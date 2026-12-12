package artifact

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
)

const (
	maxOutputSetBytes = 1 << 20
	maxOutputKeys     = 1024
)

type OutputPublication struct {
	RepositoryID uuid.UUID
	ArtifactID   uuid.UUID
	RunID        uuid.UUID
	Action       string
	CommitSHA    string
	FinishedAt   time.Time
}

type TargetOutput struct {
	Sensitive bool
	Value     json.RawMessage
}

type TargetOutputs struct {
	Publication *OutputPublication
	Values      map[string]TargetOutput
}

// The envelope matches terraform output -json. Keep values as JSON so large
// numbers and explicit nulls survive input selection unchanged.
type outputEntry struct {
	Sensitive *bool          `json:"sensitive"`
	Value     jsontext.Value `json:"value"`
	Type      jsontext.Value `json:"type"`
}

func decodeOutputSet(body []byte) (map[string]outputEntry, error) {
	var entries map[string]outputEntry
	// Decoder errors can quote secret values. Return only structural diagnostics.
	if err := jsonv2.Unmarshal(body, &entries, jsonv2.RejectUnknownMembers(true)); err != nil || entries == nil {
		return nil, invalid("outputs must be a JSON object of entries with value and sensitive fields")
	}
	if len(entries) > maxOutputKeys {
		return nil, invalid("outputs exceed the %d-key limit", maxOutputKeys)
	}
	for key, entry := range entries {
		if !catalog.ValidOutputKey(key) || entry.Sensitive == nil || len(entry.Value) == 0 {
			return nil, invalid("each output requires a valid key, a JSON value and a boolean sensitive flag")
		}
	}
	return entries, nil
}

func (s *Service) prepareOutputSet(request *UploadRequest) ([]byte, []byte, error) {
	if request.SizeBytes > maxOutputSetBytes {
		return nil, nil, invalid("outputs exceed the %d-byte limit", maxOutputSetBytes)
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, request.SizeBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read output set: %w", err)
	}
	if int64(len(body)) != request.SizeBytes {
		return nil, nil, ErrChunkConflict
	}
	entries, err := decodeOutputSet(body)
	if err != nil {
		return nil, nil, err
	}
	flags := make(map[string]bool, len(entries))
	fingerprints := make(map[string][]byte, len(entries))
	for key, entry := range entries {
		// Compare keys independently. A keyed digest keeps low-entropy values
		// out of reach of offline guesses from a database dump.
		if err := entry.Value.Canonicalize(jsontext.CanonicalizeRawInts(false)); err != nil {
			return nil, nil, invalid("cannot normalize output value")
		}
		mac := hmac.New(sha256.New, s.tokenKey)
		_, _ = mac.Write([]byte("target-output\x00" + key + "\x00"))
		_, _ = mac.Write(entry.Value)
		fingerprints[key] = mac.Sum(nil)
		flags[key] = *entry.Sensitive
	}
	request.Body = bytes.NewReader(body)
	metadata, err := json.Marshal(flags)
	if err != nil {
		return nil, nil, err
	}
	digests, err := json.Marshal(fingerprints)
	return metadata, digests, err
}

func (s *Service) readOutputSet(ctx context.Context, record Artifact) (map[string]outputEntry, error) {
	if record.OutputSensitivity == nil || record.SizeBytes > maxOutputSetBytes || !record.Sensitive {
		return nil, errors.New("invalid output set metadata")
	}
	content, err := s.openRecord(ctx, record)
	if err != nil {
		return nil, err
	}
	body, readErr := io.ReadAll(io.LimitReader(content.Body, record.SizeBytes+1))
	if err := errors.Join(readErr, content.Body.Close()); err != nil {
		return nil, fmt.Errorf("read output set: %w", err)
	}
	if int64(len(body)) != record.SizeBytes || fmt.Sprintf("%x", sha256.Sum256(body)) != *record.SHA256 {
		return nil, errors.New("output set contents do not match metadata")
	}
	return decodeOutputSet(body)
}

func (s *Service) GetTargetOutputs(ctx context.Context, targetID uuid.UUID) (TargetOutputs, error) {
	publication, err := s.artifacts.GetTargetOutputSet(ctx, targetID)
	if err != nil || publication == nil {
		return TargetOutputs{}, err
	}
	record, err := s.artifacts.GetArtifact(ctx, publication.ArtifactID)
	if err != nil {
		return TargetOutputs{}, err
	}
	entries, err := s.readOutputSet(ctx, record)
	if err != nil {
		return TargetOutputs{}, err
	}
	result := TargetOutputs{Publication: publication, Values: make(map[string]TargetOutput, len(entries))}
	for key, entry := range entries {
		output := TargetOutput{Sensitive: *entry.Sensitive}
		if !output.Sensitive {
			output.Value = json.RawMessage(entry.Value)
		}
		result.Values[key] = output
	}
	return result, nil
}

// Only execution credentials bound to this key receive its unredacted JSON.
// The Harness verifies the digest of the selected bytes.
func (s *Service) openOutputKey(ctx context.Context, record Artifact, executionID uuid.UUID, name string) (Content, error) {
	execution, err := s.runs.GetExecutionArtifactContext(ctx, executionID)
	if err != nil {
		return Content{}, err
	}
	ref := execution.Action.Inputs[name].TargetOutput
	if ref == nil || ref.Key == "" {
		return Content{}, ErrNotFound
	}
	entries, err := s.readOutputSet(ctx, record)
	if err != nil {
		return Content{}, err
	}
	entry, ok := entries[ref.Key]
	if !ok {
		return Content{}, ErrNotFound
	}
	record.Sensitive = *entry.Sensitive
	record.SizeBytes = int64(len(entry.Value))
	record.SHA256 = new(fmt.Sprintf("%x", sha256.Sum256(entry.Value)))
	return Content{Artifact: record, Body: io.NopCloser(bytes.NewReader(entry.Value))}, nil
}
