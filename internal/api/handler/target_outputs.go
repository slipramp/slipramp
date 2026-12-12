package handler

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/repository"
)

func (h *Handler) GetTargetOutputs(
	ctx context.Context,
	request api.GetTargetOutputsRequestObject,
) (api.GetTargetOutputsResponseObject, error) {
	set, err := h.artifacts.GetTargetOutputs(ctx, request.TargetID)
	if errors.Is(err, catalog.ErrTargetNotFound) {
		problem := NewProblem(http.StatusNotFound, "The Target does not exist.")
		return api.GetTargetOutputs404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}

	response := api.GetTargetOutputs200JSONResponse{Items: make([]api.TargetOutput, 0, len(set.Values))}
	if p := set.Publication; p != nil {
		key := commitKey(p.RepositoryID, p.CommitSHA)
		commits, err := h.commitResponses(ctx, []repository.CommitKey{key})
		if err != nil {
			return nil, err
		}
		response.Publication = &api.TargetOutputPublication{
			RunID: p.RunID, Action: p.Action, Commit: commits[key], FinishedAt: p.FinishedAt,
		}
	}
	for _, key := range slices.Sorted(maps.Keys(set.Values)) {
		output := set.Values[key]
		item := api.TargetOutput{Key: key, Sensitive: output.Sensitive}
		if !output.Sensitive {
			item.Value = output.Value
		}
		response.Items = append(response.Items, item)
	}
	return response, nil
}
