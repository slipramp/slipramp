package handler

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/slipramp/slipramp/internal/gate"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/cluster"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/prpreview"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
)

type RunService interface {
	ListTargetRunCommits(context.Context, uuid.UUID, int32, int32) (run.CommitGroupList, error)
	ClusterScheduling(ctx context.Context, clusterName string) (run.ClusterScheduling, error)
	CreateRun(ctx context.Context, request run.CreateRequest) (run.Run, error)
	RerunRun(ctx context.Context, request run.RerunRequest) (run.Run, error)
	GetRun(context.Context, uuid.UUID) (run.Run, error)
	ListRuns(context.Context, run.RunListFilter) (run.RunList, error)
	CancelRun(ctx context.Context, request run.CancelRequest) (run.Run, error)
	DecideRunReview(ctx context.Context, request run.ReviewDecisionRequest) (run.Run, error)
	ReportObservation(ctx context.Context, observation run.Observation) error
	Scheduling(
		ctx context.Context,
		records []run.Run,
		connectedClusters map[string]bool,
		at time.Time,
	) (map[uuid.UUID]run.Scheduling, error)
	GateSummaries(
		ctx context.Context,
		records []run.Run,
		at time.Time,
	) (map[uuid.UUID]gate.Summary, error)
}

func (h *Handler) DecideRunReview(
	ctx context.Context,
	request api.DecideRunReviewRequestObject,
) (api.DecideRunReviewResponseObject, error) {
	record, err := h.runs.DecideRunReview(ctx, run.ReviewDecisionRequest{
		RunID:    request.RunID,
		Decision: run.ReviewDecision(request.Body.Decision),
		Comment:  request.Body.Comment,
		Actor:    currentProductPrincipal(ctx),
	})
	if err != nil {
		switch {
		case errors.Is(err, run.ErrInvalidRequest):
			problem := NewProblem(http.StatusBadRequest, err.Error())

			return api.DecideRunReview400ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrRunNotFound):
			problem := NewProblem(http.StatusNotFound, "The Run does not exist.")

			return api.DecideRunReview404ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrReviewConflict):
			problem := NewProblem(
				http.StatusConflict,
				"The Run is no longer awaiting this review decision.",
			)

			return api.DecideRunReview409ApplicationProblemPlusJSONResponse(problem), nil
		default:
			return nil, err
		}
	}

	body, err := h.runResponse(ctx, record)
	if err != nil {
		return nil, err
	}

	return api.DecideRunReview200JSONResponse(body), nil
}

func (h *Handler) RerunRun(
	ctx context.Context,
	request api.RerunRunRequestObject,
) (api.RerunRunResponseObject, error) {
	created, err := h.runs.RerunRun(
		ctx,
		run.RerunRequest{
			RunID:          request.RunID,
			Mode:           run.RerunMode(request.Body.Mode),
			Source:         currentRunSource(ctx),
			IdempotencyKey: request.Params.IdempotencyKey,
			Actor:          currentProductPrincipal(ctx),
		},
	)
	if err != nil {
		switch {
		case errors.Is(err, run.ErrInvalidRequest),
			errors.Is(err, run.ErrInvalidParameters),
			errors.Is(err, run.ErrInvalidInputs):
			problem := NewProblem(http.StatusBadRequest, err.Error())

			return api.RerunRun400ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrRunNotFound):
			problem := NewProblem(http.StatusNotFound, "The Run does not exist.")

			return api.RerunRun404ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrRepositoryNotFound),
			errors.Is(err, run.ErrCatalogNotFound),
			errors.Is(err, run.ErrTargetNotFound),
			errors.Is(err, run.ErrActionNotFound),
			errors.Is(err, run.ErrRuntimeNotFound),
			errors.Is(err, run.ErrPlacementNotFound),
			errors.Is(err, run.ErrArtifactNotFound):
			problem := NewProblem(
				http.StatusNotFound,
				"The requested action could not be resolved from the active catalog.",
			)

			return api.RerunRun404ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrRunNotFinished):
			problem := NewProblem(http.StatusConflict, "Only a finished Run can be run again.")

			return api.RerunRun409ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrLatestRerunInputs):
			problem := NewProblem(
				http.StatusConflict,
				"A Run with explicitly selected artifact inputs cannot be run against the latest revision.",
			)

			return api.RerunRun409ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrRerunInputsMissing):
			problem := NewProblem(
				http.StatusConflict,
				"One or more artifact inputs are no longer retained for an exact rerun.",
			)

			return api.RerunRun409ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrIdempotencyConflict):
			problem := NewProblem(
				http.StatusConflict,
				"The idempotency key was already used for a different run request.",
			)

			return api.RerunRun409ApplicationProblemPlusJSONResponse(problem), nil
		default:
			return nil, err
		}
	}

	body, err := h.runResponse(ctx, created)
	if err != nil {
		return nil, err
	}

	return api.RerunRun201JSONResponse(body), nil
}

