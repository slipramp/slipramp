package prometheus

import (
	"context"
	"slices"
	"sync"
)

// A source reserves one slot for release checks when possible. At capacity
// one a running request finishes normally and a waiting Gate takes the next
// slot. Each class is FIFO, including chart requests alongside polling.
type budget struct {
	mu      sync.Mutex
	limit   int
	active  int
	normal  int
	gates   []chan struct{}
	queries []chan struct{}
}

func (c *Client) HealthConcurrency() int {
	return max(1, c.budget.limit-1)
}

func (b *budget) acquire(ctx context.Context, gate bool) error {
	b.mu.Lock()
	queue := &b.queries
	if gate {
		queue = &b.gates
	}
	ready := make(chan struct{})
	*queue = append(*queue, ready)
	b.admit()
	b.mu.Unlock()

	select {
	case <-ready:
		return nil
	case <-ctx.Done():
		b.mu.Lock()
		if index := slices.Index(*queue, ready); index >= 0 {
			*queue = slices.Delete(*queue, index, index+1)
			b.mu.Unlock()
		} else {
			// Admission raced cancellation and already counted this request.
			b.mu.Unlock()
			b.release(gate)
		}
		return ctx.Err()
	}
}

func (b *budget) release(gate bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active--
	if !gate {
		b.normal--
	}
	b.admit()
}

func (b *budget) admit() {
	for b.active < b.limit {
		queue := &b.gates
		if len(*queue) == 0 {
			if len(b.queries) == 0 || b.normal >= max(1, b.limit-1) {
				return
			}
			queue = &b.queries
			b.normal++
		}
		b.active++
		close((*queue)[0])
		*queue = (*queue)[1:]
	}
}
