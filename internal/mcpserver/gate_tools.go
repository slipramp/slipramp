package mcpserver

import (
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/gate"
)

func (s *toolHandler) registerGateTools(server *mcp.Server, schemas *jsonschema.ForOptions) {
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	write := &mcp.ToolAnnotations{DestructiveHint: new(true)}

	schemas.TypeSchemas[reflect.TypeFor[gate.Evidence]()] = &jsonschema.Schema{
		Type: "object",
		OneOf: []*jsonschema.Schema{
			toolSchema[api.LockGateEvidence](schemas),
			toolSchema[api.WindowGateEvidence](schemas),
			toolSchema[api.PrometheusGateEvidence](schemas),
			toolSchema[api.WebhookGateEvidence](schemas),
		},
	}
	scope := toolSchema[api.ServerGateScope](schemas)
	addObservedTool(s, server, &mcp.Tool{
		Name: "get_gate_scope", Title: "Inspect Gate policy",
		Description: "Read the current lock, weekly window, independent versions, and recent changes for one scope.",
		Annotations: read, OutputSchema: scope,
	}, s.getGateScope, inputToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name: "lock_gate_scope", Title: "Lock a Gate scope",
		Description: "Hold gated work at this scope, optionally until a specified time.",
		Annotations: write, OutputSchema: scope,
	}, s.lockGateScope, inputToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name: "unlock_gate_scope", Title: "Release a Gate lock",
		Description: "Release the observed lock for all waiting work at this scope. A newer active lock causes a conflict.",
		Annotations: write, OutputSchema: scope,
	}, s.unlockGateScope, inputToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name: "set_gate_window", Title: "Set a weekly Gate window",
		Description: "Set this scope's weekly window. Every accepted set advances the version and invalidates earlier waivers.",
		Annotations: write, OutputSchema: scope,
	}, s.setGateWindow, inputToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name: "remove_gate_window", Title: "Remove a weekly Gate window",
		Description: "Clear this scope's weekly schedule for all waiting work.",
		Annotations: write, OutputSchema: scope,
	}, s.removeGateWindow, inputToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name: "list_gate_overrides", Title: "Inspect Gate overrides",
		Description: "List eligible Gate keys, exact versions, evidence, and prior decisions for one Run or Promotion.",
		Annotations: read, OutputSchema: toolSchema[api.GateOverrideCollection](schemas),
	}, s.listGateOverrides, inputToolCallAttributes)
	addObservedTool(s, server, &mcp.Tool{
		Name: "override_gate", Title: "Override a Gate for a Run or Promotion",
		Description: "Waive one Gate on one waiting subject using the key and version from list_gate_overrides, with an optional reason.",
		Annotations: write, OutputSchema: toolSchema[api.GateRequirement](schemas),
	}, s.overrideGate, inputToolCallAttributes)
}
