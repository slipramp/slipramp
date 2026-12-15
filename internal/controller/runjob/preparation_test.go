package runjob

import (
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/run"
)

func TestObservePreparation(t *testing.T) {
	t.Parallel()

	const unsafe = "https://user:private-token@registry.example.com/?password=private-token"
	waiting := func(name, reason, message string) corev1.ContainerStatus {
		return corev1.ContainerStatus{Name: name, State: corev1.ContainerState{
			Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message},
		}}
	}
	checkoutFailed := corev1.ContainerStatus{Name: checkoutContainerName, State: corev1.ContainerState{
		Terminated: &corev1.ContainerStateTerminated{ExitCode: 128, Message: unsafe},
	}}
	missing := waiting("action", "CreateContainerConfigError", `secret "aws-iam" not found`)
	for _, tt := range []struct {
		name, jobFailure            string
		condition                   *corev1.PodCondition
		init, action                corev1.ContainerStatus
		container, reason, contains string
	}{
		{
			name: "normal startup", init: waiting("checkout", "ContainerCreating", ""),
			action: waiting("action", "PodInitializing", ""),
		},
		{
			name: "unschedulable", condition: &corev1.PodCondition{
				Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: unsafe,
			},
			reason: "FailedScheduling",
		},
		{
			name: "missing Secret", action: missing, container: "action", reason: "CreateContainerConfigError",
			contains: `Secret "aws-iam" in namespace "slipramp-dev-runs" was not found`,
		},
		{
			name:      "missing Secret key",
			action:    waiting("action", "CreateContainerConfigError", "couldn't find key AWS_REGION in Secret slipramp-dev-runs/aws-iam"),
			container: "action", reason: "CreateContainerConfigError", contains: `is missing key "AWS_REGION"`,
		},
		{
			name: "untrusted suffix", action: waiting("action", "CreateContainerConfigError", `secret "aws-iam" not found `+unsafe),
			container: "action", reason: "CreateContainerConfigError", contains: "Check Secret",
		},
		{
			name: "Harness pull", init: waiting("install-harness", "ErrImagePull", unsafe),
			action: waiting("action", "PodInitializing", ""), container: "install-harness", reason: "ErrImagePull",
		},
		{
			name: "Action pull", action: waiting("action", "ImagePullBackOff", unsafe),
			container: "action", reason: "ImagePullBackOff",
		},
		{
			name: "checkout failed", init: checkoutFailed, action: waiting("action", "PodInitializing", ""),
			container: "checkout", reason: "CheckoutFailed",
		},
		{
			name: "terminal checkout failure", jobFailure: "BackoffLimitExceeded", init: checkoutFailed,
			container: "checkout", reason: "CheckoutFailed",
		},
		{
			name: "timeout with Pod", jobFailure: "DeadlineExceeded", action: missing,
			container: "action", reason: "CreateContainerConfigError", contains: "aws-iam",
		},
		{
			name: "action started", init: checkoutFailed, action: corev1.ContainerStatus{
				Name: "action", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assignment := testRunAssignment(t)
			job := testExecutionJob(t, assignment)
			job.Namespace = "slipramp-dev-runs"
			if tt.jobFailure != "" {
				job.Status.Conditions = []batchv1.JobCondition{{
					Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: tt.jobFailure,
				}}
			}
			pod := testExecutionPod(job)
			if tt.condition != nil {
				pod.Status.Conditions = []corev1.PodCondition{*tt.condition}
			}
			pod.Status.InitContainerStatuses = []corev1.ContainerStatus{tt.init}
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{tt.action}
			client := fake.NewClientset(job, pod)
			config := validConfig()
			config.ExecutionNamespaces = []string{job.Namespace}
			jobs := New(config, client.BatchV1(), client.CoreV1())
			got, err := jobs.Observe(t.Context(), handleFromJob(job, assignment.ExecutionID))
			if err != nil {
				t.Fatal(err)
			}
			if tt.jobFailure != "" {
				if !got.Terminal() || got.Reason == nil || *got.Reason != tt.jobFailure {
					t.Fatalf("lost Job failure: %+v", got)
				}
			} else if got.Reason != nil || got.Message != nil || got.Outcome != nil || got.ExitCode != nil {
				t.Fatalf("unexpected terminal details: %+v", got)
			}
			d := got.PreparationDiagnostic
			if tt.reason == "" {
				if d != nil {
					t.Fatalf("unexpected diagnostic: %+v", d)
				}
				return
			}
			if d == nil || d.Reason != tt.reason || d.ObservedAt.IsZero() || !strings.Contains(d.Message, tt.contains) ||
				strings.Contains(d.Message, "private-token") || (d.Container == nil) != (tt.container == "") ||
				(d.Container != nil && *d.Container != tt.container) {
				t.Fatalf("diagnostic = %+v", d)
			}
			if tt.jobFailure == "" && got.Phase != api.RunObservationPhasePreparing {
				t.Fatalf("phase = %s", got.Phase)
			}
			err = run.ValidateObservationTransition(run.ObservationTransitionState{Phase: run.PhaseAssigned}, run.Observation{
				Phase: run.Phase(got.Phase), JobUID: got.JobUID, Outcome: (*run.Outcome)(got.Outcome),
				PreparationDiagnostic: (*run.PreparationDiagnostic)(d),
			})
			if err != nil {
				t.Fatalf("Server rejected Controller diagnostic: %v", err)
			}
		})
	}
}
