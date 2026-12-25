package prometheus_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/slipramp/slipramp/internal/prometheus"
)

func TestRangeRejectsInvalidRequestsBeforeSending(t *testing.T) {
	t.Parallel()

	client := testClient(t, time.Second, func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("sent an invalid range to the source")
	})
	start := time.Unix(100, 0)
	for _, tc := range []struct {
		name         string
		window, step time.Duration
	}{
		{"backwards", -time.Second, time.Second},
		{"empty", 0, time.Second},
		{"too long", prometheus.MaximumRangeWindow + time.Nanosecond, time.Hour},
		{"no step", time.Minute, 0},
		{"negative step", time.Minute, -time.Second},
		{"fractional millisecond", time.Minute, time.Second + time.Microsecond},
		{"too many inclusive points", prometheus.MaximumRangePoints * time.Second, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			points, err := client.QueryRange(t.Context(), "up", start, start.Add(tc.window), tc.step)
			if err == nil || points != nil {
				t.Fatalf("invalid range returned %v, %v", points, err)
			}
		})
	}
}

func TestRangeLimitsIncludeEndpoints(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		window, step time.Duration
		want         int
	}{
		{"window", prometheus.MaximumRangeWindow, time.Hour, 169},
		{"points", (prometheus.MaximumRangePoints - 1) * time.Second, time.Second, prometheus.MaximumRangePoints},
		{"partial last step", 1500 * time.Millisecond, time.Second, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Unix(100, 0)
			last := start.Add(time.Duration(tc.want-1) * tc.step)
			client := testClient(t, time.Second, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[
					{"values":[[100,"1"],[%d,"2"]]}
				]}}`, last.Unix())
			})
			points, err := client.QueryRange(t.Context(), "up", start, start.Add(tc.window), tc.step)
			if err != nil || len(points) != tc.want {
				t.Fatalf("got %d points, %v, want %d", len(points), err, tc.want)
			}
			if points[0].Value == nil || *points[0].Value != 1 ||
				points[tc.want-1].Value == nil || *points[tc.want-1].Value != 2 {
				t.Error("missing range endpoints")
			}
		})
	}
}

func TestRangeRejectsInvalidSeries(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, resultType, result string
	}{
		{"instant vector", "vector", `[{"value":[100,"1"]}]`},
		{"malformed result", "matrix", `{}`},
		{"no series", "matrix", `[]`},
		{"two series", "matrix", `[{"values":[[100,"1"]]},{"values":[[101,"1"]]}]`},
		{"empty series", "matrix", `[{"values":[]}]`},
		{"histogram", "matrix", `[{"values":[[100,"1"]],"histograms":[[101,{}]]}]`},
		{"null timestamp", "matrix", `[{"values":[[null,"1"]]}]`},
		{"malformed pair", "matrix", `[{"values":[[100,"1",2]]}]`},
		{"invalid numeric encoding", "matrix", `[{"values":[[100,1]]}]`},
		{"NaN", "matrix", `[{"values":[[100,"1"],[101,"NaN"]]}]`},
		{"infinite", "matrix", `[{"values":[[100,"+Inf"]]}]`},
		{"out of order", "matrix", `[{"values":[[102,"1"],[100,"2"]]}]`},
		{"duplicate", "matrix", `[{"values":[[101,"1"],[101,"2"]]}]`},
		{"off step", "matrix", `[{"values":[[100.5,"1"]]}]`},
		{"before start", "matrix", `[{"values":[[99,"1"]]}]`},
		{"after end", "matrix", `[{"values":[[103,"1"]]}]`},
		{"excess points", "matrix", `[{"values":[[100,"1"],[101,"1"],[102,"1"],[103,"1"]]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testClient(t, time.Second, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":%q,"result":%s}}`, tc.resultType, tc.result)
			})
			start := time.Unix(100, 0)
			points, err := client.QueryRange(t.Context(), "up", start, start.Add(2*time.Second), time.Second)
			if err == nil || points != nil {
				t.Fatalf("invalid series returned %v, %v", points, err)
			}
		})
	}
}

type stalledTransport struct{}

func (stalledTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func TestRangeTimeoutCapsLongSourceTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		base := &url.URL{Scheme: "https", Host: "example.test"}
		client := prometheus.NewClient(base, &http.Client{Transport: stalledTransport{}, Timeout: time.Minute}, "", 1)
		start := time.Now()
		_, err := client.QueryRange(t.Context(), "up", start, start.Add(time.Minute), time.Second)
		if err == nil || err.Error() != "request timed out" || time.Since(start) != prometheus.MaximumRangeTimeout {
			t.Fatalf("range returned %v after %v", err, time.Since(start))
		}
	})
}