func (h *Handler) ListTargetRunCommits(
	ctx context.Context, request api.ListTargetRunCommitsRequestObject,
) (api.ListTargetRunCommitsResponseObject, error) {
	limit, offset, err := listWindow(request.Params.Limit, request.Params.Offset)
	if err != nil {
		problem := NewProblem(http.StatusBadRequest, err.Error())
		return api.ListTargetRunCommits400ApplicationProblemPlusJSONResponse(problem), nil
	}
	page, err := h.runs.ListTargetRunCommits(ctx, request.TargetID, int32(limit), int32(offset))
	if err != nil {
		return nil, err
	}

	keys := make([]repository.CommitKey, 0, len(page.Items))
	for _, group := range page.Items {
		keys = append(keys, group.Key)
	}
	commits, err := h.commitResponses(ctx, keys)
	if err != nil {
		return nil, err
	}
	items := make([]api.TargetRunCommit, 0, len(page.Items))
	for _, group := range page.Items {
		items = append(items, api.TargetRunCommit{
			Commit:       commits[group.Key],
			RepositoryID: group.Key.RepositoryID,
			RunCount:     int(group.RunCount),
			LatestRunAt:  group.LatestRunAt,
		})
	}

	return api.ListTargetRunCommits200JSONResponse{
		Items: items, Total: int(page.Total), Limit: limit, Offset: offset,
	}, nil
}

func (h *Handler) ListRuns(
	ctx context.Context,
	request api.ListRunsRequestObject,
) (api.ListRunsResponseObject, error) {
	limit := int32(run.DefaultRunListLimit)
	if request.Params.Limit != nil {
		if *request.Params.Limit < 1 || *request.Params.Limit > run.MaximumRunListLimit {
			problem := NewProblem(
				http.StatusBadRequest,
				fmt.Sprintf("limit must be between 1 and %d", run.MaximumRunListLimit),
			)

			return api.ListRuns400ApplicationProblemPlusJSONResponse(problem), nil
		}
		limit = int32(*request.Params.Limit)
	}
	clusterName := ""
	if request.Params.Cluster != nil {
		clusterName = string(*request.Params.Cluster)
	}
	placementName := ""
	if request.Params.Placement != nil {
		placementName = string(*request.Params.Placement)
	}
	phase := run.Phase("")
	if request.Params.Phase != nil {
		phase = run.Phase(*request.Params.Phase)
	}
	reviewState := run.ReviewState("")
	if request.Params.ReviewState != nil {
		reviewState = run.ReviewState(*request.Params.ReviewState)
	}
	commitSHA := ""
	if request.Params.CommitSha != nil {
		commitSHA = *request.Params.CommitSha
	}
	actionName := ""
	if request.Params.Action != nil {
		actionName = string(*request.Params.Action)
	}
	sourceType := run.SourceType("")
	if request.Params.Source != nil {
		sourceType = run.SourceType(*request.Params.Source)
	}
	triggerName := ""
	if request.Params.TriggerName != nil {
		triggerName = string(*request.Params.TriggerName)
	}
	offset := int32(0)
	if request.Params.Offset != nil {
		if *request.Params.Offset < 0 || *request.Params.Offset > run.MaximumRunListOffset {
			problem := NewProblem(http.StatusBadRequest, "offset must be between 0 and 2147483647")

			return api.ListRuns400ApplicationProblemPlusJSONResponse(problem), nil
		}
		offset = *request.Params.Offset
	}

	records, err := h.runs.ListRuns(
		ctx,
		run.RunListFilter{
			RepositoryID:    request.Params.RepositoryID,
			TargetID:        request.Params.TargetID,
			ActionName:      actionName,
			SourceType:      sourceType,
			TriggerName:     triggerName,
			CommitSHA:       commitSHA,
			InputArtifactID: request.Params.InputArtifactID,
			ClusterName:     clusterName,
			PlacementName:   placementName,
			Phase:           phase,
			Activity:        valueOrEmptyString(request.Params.Activity),
			ReviewState:     reviewState,
			Limit:           limit,
			Offset:          offset,
		},
	)
	if errors.Is(err, run.ErrInvalidRequest) {
		problem := NewProblem(http.StatusBadRequest, err.Error())

		return api.ListRuns400ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}

	items, err := h.runResponses(ctx, records.Items)
	if err != nil {
		return nil, err
	}

	return api.ListRuns200JSONResponse{
		Items:  items,
		Limit:  int(limit),
		Offset: int(offset),
		Total:  int(records.Total),
	}, nil
}

