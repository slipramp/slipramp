package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/catalog"
)

func (h *Handler) GetTargetDependencies(
	ctx context.Context, request api.GetTargetDependenciesRequestObject,
) (api.GetTargetDependenciesResponseObject, error) {
	deps, err := h.catalogs.GetTargetDependencies(ctx, request.TargetID)
	if errors.Is(err, catalog.ErrTargetNotFound) {
		problem := NewProblem(http.StatusNotFound, "The Target does not exist.")
		return api.GetTargetDependencies404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}
	response := api.GetTargetDependencies200JSONResponse{Items: make([]api.TargetDependency, 0, len(deps))}
	for _, d := range deps {
		response.Items = append(response.Items, api.TargetDependency{
			ProducerID: d.ProducerID, Producer: d.Producer, ProducerAction: optionalString(d.ProducerAction), ProducerRunID: d.ProducerRunID,
			ConsumerID: d.ConsumerID, Consumer: d.Consumer, Action: d.Action, ConsumerRunID: d.ConsumerRunID,
			Input: optionalString(d.Input), Key: optionalString(d.Key), File: optionalString(d.File),
			Status: api.TargetDependencyStatus(d.Status),
		})
	}
	return response, nil
}
