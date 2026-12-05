package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/productauth"
	"github.com/slipramp/slipramp/internal/productidentity"
)

func (h *Handler) RotateAPIKey(
	ctx context.Context,
	request api.RotateAPIKeyRequestObject,
) (api.RotateAPIKeyResponseObject, error) {
	authentication, err := currentProductAuthentication(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		problem := NewProblem(http.StatusBadRequest, "An API key rotation configuration is required.")

		return api.RotateAPIKey400ApplicationProblemPlusJSONResponse(problem), nil
	}

	credential, err := h.productAuth.RotateAPIKey(ctx, authentication, request.APIKeyID, productauth.APIKeyRotation{
		TokenPrefix: request.Body.TokenPrefix,
		Immediate:   request.Body.Immediate != nil && *request.Body.Immediate,
		ExpiresAt:   request.Body.ExpiresAt,
	})
	switch {
	case errors.Is(err, productidentity.ErrInvalid):
		return api.RotateAPIKey400ApplicationProblemPlusJSONResponse(NewProblem(http.StatusBadRequest, err.Error())), nil
	case errors.Is(err, productauth.ErrForbidden):
		problem := NewProblem(http.StatusForbidden, "The caller cannot rotate this API key.")

		return api.RotateAPIKey403ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, productidentity.ErrCredentialNotFound):
		problem := NewProblem(http.StatusNotFound, "The API key is missing or revoked.")

		return api.RotateAPIKey404ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, productidentity.ErrCredentialChanged):
		problem := NewProblem(http.StatusConflict, "The token changed or a planned rotation is already in progress.")

		return api.RotateAPIKey409ApplicationProblemPlusJSONResponse(problem), nil
	case err != nil:
		return nil, err
	}

	return api.RotateAPIKey200JSONResponse(apiKeyCredentialResponse(credential)), nil
}

func (h *Handler) RetirePreviousAPIKeyToken(
	ctx context.Context,
	request api.RetirePreviousAPIKeyTokenRequestObject,
) (api.RetirePreviousAPIKeyTokenResponseObject, error) {
	authentication, err := currentProductAuthentication(ctx)
	if err != nil {
		return nil, err
	}

	err = h.productAuth.RetirePreviousAPIKeyToken(ctx, authentication, request.APIKeyID, request.Params.TokenPrefix)
	switch {
	case errors.Is(err, productidentity.ErrInvalid):
		problem := NewProblem(http.StatusBadRequest, err.Error())

		return api.RetirePreviousAPIKeyToken400ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, productauth.ErrForbidden):
		problem := NewProblem(http.StatusForbidden, "The caller cannot retire the previous token for this API key.")

		return api.RetirePreviousAPIKeyToken403ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, productidentity.ErrCredentialNotFound):
		problem := NewProblem(http.StatusNotFound, "The API key is missing or revoked.")

		return api.RetirePreviousAPIKeyToken404ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, productidentity.ErrCredentialChanged):
		problem := NewProblem(http.StatusConflict, "The current token changed. Refresh the key before trying again.")

		return api.RetirePreviousAPIKeyToken409ApplicationProblemPlusJSONResponse(problem), nil
	case err != nil:
		return nil, err
	}

	return api.RetirePreviousAPIKeyToken204Response{}, nil
}
