package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
)

func TestGetTargetOutputs(t *testing.T) {
	t.Parallel()
	service := &recordingArtifactService{}
	h := newHandler(Dependencies{Artifacts: service})
	request := api.GetTargetOutputsRequestObject{TargetID: uuid.New()}
	response, err := h.GetTargetOutputs(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(response)
	if err != nil || string(raw) != `{"items":[]}` {
		t.Fatalf("unpublished outputs = %s, %v", raw, err)
	}

	service.outputs = artifact.TargetOutputs{
		Publication: &artifact.OutputPublication{RunID: uuid.New(), Action: "apply"},
		Values: map[string]artifact.TargetOutput{
			"z": {Sensitive: true, Value: json.RawMessage(`"secret"`)},
			"a": {Value: json.RawMessage("null")},
			"b": {Value: json.RawMessage(`{"enabled":false}`)},
		},
	}
	response, err = h.GetTargetOutputs(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	result := response.(api.GetTargetOutputs200JSONResponse)
	raw, err = json.Marshal(result)
	if err != nil || result.Publication.RunID != service.outputs.Publication.RunID ||
		strings.Contains(string(raw), "secret") || !strings.Contains(string(raw), `"value":null`) ||
		len(result.Items) != 3 || result.Items[0].Key != "a" || result.Items[2].Value != nil || !result.Items[2].Sensitive {
		t.Fatal("response must preserve order, provenance and explicit nulls and omit sensitive values")
	}

	service.err = catalog.ErrTargetNotFound
	response, err = h.GetTargetOutputs(t.Context(), request)
	if _, ok := response.(api.GetTargetOutputs404ApplicationProblemPlusJSONResponse); err != nil || !ok {
		t.Fatalf("unknown Target = %T, %v", response, err)
	}
}
