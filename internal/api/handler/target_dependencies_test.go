package handler

import (
	"testing"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/catalog"
)

func TestGetTargetDependencies(t *testing.T) {
	t.Parallel()
	consumer, producer, runID := uuid.New(), uuid.New(), uuid.New()
	service := &recordingCatalogService{dependencies: []catalog.DependencyStatus{{
		ConsumerID: consumer, Consumer: "hosts", Action: "deploy", Producer: "network", ProducerID: producer,
		ProducerRunID: &runID, Status: "outdated", Key: "inventory", Input: "machines",
	}}}
	h := newHandler(Dependencies{Catalogs: service})
	request := api.GetTargetDependenciesRequestObject{TargetID: consumer}
	response, err := h.GetTargetDependencies(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	items := response.(api.GetTargetDependencies200JSONResponse).Items
	if service.targetID != consumer || len(items) != 1 || items[0].ProducerID != producer || items[0].Status != "outdated" ||
		*items[0].ProducerRunID != runID || *items[0].Key != "inventory" || items[0].File != nil {
		t.Fatalf("unexpected dependencies: %+v", items)
	}
	service.targetErr = catalog.ErrTargetNotFound
	response, err = h.GetTargetDependencies(t.Context(), request)
	if _, ok := response.(api.GetTargetDependencies404ApplicationProblemPlusJSONResponse); !ok || err != nil {
		t.Fatalf("unknown Target: %T %v", response, err)
	}
}
