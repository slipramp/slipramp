package mcpserver

import (
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/kubevalidate"
	"github.com/slipramp/slipramp/internal/promotion"
)

var errInternalToolCall = errors.New("Slipramp could not complete the request") //nolint:staticcheck // Product name.

type toolHandler struct {
	stages                 StageInventory
	promotions             PromotionReviewService
	gateScopes             gate.ScopeService
	gateOverrides          gate.OverrideStore
	gateSources            gate.SourceSet
	gateEvaluatorProcessID uuid.UUID
	catalogs               CatalogService
	runs                   RunService
	artifacts              ArtifactService
	logger                 *slog.Logger
	observer               ToolCallObserver
}

func (s *toolHandler) register(server *mcp.Server) {
	closedWorld := false
	destructive := true

	addObservedTool(s, server, &mcp.Tool{
		Name:  "list_targets",
		Title: "List Slipramp Targets",
		Description: "List active Targets and their available Actions. Use this to resolve a targetId before " +
			"inspecting or creating a Run.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.listTargets, nil)
	addObservedTool(s, server, &mcp.Tool{
		Name:  "explain_target_action",
		Title: "Explain a Target Action",
		Description: "Resolve an Action's effective command, parameters, runtime, placement, credentials, " +
			"artifacts, inputs, triggers, and diagnostics without executing it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.explainTargetAction, targetActionToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name:  "create_run",
		Title: "Create a Slipramp Run",
		Description: "Create an immutable MCP-sourced Run for one Target Action, optionally binding declared " +
			"inputs to retained Artifacts. This may change external infrastructure. Call explain_target_action " +
			"first and use a unique idempotencyKey.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: &destructive,
			IdempotentHint:  true,
		},
	}, s.createRun, createRunToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name:        "get_run",
		Title:       "Get a Slipramp Run",
		Description: "Get the current persisted state and outcome of a Run.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.getRun, runToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name:  "list_runs",
		Title: "List Slipramp Runs",
		Description: "List recent Runs in descending creation order, with filters for repository, commit, " +
			"consumed Artifact, Target, cluster, phase, and review state.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.listRuns, listRunsToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name:  "read_run_log",
		Title: "Read a Slipramp Run Log",
		Description: "Read one bounded page of currently durable Run log bytes. Use nextOffsetBytes to continue " +
			"reading live or retained logs. A finished Run that produced no log returns an empty completed page.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.readRunLog, runLogToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name:        "list_run_artifacts",
		Title:       "List Slipramp Run Artifacts",
		Description: "List durable Artifact metadata, provenance, and structured report summaries for a Run.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.listRunArtifacts, runArtifactsToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name:  "read_artifact",
		Title: "Read a Slipramp Artifact",
		Description: "Read one bounded page of retained Artifact contents. Sensitive contents require operator " +
			"or administrator authorization.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.readArtifact, artifactToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name:  "cancel_run",
		Title: "Cancel a Slipramp Run",
		Description: "Request cancellation of a queued or active Run. Active execution stops only after its " +
			"Controller observes the request.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: &destructive,
			IdempotentHint:  true,
		},
	}, s.cancelRun, runToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name: "list_promotion_stages", Title: "List Kargo Stages",
		Description: "Find a Stage by integration, cluster, and project. Use its ID for Stage Gate policy or to list Promotions.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.listPromotionStages, nil)
	addObservedTool(s, server, &mcp.Tool{
		Name: "list_promotions", Title: "List Slipramp Promotions",
		Description: "Find Promotions by Stage, status, and cancellation state. For reviews use status pending " +
			"and cancellationState not-requested. Use the ID with get_promotion or list_gate_overrides.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, s.listPromotions, func(input listPromotionsInput, _ promotionInventoryPage[promotionOutput]) []any {
		return appendUUIDToolCallAttribute(nil, "stage_id", input.StageID)
	})

	// UUIDs are encoded as strings in product responses.
	schemas := &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[uuid.UUID](): {Type: "string", Format: "uuid"},
	}}
	review := toolSchema[promotionReviewOutput](schemas)
	addObservedTool(s, server, &mcp.Tool{
		Name: "get_promotion", Title: "Get a Slipramp Promotion",
		Description: "Inspect the destination Stage, review state, revisions, and recorded decision. " +
			"Use read_artifact with the Git and Argo CD diff Artifact IDs to review the changes.",
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
		OutputSchema: review,
	}, s.getPromotion, inputToolCallAttributes)

	decision := toolSchema[decidePromotionInput](schemas)
	decision.Properties["decision"].Enum = []any{string(promotion.DecisionApproved), string(promotion.DecisionRejected)}
	decision.Properties["comment"].MinLength = new(1)
	decision.Properties["comment"].MaxLength = new(4096)
	addObservedTool(s, server, &mcp.Tool{
		Name: "decide_promotion", Title: "Approve or reject a Slipramp Promotion",
		Description: "Record an immutable decision on one pending Promotion. Approval lets Kargo proceed " +
			"subject to release Gates. Retry only with the same decision and comment.",
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
		InputSchema:  decision,
		OutputSchema: review,
	}, s.decidePromotion, inputToolCallAttributes)
	s.registerGateTools(server, schemas)
}

func toolSchema[T any](options *jsonschema.ForOptions) *jsonschema.Schema {
	schema, err := jsonschema.For[T](options)
	if err != nil {
		panic(err)
	}
	return schema
}

func inputToolCallAttributes[Input interface{ attributes() []any }, Output any](input Input, _ Output) []any {
	return input.attributes()
}

func appendUUIDToolCallAttribute(attributes []any, name, value string) []any {
	parsed, err := requiredUUID(value, name)
	if err != nil {
		return attributes
	}

	return append(attributes, name, parsed)
}

func (s *toolHandler) internalError(operation string, err error) error {
	s.logger.Error("handle MCP tool call", "operation", operation, "error", err)

	return errInternalToolCall
}

func requiredUUID(value, name string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(value))
	if err != nil || parsed == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%s must be a UUID", name)
	}

	return parsed, nil
}

func optionalUUID(value, name string) (*uuid.UUID, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}

	parsed, err := requiredUUID(value, name)
	if err != nil {
		return nil, err
	}

	return &parsed, nil
}

func requiredCatalogName(value, name string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if err := kubevalidate.DNSLabel(name, trimmed); err != nil {
		return "", fmt.Errorf("%s must be a valid catalog name", name)
	}

	return trimmed, nil
}

func optionalCatalogName(value, name string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}

	return requiredCatalogName(trimmed, name)
}