func (h *Handler) CreateRun(
	ctx context.Context,
	request api.CreateRunRequestObject,
) (api.CreateRunResponseObject, error) {
	parameters, err := runParameters(request.Body.Parameters)
	if err != nil {
		problem := NewProblem(http.StatusBadRequest, err.Error())

		return api.CreateRun400ApplicationProblemPlusJSONResponse(problem), nil
	}

	created, err := h.runs.CreateRun(
		ctx,
		run.CreateRequest{
			TargetID:       request.Body.TargetID,
			ActionName:     string(request.Body.Action),
			Parameters:     parameters,
			Inputs:         runInputs(request.Body.Inputs),
			Source:         currentRunSource(ctx),
			IdempotencyKey: request.Params.IdempotencyKey,
			Actor:          currentProductPrincipal(ctx),
		},
	)
	if err != nil {
		switch {
		case errors.Is(err, run.ErrInvalidRequest),
			errors.Is(err, run.ErrInvalidParameters),
			errors.Is(err, run.ErrInvalidInputs):
			problem := NewProblem(http.StatusBadRequest, err.Error())

			return api.CreateRun400ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrRepositoryNotFound),
			errors.Is(err, run.ErrCatalogNotFound),
			errors.Is(err, run.ErrTargetNotFound),
			errors.Is(err, run.ErrActionNotFound),
			errors.Is(err, run.ErrRuntimeNotFound),
			errors.Is(err, run.ErrPlacementNotFound),
			errors.Is(err, run.ErrArtifactNotFound):
			problem := NewProblem(
				http.StatusNotFound,
				"The requested action could not be resolved from the active catalog.",
			)

			return api.CreateRun404ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrIdempotencyConflict):
			problem := NewProblem(
				http.StatusConflict,
				"The idempotency key was already used for a different run request.",
			)

			return api.CreateRun409ApplicationProblemPlusJSONResponse(problem), nil
		default:
			return nil, err
		}
	}

	body, err := h.runResponse(ctx, created)
	if err != nil {
		return nil, err
	}

	return api.CreateRun201JSONResponse(body), nil
}

func currentRunSource(ctx context.Context) run.Source {
	authentication, authenticated := productAuthenticationFromContext(ctx)
	if authenticated && authentication.Method == productidentity.AuthenticationMethodAPIKey {
		return run.Source{Type: run.SourceTypeAPI}
	}

	return run.Source{Type: run.SourceTypeManual}
}

func (h *Handler) GetRun(ctx context.Context, request api.GetRunRequestObject) (api.GetRunResponseObject, error) {
	record, err := h.runs.GetRun(ctx, request.RunID)
	if errors.Is(err, run.ErrRunNotFound) {
		problem := NewProblem(http.StatusNotFound, "The Run does not exist.")

		return api.GetRun404ApplicationProblemPlusJSONResponse(problem), nil
	}
	if err != nil {
		return nil, err
	}

	body, err := h.runResponse(ctx, record)
	if err != nil {
		return nil, err
	}

	return api.GetRun200JSONResponse(body), nil
}

func runInputs(values *map[string]uuid.UUID) map[string]uuid.UUID {
	if values == nil {
		return map[string]uuid.UUID{}
	}

	result := make(map[string]uuid.UUID, len(*values))
	maps.Copy(result, *values)

	return result
}

