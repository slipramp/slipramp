// Package run owns immutable action execution records and their creation
// boundary.
package run

import (
	"errors"
	"time"

	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/productidentity"
)

const (
	DefaultRunListLimit            = 50
	MaximumRunListLimit            = 100
	MaximumRunListOffset           = 2_147_483_647
	DefaultMaximumActiveRuns int32 = 4
	MaximumImageIDLength           = 2_048

	PhaseQueued    Phase = "queued"
	PhaseAssigned  Phase = "assigned"
	PhasePreparing Phase = "preparing"
	PhaseRunning   Phase = "running"
	PhaseFinished  Phase = "finished"

	OutcomeSucceeded Outcome = "succeeded"
	OutcomeFailed    Outcome = "failed"
	OutcomeCanceled  Outcome = "canceled"
	OutcomeTimedOut  Outcome = "timed-out"

	SourceTypeManual      SourceType = "manual"
	SourceTypeAPI         SourceType = "api"
	SourceTypeMCP         SourceType = "mcp"
	SourceTypeDependency  SourceType = "dependency"
	SourceTypeGit         SourceType = "git"
	SourceTypePullRequest SourceType = "pull-request"
	SourceTypeSchedule    SourceType = "schedule"
	SourceTypePromotion   SourceType = "promotion"

	RerunModeExact  RerunMode = "exact"
	RerunModeLatest RerunMode = "latest"

	ReviewStateNotRequired ReviewState = "not-required"
	ReviewStatePending     ReviewState = "pending"
	ReviewStateApproved    ReviewState = "approved"
	ReviewStateRejected    ReviewState = "rejected"

	ReviewDecisionApproved ReviewDecision = "approved"
	ReviewDecisionRejected ReviewDecision = "rejected"

	ReasonPlanArtifactMissing     = "PlanArtifactMissing"
	ReasonPlanNoChanges           = "PlanNoChanges"
	ReasonCancelRequested         = "CancelRequested"
	ReasonSupersededByGitChange   = "SupersededByGitChange"
	ReasonSupersededByPullRequest = "SupersededByPullRequest"
	ReasonReviewRejected          = "ReviewRejected"

	SchedulingStateAwaitingReview     SchedulingState = "awaiting-review"
	SchedulingStateAwaitingGates      SchedulingState = "awaiting-gates"
	SchedulingStateTargetBusy         SchedulingState = "target-busy"
	SchedulingStateClusterUnreachable SchedulingState = "cluster-unreachable"
	SchedulingStateClusterCapacity    SchedulingState = "cluster-capacity"
	SchedulingStateEligible           SchedulingState = "eligible"
)

var (
	ErrInvalidRequest      = errors.New("invalid run request")
	ErrInvalidParameters   = errors.New("invalid run parameters")
	ErrInvalidInputs       = errors.New("invalid run artifact inputs")
	ErrArtifactNotFound    = errors.New("run artifact input not found")
	ErrRepositoryNotFound  = errors.New("run repository not found")
	ErrCatalogNotFound     = errors.New("active run catalog not found")
	ErrTargetNotFound      = errors.New("run target not found")
	ErrActionNotFound      = errors.New("run action not found")
	ErrRuntimeNotFound     = errors.New("run runtime not found")
	ErrPlacementNotFound   = errors.New("run placement not found")
	ErrRunNotFound         = errors.New("run not found")
	ErrRunNotFinished      = errors.New("run is not finished")
	ErrLatestRerunInputs   = errors.New("latest rerun does not support explicitly selected artifact inputs")
	ErrRerunInputsMissing  = errors.New("rerun artifact inputs are no longer available")
	ErrRunFinished         = errors.New("run already finished")
	ErrNoRunAssignment     = errors.New("no run assignment available")
	ErrNoRunToCancel       = errors.New("no run to cancel")
	ErrInvalidCancellation = errors.New("invalid run cancellation state")
	ErrObservationConflict = errors.New("run observation conflict")
	ErrReviewConflict      = errors.New("run review decision conflicts with current state")
	ErrIdempotencyConflict = errors.New("run idempotency key conflict")
	ErrDependencyWaiting   = errors.New("delivery has unfinished dependencies")
	ErrGitRunSuperseded    = errors.New("git-triggered run superseded by a newer desired commit")
	ErrScheduleOverlap     = errors.New("previous run from the named schedule is unfinished")
	ErrScheduleNotFound    = errors.New("scheduled trigger not found in active catalog")
)

