package health

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/slipramp/slipramp/internal/prometheus"
)

type QueryObserver interface {
	ObserveHealthQuery(ctx context.Context, history, success bool, elapsed time.Duration)
}

type Service struct {
	observer QueryObserver
	store    Store
	sources  map[string]prometheus.Source
	logger   *slog.Logger
	now      func() time.Time
	wake     chan struct{}
}

func NewService(
	store Store, sources map[string]prometheus.Source,
	logger *slog.Logger, observer QueryObserver,
) *Service {
	return &Service{
		observer: observer,
		store:    store,
		sources:  sources,
		logger:   logger.With("component", "health"),
		now:      time.Now,
		wake:     make(chan struct{}, 1),
	}
}

// Notify coalesces catalog and Stage updates. Periodic reconciliation also
// catches removals, stale Stage mappings and missed notifications.
func (s *Service) Notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type queryKey struct {
	source string
	query  string
}

type metricKey struct {
	DefinitionKey
	metric string
}

type poll struct {
	key       queryKey
	consumers []metricKey
	next      time.Time
	failures  int
	cancel    context.CancelFunc
}

type completion struct {
	task   *poll
	failed bool
}

func (s *Service) Run(ctx context.Context) {
	if len(s.sources) == 0 {
		return
	}
	polls := make(map[queryKey]*poll)
	active := make(map[string]int)
	finished := make(chan completion)
	var workers sync.WaitGroup
	defer workers.Wait()

	s.reconcile(ctx, polls)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for ctx.Err() == nil {
		// Limit worker creation before queuing at the shared source budget.
		// A slow source can occupy only its own workers.
		var due <-chan time.Time
		for {
			task := s.nextPoll(polls, active)
			if task == nil {
				break
			}
			if delay := task.next.Sub(s.now()); delay > 0 {
				due = time.After(delay)
				break
			}

			queryCtx, cancel := context.WithCancel(ctx)
			task.cancel = cancel
			active[task.key.source]++
			// Pin recipients before starting the query. A catalog edit can
			// replace them while this request is running.
			consumers := task.consumers
			workers.Go(func() {
				failed := s.observe(queryCtx, task.key, consumers)
				select {
				case finished <- completion{task: task, failed: failed}:
				case <-ctx.Done():
				}
			})
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reconcile(ctx, polls)
		case <-s.wake:
			s.reconcile(ctx, polls)
		case <-due:
		case result := <-finished:
			task := result.task
			active[task.key.source]--
			task.cancel()
			task.cancel = nil
			if result.failed {
				task.failures++
			} else {
				task.failures = 0
			}
			interval := s.sources[task.key.source].Interval
			task.next = s.now().Add(pollDelay(interval, task.failures))
		}
	}
}

func (s *Service) nextPoll(polls map[queryKey]*poll, active map[string]int) *poll {
	var next *poll
	for key, task := range polls {
		if task.cancel != nil || active[key.source] >= s.sources[key.source].Client.HealthConcurrency() {
			continue
		}
		if next == nil || task.next.Before(next.next) {
			next = task
		}
	}
	return next
}

func (s *Service) reconcile(ctx context.Context, polls map[queryKey]*poll) {
	attachments, err := s.store.ListHealthAttachments(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("list Health attachments", "error", err)
		}
		return
	}

	now := s.now()
	seen := make(map[DefinitionKey]bool)
	demand := make(map[queryKey][]metricKey)
	for _, a := range attachments {
		if a.Definition == nil || a.stale(now) || seen[a.DefinitionKey] {
			continue
		}
		seen[a.DefinitionKey] = true
		spec := a.Definition.Spec
		if _, ok := s.sources[spec.Source]; !ok {
			continue
		}
		for _, metric := range spec.Metrics {
			key := queryKey{source: spec.Source, query: metric.Query}
			demand[key] = append(demand[key], metricKey{DefinitionKey: a.DefinitionKey, metric: metric.Name})
		}
	}

	for key, task := range polls {
		if _, needed := demand[key]; !needed {
			if task.cancel != nil {
				task.cancel()
			}
			delete(polls, key)
		}
	}
	for key, consumers := range demand {
		if polls[key] == nil {
			polls[key] = &poll{key: key}
		}
		polls[key].consumers = consumers
	}
}

func (s *Service) observe(ctx context.Context, key queryKey, consumers []metricKey) bool {
	source := s.sources[key.source]
	at := s.now().UTC()
	// Include time waiting for a slot in the bound on an observation attempt.
	requestCtx, cancel := context.WithTimeout(ctx, source.Interval)
	defer cancel()
	started := time.Now()
	value, err := source.Client.Query(requestCtx, key.query, at)
	s.recordQuery(ctx, false, err, started)
	sample := Observation{EvaluatedAt: at, ValidUntil: at.Add(3 * source.Interval)}
	if err != nil {
		sample.Diagnostic = "Prometheus " + err.Error() + "."
	} else {
		sample.Value = &value
	}

	failed := err != nil
	for _, consumer := range consumers {
		if ctx.Err() != nil {
			break
		}
		if err := s.store.UpsertHealthObservation(ctx, consumer.DefinitionKey, consumer.metric, sample); err != nil {
			if ctx.Err() == nil {
				s.logger.Warn("record Health observation",
					"repository_id", consumer.RepositoryID,
					"metric", consumer.metric,
					"error", err,
				)
			}
			failed = true
		}
	}
	return failed
}

func pollDelay(interval time.Duration, failures int) time.Duration {
	if failures == 0 {
		return interval
	}
	limit := max(time.Minute, interval)
	delay := interval
	for i := 1; i < failures && delay < limit; i++ {
		delay = min(2*delay, limit)
	}
	return min(limit, max(interval, time.Duration(float64(delay)*(0.9+0.2*rand.Float64()))))
}

func (s *Service) recordQuery(ctx context.Context, history bool, err error, started time.Time) {
	if s.observer != nil && ctx.Err() != context.Canceled {
		s.observer.ObserveHealthQuery(ctx, history, err == nil, time.Since(started))
	}
}
