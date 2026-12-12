package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/repository"
)

type ArtifactService interface {
	GetTargetOutputs(context.Context, uuid.UUID) (artifact.TargetOutputs, error)
	AppendLogChunk(context.Context, artifact.AppendLogChunkRequest) error
	GetLogCursor(context.Context, uuid.UUID, string) (artifact.LogCursor, error)
	FailLog(context.Context, artifact.FailLogRequest) error
	SealLog(context.Context, artifact.SealLogRequest) error
	ExecutionToken(uuid.UUID) string
	AuthenticateExecutionToken(uuid.UUID, string) bool
	Upload(context.Context, artifact.UploadRequest) error
	List(context.Context, uuid.UUID) ([]artifact.Record, error)
	GetStorageUsage(context.Context) (artifact.StorageUsage, error)
	OpenArtifact(context.Context, uuid.UUID) (artifact.Content, error)
	OpenReport(context.Context, uuid.UUID) (artifact.ReportContent, error)
	OpenInput(context.Context, uuid.UUID, string) (artifact.Content, error)
	StreamLog(context.Context, uuid.UUID, *uuid.UUID, int64) (artifact.LogStream, error)
}

func (h *Handler) AppendExecutionLogChunk(
	ctx context.Context,
	request api.AppendExecutionLogChunkRequestObject,
) (api.AppendExecutionLogChunkResponseObject, error) {
	principal, err := controllerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		problem := NewProblem(http.StatusBadRequest, "A log chunk body is required.")
		return api.AppendExecutionLogChunk400ApplicationProblemPlusJSONResponse(problem), nil
	}

	contents, err := io.ReadAll(io.LimitReader(request.Body, artifact.MaxLogChunkSizeBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read log chunk body: %w", err)
	}
	if len(contents) > artifact.MaxLogChunkSizeBytes {
		problem := NewProblem(http.StatusRequestEntityTooLarge, "The log chunk exceeds the 256 KiB limit.")
		return api.AppendExecutionLogChunk413ApplicationProblemPlusJSONResponse(problem), nil
	}

	err = h.artifacts.AppendLogChunk(ctx, artifact.AppendLogChunkRequest{
		ExecutionID: request.ExecutionID,
		ClusterName: principal.ClusterName,
		OffsetBytes: request.Params.OffsetBytes,
		Contents:    contents,
	})
	if err != nil {
		return appendLogError(err)
	}
	if err := h.clusters.RecordControllerContact(ctx, principal.ClusterName); err != nil {
		return nil, err
	}

	return api.AppendExecutionLogChunk204Response{}, nil
}

func appendLogError(err error) (api.AppendExecutionLogChunkResponseObject, error) {
	switch {
	case errors.Is(err, artifact.ErrInvalid):
		problem := NewProblem(http.StatusBadRequest, err.Error())
		return api.AppendExecutionLogChunk400ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrChunkTooLarge):
		problem := NewProblem(http.StatusRequestEntityTooLarge, "The log chunk exceeds the 256 KiB limit.")
		return api.AppendExecutionLogChunk413ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrNotFound):
		problem := NewProblem(http.StatusNotFound, "The Run does not exist for this controller.")
		return api.AppendExecutionLogChunk404ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrChunkConflict), errors.Is(err, artifact.ErrLogClosed):
		problem := NewProblem(http.StatusConflict, "The log chunk conflicts with the durable Run log.")
		return api.AppendExecutionLogChunk409ApplicationProblemPlusJSONResponse(problem), nil
	default:
		return nil, err
	}
}

func (h *Handler) GetExecutionLogCursor(
	ctx context.Context,
	request api.GetExecutionLogCursorRequestObject,
) (api.GetExecutionLogCursorResponseObject, error) {
	principal, err := controllerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	cursor, err := h.artifacts.GetLogCursor(ctx, request.ExecutionID, principal.ClusterName)
	if errors.Is(err, artifact.ErrNotFound) {
		problem := NewProblem(http.StatusNotFound, "The Run does not exist for this controller.")
		return api.GetExecutionLogCursor404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}

	return api.GetExecutionLogCursor200JSONResponse{
		NextOffsetBytes: cursor.NextOffsetBytes,
		State:           api.LogCursorState(cursor.State),
		Sha256:          cursor.SHA256,
	}, nil
}

