package health

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/prometheus"
)

type pollStore struct {
	Store
	mu          sync.Mutex
	attachments []Attachment
	samples     map[metricKey]Observation
}

func (s *pollStore) ListHealthAttachments(context.Context) ([]Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attachments, nil
}

func (s *pollStore) UpsertHealthObservation(
	_ context.Context, key DefinitionKey, name string, sample Observation,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samples[metricKey{DefinitionKey: key, metric: name}] = sample
	return nil
}

func (s *pollStore) observations() map[metricKey]Observation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.samples)
}

func (s *pollStore) replace(attachments ...Attachment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attachments = attachments
}

type sourceTransport func(*http.Request) (*http.Response, error)

func (f sourceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func pollSource(transport sourceTransport) prometheus.Source {
	base := &url.URL{Scheme: "https", Host: "private.test"}
	client := prometheus.NewClient(base, &http.Client{Transport: transport}, "", 1)
	return prometheus.Source{Client: client, Interval: 10 * time.Second}
}

func sampleResponse(status int) *http.Response {
	body := `{"status":"success","data":{"resultType":"scalar","result":[100,"0.03"]}}`
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestPollDemandAndCancellation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		first := testAttachment("main", "same_query")
		second := testAttachment("main", "same_query")
		second.Definition.Spec.Metrics[0].Warning.Above = new(0.04)
		second.Definition.Spec.Metrics = append(second.Definition.Spec.Metrics,
			catalog.HealthMetric{Name: "context", Query: "same_query", Unit: "number"})
		stalled := testAttachment("stalled", "same_query")
		stale := testAttachment("main", "stale_query")
		stale.StaleAfter = time.Now().Add(-time.Second)
		store := &pollStore{
			attachments: []Attachment{first, first, second, stalled, stale, testAttachment("removed", "missing")},
			samples:     make(map[metricKey]Observation),
		}
		var calls atomic.Int32
		canceled := false
		service := NewService(store, map[string]prometheus.Source{
			"main": pollSource(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				if r.URL.Query().Get("query") != "same_query" {
					t.Error("polled stale Stage")
				}
				return sampleResponse(200), nil
			}),
			"stalled": pollSource(func(r *http.Request) (*http.Response, error) {
				<-r.Context().Done()
				canceled = true
				return nil, r.Context().Err()
			}),
		}, slog.New(slog.DiscardHandler), nil)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go service.Run(ctx)
		synctest.Wait()
		if calls.Load() != 1 || canceled || len(store.observations()) != 3 {
			t.Fatalf("calls %d, canceled %v, observations %#v", calls.Load(), canceled, store.observations())
		}
		for _, a := range []Attachment{first, second} {
			sample := store.observations()[metricKey{DefinitionKey: a.DefinitionKey, metric: "errors"}]
			m := currentMetric(a.Definition.Spec.Metrics[0], sample, true, time.Now())
			if sample.ValidUntil.Sub(sample.EvaluatedAt) != 30*time.Second ||
				(m.Severity == "warning") != (a.RepositoryID == first.RepositoryID) {
				t.Fatalf("per-definition observation = %#v, metric %#v", sample, m)
			}
		}

		store.replace(first)
		service.Notify()
		synctest.Wait()
		if !canceled || calls.Load() != 1 {
			t.Fatalf("removed source canceled = %v, calls = %d", canceled, calls.Load())
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatalf("periodic calls = %d", calls.Load())
		}
		store.replace()
		service.Notify()
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatal("continued polling a detached definition")
		}

		store.replace(second)
		service.Notify()
		synctest.Wait()
		if calls.Load() != 3 {
			t.Fatal("new attachment did not wake polling")
		}
	})
}

func TestPollFailureBackoffAndRecovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a := testAttachment("main", "active")
		store := &pollStore{attachments: []Attachment{a}, samples: make(map[metricKey]Observation)}
		var calls atomic.Int32
		source := pollSource(func(*http.Request) (*http.Response, error) {
			if calls.Add(1) < 3 {
				return sampleResponse(503), nil
			}
			return sampleResponse(200), nil
		})
		s := NewService(store, map[string]prometheus.Source{"main": source}, slog.New(slog.DiscardHandler), nil)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go s.Run(ctx)
		synctest.Wait()
		key := metricKey{DefinitionKey: a.DefinitionKey, metric: "errors"}
		if sample := store.observations()[key]; sample.Value != nil || sample.Diagnostic == "" {
			t.Fatalf("failed observation = %#v", sample)
		}
		time.Sleep(25 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatalf("backoff calls = %d", calls.Load())
		}
		time.Sleep(9 * time.Second)
		synctest.Wait()
		if calls.Load() != 3 || store.observations()[key].Value == nil || store.observations()[key].Diagnostic != "" {
			t.Fatalf("recovery calls %d, observation %#v", calls.Load(), store.observations()[key])
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if calls.Load() != 4 {
			t.Fatalf("did not resume normal polling: %d", calls.Load())
		}
	})
	for range 100 {
		if delay := pollDelay(10*time.Second, 100); delay < 54*time.Second || delay > time.Minute {
			t.Fatalf("delay = %v", delay)
		}
	}
}
