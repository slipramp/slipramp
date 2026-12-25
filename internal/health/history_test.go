package health

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/prometheus"
)

type historyStore struct {
	summaryStore
	markers []Marker
}

func (s *historyStore) ListHealthMarkers(context.Context, Subject, time.Time, time.Time) ([]Marker, error) {
	return s.markers, nil
}

func TestHistoryBoundedSharedQueriesAndViewerLinks(t *testing.T) {
	t.Parallel()
	a := testAttachment("main", "sum(rate(errors[1m]))")
	a.RepositoryName = "ops"
	a.Definition.Spec.Metrics = append(a.Definition.Spec.Metrics,
		catalog.HealthMetric{Name: "same", Query: a.Definition.Spec.Metrics[0].Query},
		catalog.HealthMetric{Name: "other", Query: "other"})
	store := &historyStore{markers: make([]Marker, MaxMarkers+1)}
	store.state.Attachment = a
	var calls atomic.Int32
	source := pollSource(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Query().Get("query") == "other" {
			return sampleResponse(http.StatusServiceUnavailable), nil
		}
		const body = `{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"secret":"label"},"values":[[100,"1"],[130,"2"]]}
		]}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	source.PublicURL = "https://viewer.example/prom"
	source.GrafanaDashboards = map[string]string{"ops/service": "https://grafana.example/d/service"}
	service := NewService(store, map[string]prometheus.Source{"main": source}, slog.New(slog.DiscardHandler), nil)
	service.now = func() time.Time { return time.Unix(3700, 0) }
	result, err := service.History(t.Context(), Subject{}, "1h")
	if err != nil || len(result.Series) != 3 || calls.Load() != 2 || result.CatalogRevisionID != a.CatalogRevisionID ||
		result.DefinitionDigest != a.DefinitionDigest || !result.MarkersTruncated || len(result.Markers) != MaxMarkers {
		t.Fatalf("history=%#v, calls=%d, err=%v", result, calls.Load(), err)
	}
	if result.GrafanaURL != "https://grafana.example/d/service?from=100000&to=3700000" {
		t.Fatal(result.GrafanaURL)
	}
	for i, name := range []string{"errors", "same"} {
		series := result.Series[i]
		v := series.Values
		if series.Name != name || len(v) != 241 || v[0] == nil || *v[0] != 1 || v[1] != nil || v[2] == nil || *v[2] != 2 {
			t.Fatalf("series = %#v", series)
		}
		link, err := url.Parse(series.PrometheusURL)
		if err != nil || link.Host != "viewer.example" || link.Path != "/prom/query" ||
			link.Query().Get("g0.expr") != a.Definition.Spec.Metrics[0].Query || link.Query().Get("g0.range_input") != "1h" ||
			link.Query().Get("g0.end_input") != "1970-01-01T01:01:40.000Z" {
			t.Fatalf("viewer = %s", series.PrometheusURL)
		}
	}
	if failed := result.Series[2]; len(failed.Values) != 0 || !strings.Contains(failed.Diagnostic, "503") {
		t.Fatalf("failed metric = %#v", failed)
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "private.test") || strings.Contains(string(data), "secret") {
		t.Fatalf("unsafe history: %s, %v", data, err)
	}
}

func TestHistoryRequiresCurrentAttachmentAndFixedWindow(t *testing.T) {
	t.Parallel()
	a := testAttachment("main", "hidden_query")
	store := &historyStore{}
	source := pollSource(func(*http.Request) (*http.Response, error) { return sampleResponse(503), nil })
	source.GrafanaDashboards = map[string]string{"other/service": "https://grafana.example/d/service"}
	service := NewService(store, map[string]prometheus.Source{"main": source}, slog.New(slog.DiscardHandler), nil)
	read := func(span string, want error) History {
		t.Helper()
		got, err := service.History(t.Context(), Subject{}, span)
		if !errors.Is(err, want) {
			t.Fatalf("History(%q) = %v, want %v", span, err, want)
		}
		return got
	}
	read("2h", ErrRange)
	read("7d", ErrUnavailable)
	store.state.Attachment = testAttachment("removed", "missing")
	read("7d", ErrUnavailable)
	store.state.Attachment = a
	store.state.Attachment.StaleAfter = time.Unix(1, 0)
	read("7d", ErrUnavailable)
	store.state.Attachment = a
	for span, count := range map[string]int{"1h": 241, "6h": 361, "24h": 289, "7d": 337} {
		result := read(span, nil)
		if int(result.End.Sub(result.Start)/time.Second)/result.StepSeconds+1 != count ||
			result.GrafanaURL != "" || result.Series[0].PrometheusURL != "" {
			t.Fatalf("window %s = %#v", span, result)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := service.History(ctx, Subject{}, "1h"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

type historyTimeouts struct {
	failures atomic.Int32
}

func (h *historyTimeouts) ObserveHealthQuery(_ context.Context, history, success bool, duration time.Duration) {
	if history && !success && duration == prometheus.MaximumRangeTimeout {
		h.failures.Add(1)
	}
}

func TestHistoryCountsTimeoutsIncludingQueuedQueries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a := testAttachment("main", "stalled")
		a.Definition.Spec.Metrics = append(a.Definition.Spec.Metrics, catalog.HealthMetric{Name: "second", Query: "queued"})
		store := &historyStore{}
		store.state.Attachment = a
		source := pollSource(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		observer := &historyTimeouts{}
		service := NewService(store, map[string]prometheus.Source{"main": source}, slog.New(slog.DiscardHandler), observer)
		result, err := service.History(t.Context(), Subject{}, "1h")
		if err != nil || len(result.Series) != 2 || observer.failures.Load() != 2 {
			t.Fatalf("history = %#v, failures = %d, err = %v", result, observer.failures.Load(), err)
		}
		for _, series := range result.Series {
			if !strings.Contains(series.Diagnostic, "timed out") {
				t.Fatalf("series = %#v", series)
			}
		}
	})
}