func (h *Handler) SealExecutionLog(
	ctx context.Context,
	request api.SealExecutionLogRequestObject,
) (api.SealExecutionLogResponseObject, error) {
	principal, err := controllerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		problem := NewProblem(http.StatusBadRequest, "A log seal is required.")
		return api.SealExecutionLog400ApplicationProblemPlusJSONResponse(problem), nil
	}

	err = h.artifacts.SealLog(ctx, artifact.SealLogRequest{
		ExecutionID: request.ExecutionID,
		ClusterName: principal.ClusterName,
		SizeBytes:   request.Body.SizeBytes,
		SHA256:      request.Body.Sha256,
	})
	switch {
	case err == nil:
		return api.SealExecutionLog204Response{}, nil
	case errors.Is(err, artifact.ErrInvalid):
		problem := NewProblem(http.StatusBadRequest, err.Error())
		return api.SealExecutionLog400ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrNotFound):
		problem := NewProblem(http.StatusNotFound, "The Run does not exist for this controller.")
		return api.SealExecutionLog404ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrSealConflict):
		problem := NewProblem(http.StatusConflict, "The log seal conflicts with durable bytes.")
		return api.SealExecutionLog409ApplicationProblemPlusJSONResponse(problem), nil
	default:
		return nil, err
	}
}

func (h *Handler) FailExecutionLog(
	ctx context.Context,
	request api.FailExecutionLogRequestObject,
) (api.FailExecutionLogResponseObject, error) {
	principal, err := controllerPrincipal(ctx)
	if err != nil {
		return nil, err
	}

	err = h.artifacts.FailLog(ctx, artifact.FailLogRequest{
		ExecutionID: request.ExecutionID,
		ClusterName: principal.ClusterName,
	})
	switch {
	case err == nil:
		return api.FailExecutionLog204Response{}, nil
	case errors.Is(err, artifact.ErrInvalid):
		problem := NewProblem(http.StatusBadRequest, err.Error())
		return api.FailExecutionLog400ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrNotFound):
		problem := NewProblem(http.StatusNotFound, "The Run does not exist for this controller.")
		return api.FailExecutionLog404ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrSealConflict):
		problem := NewProblem(http.StatusConflict, "The Run log is already sealed.")
		return api.FailExecutionLog409ApplicationProblemPlusJSONResponse(problem), nil
	default:
		return nil, err
	}
}

func (h *Handler) UploadExecutionArtifact(
	ctx context.Context,
	request api.UploadExecutionArtifactRequestObject,
) (api.UploadExecutionArtifactResponseObject, error) {
	execution, err := currentExecutionRequest(ctx)
	if err != nil {
		return nil, err
	}
	if !h.artifacts.AuthenticateExecutionToken(request.ExecutionID, execution.BearerToken) {
		problem := NewProblem(http.StatusUnauthorized, "The Run artifact credential is invalid.")
		return api.UploadExecutionArtifact401ApplicationProblemPlusJSONResponse(problem), nil
	}
	if request.Body == nil || execution.ContentLength < 0 {
		problem := NewProblem(http.StatusBadRequest, "A body with Content-Length is required.")
		return api.UploadExecutionArtifact400ApplicationProblemPlusJSONResponse(problem), nil
	}

	err = h.artifacts.Upload(ctx, artifact.UploadRequest{
		ExecutionID: request.ExecutionID,
		Name:        string(request.ArtifactName),
		Body:        request.Body,
		SizeBytes:   execution.ContentLength,
		SHA256:      request.Params.XSliprampContentSHA256,
	})
	switch {
	case err == nil:
		return api.UploadExecutionArtifact204Response{}, nil
	case errors.Is(err, artifact.ErrInvalid):
		problem := NewProblem(http.StatusBadRequest, err.Error())
		return api.UploadExecutionArtifact400ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrNotFound):
		problem := NewProblem(http.StatusNotFound, "The Run or artifact declaration does not exist.")
		return api.UploadExecutionArtifact404ApplicationProblemPlusJSONResponse(problem), nil
	case errors.Is(err, artifact.ErrChunkConflict):
		problem := NewProblem(http.StatusConflict, "The artifact already contains different bytes.")
		return api.UploadExecutionArtifact409ApplicationProblemPlusJSONResponse(problem), nil
	default:
		return nil, err
	}
}

