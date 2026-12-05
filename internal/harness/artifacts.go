package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	ServerURLEnvironment      = "SLIPRAMP_SERVER_URL"
	ExecutionIDEnvironment    = "SLIPRAMP_EXECUTION_ID"
	ArtifactTokenEnvironment  = "SLIPRAMP_ARTIFACT_TOKEN"
	ArtifactsEnvironment      = "SLIPRAMP_ARTIFACTS"
	ArtifactInputsEnvironment = "SLIPRAMP_ARTIFACT_INPUTS"

	maximumErrorResponseBodyBytes = 4 << 10

	artifactUploadRetryBudget         = 5 * time.Minute
	artifactUploadInitialRetryBackoff = 500 * time.Millisecond
	artifactUploadMaximumRetryBackoff = 30 * time.Second
)

var internalEnvironmentNames = map[string]struct{}{
	ServerURLEnvironment:        {},
	ExecutionIDEnvironment:      {},
	ArtifactTokenEnvironment:    {},
	ArtifactsEnvironment:        {},
	ArtifactInputsEnvironment:   {},
	CancellationFileEnvironment: {},
}

var errArtifactUploadRetryBudgetExhausted = errors.New("artifact upload retry budget exhausted")

type ArtifactDeclaration struct {
	Path      string `json:"path"`
	MediaType string `json:"mediaType,omitempty"`
	Sensitive bool   `json:"sensitive,omitempty"`
}

type InputDeclaration struct {
	MountPath string `json:"mountPath"`
}

type ArtifactConfig struct {
	ServerURL   string
	ExecutionID string
	Token       string
	Artifacts   map[string]ArtifactDeclaration
	Inputs      map[string]InputDeclaration
	Client      *http.Client

	uploadRetryPolicy artifactUploadRetryPolicy
}

type artifactUploadRetryPolicy struct {
	budget         time.Duration
	initialBackoff time.Duration
	maximumBackoff time.Duration
}

func LoadArtifactConfig(lookup func(string) string) (ArtifactConfig, error) {
	values := []string{
		lookup(ServerURLEnvironment),
		lookup(ExecutionIDEnvironment),
		lookup(ArtifactTokenEnvironment),
		lookup(ArtifactsEnvironment),
		lookup(ArtifactInputsEnvironment),
	}
	allEmpty := true
	for _, value := range values {
		allEmpty = allEmpty && value == ""
	}
	if allEmpty {
		return ArtifactConfig{}, nil
	}
	if values[0] == "" || values[1] == "" || values[2] == "" {
		return ArtifactConfig{}, errors.New("artifact transfer environment is incomplete")
	}
	serverURL, err := url.Parse(values[0])
	if err != nil || serverURL.Scheme == "" || serverURL.Host == "" {
		return ArtifactConfig{}, errors.New("artifact Server URL must be absolute")
	}

	config := ArtifactConfig{
		ServerURL:   strings.TrimRight(values[0], "/"),
		ExecutionID: values[1],
		Token:       values[2],
		Artifacts:   map[string]ArtifactDeclaration{},
		Inputs:      map[string]InputDeclaration{},
		Client:      &http.Client{Timeout: 2 * time.Minute},
	}
	if values[3] != "" && values[3] != "null" {
		if err := json.Unmarshal([]byte(values[3]), &config.Artifacts); err != nil {
			return ArtifactConfig{}, fmt.Errorf("decode artifact declarations: %w", err)
		}
	}
	if values[4] != "" && values[4] != "null" {
		if err := json.Unmarshal([]byte(values[4]), &config.Inputs); err != nil {
			return ArtifactConfig{}, fmt.Errorf("decode artifact input declarations: %w", err)
		}
	}

	return config, nil
}

func (c ArtifactConfig) Enabled() bool {
	return c.ServerURL != ""
}

func (c ArtifactConfig) PrepareArtifactOutputs() error {
	for _, name := range slices.Sorted(maps.Keys(c.Artifacts)) {
		declaration := c.Artifacts[name]
		if err := os.MkdirAll(filepath.Dir(declaration.Path), 0o755); err != nil {
			return fmt.Errorf("prepare artifact %q directory: %w", name, err)
		}
	}

	return nil
}

func (c ArtifactConfig) MaterializeInputs(ctx context.Context) error {
	for _, name := range slices.Sorted(maps.Keys(c.Inputs)) {
		declaration := c.Inputs[name]
		if err := c.downloadInput(ctx, name, declaration.MountPath); err != nil {
			return fmt.Errorf("materialize input %q: %w", name, err)
		}
	}

	return nil
}

func (c ArtifactConfig) UploadArtifacts(ctx context.Context) error {
	policy := c.effectiveUploadRetryPolicy()
	retryContext, cancel := context.WithTimeoutCause(ctx, policy.budget, errArtifactUploadRetryBudgetExhausted)
	defer cancel()

	for _, name := range slices.Sorted(maps.Keys(c.Artifacts)) {
		declaration := c.Artifacts[name]
		if err := c.uploadArtifact(retryContext, policy, name, declaration.Path); err != nil {
			return fmt.Errorf("upload artifact %q: %w", name, err)
		}
	}

	return nil
}

