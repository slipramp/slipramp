package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/health"
)

type HealthService interface {
	History(context.Context, health.Subject, string) (health.History, error)
	Summary(context.Context, health.Subject) (health.Summary, error)
}

func (h *Handler) GetTargetHealth(
	ctx context.Context,
	request api.GetTargetHealthRequestObject,
) (api.GetTargetHealthResponseObject, error) {
	summary, err := h.health.Summary(ctx, health.Subject{Type: "target", ID: request.TargetID})
	if errors.Is(err, health.ErrSubjectNotFound) {
		problem := NewProblem(http.StatusNotFound, "The Target does not exist.")
		return api.GetTargetHealth404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}
	return api.GetTargetHealth200JSONResponse(summary), nil
}

func (h *Handler) GetPromotionStageHealth(
	ctx context.Context,
	request api.GetPromotionStageHealthRequestObject,
) (api.GetPromotionStageHealthResponseObject, error) {
	summary, err := h.health.Summary(ctx, health.Subject{Type: "stage", ID: request.StageID})
	if errors.Is(err, health.ErrSubjectNotFound) {
		problem := NewProblem(http.StatusNotFound, "The observed Kargo Stage does not exist.")
		return api.GetPromotionStageHealth404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse(problem),
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return api.GetPromotionStageHealth200JSONResponse(summary), nil
}

func (h *Handler) GetTargetHealthHistory(
	ctx context.Context,
	request api.GetTargetHealthHistoryRequestObject,
) (api.GetTargetHealthHistoryResponseObject, error) {
	subject := health.Subject{Type: "target", ID: request.TargetID}
	history, err := h.health.History(ctx, subject, string(request.Params.Range))
	switch {
	case errors.Is(err, health.ErrRange):
		problem := NewProblem(http.StatusBadRequest, err.Error())
		return api.GetTargetHealthHistory400ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, health.ErrSubjectNotFound):
		problem := NewProblem(http.StatusNotFound, "The Target does not exist.")
		return api.GetTargetHealthHistory404ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, health.ErrUnavailable):
		problem := NewProblem(http.StatusConflict, err.Error())
		return api.GetTargetHealthHistory409ApplicationProblemPlusJSONResponse(problem), nil
	case err != nil:
		return nil, err
	default:
		return api.GetTargetHealthHistory200JSONResponse(history), nil
	}
}

func (h *Handler) GetPromotionStageHealthHistory(
	ctx context.Context,
	request api.GetPromotionStageHealthHistoryRequestObject,
) (api.GetPromotionStageHealthHistoryResponseObject, error) {
	subject := health.Subject{Type: "stage", ID: request.StageID}
	history, err := h.health.History(ctx, subject, string(request.Params.Range))
	switch {
	case errors.Is(err, health.ErrRange):
		problem := NewProblem(http.StatusBadRequest, err.Error())
		return api.GetPromotionStageHealthHistory400ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, health.ErrSubjectNotFound):
		problem := NewProblem(http.StatusNotFound, "The Kargo Stage does not exist.")
		return api.GetPromotionStageHealthHistory404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse(problem),
		}, nil
	case errors.Is(err, health.ErrUnavailable):
		problem := NewProblem(http.StatusConflict, err.Error())
		return api.GetPromotionStageHealthHistory409ApplicationProblemPlusJSONResponse(problem), nil
	case err != nil:
		return nil, err
	default:
		return api.GetPromotionStageHealthHistory200JSONResponse(history), nil
	}
}
