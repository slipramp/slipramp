// Package catalog discovers and decodes repository-defined Slipramp resources.
package catalog

import (
	"slices"

	"github.com/slipramp/slipramp/internal/gate"
)

const (
	Directory  = ".slipramp"
	APIVersion = "slipramp.com/v1alpha1"

	RuntimeKind = "Runtime"
	TargetKind  = "Target"
	GateKind    = "Gate"
	HealthKind  = "Health"

	ParameterTypeString  = "string"
	ParameterTypeBoolean = "boolean"
	ParameterTypeNumber  = "number"
	ParameterTypeEnum    = "enum"

	ArtifactCompatibilityExactCatalogRevision = "exact-catalog-revision"
	ReviewRequired                            = "required"
)

type Catalog struct {
	Runtimes []Runtime `json:"runtimes"`
	Targets  []Target  `json:"targets"`
	Gates    []Gate    `json:"gates"`
	Health   []Health  `json:"health,omitempty"`

	locations sourceLocations
}

type Source struct {
	Path     string `json:"path"`
	Document int    `json:"document"`
}

type Metadata struct {
	Name  string `json:"name"            yaml:"name"`
	Title string `json:"title,omitempty" yaml:"title,omitempty"`
}

type Runtime struct {
	APIVersion string      `json:"apiVersion" yaml:"apiVersion"`
	Kind       string      `json:"kind"       yaml:"kind"`
	Metadata   Metadata    `json:"metadata"   yaml:"metadata"`
	Spec       RuntimeSpec `json:"spec"       yaml:"spec"`
	Source     Source      `json:"source"     yaml:"-"`
}

type RuntimeSpec struct {
	Image            string                       `json:"image"                      yaml:"image"`
	WorkingDirectory string                       `json:"workingDirectory,omitempty" yaml:"workingDirectory,omitempty"`
	Environment      map[string]string            `json:"environment,omitempty"      yaml:"environment,omitempty"`
	Credentials      map[string]RuntimeCredential `json:"credentials,omitempty"      yaml:"credentials,omitempty"`
}

type RuntimeCredential struct {
	Inject CredentialInjection `json:"inject" yaml:"inject"`
}

type Gate struct {
	APIVersion string          `json:"apiVersion" yaml:"apiVersion"`
	Kind       string          `json:"kind"       yaml:"kind"`
	Metadata   Metadata        `json:"metadata"   yaml:"metadata"`
	Spec       gate.Definition `json:"spec"       yaml:"spec"`
	Source     Source          `json:"source"     yaml:"-"`
}

type CredentialInjection struct {
	Environment     map[string]CredentialEnvironmentVariable `json:"environment,omitempty"     yaml:"environment,omitempty"`
	EnvironmentFrom bool                                     `json:"environmentFrom,omitempty" yaml:"environmentFrom,omitempty"`
	Files           []CredentialFile                         `json:"files,omitempty"           yaml:"files,omitempty"`
	Directory       *CredentialDirectory                     `json:"directory,omitempty"       yaml:"directory,omitempty"`
}

type CredentialEnvironmentVariable struct {
	Key string `json:"key" yaml:"key"`
}

type CredentialFile struct {
	Key  string `json:"key"            yaml:"key"`
	Path string `json:"path"           yaml:"path"`
	Mode uint32 `json:"mode,omitempty" yaml:"mode,omitempty"`
}

type CredentialDirectory struct {
	Path string `json:"path"           yaml:"path"`
	Mode uint32 `json:"mode,omitempty" yaml:"mode,omitempty"`
}

type Target struct {
	APIVersion string     `json:"apiVersion" yaml:"apiVersion"`
	Kind       string     `json:"kind"       yaml:"kind"`
	Metadata   Metadata   `json:"metadata"   yaml:"metadata"`
	Spec       TargetSpec `json:"spec"       yaml:"spec"`
	Source     Source     `json:"source"     yaml:"-"`
}

type TargetSpec struct {
	Health            string               `json:"health,omitempty" yaml:"health,omitempty"`
	Queue             string               `json:"queue,omitempty" yaml:"queue,omitempty"`
	Path              string               `json:"path,omitempty"              yaml:"path,omitempty"`
	Watch             []string             `json:"watch,omitempty"             yaml:"watch,omitempty"`
	Runtime           string               `json:"runtime,omitempty"           yaml:"runtime,omitempty"`
	Placement         string               `json:"placement,omitempty"         yaml:"placement,omitempty"`
	MaximumActiveRuns *int32               `json:"maximumActiveRuns,omitempty" yaml:"maximumActiveRuns,omitempty"`
	Credentials       map[string]string    `json:"credentials,omitempty"       yaml:"credentials,omitempty"`
	Timeout           string               `json:"timeout,omitempty"           yaml:"timeout,omitempty"`
	Resources         ResourceRequirements `json:"resources,omitzero"          yaml:"resources,omitempty"`
	Actions           map[string]Action    `json:"actions"                     yaml:"actions"`
}