func (h *Handler) CancelRun(
	ctx context.Context,
	request api.CancelRunRequestObject,
) (api.CancelRunResponseObject, error) {
	record, err := h.runs.CancelRun(
		ctx,
		run.CancelRequest{
			RunID: request.RunID,
			Actor: currentProductPrincipal(ctx),
		},
	)
	if err != nil {
		switch {
		case errors.Is(err, run.ErrRunNotFound):
			problem := NewProblem(http.StatusNotFound, "The Run does not exist.")

			return api.CancelRun404ApplicationProblemPlusJSONResponse(problem), nil
		case errors.Is(err, run.ErrRunFinished):
			problem := NewProblem(http.StatusConflict, "The Run already finished and cannot be canceled.")

			return api.CancelRun409ApplicationProblemPlusJSONResponse(problem), nil
		default:
			return nil, err
		}
	}

	body, err := h.runResponse(ctx, record)
	if err != nil {
		return nil, err
	}

	return api.CancelRun200JSONResponse(body), nil
}

func runParameters(values *map[string]api.ParameterValue) (map[string]any, error) {
	if values == nil {
		return map[string]any{}, nil
	}

	parameters := make(map[string]any, len(*values))
	for name, value := range *values {
		encoded, err := value.MarshalJSON()
		if err != nil {
			return nil, fmt.Errorf("encode parameter %q: %w", name, err)
		}

		var decoded any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			return nil, fmt.Errorf("decode parameter %q: %w", name, err)
		}

		parameters[name] = decoded
	}

	return parameters, nil
}

func runResponse(
	record run.Run,
	commits map[repository.CommitKey]api.GitCommit,
) (api.Run, error) {
	parameters, err := runParameterResponse(record.Parameters)
	if err != nil {
		return api.Run{}, err
	}
	cancellationState, err := record.CancellationState()
	if err != nil {
		return api.Run{}, fmt.Errorf("derive Run cancellation state: %w", err)
	}

	return api.Run{
		ID:                     record.ID,
		ExecutionKind:          api.RunExecutionKind(record.ExecutionKind),
		Phase:                  api.RunPhase(record.Phase),
		Outcome:                apiRunOutcome(record.Outcome),
		TargetID:               record.TargetID,
		RepositoryID:           record.RepositoryID,
		CatalogRevisionID:      record.CatalogRevisionID,
		Commit:                 commits[commitKey(record.RepositoryID, record.CommitSHA)],
		TargetRelevanceCommit:  optionalCommit(record.RepositoryID, record.TargetRelevanceCommitSHA, commits),
		Target:                 api.CatalogName(record.TargetName),
		Action:                 api.CatalogName(record.ActionName),
		ActionTitle:            optionalString(record.Snapshot.Action.Title),
		ActionDescription:      optionalString(record.Snapshot.Action.Description),
		ActionDocumentationURL: optionalString(record.Snapshot.Action.DocumentationURL),
		Parameters:             parameters,
		Runtime:                api.CatalogName(record.Snapshot.Runtime.Metadata.Name),
		Placement:              api.CatalogName(record.PlacementName),
		Cluster:                api.CatalogName(record.ClusterName),
		Timeout:                optionalString(cmp.Or(record.Snapshot.Action.Timeout, record.Snapshot.Placement.Timeout)),
		Source:                 apiRunSource(record.Source, record.Snapshot.Repository.CloneURL),
		RerunOfRunID:           record.RerunOfRunID,
		RerunMode:              apiRerunMode(record.RerunMode),
		CreatedBy:              apiActorSnapshot(record.CreatedBy),
		Review: api.RunReview{
			State:     api.RunReviewState(record.Review.State),
			DecidedBy: apiActorSnapshot(record.Review.DecidedBy),
			DecidedAt: record.Review.DecidedAt,
			Comment:   record.Review.Comment,
		},
		Inputs:                runInputResponse(record.Snapshot, commits),
		ArtifactConsumers:     runArtifactConsumers(record),
		CreatedAt:             record.CreatedAt,
		AssignedAt:            record.AssignedAt,
		PreparingAt:           record.PreparingAt,
		StartedAt:             record.StartedAt,
		FinishedAt:            record.FinishedAt,
		LastObservedAt:        record.LastObservedAt,
		Cancellation:          cancellationResponse(cancellationState, record.CancellationRequestedAt, record.CanceledBy),
		JobUID:                record.JobUID,
		Images:                apiExecutionImages(record.Images),
		PreparationDiagnostic: (*api.PreparationDiagnostic)(record.PreparationDiagnostic),
		OutcomeReason:         record.OutcomeReason,
		OutcomeMessage:        record.OutcomeMessage,
		ExitCode:              record.ExitCode,
	}, nil
}