func (c ArtifactConfig) downloadInput(ctx context.Context, name string, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return fmt.Errorf("create input directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".slipramp-input-*")
	if err != nil {
		return fmt.Errorf("create temporary input: %w", err)
	}
	temporaryName := temporary.Name()
	defer func() { _ = os.Remove(temporaryName) }()

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		c.ServerURL+"/execution/v1/executions/"+url.PathEscape(c.ExecutionID)+"/inputs/"+url.PathEscape(name),
		nil,
	)
	if err != nil {
		_ = temporary.Close()
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.Token)
	response, err := c.Client.Do(request)
	if err != nil {
		_ = temporary.Close()
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		_ = temporary.Close()
		return serverResponseError(response)
	}

	digest := sha256.New()
	if _, err := io.Copy(io.MultiWriter(temporary, digest), response.Body); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write input: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close input: %w", err)
	}
	wantDigest := strings.TrimPrefix(response.Header.Get("Digest"), "sha-256=")
	gotDigest := hex.EncodeToString(digest.Sum(nil))
	if wantDigest == "" || gotDigest != wantDigest {
		return errors.New("input digest does not match metadata")
	}
	if err := os.Rename(temporaryName, destination); err != nil {
		return fmt.Errorf("install input: %w", err)
	}

	return nil
}

func (c ArtifactConfig) uploadArtifact(
	ctx context.Context,
	policy artifactUploadRetryPolicy,
	name string,
	path string,
) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat declared file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("declared artifact must be a regular file")
	}

	digest, err := fileSHA256(path)
	if err != nil {
		return err
	}
	endpoint := c.ServerURL + "/execution/v1/executions/" + url.PathEscape(c.ExecutionID) +
		"/artifacts/" + url.PathEscape(name)

	var lastErr error
	backoff := policy.initialBackoff
	for attempt := 1; ; attempt++ {
		body := io.ReadCloser(http.NoBody)
		if info.Size() > 0 {
			body, err = os.Open(path)
			if err != nil {
				return fmt.Errorf("open declared file: %w", err)
			}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, body)
		if err != nil {
			_ = body.Close()
			return err
		}
		request.ContentLength = info.Size()
		request.Header.Set("Authorization", "Bearer "+c.Token)
		request.Header.Set("Content-Type", "application/octet-stream")
		request.Header.Set("X-Slipramp-Content-SHA256", digest)
		response, err := c.Client.Do(request)
		_ = body.Close()
		retryAfter := time.Duration(0)
		if err == nil {
			if response.StatusCode == http.StatusNoContent {
				_ = response.Body.Close()
				return nil
			}
			responseErr := serverResponseError(response)
			retryAfter = artifactUploadRetryAfter(response.Header.Get("Retry-After"), time.Now())
			_ = response.Body.Close()
			if !retryableArtifactUploadStatus(response.StatusCode) {
				return responseErr
			}
			lastErr = responseErr
		} else {
			lastErr = err
		}

		if ctx.Err() != nil {
			return artifactUploadRetryExhausted(ctx, policy.budget, attempt, lastErr)
		}

		delay := max(backoff, retryAfter)
		if !waitForArtifactUploadRetry(ctx, delay) {
			return artifactUploadRetryExhausted(ctx, policy.budget, attempt, lastErr)
		}
		backoff = min(backoff*2, policy.maximumBackoff)
	}
}

func (c ArtifactConfig) effectiveUploadRetryPolicy() artifactUploadRetryPolicy {
	policy := c.uploadRetryPolicy
	if policy.budget <= 0 {
		policy.budget = artifactUploadRetryBudget
	}
	if policy.initialBackoff <= 0 {
		policy.initialBackoff = artifactUploadInitialRetryBackoff
	}
	if policy.maximumBackoff <= 0 {
		policy.maximumBackoff = artifactUploadMaximumRetryBackoff
	}
	if policy.maximumBackoff < policy.initialBackoff {
		policy.maximumBackoff = policy.initialBackoff
	}

	return policy
}

func retryableArtifactUploadStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

func artifactUploadRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}

	seconds, err := strconv.ParseInt(value, 10, 64)
	if err == nil && seconds > 0 {
		maximumSeconds := int64(artifactUploadRetryBudget / time.Second)
		if seconds >= maximumSeconds {
			return artifactUploadRetryBudget
		}

		return time.Duration(seconds) * time.Second
	}

	retryAt, err := http.ParseTime(value)
	if err != nil || !retryAt.After(now) {
		return 0
	}

	return min(retryAt.Sub(now), artifactUploadRetryBudget)
}

func waitForArtifactUploadRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func artifactUploadRetryExhausted(
	ctx context.Context,
	budget time.Duration,
	attempts int,
	lastErr error,
) error {
	if !errors.Is(context.Cause(ctx), errArtifactUploadRetryBudgetExhausted) {
		return ctx.Err()
	}

	return fmt.Errorf(
		"artifact upload retry budget exhausted after %s and %d attempts: %w",
		budget,
		attempts,
		lastErr,
	)
}

func serverResponseError(response *http.Response) error {
	prefix := fmt.Sprintf("server returned HTTP %d", response.StatusCode)
	if response.Body == nil {
		return errors.New(prefix)
	}

	contents, err := io.ReadAll(io.LimitReader(response.Body, maximumErrorResponseBodyBytes+1))
	if err != nil {
		return fmt.Errorf("%s; read response body: %w", prefix, err)
	}

	truncated := len(contents) > maximumErrorResponseBodyBytes
	if truncated {
		contents = contents[:maximumErrorResponseBodyBytes]
	}
	body := strings.TrimSpace(string(contents))
	if body == "" {
		return errors.New(prefix)
	}
	if truncated {
		return fmt.Errorf("%s: response body %q (truncated)", prefix, body)
	}

	return fmt.Errorf("%s: response body %q", prefix, body)
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open declared file for digest: %w", err)
	}
	defer func() { _ = file.Close() }()

	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", fmt.Errorf("digest declared file: %w", err)
	}

	return hex.EncodeToString(digest.Sum(nil)), nil
}

func actionEnvironment(environment []string) []string {
	result := make([]string, 0, len(environment))
	for _, value := range environment {
		name, _, _ := strings.Cut(value, "=")
		if _, internal := internalEnvironmentNames[name]; !internal {
			result = append(result, value)
		}
	}

	return result
}
