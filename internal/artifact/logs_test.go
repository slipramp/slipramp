package artifact

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/objectstore"
)

func TestSealLogWithManySmallChunks(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		metadata := &serviceMetadataStore{runCluster: "colo", chunks: map[int64]LogChunk{}}
		contents := &serviceContentStore{}
		service := newTestService(metadata, contents)
		runID := uuid.New()
		var log []byte
		for index := range 1025 {
			line := fmt.Appendf(nil, "log line %d\n", index)
			if err := service.AppendLogChunk(t.Context(), AppendLogChunkRequest{
				ExecutionID: runID, ClusterName: "colo", OffsetBytes: int64(len(log)), Contents: line,
			}); err != nil {
				t.Fatalf("append chunk %d: %v", index, err)
			}
			log = append(log, line...)
		}

		// At 50 ms per object, sequential verification would take over 51 seconds.
		service.contents = &delayedLogStore{ContentStore: contents, firstKey: metadata.chunks[0].ObjectKey}
		ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
		defer cancel()
		digest := fmt.Sprintf("%x", sha256.Sum256(log))
		if err := service.SealLog(ctx, SealLogRequest{
			ExecutionID: runID, ClusterName: "colo", SizeBytes: int64(len(log)), SHA256: digest,
		}); err != nil {
			t.Fatalf("seal log: %v", err)
		}
		record := metadata.record
		if record.State != StateSealed || record.SHA256 == nil || *record.SHA256 != digest {
			t.Fatalf("sealed log = %#v", record)
		}
	})
}

type delayedLogStore struct {
	ContentStore
	firstKey string
	active   atomic.Int32
}

func (s *delayedLogStore) Open(ctx context.Context, key string) (objectstore.Object, error) {
	active := s.active.Add(1)
	defer s.active.Add(-1)
	if active > maximumLogStreamReadWorkers {
		return objectstore.Object{}, fmt.Errorf("too many concurrent reads: %d", active)
	}

	// Force out-of-order completion so the digest checks reassembly order.
	if key == s.firstKey {
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if err := ctx.Err(); err != nil {
		return objectstore.Object{}, err
	}
	return s.ContentStore.Open(ctx, key)
}

func TestSealLogRejectsDamagedChunks(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name         string
		middle       string
		wantConflict bool
	}{
		{name: "gap"},
		{name: "short object", middle: "c"},
		{name: "oversized object", middle: "cde"},
		{name: "wrong digest", middle: "dc", wantConflict: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			metadata := &serviceMetadataStore{runCluster: "colo", chunks: map[int64]LogChunk{}}
			contents := &serviceContentStore{}
			service := newTestService(metadata, contents)
			runID := uuid.New()
			for index, part := range []string{"ab", "cd", "ef"} {
				if err := service.AppendLogChunk(t.Context(), AppendLogChunkRequest{
					ExecutionID: runID, ClusterName: "colo", OffsetBytes: int64(index * 2), Contents: []byte(part),
				}); err != nil {
					t.Fatal(err)
				}
			}

			if test.middle == "" {
				delete(metadata.chunks, 2)
			} else {
				contents.objects[metadata.chunks[2].ObjectKey] = test.middle
			}

			err := service.SealLog(t.Context(), SealLogRequest{
				ExecutionID: runID,
				ClusterName: "colo",
				SizeBytes:   6,
				SHA256:      fmt.Sprintf("%x", sha256.Sum256([]byte("abcdef"))),
			})
			if err == nil || metadata.record.State != StateOpen {
				t.Fatalf("seal error = %v, state = %s", err, metadata.record.State)
			}
			if errors.Is(err, ErrSealConflict) != test.wantConflict {
				t.Fatalf("unexpected seal error: %v", err)
			}
		})
	}
}
