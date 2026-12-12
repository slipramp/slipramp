package artifact

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
)

func TestTargetOutputSet(t *testing.T) {
	t.Parallel()
	metadata := &serviceMetadataStore{runCluster: "colo"}
	metadata.context.Action.Outputs = &catalog.ActionOutputs{}
	contents := &serviceContentStore{}
	service := newTestService(metadata, contents)
	doc := `{
		"subnet_ids":{"type":["list","string"],"sensitive":false,"value":["a","b"]},
		"settings":{"sensitive":false,"value":{"enabled":false,"limit":12345678901234567890123}},
		"empty":{"sensitive":false,"value":null},
		"auth":{"sensitive":true,"value":{"password":"do-not-print"}}
	}`
	req := UploadRequest{
		ExecutionID: uuid.New(), Name: catalog.TargetOutputsArtifact,
		SizeBytes: int64(len(doc)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(doc))),
	}
	for range 2 {
		req.Body = strings.NewReader(doc)
		if err := service.Upload(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	record := metadata.record
	if contents.puts != 1 || !record.Sensitive ||
		string(record.OutputSensitivity) != `{"auth":true,"empty":false,"settings":false,"subnet_ids":false}` {
		t.Fatal("expected one sensitive source and only key sensitivity in metadata")
	}
	metadata.publication = &OutputPublication{ArtifactID: record.ID}
	set, err := service.GetTargetOutputs(t.Context(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if !set.Values["auth"].Sensitive || set.Values["auth"].Value != nil ||
		string(set.Values["empty"].Value) != "null" ||
		string(set.Values["settings"].Value) != `{"enabled":false,"limit":12345678901234567890123}` {
		t.Fatal("incorrect Target output projection")
	}
	contents.objects[contents.key] = strings.Replace(doc, "true", "null", 1)
	if _, err := service.GetTargetOutputs(t.Context(), uuid.New()); err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatal("source integrity was not checked")
	}
}

func TestRejectInvalidOutputSets(t *testing.T) {
	t.Parallel()
	metadata := &serviceMetadataStore{runCluster: "colo"}
	metadata.context.Action.Outputs = &catalog.ActionOutputs{}
	contents := &serviceContentStore{}
	service := newTestService(metadata, contents)
	for _, doc := range []string{
		"", "null", "[]", "{}{}", `{"k":"do-not-print"}`, `{"k":{"sensitive":true}}`,
		`{"k":{"value":"do-not-print"}}`, `{"k":{"value":"do-not-print","sensitive":null}}`,
		`{"k":{"value":true,"Sensitive":false}}`, `{"k":{"value":true,"sensitive":"do-not-print"}}`,
		`{"k":{"value":"do-not-print","sensitive":true,"sensitive":false}}`,
		`{"k":{"value":1,"sensitive":true},"k":{"value":2,"sensitive":false}}`,
		`{"":{"value":1,"sensitive":false}}`, `{"a\u0000b":{"value":1,"sensitive":false}}`,
		strings.Repeat(" ", maxOutputSetBytes+1),
	} {
		err := service.Upload(t.Context(), UploadRequest{
			ExecutionID: uuid.New(), Name: catalog.TargetOutputsArtifact, Body: strings.NewReader(doc),
			SizeBytes: int64(len(doc)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(doc))),
		})
		if !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "do-not-print") {
			t.Fatalf("expected sanitized invalid output error, got %v", err)
		}
	}
	if contents.puts != 0 || metadata.record != nil {
		t.Fatal("invalid output set persisted")
	}
}
