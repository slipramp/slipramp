package artifact

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	logStreamPollPeriod         = 250 * time.Millisecond
	maximumLogStreamReadWorkers = 16
	maximumLogStreamSourceReads = 128
)

type LogStreamChunk struct {
	OffsetBytes     int64
	NextOffsetBytes int64
	Contents        []byte
}

// LogStream reads bounded batches of durable log bytes on demand. Next calls
// must be serial; Close may run concurrently to cancel a pending read. EOF
// means the log is drained.
type LogStream interface {
	Next() (LogStreamChunk, error)
	Close() error
}

type durableLogStream struct {
	service    *Service
	ctx        context.Context
	cancel     context.CancelFunc
	artifactID uuid.UUID
	cursor     int64
	pending    []LogChunk
	terminal   error
}

func (s *Service) StreamLog(
	ctx context.Context,
	runID uuid.UUID,
	artifactID *uuid.UUID,
	offsetBytes int64,
) (LogStream, error) {
	if offsetBytes < 0 {
		return nil, invalid("log offset must not be negative")
	}
	record, err := s.runLogArtifact(ctx, runID, artifactID)
	if err != nil {
		return nil, err
	}
	if record.RunID != runID || record.Kind != KindLog || record.RetentionState != RetentionRetained {
		return nil, ErrNotFound
	}
	if offsetBytes > record.SizeBytes {
		return nil, invalid("log offset exceeds durable size")
	}

	streamContext, cancel := context.WithCancel(ctx)
	stream := &durableLogStream{
		service:    s,
		ctx:        streamContext,
		cancel:     cancel,
		artifactID: record.ID,
		cursor:     offsetBytes,
	}
	return stream, nil
}

func (s *Service) runLogArtifact(ctx context.Context, runID uuid.UUID, artifactID *uuid.UUID) (Artifact, error) {
	if artifactID != nil {
		return s.artifacts.GetArtifact(ctx, *artifactID)
	}
	run, err := s.runs.GetRunArtifactContext(ctx, runID)
	if err != nil {
		return Artifact{}, err
	}
	return s.artifacts.GetArtifactByRunAndName(ctx, runID, run.LogName())
}

func (s *durableLogStream) Next() (LogStreamChunk, error) {
	if s.terminal != nil {
		return LogStreamChunk{}, s.terminal
	}
	chunk, err := s.next()
	if err != nil {
		s.terminal = err
		_ = s.Close()
	}

	return chunk, err
}

func (s *durableLogStream) next() (LogStreamChunk, error) {
	for {
		if err := s.ctx.Err(); err != nil {
			return LogStreamChunk{}, err
		}
		if len(s.pending) == 0 {
			chunks, err := s.service.logChunks.ListLogChunks(s.ctx, s.artifactID, s.cursor)
			if err != nil {
				return LogStreamChunk{}, logStreamSourceError("list log chunks", err)
			}
			s.pending = chunks
		}
		result := LogStreamChunk{OffsetBytes: s.cursor, NextOffsetBytes: s.cursor}
		selected := make([]LogChunk, 0, min(len(s.pending), maximumLogStreamSourceReads))
		selectionCursor := s.cursor
		var resultSize int64
		for sourceReads := 0; len(s.pending) > 0 && sourceReads < maximumLogStreamSourceReads; {
			chunk := s.pending[0]
			if chunk.EndOffset() <= selectionCursor {
				s.pending = s.pending[1:]
				continue
			}
			if chunk.OffsetBytes > selectionCursor {
				return LogStreamChunk{}, fmt.Errorf("log chunk gap at byte %d", selectionCursor)
			}

			remainingBytes := chunk.EndOffset() - selectionCursor
			if resultSize > 0 && resultSize+remainingBytes > MaxLogChunkSizeBytes {
				break
			}

			s.pending = s.pending[1:]
			selected = append(selected, chunk)
			resultSize += remainingBytes
			result.NextOffsetBytes = chunk.EndOffset()
			selectionCursor = chunk.EndOffset()
			sourceReads++
		}
		if len(selected) > 0 {
			result.Contents = make([]byte, 0, resultSize)
			return s.readChunks(result, selected)
		}

		record, err := s.service.artifacts.GetArtifact(s.ctx, s.artifactID)
		if err != nil {
			return LogStreamChunk{}, logStreamSourceError("get log artifact", err)
		}
		if err := s.ctx.Err(); err != nil {
			return LogStreamChunk{}, err
		}
		if s.cursor >= record.SizeBytes {
			switch record.State {
			case StateSealed:
				return LogStreamChunk{}, io.EOF
			case StateFailed:
				return LogStreamChunk{}, ErrLogFailed
			}
		}

		timer := time.NewTimer(logStreamPollPeriod)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return LogStreamChunk{}, s.ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *durableLogStream) readChunks(
	result LogStreamChunk,
	chunks []LogChunk,
) (LogStreamChunk, error) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()

	results := make([][]byte, len(chunks))
	failures := make(chan error, 1)
	workers := make(chan struct{}, maximumLogStreamReadWorkers)
	recordFailure := func(err error) {
		select {
		case failures <- err:
		default:
		}
		cancel()
	}
	var wait sync.WaitGroup
	for index, chunk := range chunks {
		cursor := chunk.OffsetBytes
		if index == 0 {
			cursor = result.OffsetBytes
		}
		wait.Go(func() {
			select {
			case workers <- struct{}{}:
				defer func() { <-workers }()
			case <-ctx.Done():
				recordFailure(ctx.Err())
				return
			}

			contents, err := s.readChunk(ctx, chunk, cursor)
			if err != nil {
				recordFailure(err)
				return
			}
			results[index] = contents
		})
	}
	wait.Wait()

	select {
	case err := <-failures:
		return LogStreamChunk{}, err
	default:
	}

	for _, contents := range results {
		result.Contents = append(result.Contents, contents...)
	}
	s.cursor = result.NextOffsetBytes

	return result, nil
}

func (s *durableLogStream) readChunk(ctx context.Context, chunk LogChunk, cursor int64) ([]byte, error) {
	object, err := s.service.contents.Open(ctx, chunk.ObjectKey)
	if err != nil {
		return nil, logStreamSourceError("open log chunk", err)
	}
	closeBody := sync.OnceValue(object.Body.Close)
	stopClose := context.AfterFunc(ctx, func() { _ = closeBody() })
	contents, readErr := io.ReadAll(object.Body)
	stopClose()
	closeErr := closeBody()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if readErr != nil || closeErr != nil {
		return nil, logStreamSourceError("read log chunk", errors.Join(readErr, closeErr))
	}
	if int64(len(contents)) != chunk.SizeBytes {
		return nil, fmt.Errorf(
			"log chunk at byte %d has size %d, expected %d",
			chunk.OffsetBytes,
			len(contents),
			chunk.SizeBytes,
		)
	}

	start := max(cursor-chunk.OffsetBytes, 0)
	if start > int64(len(contents)) {
		return nil, errors.New("log cursor exceeds chunk contents")
	}

	return contents[start:], nil
}

func (s *durableLogStream) Close() error {
	s.cancel()

	return nil
}

func logStreamSourceError(operation string, err error) error {
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %s: %w", operation, err.Error(), io.ErrUnexpectedEOF)
	}

	return fmt.Errorf("%s: %w", operation, err)
}
