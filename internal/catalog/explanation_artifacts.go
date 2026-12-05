package catalog

import (
	"maps"
	"slices"
)

func (b explanationBuilder) inputCompatibility(actionName, inputName string) ExplainedValue[string] {
	input := b.target.Spec.Actions[actionName].Inputs[inputName]
	if input.Artifact.Compatibility == "" {
		return explained(ArtifactCompatibilityExactCatalogRevision, systemOrigin("artifact.compatibility"))
	}
	origin := b.targetOrigin("spec.actions." + actionName + ".inputs." + inputName + ".artifact.compatibility")
	origin.Kind = "action-declaration"
	origin.Name = b.target.Metadata.Name + "/" + actionName

	return explained(input.Artifact.Compatibility, origin)
}

func (b explanationBuilder) explainArtifacts(result *Explanation) {
	outputs := b.action.OutputArtifacts()
	for _, name := range slices.Sorted(maps.Keys(outputs)) {
		output := OutputExplanation{
			Name: name, ProducerAction: b.action.Name,
			Artifact:  b.explainedOutput(b.action.Name, name),
			Consumers: []ArtifactConsumer{},
		}
		for _, actionName := range slices.Sorted(maps.Keys(b.target.Spec.Actions)) {
			input, found := b.target.Spec.Actions[actionName].Inputs[name]
			if found && input.Artifact.FromAction == b.action.Name {
				output.Consumers = append(output.Consumers, ArtifactConsumer{
					Action: actionName, MountPath: input.MountPath,
					Compatibility: b.inputCompatibility(actionName, name),
				})
			}
		}
		result.Outputs = append(result.Outputs, output)
	}
	for _, name := range slices.Sorted(maps.Keys(b.action.Inputs)) {
		input := b.action.Inputs[name]
		result.Inputs = append(result.Inputs, InputExplanation{
			Name: name, Input: explained(input, b.actionOrigin(".inputs."+name)),
			Compatibility: b.inputCompatibility(b.action.Name, name),
			Producer:      b.explainedOutput(input.Artifact.FromAction, name),
		})
	}
}

func (b explanationBuilder) explainedOutput(actionName, name string) ExplainedValue[Artifact] {
	action := b.target.Spec.Actions[actionName]
	field := ".artifacts."
	if action.Phases != nil {
		field = ".phases.plan.artifacts."
	}
	origin := b.targetOrigin("spec.actions." + actionName + field + name)
	origin.Kind = "action-declaration"
	origin.Name = b.target.Metadata.Name + "/" + actionName
	return explained(action.OutputArtifacts()[name], origin)
}
