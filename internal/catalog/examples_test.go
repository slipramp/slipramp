package catalog_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/placement"
)

func TestInfrastructureOpsExample(t *testing.T) {
	t.Parallel()

	exampleRoot := filepath.Join("..", "..", "examples", "infrastructure-ops")
	portable, err := catalog.Process(os.DirFS(exampleRoot), catalog.Options{})
	if err != nil {
		t.Fatalf("portable catalog.Process() error = %v", err)
	}
	if portable.Level != catalog.ValidationLevelPortable {
		t.Errorf("portable level = %q, want %q", portable.Level, catalog.ValidationLevelPortable)
	}
	if portable.Diagnostics.HasErrors() {
		t.Fatalf("portable catalog.Process() diagnostics = %s", portable.Diagnostics.ErrorSummary())
	}

	placements, err := placement.LoadFile(filepath.Join(exampleRoot, "placements.yaml"))
	if err != nil {
		t.Fatalf("placement.LoadFile() error = %v", err)
	}
	gateSources, err := gate.LoadSourceFile(filepath.Join(exampleRoot, "gate-sources.yaml"))
	if err != nil {
		t.Fatalf("gate.LoadSourceFile() error = %v", err)
	}

	result, err := catalog.Process(os.DirFS(exampleRoot), catalog.Options{
		Placements:  &placements,
		GateSources: &gateSources,
	})
	if err != nil {
		t.Fatalf("deployment catalog.Process() error = %v", err)
	}
	if result.Level != catalog.ValidationLevelDeployment {
		t.Errorf("deployment level = %q, want %q", result.Level, catalog.ValidationLevelDeployment)
	}
	if result.Diagnostics.HasErrors() {
		t.Fatalf("deployment catalog.Process() diagnostics = %s", result.Diagnostics.ErrorSummary())
	}
	loaded := result.Catalog

	var ansible, rustfs *catalog.Target
	for _, target := range loaded.Targets {
		switch target.Metadata.Name {
		case "ansible-baseline":
			ansible = &target
		case "rustfs-buckets":
			rustfs = &target
		}
	}
	if ansible == nil {
		t.Fatal("ansible-baseline target not found")
	}
	if ansible.Spec.Credentials["ssh"] != "ansible-ssh" ||
		ansible.Spec.Credentials["ssh-known-hosts"] != "ssh-known-hosts" {
		t.Errorf("ansible credentials = %#v", ansible.Spec.Credentials)
	}
	direct, found := ansible.EffectiveAction("direct-playbook")
	if !found {
		t.Fatal("ansible direct-playbook action not found")
	}
	wantDirectCommand := []string{"ansible-playbook", "--inventory", "inventory/hosts.yml", "site.yml"}
	if !reflect.DeepEqual(direct.Command, wantDirectCommand) {
		t.Errorf("ansible direct-playbook command = %#v, want %#v", direct.Command, wantDirectCommand)
	}
	if len(direct.Artifacts) != 0 {
		t.Errorf("ansible direct-playbook artifacts = %#v, want none", direct.Artifacts)
	}
	wantCommands := map[string][]string{
		"preview": {"slipramp-ansible", "preview", "site.yml"},
		"canary": {
			"slipramp-ansible",
			"apply",
			"--limit",
			"node01.example.com",
			"site.yml",
		},
		"sync": {"slipramp-ansible", "apply", "site.yml"},
	}
	for name, wantCommand := range wantCommands {
		action, found := ansible.EffectiveAction(name)
		if !found {
			t.Errorf("ansible %s action not found", name)
			continue
		}
		if !reflect.DeepEqual(action.Command, wantCommand) {
			t.Errorf("ansible %s command = %#v, want %#v", name, action.Command, wantCommand)
		}
		report, found := action.Artifacts["report"]
		if !found {
			t.Errorf("ansible %s report artifact not found", name)
			continue
		}
		if report.Path != "/slipramp/artifacts/ansible-playbook.json" ||
			report.MediaType != "application/vnd.slipramp.ansible-playbook+json" || !report.Sensitive {
			t.Errorf("ansible %s report artifact = %#v", name, report)
		}
	}

	if rustfs == nil {
		t.Fatal("rustfs-buckets target not found")
	}
	apply, found := rustfs.EffectiveAction("apply")
	if !found {
		t.Fatal("rustfs apply action not found")
	}
	plan := apply.Inputs["plan"]
	if plan.Artifact.Compatibility != catalog.ArtifactCompatibilityExactCatalogRevision {
		t.Errorf(
			"plan compatibility = %q, want %q",
			plan.Artifact.Compatibility,
			catalog.ArtifactCompatibilityExactCatalogRevision,
		)
	}

	syncAction, found := rustfs.EffectiveAction("sync")
	if !found {
		t.Fatal("rustfs sync action not found")
	}
	for _, action := range []catalog.EffectiveAction{apply, syncAction} {
		if action.Outputs == nil || action.Outputs.Path != "/slipramp/artifacts/outputs.json" {
			t.Errorf("rustfs %s must publish the wrapper's Terraform outputs", action.Name)
		}
	}
	if len(syncAction.Triggers) != 1 || syncAction.Triggers[0].Review != catalog.ReviewRequired {
		t.Errorf("rustfs sync triggers = %#v, want one review-required trigger", syncAction.Triggers)
	}
}