func (h *Handler) ListRunArtifacts(
	ctx context.Context,
	request api.ListRunArtifactsRequestObject,
) (api.ListRunArtifactsResponseObject, error) {
	records, err := h.artifacts.List(ctx, request.RunID)
	if errors.Is(err, artifact.ErrNotFound) {
		problem := NewProblem(http.StatusNotFound, "The Run does not exist.")
		return api.ListRunArtifacts404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}
	keys := make([]repository.CommitKey, 0, len(records))
	for _, record := range records {
		keys = append(keys, commitKey(record.Provenance.RepositoryID, record.Provenance.CommitSHA))
	}
	commits, err := h.commitResponses(ctx, keys)
	if err != nil {
		return nil, err
	}

	items := make([]api.Artifact, 0, len(records))
	for _, record := range records {
		commit := commits[commitKey(record.Provenance.RepositoryID, record.Provenance.CommitSHA)]
		item, err := artifactResponse(record, commit)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return api.ListRunArtifacts200JSONResponse{Items: items}, nil
}

func (h *Handler) GetArtifactStorageUsage(
	ctx context.Context,
	_ api.GetArtifactStorageUsageRequestObject,
) (api.GetArtifactStorageUsageResponseObject, error) {
	usage, err := h.artifacts.GetStorageUsage(ctx)
	if err != nil {
		return nil, err
	}

	return api.GetArtifactStorageUsage200JSONResponse{
		ArtifactCount: usage.ArtifactCount,
		RecordedBytes: usage.RecordedBytes,
	}, nil
}

func (h *Handler) DownloadArtifact(
	ctx context.Context,
	request api.DownloadArtifactRequestObject,
) (api.DownloadArtifactResponseObject, error) {
	content, err := h.artifacts.OpenArtifact(ctx, request.ArtifactID)
	if errors.Is(err, artifact.ErrNotFound) {
		problem := NewProblem(http.StatusNotFound, "The artifact does not exist.")
		return api.DownloadArtifact404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if errors.Is(err, artifact.ErrNotSealed) {
		problem := NewProblem(http.StatusConflict, "The artifact is not sealed.")
		return api.DownloadArtifact409ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}
	if content.Artifact.Sensitive && !canDownloadSensitiveArtifact(ctx) {
		if closeErr := content.Body.Close(); closeErr != nil {
			return nil, fmt.Errorf("close unauthorized artifact: %w", closeErr)
		}
		problem := NewProblem(
			http.StatusForbidden,
			"The authenticated principal cannot download sensitive artifact contents.",
		)

		return api.DownloadArtifact403ApplicationProblemPlusJSONResponse(problem), nil
	}

	disposition := fmt.Sprintf("attachment; filename=%q", content.Artifact.Name)
	digest := "sha-256=" + *content.Artifact.SHA256
	return api.DownloadArtifact200ApplicationOctetStreamResponse{
		Body:          content.Body,
		ContentLength: content.Artifact.SizeBytes,
		Headers: api.DownloadArtifact200ResponseHeaders{
			ContentDisposition: &disposition,
			Digest:             &digest,
		},
	}, nil
}

func canDownloadSensitiveArtifact(ctx context.Context) bool {
	authentication, authenticated := productAuthenticationFromContext(ctx)
	if !authenticated {
		return false
	}

	return authentication.Authorizes(productidentity.PermissionSensitiveArtifactsRead)
}

func (h *Handler) DownloadExecutionInput(
	ctx context.Context,
	request api.DownloadExecutionInputRequestObject,
) (api.DownloadExecutionInputResponseObject, error) {
	execution, err := currentExecutionRequest(ctx)
	if err != nil {
		return nil, err
	}
	if !h.artifacts.AuthenticateExecutionToken(request.ExecutionID, execution.BearerToken) {
		problem := NewProblem(http.StatusUnauthorized, "The Run artifact credential is invalid.")
		return api.DownloadExecutionInput401ApplicationProblemPlusJSONResponse(problem), nil
	}

	content, err := h.artifacts.OpenInput(ctx, request.ExecutionID, string(request.InputName))
	if errors.Is(err, artifact.ErrNotFound) || errors.Is(err, artifact.ErrNotSealed) {
		problem := NewProblem(http.StatusNotFound, "The Run input does not exist.")
		return api.DownloadExecutionInput404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}

	digest := "sha-256=" + *content.Artifact.SHA256
	return api.DownloadExecutionInput200ApplicationOctetStreamResponse{
		Body:          content.Body,
		ContentLength: content.Artifact.SizeBytes,
		Headers:       api.DownloadExecutionInput200ResponseHeaders{Digest: &digest},
	}, nil
}

func artifactResponse(record artifact.Record, commit api.GitCommit) (api.Artifact, error) {
	report, err := reportSummaryResponse(record)
	if err != nil {
		return api.Artifact{}, err
	}

	return api.Artifact{
		ID:             record.ID,
		RunID:          record.RunID,
		Name:           api.CatalogName(record.Name),
		Description:    optionalString(record.Description),
		Kind:           api.ArtifactKind(record.Kind),
		State:          api.ArtifactState(record.State),
		MediaType:      record.MediaType,
		SizeBytes:      record.SizeBytes,
		Sha256:         record.SHA256,
		Sensitive:      record.Sensitive,
		RetentionState: api.ArtifactRetentionState(record.RetentionState),
		CreatedAt:      record.CreatedAt,
		SealedAt:       record.SealedAt,
		Report:         report,
		Provenance: api.ArtifactProvenance{
			ProducerRunID:     record.Provenance.ProducerRunID,
			RepositoryID:      record.Provenance.RepositoryID,
			CatalogRevisionID: record.Provenance.CatalogRevisionID,
			Commit:            commit,
			Target:            api.CatalogName(record.Provenance.TargetName),
			Action:            api.CatalogName(record.Provenance.ActionName),
		},
	}, nil
}
