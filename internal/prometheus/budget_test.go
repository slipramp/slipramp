package prometheus_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/slipramp/slipramp/internal/prometheus"
)

type blockingTransport struct {
	started chan string
	resume  chan struct{}
}

func (b blockingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	b.started <- r.URL.Query().Get("query")
	select {
	case <-r.Context().Done():
		return nil, r.Context().Err()
	case <-b.resume:
	}
	data := `{"resultType":"scalar","result":[100,"1"]}`
	if strings.HasSuffix(r.URL.Path, "query_range") {
		data = `{"resultType":"matrix","result":[{"values":[[100,"1"]]}]}`
	}
	return &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(strings.NewReader(`{"status":"success","data":` + data + `}`)),
	}, nil
}

func TestSourceBudgetPrioritizesGates(t *testing.T) {
	t.Parallel()
	for _, limit := range []int{1, 2} {
		synctest.Test(t, func(t *testing.T) {
			transport := blockingTransport{started: make(chan string, 8), resume: make(chan struct{})}
			client := prometheus.NewClient(&url.URL{Scheme: "https", Host: "metrics.test"},
				&http.Client{Transport: transport}, "", limit)
			defer client.Close()
			ctx := t.Context()
			at := time.Unix(100, 0)
			check := func(expected string) {
				t.Helper()
				synctest.Wait()
				if expected == "" {
					if len(transport.started) > 0 {
						t.Fatalf("limit %d: unexpected request %s", limit, <-transport.started)
					}
					return
				}
				select {
				case got := <-transport.started:
					if got != expected {
						t.Fatalf("limit %d: started %s, want %s", limit, got, expected)
					}
				default:
					t.Fatalf("limit %d: %s did not start", limit, expected)
				}
			}
			go func() {
				if _, err := client.Query(ctx, "poll", at); err != nil {
					t.Error(err)
				}
			}()
			check("poll")
			go func() {
				if _, err := client.QueryRange(ctx, "chart", at, at.Add(time.Second), time.Second); err != nil {
					t.Error(err)
				}
			}()
			check("")
			canceled, cancel := context.WithCancel(ctx)
			go func() {
				if _, err := client.Query(canceled, "canceled", at); err == nil {
					t.Error("canceled waiter unexpectedly succeeded")
				}
			}()
			synctest.Wait()
			cancel()
			check("")
			go func() {
				if _, err := client.QueryGate(ctx, "gate", at); err != nil {
					t.Error(err)
				}
			}()
			if limit == 1 {
				check("")
				transport.resume <- struct{}{}
			}
			check("gate")
			if limit == 2 {
				transport.resume <- struct{}{}
			}
			transport.resume <- struct{}{}
			check("chart")
			transport.resume <- struct{}{}
			check("")
		})
	}
}
