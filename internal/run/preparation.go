package run

import (
	"regexp"
	"time"
)

type PreparationDiagnostic struct {
	Container  *string   `json:"container,omitempty"`
	Message    string    `json:"message"`
	ObservedAt time.Time `json:"observedAt"`
	Reason     string    `json:"reason"`
}

// Use the same bounded summaries on both sides of the observation API.
// Kubernetes and registry error text can include credentials.
func PreparationMessage(reason string) string {
	switch reason {
	case "FailedScheduling":
		return "Kubernetes could not schedule the Pod. Check node availability, resource requests and Placement constraints."
	case "CreateContainerConfigError":
		return "Kubernetes could not configure the container. Check Secret and ConfigMap references in the Job namespace."
	case "ErrImagePull", "ImagePullBackOff":
		return "Kubernetes could not pull the image. Check the image reference and registry access."
	case "InvalidImageName", "ErrImageNeverPull":
		return "Check the container image reference and pull policy."
	case "CreateContainerError", "RunContainerError", "CrashLoopBackOff":
		return "Kubernetes could not start the container. Check the image, command and volume mounts."
	case "CheckoutFailed":
		return "Repository checkout failed. Check Git access and availability of the requested commit."
	case "HarnessInstallFailed":
		return "Harness installation failed. Check the installer image and workspace permissions."
	default:
		return ""
	}
}

var missingSecretMessage = regexp.MustCompile(
	`^Secret "[a-z0-9.-]{1,253}" in namespace "[a-z0-9-]{1,63}" (was not found|is missing key "[A-Za-z0-9_.-]{1,253}")\.$`,
)

func (d PreparationDiagnostic) valid() bool {
	if d.ObservedAt.IsZero() || d.Message == "" {
		return false
	}
	switch d.Reason {
	case "FailedScheduling":
		return d.Container == nil && d.Message == PreparationMessage(d.Reason)
	case "CheckoutFailed":
		return d.Container != nil && *d.Container == "checkout" && d.Message == PreparationMessage(d.Reason)
	case "HarnessInstallFailed":
		return d.Container != nil && *d.Container == "install-harness" && d.Message == PreparationMessage(d.Reason)
	}
	if d.Container == nil || (*d.Container != "action" && *d.Container != "checkout" && *d.Container != "install-harness") {
		return false
	}
	return d.Message == PreparationMessage(d.Reason) ||
		(d.Reason == "CreateContainerConfigError" && missingSecretMessage.MatchString(d.Message))
}
