// Package prometheus queries a configured Prometheus source. Errors are safe
// to show to readers and never include the endpoint, query, or response body.
package prometheus

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const MaximumResponseSize = 1 << 20

type Source struct {
	Client            *Client
	Interval          time.Duration
	PublicURL         string
	GrafanaDashboards map[string]string
}

type Client struct {
	budget      budget
	baseURL     *url.URL
	httpClient  *http.Client
	bearerToken string
}

// NewClient uses the operator-validated base URL and source HTTP client.
func NewClient(baseURL *url.URL, httpClient *http.Client, bearerToken string, concurrency int) *Client {
	return &Client{
		baseURL:     baseURL,
		httpClient:  httpClient,
		bearerToken: bearerToken,
		budget:      budget{limit: concurrency},
	}
}

func (c *Client) Close() {
	c.httpClient.CloseIdleConnections()
}

type queryData struct {
	ResultType string         `json:"resultType"`
	Result     jsontext.Value `json:"result"`
}

func (c *Client) request(ctx context.Context, path string, parameters url.Values, gate bool) (queryData, error) {
	if err := c.budget.acquire(ctx, gate); err != nil {
		return queryData{}, requestError(ctx, err, "request was canceled")
	}
	defer c.budget.release(gate)

	endpoint := c.baseURL.JoinPath("api/v1", path)
	endpoint.RawQuery = parameters.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return queryData{}, errors.New("request could not be created")
	}
	request.Header.Set("Accept", "application/json")
	if c.bearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+c.bearerToken)
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return queryData{}, requestError(ctx, err, "request failed before a response was received")
	}
	defer func() { _ = response.Body.Close() }()

	contents, err := io.ReadAll(io.LimitReader(response.Body, MaximumResponseSize+1))
	if err != nil {
		return queryData{}, requestError(ctx, err, "response could not be read")
	}
	if len(contents) > MaximumResponseSize {
		return queryData{}, errors.New("response exceeded the size limit")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return queryData{}, errors.New("source returned HTTP " + strconv.Itoa(response.StatusCode))
	}

	var envelope struct {
		Status string    `json:"status"`
		Data   queryData `json:"data"`
	}
	if err := json.Unmarshal(contents, &envelope); err != nil {
		return queryData{}, errors.New("response was malformed")
	}
	if envelope.Status != "success" {
		return queryData{}, errors.New("query was unsuccessful")
	}

	return envelope.Data, nil
}

func requestError(ctx context.Context, err error, fallback string) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return errors.New("request was canceled")
	}
	var networkError net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
		return errors.New("request timed out")
	}

	return errors.New(fallback)
}

func parseSample(raw jsontext.Value) (timestamp, value float64, ok bool) {
	var sample [2]jsontext.Value
	if err := json.Unmarshal(raw, &sample); err != nil {
		return 0, 0, false
	}

	var seconds *float64
	if err := json.Unmarshal(sample[0], &seconds); err != nil || seconds == nil {
		return 0, 0, false
	}
	var encodedValue string
	if err := json.Unmarshal(sample[1], &encodedValue); err != nil {
		return 0, 0, false
	}
	value, err := strconv.ParseFloat(encodedValue, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, 0, false
	}

	return *seconds, value, true
}

// ViewerURL opens an expression at the requested time on a validated public endpoint.
func ViewerURL(base *url.URL, query, span string, end *time.Time) string {
	viewer := base.JoinPath("query")
	params := url.Values{}
	params.Set("g0.expr", query)
	params.Set("g0.tab", "graph")
	if span != "" {
		params.Set("g0.range_input", span)
	}
	if end != nil {
		params.Set("g0.end_input", end.UTC().Format("2006-01-02T15:04:05.000Z"))
	}
	viewer.RawQuery = params.Encode()
	return viewer.String()
}
