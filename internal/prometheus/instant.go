package prometheus

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/url"
	"time"
)

// Query accepts only a scalar or an instant vector with one finite sample.
func (c *Client) Query(ctx context.Context, query string, at time.Time) (float64, error) {
	return c.query(ctx, query, at, false)
}

// QueryGate gives a waiting release check priority over workload reads.
func (c *Client) QueryGate(ctx context.Context, query string, at time.Time) (float64, error) {
	return c.query(ctx, query, at, true)
}

func (c *Client) query(ctx context.Context, query string, at time.Time, gate bool) (float64, error) {
	data, err := c.request(ctx, "query", url.Values{
		"query": {query},
		"time":  {at.UTC().Format(time.RFC3339Nano)},
	}, gate)
	if err != nil {
		return 0, err
	}

	switch data.ResultType {
	case "scalar":
		_, value, ok := parseSample(data.Result)
		if !ok {
			return 0, errors.New("scalar result was invalid")
		}
		return value, nil
	case "vector":
		var samples [1]struct {
			Value jsontext.Value `json:"value"`
		}
		if data.Result.Kind() != '[' {
			return 0, errors.New("vector result was malformed")
		}
		if err := json.Unmarshal(data.Result, &samples); err != nil {
			return 0, errors.New("vector result must contain exactly one sample")
		}
		_, value, ok := parseSample(samples[0].Value)
		if !ok {
			return 0, errors.New("vector sample was invalid")
		}
		return value, nil
	default:
		return 0, errors.New("result type is unsupported")
	}
}
