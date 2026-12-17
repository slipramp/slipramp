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
		for len(s.pending) > 0 && s.pending[0].EndOffset() <= s.cursor {
			s.pending = s.pending[1:]
		}
		if len(s.pending) > 0 {
			batch, remaining, err := s.service.readLogBatch(s.ctx, s.cursor, s.pending)
			if err != nil {
				return LogStreamChunk{}, err
			}
			s.cursor = batch.NextOffsetBytes
			s.pending = remaining
			return batch, nil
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

// readLogBatch reads a bounded prefix of the listed chunks without waiting for
// more data. Only a reconnecting stream can start partway through the first chunk.
func (s *Service) readLogBatch(
	ctx context.Context,
	offset int64,
	chunks []LogChunk,
) (LogStreamChunk, []LogChunk, error) {
	nextOffset := min(offset, chunks[0].OffsetBytes)
	count := 0
	for count < len(chunks) && count < maximumLogStreamSourceReads {
		chunk := chunks[count]
		if chunk.OffsetBytes != nextOffset {
			return LogStreamChunk{}, nil, fmt.Errorf("log chunk gap at byte %d", nextOffset)
		}
		if chunk.SizeBytes <= 0 || chunk.SizeBytes > MaxLogChunkSizeBytes {
			return LogStreamChunk{}, nil, fmt.Errorf("invalid log chunk size %d at byte %d", chunk.SizeBytes, nextOffset)
		}
		if count > 0 && chunk.EndOffset()-offset > MaxLogChunkSizeBytes {
			break
		}
		nextOffset = chunk.EndOffset()
		count++
	}

	result := LogStreamChunk{
		OffsetBytes:     offset,
		NextOffsetBytes: nextOffset,
		Contents:        make([]byte, 0, nextOffset-offset),
	}
	batch, err := s.readChunks(ctx, result, chunks[:count])
	return batch, chunks[count:], err
}

func (s *Service) readChunks(
	ctx context.Context,
	result LogStreamChunk,
	chunks []LogChunk,
) (LogStreamChunk, error) {
	ctx, cancel := context.WithCancel(ctx)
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
	return result, nil
}

func (s *Service) readChunk(ctx context.Context, chunk LogChunk, cursor int64) ([]byte, error) {
	object, err := s.contents.Open(ctx, chunk.ObjectKey)
	if err != nil {
		return nil, logStreamSourceError("open log chunk", err)
	}
	closeBody := sync.OnceValue(object.Body.Close)
	stopClose := context.AfterFunc(ctx, func() { _ = closeBody() })
	contents, readErr := io.ReadAll(io.LimitReader(object.Body, chunk.SizeBytes+1))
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