type Phase string

type Outcome string

type SourceType string

type RerunMode string

type ReviewState string

type ReviewDecision string

type ObservationState string

type SchedulingState string

const (
	ObservationStateCurrent ObservationState = "current"
	ObservationStatePending ObservationState = "pending"
	ObservationStateUnknown ObservationState = "unknown"
)

type Source struct {
	Type        SourceType            `json:"type"`
	Dependency  *DependencyRunSource  `json:"dependency,omitempty"`
	Git         *GitRunSource         `json:"git,omitempty"`
	PullRequest *PullRequestRunSource `json:"pullRequest,omitempty"`
	Schedule    *ScheduleRunSource    `json:"schedule,omitempty"`
	Promotion   *PromotionRunSource   `json:"promotion,omitempty"`
}

type GitRunSource struct {
	TriggerName string    `json:"triggerName"`
	DeliveryID  uuid.UUID `json:"deliveryId"`
}

type DependencyRunSource struct {
	TriggerName   string    `json:"triggerName"`
	DeliveryID    uuid.UUID `json:"deliveryId"`
	ProducerRunID uuid.UUID `json:"producerRunId"`
}

type PullRequestRunSource struct {
	TriggerName string    `json:"triggerName"`
	Number      int       `json:"number"`
	BaseSHA     string    `json:"baseSha"`
	HeadSHA     string    `json:"headSha"`
	DeliveryID  uuid.UUID `json:"deliveryId"`
}

type ScheduleRunSource struct {
	TriggerName string    `json:"triggerName"`
	ScheduledAt time.Time `json:"scheduledAt"`
}

type PromotionRunSource struct {
	PromotionID uuid.UUID `json:"promotionId"`
}

type CreateRequest struct {
	TargetID   uuid.UUID
	ActionName string
	Parameters map[string]any
	Inputs     map[string]uuid.UUID
	// CatalogRevisionID pins internal automated requests to an immutable
	// accepted catalog revision. HTTP-created Runs leave it unset.
	CatalogRevisionID *uuid.UUID
	// PerCommit and ReviewRequired are frozen by Git delivery at admission.
	PerCommit      bool
	ReviewRequired bool
	Source         Source
	IdempotencyKey *string
	Actor          *productidentity.Principal
}

type CancelRequest struct {
	RunID uuid.UUID
	Actor *productidentity.Principal
}

type ReviewDecisionRequest struct {
	RunID    uuid.UUID
	Decision ReviewDecision
	Comment  *string
	Actor    *productidentity.Principal
}

type RerunRequest struct {
	RunID          uuid.UUID
	Mode           RerunMode
	Source         Source
	IdempotencyKey *string
	Actor          *productidentity.Principal
}

type RunListFilter struct {
	RepositoryID    *uuid.UUID
	TargetID        *uuid.UUID
	ActionName      string
	SourceType      SourceType
	TriggerName     string
	CommitSHA       string
	InputArtifactID *uuid.UUID
	ClusterName     string
	PlacementName   string
	Phase           Phase
	Activity        string
	ReviewState     ReviewState
	Limit           int32
	Offset          int32
}

type RunList struct {
	Items []Run
	Total int64
}

type Observation struct {
	ExecutionID           uuid.UUID
	ClusterName           string
	Phase                 Phase
	Outcome               *Outcome
	JobUID                *string
	Images                ExecutionImages
	PreparationDiagnostic *PreparationDiagnostic
	Reason                *string
	Message               *string
	ExitCode              *int32
	ObservedAt            time.Time
}

type ExecutionImages struct {
	Action   *string
	Checkout *string
	Harness  *string
}

func (i ExecutionImages) Present() bool {
	return i.Action != nil || i.Checkout != nil || i.Harness != nil
}

