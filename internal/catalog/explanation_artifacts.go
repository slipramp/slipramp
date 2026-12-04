package catalog

import (
	"maps"
	"slices"
)

func (b explanationBuilder) inputCompatibility(inputName string) ExplainedValue[string] {
	actionName := b.action.Name
	input := b.target.Spec.Actions[actionName].Inputs[inputName]
	if input.TargetOutput != nil {
		return explained("published-at-run-creation", b.actionOrigin(".inputs."+inputName+".targetOutput"))
	}
	if input.Artifact.Compatibility == "" {
		return explained(ArtifactCompatibilityExactCatalogRevision, systemOrigin("artifact.compatibility"))
	}
	origin := b.actionOrigin(".inputs." + inputName + ".artifact.compatibility")

	return explained(input.Artifact.Compatibility, origin)
}

func (b explanationBuilder) explainArtifacts(result *Explanation) {
	consumers := b.artifactConsumers()
	for _, name := range slices.Sorted(maps.Keys(b.action.OutputArtifacts())) {
		output := OutputExplanation{
			Name: name, ProducerAction: b.action.Name,
			Artifact:  b.explainedOutput(b.action.Name, name),
			Consumers: append([]ArtifactConsumer{}, consumers[name]...),
		}

		result.Outputs = append(result.Outputs, output)
	}
	for _, name := range slices.Sorted(maps.Keys(b.action.Inputs)) {
		input := b.action.Inputs[name]
		targetName, actionName, outputName := input.producer(b.target.Metadata.Name, name)
		target, _ := b.catalog.targetNamed(targetName)
		source := explanationBuilder{catalog: b.catalog, target: target}
		result.Inputs = append(result.Inputs, InputExplanation{
			Name: name, Input: explained(input, b.actionOrigin(".inputs."+name)),
			Compatibility: b.inputCompatibility(name),
			Producer:      source.explainedOutput(actionName, outputName),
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

func (b explanationBuilder) artifactConsumers() map[string][]ArtifactConsumer {
	consumers := map[string][]ArtifactConsumer{}
	if len(b.action.OutputArtifacts()) == 0 {
		return consumers
	}
	for _, target := range b.catalog.Targets {
		for _, actionName := range slices.Sorted(maps.Keys(target.Spec.Actions)) {
			action := target.Spec.Actions[actionName]
			for _, inputName := range slices.Sorted(maps.Keys(action.Inputs)) {
				input := action.Inputs[inputName]
				producerTarget, producerAction, outputName := input.producer(target.Metadata.Name, inputName)
				if producerTarget != b.target.Metadata.Name || producerAction != b.action.Name {
					continue
				}
				consumer := explanationBuilder{
					catalog: b.catalog, target: target, action: EffectiveAction{Name: actionName},
				}
				consumers[outputName] = append(consumers[outputName], ArtifactConsumer{
					Target: target.Metadata.Name, Action: actionName, MountPath: input.MountPath,
					Compatibility: consumer.inputCompatibility(inputName),
				})
			}
		}
	}
	return consumers
}

func (i Input) producer(targetName, inputName string) (string, string, string) {
	if ref := i.TargetOutput; ref != nil {
		return ref.Target, ref.Action, ref.Name
	}
	return targetName, i.Artifact.FromAction, inputName
}