func (s TargetSpec) EffectiveMaximumActiveRuns() int32 {
	if s.MaximumActiveRuns == nil {
		return 1
	}

	return *s.MaximumActiveRuns
}

type ActionIntent string

const (
	ActionIntentPreview   ActionIntent = "preview"
	ActionIntentReconcile ActionIntent = "reconcile"
	ActionIntentOperation ActionIntent = "operation"
)

type Action struct {
	Title            string               `json:"title,omitempty"            yaml:"title,omitempty"`
	Description      string               `json:"description,omitempty"      yaml:"description,omitempty"`
	DocumentationURL string               `json:"documentationUrl,omitempty" yaml:"documentationUrl,omitempty"`
	Intent           ActionIntent         `json:"intent"                     yaml:"intent"`
	Command          []string             `json:"command,omitempty" yaml:"command,omitempty"`
	Phases           *ActionPhases        `json:"phases,omitempty" yaml:"phases,omitempty"`
	Runtime          string               `json:"runtime,omitempty"          yaml:"runtime,omitempty"`
	Placement        string               `json:"placement,omitempty"        yaml:"placement,omitempty"`
	Credentials      map[string]string    `json:"credentials,omitempty"      yaml:"credentials,omitempty"`
	Timeout          string               `json:"timeout,omitempty"          yaml:"timeout,omitempty"`
	Resources        ResourceRequirements `json:"resources,omitzero"         yaml:"resources,omitempty"`
	Parameters       map[string]Parameter `json:"parameters,omitempty"       yaml:"parameters,omitempty"`
	Outputs          *ActionOutputs       `json:"outputs,omitempty"          yaml:"outputs,omitempty"`
	Artifacts        map[string]Artifact  `json:"artifacts,omitempty"        yaml:"artifacts,omitempty"`
	Inputs           map[string]Input     `json:"inputs,omitempty"           yaml:"inputs,omitempty"`
	DependsOn        []ActionDependency   `json:"dependsOn,omitempty" yaml:"dependsOn,omitempty"`
	Triggers         []Trigger            `json:"triggers,omitempty"         yaml:"triggers,omitempty"`
	Gates            []string             `json:"gates,omitempty"            yaml:"gates,omitempty"`
}

// OutputArtifacts returns the authored files available to Artifact references.
func (a Action) OutputArtifacts() map[string]Artifact {
	return outputArtifacts(a.Artifacts, a.Phases)
}

func outputArtifacts(command map[string]Artifact, phases *ActionPhases) map[string]Artifact {
	if phases != nil {
		return phases.Plan.Artifacts
	}
	return command
}

type ActionPhases struct {
	Plan  PlanPhase  `json:"plan" yaml:"plan"`
	Apply ApplyPhase `json:"apply" yaml:"apply"`
}

type PlanPhase struct {
	Command   []string            `json:"command" yaml:"command"`
	Artifacts map[string]Artifact `json:"artifacts,omitempty" yaml:"artifacts,omitempty"`
}

type ApplyPhase struct {
	Command []string              `json:"command" yaml:"command"`
	Review  string                `json:"review,omitempty" yaml:"review,omitempty"`
	Inputs  map[string]ApplyInput `json:"inputs,omitempty" yaml:"inputs,omitempty"`
}

type ApplyInput struct {
	FromPlan  string `json:"fromPlan" yaml:"fromPlan"`
	MountPath string `json:"mountPath,omitempty" yaml:"mountPath,omitempty"`
}

// Trigger declares one named source of automatic action Runs.
type Trigger struct {
	Dependency  *DependencyTrigger  `json:"dependency,omitempty" yaml:"dependency,omitempty"`
	Name        string              `json:"name"                 yaml:"name"`
	Git         *GitTrigger         `json:"git,omitempty"        yaml:"git,omitempty"`
	PullRequest *PullRequestTrigger `json:"pullRequest,omitempty" yaml:"pullRequest,omitempty"`
	Schedule    *ScheduleTrigger    `json:"schedule,omitempty" yaml:"schedule,omitempty"`
	Review      string              `json:"review,omitempty"     yaml:"review,omitempty"`
	Parameters  map[string]any      `json:"parameters,omitempty" yaml:"parameters,omitempty"`
}