func apiExecutionImages(value run.ExecutionImages) *api.ExecutionImages {
	if !value.Present() {
		return nil
	}

	return &api.ExecutionImages{
		Action:   value.Action,
		Checkout: value.Checkout,
		Harness:  value.Harness,
	}
}

func apiRerunMode(value *run.RerunMode) *api.RunRerunMode {
	if value == nil {
		return nil
	}

	converted := api.RunRerunMode(*value)

	return &converted
}

func apiRunSource(source run.Source, cloneURL string) api.RunSource {
	response := api.RunSource{Type: api.RunSourceType(source.Type)}
	if d := source.Dependency; d != nil {
		response.Dependency = &api.DependencyRunSource{TriggerName: d.TriggerName, DeliveryID: d.DeliveryID, ProducerRunID: d.ProducerRunID}
	}
	if source.Git != nil {
		response.Git = &api.GitRunSource{
			TriggerName: api.CatalogName(source.Git.TriggerName),
			DeliveryID:  source.Git.DeliveryID,
		}
	}
	if pr := source.PullRequest; pr != nil {
		response.PullRequest = &api.PullRequestRunSource{
			TriggerName: pr.TriggerName,
			Number:      pr.Number,
			URL:         prpreview.PullRequestURL(cloneURL, pr.Number),
			BaseSha:     pr.BaseSHA,
			HeadSha:     pr.HeadSHA,
			DeliveryID:  pr.DeliveryID,
		}
	}
	if source.Schedule != nil {
		response.Schedule = &api.ScheduleRunSource{
			TriggerName: api.CatalogName(source.Schedule.TriggerName),
			ScheduledAt: source.Schedule.ScheduledAt,
		}
	}
	if source.Promotion != nil {
		response.Promotion = &api.PromotionRunSource{
			PromotionID: source.Promotion.PromotionID,
		}
	}

	return response
}

func (h *Handler) runResponse(ctx context.Context, record run.Run) (api.Run, error) {
	items, err := h.runResponses(ctx, []run.Run{record})
	if err != nil {
		return api.Run{}, err
	}

	return items[0], nil
}

func (h *Handler) runResponses(ctx context.Context, records []run.Run) ([]api.Run, error) {
	commitKeys := make([]repository.CommitKey, 0, len(records))
	for _, record := range records {
		commitKeys = append(commitKeys, commitKey(record.RepositoryID, record.CommitSHA))
		if record.TargetRelevanceCommitSHA != nil {
			commitKeys = append(commitKeys, commitKey(record.RepositoryID, *record.TargetRelevanceCommitSHA))
		}
		for _, input := range record.Snapshot.Inputs {
			commitKeys = append(commitKeys, commitKey(input.RepositoryID, input.CommitSHA))
		}
	}
	commits, err := h.commitResponses(ctx, commitKeys)
	if err != nil {
		return nil, err
	}

	needsClusterStatus := false
	for _, record := range records {
		if record.Phase != run.PhaseFinished {
			needsClusterStatus = true
			break
		}
	}

	connectedClusters := make(map[string]bool)
	if needsClusterStatus {
		clusters, err := h.clusters.ListClusters(ctx)
		if err != nil {
			return nil, fmt.Errorf("load cluster status for Runs: %w", err)
		}
		for _, status := range clusters {
			connectedClusters[status.Name] =
				status.ConnectionState == cluster.ConnectionStateConnected
		}
	}

	items := make([]api.Run, 0, len(records))
	now := h.now().UTC()
	scheduling, err := h.runs.Scheduling(ctx, records, connectedClusters, now)
	if err != nil {
		return nil, err
	}
	gates, err := h.runs.GateSummaries(ctx, records, now)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		body, err := runResponse(record, commits)
		if err != nil {
			return nil, err
		}

		state, present := run.DeriveObservationState(
			record.ObservationStatus(),
			connectedClusters[record.ClusterName],
			now,
		)
		if present {
			value := api.RunObservationState(state)
			body.ObservationState = &value
		}
		if detail, present := scheduling[record.ID]; present {
			state := api.RunSchedulingState(detail.State)
			body.SchedulingState = &state
			body.BlockingRunID = detail.BlockingRunID
			body.BlockingDeliveryID = detail.BlockingDeliveryID
			body.QueueAgeSeconds = new(int64(detail.QueueAge / time.Second))
			body.EligiblePosition = detail.EligiblePosition
			body.SchedulingSnapshotAt = &detail.SnapshotAt
		}
		body.Gates = h.gateSummaryResponse(gates[record.ID])

		items = append(items, body)
	}

	return items, nil
}