type Run struct {
	ID                       uuid.UUID
	ExecutionID              uuid.UUID
	ExecutionKind            ExecutionKind
	Phase                    Phase
	Outcome                  *Outcome
	TargetID                 uuid.UUID
	RepositoryID             uuid.UUID
	CatalogRevisionID        uuid.UUID
	CommitSHA                string
	TargetRelevanceCommitSHA *string
	TargetName               string
	ActionName               string
	Parameters               map[string]any
	PlacementName            string
	ClusterName              string
	Source                   Source
	IdempotencyKey           *string
	RequestDigest            string
	RerunOfRunID             *uuid.UUID
	RerunMode                *RerunMode
	Snapshot                 Snapshot
	CreatedBy                *productidentity.ActorSnapshot
	CanceledBy               *productidentity.ActorSnapshot
	Review                   Review
	CreatedAt                time.Time
	AssignedAt               *time.Time
	PreparingAt              *time.Time
	StartedAt                *time.Time
	FinishedAt               *time.Time
	LastObservedAt           *time.Time
	CancellationRequestedAt  *time.Time
	JobUID                   *string
	Images                   ExecutionImages
	PreparationDiagnostic    *PreparationDiagnostic
	OutcomeReason            *string
	OutcomeMessage           *string
	ExitCode                 *int32
	Scheduling               *Scheduling
}

type Scheduling struct {
	State              SchedulingState
	BlockingDeliveryID *uuid.UUID
	BlockingRunID      *uuid.UUID
	QueueAge           time.Duration
	EligiblePosition   *int32
	SnapshotAt         time.Time
}

type SchedulingSnapshot struct {
	WaitingForHead      bool
	RunID               uuid.UUID
	GatesReady          bool
	BlockingDeliveryID  *uuid.UUID
	BlockingRunID       *uuid.UUID
	ClusterActiveRuns   int64
	PlacementActiveRuns int64
	EligiblePosition    *int32
}

type SchedulingCapacity struct {
	ClusterMaximumActiveRuns   int32
	PlacementMaximumActiveRuns map[string]int32
}

type Review struct {
	State     ReviewState
	DecidedBy *productidentity.ActorSnapshot
	DecidedAt *time.Time
	Comment   *string
}

type Snapshot struct {
	CatalogCommitSHA string                   `json:"catalogCommitSha,omitempty"`
	Repository       RepositorySnapshot       `json:"repository"`
	Target           catalog.Target           `json:"target"`
	Action           catalog.EffectiveAction  `json:"action"`
	Runtime          catalog.Runtime          `json:"runtime"`
	Placement        PlacementSnapshot        `json:"placement"`
	Inputs           map[string]ArtifactInput `json:"inputs"`
}

type ArtifactInput struct {
	Description              string    `json:"description,omitempty"`
	ArtifactID               uuid.UUID `json:"artifactId"`
	ProducerRunID            uuid.UUID `json:"producerRunId"`
	Name                     string    `json:"name"`
	MediaType                string    `json:"mediaType"`
	SizeBytes                int64     `json:"sizeBytes"`
	SHA256                   string    `json:"sha256"`
	Sensitive                bool      `json:"sensitive"`
	RetentionState           string    `json:"retentionState"`
	TargetID                 uuid.UUID `json:"targetId"`
	RepositoryID             uuid.UUID `json:"repositoryId"`
	CatalogRevisionID        uuid.UUID `json:"catalogRevisionId"`
	CommitSHA                string    `json:"commitSha"`
	TargetRelevanceCommitSHA *string   `json:"targetRelevanceCommitSha,omitempty"`
	TargetName               string    `json:"targetName"`
	ActionName               string    `json:"actionName"`
}

type RepositorySnapshot struct {
	Name                   string  `json:"name"`
	CloneURL               string  `json:"cloneUrl"`
	Branch                 string  `json:"branch"`
	CheckoutCredentialName *string `json:"checkoutCredentialName,omitempty"`
}

type PlacementSnapshot struct {
	Name               string                        `json:"name"`
	ClusterName        string                        `json:"cluster"`
	JobNamespace       string                        `json:"jobNamespace"`
	ServiceAccountName string                        `json:"serviceAccountName,omitempty"`
	Timeout            string                        `json:"timeout,omitempty"`
	Resources          catalog.ResourceRequirements  `json:"resources,omitzero"`
	NodeSelector       map[string]string             `json:"nodeSelector,omitempty"`
	Credentials        map[string]CredentialSnapshot `json:"credentials,omitempty"`
	PodTemplate        *corev1.PodTemplateSpec       `json:"podTemplate,omitempty"`
	ActionVolumes      []corev1.Volume               `json:"actionVolumes,omitempty"`
	ActionVolumeMounts []corev1.VolumeMount          `json:"actionVolumeMounts,omitempty"`
}

type CredentialSnapshot struct {
	SecretName string `json:"secretName"`
}
