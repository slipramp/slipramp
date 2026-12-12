package catalog_test

import (
	"strings"
	"testing"

	"github.com/slipramp/slipramp/internal/catalog"
)

func TestTargetDependencies(t *testing.T) {
	defs := validCatalog()
	network := defs.Targets[0]
	publish := catalog.Action{Intent: "reconcile", Command: []string{"./apply"}, Outputs: &catalog.ActionOutputs{}}
	network.Spec.Actions = map[string]catalog.Action{"apply": publish}
	hosts := network
	hosts.Metadata.Name = "hosts"
	deploy := catalog.Action{
		Intent: "reconcile", Command: []string{"./deploy"},
		Inputs: map[string]catalog.Input{
			"subnets": {TargetOutput: &catalog.TargetOutputReference{Target: "network", Key: "subnet_ids"}},
		},
		Triggers: []catalog.Trigger{{Name: "changed", Dependency: &catalog.DependencyTrigger{Inputs: []string{"subnets"}}}},
	}
	hosts.Spec.Actions = map[string]catalog.Action{"deploy": deploy}
	defs.Targets = []catalog.Target{hosts, network}
	if ds := catalog.ValidatePortable(defs); ds.HasErrors() {
		t.Fatal(ds.ErrorSummary())
	}
	effective, _ := hosts.EffectiveAction("deploy")
	effective.Triggers[0].Dependency.Inputs[0] = "other"
	if deploy.Triggers[0].Dependency.Inputs[0] != "subnets" {
		t.Fatal("effective trigger shared an input slice")
	}
	publish.DependsOn = []catalog.ActionDependency{{Target: "hosts", Action: "deploy"}}
	network.Spec.Actions["apply"] = publish
	ds := catalog.ValidatePortable(defs)
	findDiagnostic(t, ds, "catalog.dependency.cycle")
	if !strings.Contains(ds.ErrorSummary(), "hosts -> network -> hosts") {
		t.Fatal(ds.ErrorSummary())
	}
	publish.DependsOn[0].Action = "invalid"
	findDiagnostic(t, catalog.ValidatePortable(defs), "catalog.dependency.missing")
	publish.DependsOn[0].Target = "network"
	publish.DependsOn[0].Action = "apply"
	findDiagnostic(t, catalog.ValidatePortable(defs), "catalog.dependency.cycle")
	for _, d := range []catalog.DependencyTrigger{
		{}, {Inputs: []string{"unknown"}}, {Targets: []string{"network"}}, {Inputs: []string{"subnets", "subnets"}},
	} {
		deploy.Triggers[0].Dependency = &d
		findDiagnostic(t, catalog.ValidatePortable(defs), "catalog.trigger.dependency-invalid")
	}
}