const QueueStrictFIFO = "strict-fifo"

type GitDelivery string

const (
	DeliveryLatestWins GitDelivery = ""
	DeliveryPerCommit  GitDelivery = "per-commit"
)

type PullRequestTrigger struct{}

type GitTrigger struct {
	Delivery GitDelivery `json:"delivery,omitempty" yaml:"delivery,omitempty"`
}

func (t Trigger) UsesGitDelivery(delivery GitDelivery) bool {
	return t.Git != nil && t.Git.Delivery == delivery
}

func (s TargetSpec) HasGitDelivery(delivery GitDelivery) bool {
	for _, action := range s.Actions {
		for _, trigger := range action.Triggers {
			if trigger.UsesGitDelivery(delivery) {
				return true
			}
		}
	}
	return false
}

func (c Catalog) HasPerCommitDelivery() bool {
	for _, target := range c.Targets {
		if target.Spec.HasGitDelivery(DeliveryPerCommit) {
			return true
		}
	}
	return false
}

// ScheduleTrigger evaluates a five-field cron expression in UTC.
type ScheduleTrigger struct {
	Cron string `json:"cron" yaml:"cron"`
}

type ResourceRequirements struct {
	Requests map[string]string `json:"requests,omitempty" yaml:"requests,omitempty"`
	Limits   map[string]string `json:"limits,omitempty"   yaml:"limits,omitempty"`
}

type Parameter struct {
	Title       string             `json:"title,omitempty"       yaml:"title,omitempty"`
	Description string             `json:"description,omitempty" yaml:"description,omitempty"`
	Type        string             `json:"type"                  yaml:"type"`
	Required    bool               `json:"required,omitempty"    yaml:"required,omitempty"`
	Values      []string           `json:"values,omitempty"      yaml:"values,omitempty"`
	Environment string             `json:"environment,omitempty" yaml:"environment,omitempty"`
	Argument    *ParameterArgument `json:"argument,omitempty"    yaml:"argument,omitempty"`
}

type ParameterArgument struct {
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
}

type Artifact struct {
	Publish     bool   `json:"publish,omitempty" yaml:"publish,omitempty"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Path        string `json:"path,omitempty"        yaml:"path,omitempty"`
	MediaType   string `json:"mediaType,omitempty"   yaml:"mediaType,omitempty"`
	Sensitive   bool   `json:"sensitive,omitempty"   yaml:"sensitive,omitempty"`
}

type Input struct {
	Artifact     *ArtifactReference     `json:"artifact,omitempty" yaml:"artifact,omitempty"`
	TargetOutput *TargetOutputReference `json:"targetOutput,omitempty" yaml:"targetOutput,omitempty"`
	MountPath    string                 `json:"mountPath,omitempty" yaml:"mountPath,omitempty"`
}

type ArtifactReference struct {
	FromAction    string `json:"fromAction"              yaml:"fromAction"`
	Compatibility string `json:"compatibility,omitempty" yaml:"compatibility,omitempty"`
}

type TargetOutputReference struct {
	Target string `json:"target" yaml:"target"`
	Key    string `json:"key,omitempty" yaml:"key,omitempty"`
	Action string `json:"action,omitempty" yaml:"action,omitempty"`
	Name   string `json:"name,omitempty" yaml:"name,omitempty"`
}

func (i Input) RequiresSelection() bool {
	return i.TargetOutput == nil
}

// Producer resolves the producer identity using the consuming Target and input name.
func (i Input) Producer(targetName, inputName string) TargetOutputReference {
	if ref := i.TargetOutput; ref != nil {
		resolved := *ref
		if resolved.Key == "" && resolved.Name == "" {
			resolved.Name = inputName
		}
		return resolved
	}
	ref := TargetOutputReference{Target: targetName, Name: inputName}
	if i.Artifact != nil {
		ref.Action = i.Artifact.FromAction
	}
	return ref
}

func ManualInputNames(inputs map[string]Input) []string {
	var names []string
	for name, input := range inputs {
		if input.RequiresSelection() {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (c Catalog) targetNamed(name string) (Target, bool) {
	for _, target := range c.Targets {
		if target.Metadata.Name == name {
			return target, true
		}
	}
	return Target{}, false
}
