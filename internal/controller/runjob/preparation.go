package runjob

import (
	"fmt"
	"regexp"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/run"
)

// Only inspect the current Pod. A replaced Pod can still have failed init statuses.
func preparationDiagnostic(pods []corev1.Pod) *api.PreparationDiagnostic {
	if len(pods) == 0 {
		return nil
	}
	pod := &pods[0]
	for i := range pods {
		if pod.CreationTimestamp.Before(&pods[i].CreationTimestamp) {
			pod = &pods[i]
		}
	}

	for _, condition := range pod.Status.Conditions {
		if condition.Type != corev1.PodScheduled || condition.Status != corev1.ConditionFalse {
			continue
		}
		switch condition.Reason {
		case corev1.PodReasonUnschedulable, corev1.PodReasonSchedulerError, "FailedScheduling":
			return &api.PreparationDiagnostic{
				Reason:     "FailedScheduling",
				Message:    run.PreparationMessage("FailedScheduling"),
				ObservedAt: time.Now().UTC(),
			}
		}
	}

	for _, status := range pod.Status.InitContainerStatuses {
		if status.Name != harnessContainerName && status.Name != checkoutContainerName {
			continue
		}
		if diagnostic := containerDiagnostic(pod.Namespace, status); diagnostic != nil {
			return diagnostic
		}
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == actionContainerName {
			return containerDiagnostic(pod.Namespace, status)
		}
	}
	return nil
}

func containerDiagnostic(namespace string, status corev1.ContainerStatus) *api.PreparationDiagnostic {
	var reason string
	switch {
	case status.State.Waiting != nil:
		reason = status.State.Waiting.Reason
	case status.State.Terminated != nil && status.State.Terminated.ExitCode != 0:
		if status.Name == checkoutContainerName {
			reason = "CheckoutFailed"
		} else {
			reason = "HarnessInstallFailed"
		}
	default:
		return nil
	}

	message := run.PreparationMessage(reason)
	if message == "" {
		// PodInitializing and ContainerCreating are normal startup progress.
		return nil
	}
	if reason == "CreateContainerConfigError" {
		message = configurationMessage(namespace, status.State.Waiting.Message)
	}
	return &api.PreparationDiagnostic{
		Container: &status.Name, Reason: reason, Message: message, ObservedAt: time.Now().UTC(),
	}
}

// Extract only identifiers from known kubelet errors. Never forward arbitrary
// waiting messages, termination logs, image URLs or environment values.
var (
	missingSecret = regexp.MustCompile(`^(?:Error: )?secret "([a-z0-9.-]{1,253})" not found$`)
	missingKey    = regexp.MustCompile(
		`^(?:Error: )?couldn't find key ([A-Za-z0-9_.-]{1,253}) in Secret ([a-z0-9-]{1,63})/([a-z0-9.-]{1,253})$`,
	)
)

func configurationMessage(namespace, message string) string {
	if match := missingSecret.FindStringSubmatch(message); match != nil {
		return fmt.Sprintf("Secret %q in namespace %q was not found.", match[1], namespace)
	}
	if match := missingKey.FindStringSubmatch(message); match != nil && match[2] == namespace {
		return fmt.Sprintf("Secret %q in namespace %q is missing key %q.", match[3], namespace, match[1])
	}
	return run.PreparationMessage("CreateContainerConfigError")
}