func optionalCommit(
	repositoryID uuid.UUID,
	commitSHA *string,
	commits map[repository.CommitKey]api.GitCommit,
) *api.GitCommit {
	if commitSHA == nil {
		return nil
	}
	commit := commits[commitKey(repositoryID, *commitSHA)]

	return &commit
}

func runArtifactConsumers(record run.Run) map[string][]api.RunArtifactConsumer {
	result := make(map[string][]api.RunArtifactConsumer)
	snapshot := record.Snapshot
	if snapshot.CatalogCommitSHA != "" && record.CommitSHA != snapshot.CatalogCommitSHA {
		return result
	}
	for _, actionName := range slices.Sorted(maps.Keys(snapshot.Target.Spec.Actions)) {
		action := snapshot.Target.Spec.Actions[actionName]
		names := catalog.ManualInputNames(action.Inputs)
		if len(names) != 1 || hasRequiredParameters(action) {
			continue
		}

		inputName := names[0]
		ref := action.Inputs[inputName].Producer(snapshot.Target.Metadata.Name, inputName)
		if ref.Action != snapshot.Action.Name {
			continue
		}
		if _, declared := snapshot.Action.OutputArtifacts()[ref.Name]; !declared {
			continue
		}

		result[ref.Name] = append(result[ref.Name], api.RunArtifactConsumer{
			Action:      api.CatalogName(actionName),
			ActionTitle: optionalString(action.Title),
			Input:       api.CatalogName(inputName),
		})
	}

	return result
}

func hasRequiredParameters(action catalog.Action) bool {
	for _, parameter := range action.Parameters {
		if parameter.Required {
			return true
		}
	}

	return false
}

func runInputResponse(
	snapshot run.Snapshot,
	commits map[repository.CommitKey]api.GitCommit,
) map[string]api.RunArtifactInput {
	values := snapshot.Inputs
	result := make(map[string]api.RunArtifactInput, len(values))
	for name, value := range values {
		description := value.Description
		declaration := snapshot.Action.Inputs[name]
		if description == "" && declaration.RequiresSelection() {
			ref := declaration.Producer(snapshot.Target.Metadata.Name, name)
			producer := snapshot.Target.Spec.Actions[ref.Action]
			description = producer.OutputArtifacts()[ref.Name].Description
		}
		result[name] = api.RunArtifactInput{
			ArtifactID:        value.ArtifactID,
			TargetOutput:      catalogTargetOutputResponse(declaration.TargetOutput),
			RequiresSelection: declaration.RequiresSelection(),
			ProducerRunID:     value.ProducerRunID,
			Name:              api.CatalogName(value.Name),
			Description:       optionalString(description),
			MediaType:         value.MediaType,
			SizeBytes:         value.SizeBytes,
			Sha256:            value.SHA256,
			Sensitive:         value.Sensitive,
			RetentionState:    api.RunArtifactInputRetentionState(value.RetentionState),
			Commit:            commits[commitKey(value.RepositoryID, value.CommitSHA)],
			CatalogRevisionID: value.CatalogRevisionID,
		}
	}

	return result
}

func apiRunOutcome(value *run.Outcome) *api.RunOutcome {
	if value == nil {
		return nil
	}

	converted := api.RunOutcome(*value)

	return &converted
}

func runParameterResponse(values map[string]any) (map[string]api.ParameterValue, error) {
	parameters := make(map[string]api.ParameterValue, len(values))
	for name, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode Run parameter %q: %w", name, err)
		}

		var parameter api.ParameterValue
		if err := parameter.UnmarshalJSON(encoded); err != nil {
			return nil, fmt.Errorf("convert Run parameter %q: %w", name, err)
		}

		parameters[name] = parameter
	}

	return parameters, nil
}
