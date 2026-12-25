package prometheus

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/url"
	"strconv"
	"time"
)

const (
	MaximumRangeWindow  = 7 * 24 * time.Hour
	MaximumRangePoints  = 2048
	MaximumRangeTimeout = 15 * time.Second
)

// Point represents one evaluation step. A nil value is a gap in the series.
type Point struct {
	Time  time.Time
	Value *float64
}

// QueryRange returns one ordered series on the requested grid, including
// both endpoints when the window is an exact multiple of step.
func (c *Client) QueryRange(
	ctx context.Context,
	query string,
	start, end time.Time,
	step time.Duration,
) ([]Point, error) {
	if window := end.Sub(start); window < time.Millisecond || window > MaximumRangeWindow {
		return nil, errors.New("range window is invalid")
	}
	if step <= 0 || step > MaximumRangeWindow || step%time.Millisecond != 0 {
		return nil, errors.New("range step is invalid")
	}

	// Prometheus evaluates range queries at millisecond precision.
	start = start.UTC().Truncate(time.Millisecond)
	end = end.UTC().Truncate(time.Millisecond)
	count := int(end.Sub(start)/step) + 1
	if count > MaximumRangePoints {
		return nil, errors.New("range exceeds the point limit")
	}

	ctx, cancel := context.WithTimeout(ctx, MaximumRangeTimeout)
	defer cancel()

	data, err := c.request(ctx, "query_range", url.Values{
		"query": {query},
		"start": {start.Format(time.RFC3339Nano)},
		"end":   {end.Format(time.RFC3339Nano)},
		"step":  {strconv.FormatInt(step.Milliseconds(), 10) + "ms"},
		// Request a second series so truncation cannot hide a cardinality error.
		"limit": {"2"},
	}, false)
	if err != nil {
		return nil, err
	}
	if data.ResultType != "matrix" {
		return nil, errors.New("range result must be a matrix")
	}

	return parseSeries(data.Result, start, step, count)
}

func parseSeries(raw jsontext.Value, start time.Time, step time.Duration, count int) ([]Point, error) {
	var series [1]struct {
		Values     jsontext.Value `json:"values"`
		Histograms jsontext.Value `json:"histograms"`
	}
	if err := json.Unmarshal(raw, &series); err != nil {
		return nil, errors.New("matrix result must contain exactly one series")
	}
	if series[0].Histograms != nil {
		return nil, errors.New("matrix histograms are unsupported")
	}

	// Decode one sample at a time so even a malformed series is bounded by
	// the requested point count before allocating per-sample storage.
	values := jsontext.NewDecoder(bytes.NewReader(series[0].Values))
	open, err := values.ReadToken()
	if err != nil || open.Kind() != '[' || values.PeekKind() == ']' {
		return nil, errors.New("matrix series must contain samples")
	}

	points := make([]Point, count)
	for i := range points {
		points[i].Time = start.Add(time.Duration(i) * step)
	}
	next := 0
	for values.PeekKind() != ']' {
		if next == count {
			return nil, errors.New("matrix series exceeded the requested point count")
		}
		raw, err := values.ReadValue()
		if err != nil {
			return nil, errors.New("matrix sample was malformed")
		}
		seconds, value, ok := parseSample(raw)
		if !ok {
			return nil, errors.New("matrix sample was invalid")
		}

		// Advance past omitted steps without interpolating or reordering samples.
		for next < count && float64(points[next].Time.UnixMilli())/1000 < seconds {
			next++
		}
		if next == count || float64(points[next].Time.UnixMilli())/1000 != seconds {
			return nil, errors.New("matrix timestamps do not match the requested steps")
		}
		points[next].Value = &value
		next++
	}
	return points, nil
}
