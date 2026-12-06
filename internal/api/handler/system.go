package handler

import (
	"context"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/readiness"
)

const productAPIContract = 10

func (h *Handler) GetClientCompatibility(
	context.Context,
	api.GetClientCompatibilityRequestObject,
) (api.GetClientCompatibilityResponseObject, error) {
	return api.GetClientCompatibility200JSONResponse{
		ServerVersion:         h.serviceVersion,
		ProductAPIContract:    productAPIContract,
		AuthenticationMethods: []string{"oidc-native", "api-key"},
		KargoEnabled:          len(h.kargoIntegrations) > 0,
	}, nil
}

func (*Handler) GetHealth(context.Context, api.GetHealthRequestObject) (api.GetHealthResponseObject, error) {
	return api.GetHealth200JSONResponse{
		Status: api.HealthResponseStatusOk,
	}, nil
}

func (h *Handler) GetReadiness(
	ctx context.Context,
	_ api.GetReadinessRequestObject,
) (api.GetReadinessResponseObject, error) {
	report := readiness.Report{}
	if h.readiness != nil {
		report = h.readiness.Check(ctx)
	}

	response := api.ReadinessResponse{
		Status:          api.ReadinessResponseStatusNotReady,
		Database:        readinessStatus(report.Database),
		ArtifactStorage: readinessStatus(report.ArtifactStorage),
	}
	if report.Ready() {
		response.Status = api.ReadinessResponseStatusReady

		return api.GetReadiness200JSONResponse(response), nil
	}

	return api.GetReadiness503JSONResponse(response), nil
}

func readinessStatus(status readiness.DependencyStatus) api.DependencyStatus {
	if status == readiness.DependencyAvailable {
		return api.DependencyStatusAvailable
	}

	return api.DependencyStatusUnavailable
}
