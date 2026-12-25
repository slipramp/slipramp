package health

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/prometheus"
)

const MaxMarkers = 100

var (
	ErrRange       = errors.New("choose a Health range of 1h, 6h, 24h or 7d")
	ErrUnavailable = errors.New("workload history is unavailable for this attachment")
)

type History struct {
	CatalogRevisionID uuid.UUID `json:"catalogRevisionId"`
	DefinitionDigest  string    `json:"definitionDigest"`
	Start             time.Time `json:"start"`
	End               time.Time `json:"end"`
	StepSeconds       int       `json:"stepSeconds"`
	GrafanaURL        string    `json:"grafanaUrl,omitempty"`
	Series            []Series  `json:"series"`
	Markers           []Marker  `json:"markers"`
	MarkersTruncated  bool      `json:"markersTruncated"`
}

type Series struct {
	Name          string     `json:"name"`
	Values        []*float64 `json:"values"`
	Diagnostic    string     `json:"diagnostic,omitempty"`
	PrometheusURL string     `json:"prometheusUrl,omitempty"`
}

type Marker struct {
	Time    time.Time `json:"time"`
	Type    string    `json:"type"`
	Outcome string    `json:"outcome"`
	Action  string    `json:"action,omitempty"`
	Link    string    `json:"link"`
}

// Each window has at most 361 points per metric, including both endpoints.
var windows = map[string]struct{ width, step time.Duration }{
	"1h":  {time.Hour, 15 * time.Second},
	"6h":  {6 * time.Hour, time.Minute},
	"24h": {24 * time.Hour, 5 * time.Minute},
	"7d":  {7 * 24 * time.Hour, 30 * time.Minute},
}

func (s *Service) History(ctx context.Context, subject Subject, span string) (History, error) {
	window, ok := windows[span]
	if !ok {
		return History{}, ErrRange
	}
	state, err := s.store.GetHealthState(ctx, subject)
	if err != nil {
		return History{}, err
	}
	now := s.now().UTC()
	a := state.Attachment
	if !a.Attached || a.Definition == nil || a.stale(now) {
		return History{}, ErrUnavailable
	}
	spec := a.Definition.Spec
	source, ok := s.sources[spec.Source]
	if !ok {
		return History{}, ErrUnavailable
	}

	end := now.Truncate(time.Millisecond)
	start := end.Add(-window.width)
	markers, err := s.store.ListHealthMarkers(ctx, subject, start, end)
	if err != nil {
		return History{}, err
	}
	result := History{
		CatalogRevisionID: a.CatalogRevisionID,
		DefinitionDigest:  a.DefinitionDigest,
		Start:             start,
		End:               end,
		StepSeconds:       int(window.step.Seconds()),
		Markers:           markers[:min(len(markers), MaxMarkers)],
		MarkersTruncated:  len(markers) > MaxMarkers,
		Series:            make([]Series, len(spec.Metrics)),
	}
	if dashboard := source.GrafanaDashboards[a.RepositoryName+"/"+a.Name]; dashboard != "" {
		result.GrafanaURL = dashboard + "?from=" + strconv.FormatInt(start.UnixMilli(), 10) +
			"&to=" + strconv.FormatInt(end.UnixMilli(), 10)
	}

	// Query each distinct expression once. All series share the same deadline,
	// including time queued behind release checks or other charts.
	queries := make(map[string][]int)
	for i, metric := range spec.Metrics {
		queries[metric.Query] = append(queries[metric.Query], i)
	}
	queryCtx, cancel := context.WithTimeout(ctx, prometheus.MaximumRangeTimeout)
	defer cancel()
	var workers sync.WaitGroup
	for query, indices := range queries {
		workers.Go(func() {
			series := s.rangeQuery(queryCtx, source, query, span, start, end, window.step)
			for _, i := range indices {
				series.Name = spec.Metrics[i].Name
				result.Series[i] = series
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return History{}, ctx.Err()
	}
	return result, nil
}

func (s *Service) rangeQuery(
	ctx context.Context, source prometheus.Source, query, span string, start, end time.Time, step time.Duration,
) Series {
	series := Series{Values: []*float64{}}
	if source.PublicURL != "" {
		base, err := url.Parse(source.PublicURL)
		if err == nil {
			series.PrometheusURL = prometheus.ViewerURL(base, query, span, &end)
		}
	}

	started := time.Now()
	points, err := source.Client.QueryRange(ctx, query, start, end, step)
	s.recordQuery(ctx, true, err, started)
	if err != nil {
		series.Diagnostic = "Prometheus " + err.Error() + "."
		return series
	}
	series.Values = make([]*float64, len(points))
	for i, point := range points {
		series.Values[i] = point.Value
	}
	return series
}
