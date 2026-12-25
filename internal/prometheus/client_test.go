package prometheus_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/slipramp/slipramp/internal/prometheus"
)

func testClient(t *testing.T, timeout time.Duration, handler http.HandlerFunc) *prometheus.Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	base, err := url.Parse(server.URL + "/tenant/")
	if err != nil {
		t.Fatal(err)
	}
	httpClient := server.Client()
	httpClient.Timeout = timeout
	client := prometheus.NewClient(base, httpClient, "private-token", 1)
	t.Cleanup(client.Close)
	return client
}

func TestClientQueries(t *testing.T) {
	t.Parallel()

	const query = `sum(rate(requests{path="/a&b",job=~"api|web"}[5m])) + 1`
	start := time.Unix(100, 125000000).In(time.FixedZone("offset", -5*60*60))
	client := testClient(t, time.Second, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Accept") != "application/json" ||
			r.Header.Get("Authorization") != "Bearer private-token" || r.URL.Query().Get("query") != query {
			t.Error("unexpected query or credentials")
		}
		params := r.URL.Query()
		switch r.URL.Path {
		case "/tenant/api/v1/query":
			if len(params) != 2 || params.Get("time") != "1970-01-01T00:01:40.125Z" {
				t.Errorf("instant parameters = %v", params)
			}
			_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"scalar","result":[100.125,"-1.25"]}}`)
		case "/tenant/api/v1/query_range":
			if params.Get("start") != "1970-01-01T00:01:40.125Z" || params.Get("end") != "1970-01-01T00:02:20.125Z" ||
				params.Get("step") != "10000ms" || params.Get("limit") != "2" {
				t.Errorf("range parameters = %v", params)
			}
			_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[
				{"metric":{"secret":"private-label"},"values":[[110.125,"0"],[130.125,"-2.5"]]}
			]}}`)
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	})

	value, err := client.Query(t.Context(), query, start)
	if err != nil || value != -1.25 {
		t.Fatalf("instant query = %v, %v", value, err)
	}
	points, err := client.QueryRange(t.Context(), query, start, start.Add(40*time.Second), 10*time.Second)
	if err != nil || len(points) != 5 {
		t.Fatalf("range query = %v, %v", points, err)
	}
	for i, point := range points {
		if !point.Time.Equal(start.Add(time.Duration(i)*10*time.Second)) || point.Time.Location() != time.UTC {
			t.Errorf("time at step %d = %v", i, point.Time)
		}
	}
	if points[0].Value != nil || points[2].Value != nil || points[4].Value != nil ||
		points[1].Value == nil || *points[1].Value != 0 || points[3].Value == nil || *points[3].Value != -2.5 {
		t.Errorf("expected gaps surrounding a real zero and -2.5, got %v", points)
	}
}

func TestClientResponseErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"upstream error", 503, "private-token", "source returned HTTP 503"},
		{"query failure", 200, `{"status":"error","error":"private-query"}`, "query was unsuccessful"},
		{"invalid JSON", 200, `{"private-label"`, "response was malformed"},
		{"oversized", 200, strings.Repeat("x", prometheus.MaximumResponseSize+1), "response exceeded the size limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := testClient(t, time.Second, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			at := time.Now()
			_, err := client.Query(t.Context(), "private-query", at)
			if err == nil || err.Error() != tc.want {
				t.Errorf("instant error = %v, want %q", err, tc.want)
			}
			points, err := client.QueryRange(t.Context(), "private-query", at, at.Add(time.Minute), time.Second)
			if points != nil || err == nil || err.Error() != tc.want {
				t.Errorf("range = %v, %v, want %q", points, err, tc.want)
			}
		})
	}
}

func TestClientCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := testClient(t, time.Second, func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})
	_, err := client.Query(ctx, "private-query", time.Now())
	if err == nil || err.Error() != "request was canceled" {
		t.Fatalf("cancellation error = %v", err)
	}
}

func TestRangeSourceTimeoutDuringRead(t *testing.T) {
	t.Parallel()

	client := testClient(t, 100*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"status":`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	start := time.Now()
	points, err := client.QueryRange(t.Context(), "private-query", start, start.Add(time.Minute), time.Second)
	if points != nil || err == nil || err.Error() != "request timed out" {
		t.Fatalf("timeout result = %v, %v", points, err)
	}
}
