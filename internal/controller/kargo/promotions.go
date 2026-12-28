package kargo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/slipramp/slipramp/internal/api"
)

const promotionIDAnnotation = "slipramp.com/promotion-id"

var errPromotionIdentityConflict = errors.New("conflicting Kargo Promotion identity")

var kargoPromotionResource = schema.GroupVersionResource{
	Group:    "kargo.akuity.io",
	Version:  "v1alpha1",
	Resource: "promotions",
}

type permanentKargoPromotionError struct {
	err error
}

func (e *permanentKargoPromotionError) Error() string { return e.err.Error() }
func (e *permanentKargoPromotionError) Unwrap() error { return e.err }

func permanentKargoPromotionFailure(format string, values ...any) error {
	return &permanentKargoPromotionError{err: fmt.Errorf(format, values...)}
}

func IsPermanentPromotionError(err error) bool {
	var permanent *permanentKargoPromotionError
	return errors.As(err, &permanent)
}

type PromotionMaterialization struct {
	Name    string
	UID     string
	Created bool
}

type PromotionObservation struct {
	CancellationConflict     *string
	CancellationAcknowledged bool
	Name                     string
	UID                      string
	Phase                    *api.KargoPromotionReconciliationReportPhase
	Diagnostic               *string
}

type PromotionManager struct {
	stages            dynamic.NamespaceableResourceInterface
	promotions        dynamic.NamespaceableResourceInterface
	allowedNamespaces map[string][]string
}

func NewPromotionManager(
	config Config,
	client dynamic.Interface,
) *PromotionManager {
	allowed := make(map[string][]string, len(config.Integrations))
	for _, integration := range config.Integrations {
		allowed[integration.Name] = slices.Clone(integration.StageNamespaces)
	}

	return &PromotionManager{
		stages:            client.Resource(kargoStageResource),
		promotions:        client.Resource(kargoPromotionResource),
		allowedNamespaces: allowed,
	}
}

func (c *PromotionManager) Ensure(
	ctx context.Context,
	command api.KargoPromotionCreationCommand,
) (PromotionMaterialization, error) {
	integration := string(command.Integration)
	namespace := string(command.Project)
	if !slices.Contains(c.allowedNamespaces[integration], namespace) {
		return PromotionMaterialization{}, permanentKargoPromotionFailure(
			"Kargo integration %q does not observe project namespace %q",
			integration,
			namespace,
		)
	}

	stage, err := c.stages.Namespace(namespace).Get(ctx, command.Stage, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return PromotionMaterialization{}, permanentKargoPromotionFailure(
				"target Kargo Stage %s/%s no longer exists",
				namespace,
				command.Stage,
			)
		}
		return PromotionMaterialization{}, classifyKargoPromotionAPIError("get target Kargo Stage", err)
	}
	if string(stage.GetUID()) != command.StageUID {
		return PromotionMaterialization{}, permanentKargoPromotionFailure(
			"target Kargo Stage %s/%s UID changed from %q to %q",
			namespace,
			command.Stage,
			command.StageUID,
			stage.GetUID(),
		)
	}

	existing, err := c.findKargoPromotion(ctx, namespace, command)
	if err != nil {
		return PromotionMaterialization{}, err
	}
	if existing != nil {
		return kargoPromotionIdentity(existing, false)
	}

	desired := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kargo.akuity.io/v1alpha1",
		"kind":       "Promotion",
		"metadata": map[string]any{
			"name":      command.ExternalName,
			"namespace": namespace,
			"annotations": map[string]any{
				promotionIDAnnotation: command.ID.String(),
			},
		},
		"spec": map[string]any{
			"stage":   command.Stage,
			"freight": command.Freight,
		},
	}}
	created, err := c.promotions.Namespace(namespace).Create(ctx, desired, metav1.CreateOptions{})
	if err == nil {
		if err := validateExistingKargoPromotion(created, command); err != nil {
			return PromotionMaterialization{}, err
		}
		return kargoPromotionIdentity(created, true)
	}
	if !apierrors.IsAlreadyExists(err) {
		return PromotionMaterialization{}, classifyKargoPromotionAPIError("create Kargo Promotion", err)
	}

	existing, err = c.promotions.Namespace(namespace).Get(ctx, command.ExternalName, metav1.GetOptions{})
	if err != nil {
		return PromotionMaterialization{}, classifyKargoPromotionAPIError("get existing Kargo Promotion", err)
	}
	if err := validateExistingKargoPromotion(existing, command); err != nil {
		return PromotionMaterialization{}, err
	}

	return kargoPromotionIdentity(existing, false)
}

func (c *PromotionManager) Reconcile(
	ctx context.Context,
	command api.KargoPromotionReconciliationCommand,
) (*PromotionObservation, error) {
	return c.observe(ctx, command, false)
}

func (c *PromotionManager) Cancel(ctx context.Context, command api.KargoPromotionReconciliationCommand) (*PromotionObservation, error) {
	return c.observe(ctx, command, true)
}

func (c *PromotionManager) observe(ctx context.Context, command api.KargoPromotionReconciliationCommand, cancelRequested bool) (*PromotionObservation, error) {
	integration := string(command.Integration)
	namespace := string(command.Project)
	if !slices.Contains(c.allowedNamespaces[integration], namespace) {
		return nil, fmt.Errorf(
			"kargo integration %q does not observe project namespace %q",
			integration,
			namespace,
		)
	}

	if recovery := command.Recovery; recovery != nil {
		if !cancelRequested || command.Source != api.Slipramp || command.KargoUID != nil || recovery.ID != command.ID ||
			recovery.Project != command.Project || recovery.Integration != command.Integration || recovery.Stage != command.Stage {
			return nil, errors.New("invalid Promotion cancellation recovery identity")
		}
		object, err := c.findKargoPromotion(ctx, namespace, *recovery)
		if errors.Is(err, errPromotionIdentityConflict) {
			return &PromotionObservation{
				Name:                 command.KargoName,
				CancellationConflict: new(BoundedPromotionDiagnostic(err.Error())),
			}, nil
		}
		if err != nil || object == nil {
			return nil, err
		}
		identity, err := kargoPromotionIdentity(object, false)
		if err != nil {
			return nil, err
		}
		return &PromotionObservation{Name: identity.Name, UID: identity.UID}, nil
	}
	object, err := c.promotions.Namespace(namespace).Get(ctx, command.KargoName, metav1.GetOptions{})
	if err != nil {
		return nil, classifyKargoPromotionAPIError("get Kargo Promotion for reconciliation", err)
	}
	if conflict := promotionIdentityConflict(object, command); conflict != "" {
		if !cancelRequested {
			return nil, errors.New(conflict)
		}
		// Never bind an unverified UID, accept its outcome, or patch the object.
		return &PromotionObservation{Name: command.KargoName, CancellationConflict: &conflict}, nil
	}
	uid := string(object.GetUID())
	if uid == "" {
		return nil, fmt.Errorf("kargo Promotion %s/%s has no Kubernetes UID", namespace, command.KargoName)
	}

	observation := &PromotionObservation{Name: command.KargoName, UID: uid}
	phase, foundPhase, err := unstructured.NestedString(object.Object, "status", "phase")
	if err != nil {
		return nil, fmt.Errorf("read Kargo Promotion %s/%s phase: %w", namespace, command.KargoName, err)
	}
	if !foundPhase || !terminalKargoPromotionPhase(phase) {
		// Bind a Kargo-originated object's UID on the Server before mutating it.
		if cancelRequested && command.KargoUID != nil {
			if err := c.requestAbort(ctx, object, command.ID.String()); err != nil {
				return nil, err
			}
		}
		return observation, nil
	}
	terminalPhase := api.KargoPromotionReconciliationReportPhase(phase)
	observation.Phase = &terminalPhase
	observation.CancellationAcknowledged = terminalPhase == api.KargoPromotionReconciliationReportPhaseAborted &&
		object.GetAnnotations()[cancellationAnnotation] == command.ID.String()
	message, _, err := unstructured.NestedString(object.Object, "status", "message")
	if err != nil {
		return nil, fmt.Errorf("read Kargo Promotion %s/%s message: %w", namespace, command.KargoName, err)
	}
	if strings.TrimSpace(message) != "" {
		diagnostic := BoundedPromotionDiagnostic(message)
		if diagnostic != "" {
			observation.Diagnostic = &diagnostic
		}
	}

	return observation, nil
}

func promotionIdentityConflict(
	object *unstructured.Unstructured,
	command api.KargoPromotionReconciliationCommand,
) string {
	namespace := string(command.Project)
	name := namespace + "/" + command.KargoName
	if object.GetName() != command.KargoName || (object.GetNamespace() != "" && object.GetNamespace() != namespace) {
		return fmt.Sprintf("Kargo returned a different Promotion for %s.", name)
	}
	stage, found, err := unstructured.NestedString(object.Object, "spec", "stage")
	if err != nil || !found || stage != command.Stage {
		return fmt.Sprintf("Kargo Promotion %s does not match Stage %s.", name, command.Stage)
	}
	annotation := object.GetAnnotations()[promotionIDAnnotation]
	if annotation == "" && command.Source == api.Slipramp {
		return fmt.Sprintf("Kargo Promotion %s is missing the %s annotation.", name, promotionIDAnnotation)
	}
	if annotation != "" && annotation != command.ID.String() {
		// Only expose a parsed ID. An arbitrary annotation can contain sensitive data.
		if owner, err := uuid.Parse(annotation); err == nil && owner.String() == annotation {
			return fmt.Sprintf("Kargo Promotion %s has %s set to %s instead of %s.",
				name, promotionIDAnnotation, owner, command.ID)
		}
		return fmt.Sprintf("Kargo Promotion %s has an invalid %s annotation.", name, promotionIDAnnotation)
	}
	if command.KargoUID != nil && object.GetUID() != "" && string(object.GetUID()) != *command.KargoUID {
		return fmt.Sprintf("Kargo Promotion %s has a different Kubernetes UID than the one recorded by Slipramp.", name)
	}
	return ""
}

func terminalKargoPromotionPhase(phase string) bool {
	switch api.KargoPromotionReconciliationReportPhase(phase) {
	case api.KargoPromotionReconciliationReportPhaseFailed,
		api.KargoPromotionReconciliationReportPhaseErrored,
		api.KargoPromotionReconciliationReportPhaseAborted,
		api.KargoPromotionReconciliationReportPhaseSucceeded:
		return true
	default:
		return false
	}
}

func (c *PromotionManager) findKargoPromotion(
	ctx context.Context,
	namespace string,
	command api.KargoPromotionCreationCommand,
) (*unstructured.Unstructured, error) {
	items, err := c.promotions.Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, classifyKargoPromotionAPIError("list Kargo Promotions", err)
	}

	var found *unstructured.Unstructured
	for index := range items.Items {
		candidate := &items.Items[index]
		if candidate.GetAnnotations()[promotionIDAnnotation] != command.ID.String() {
			continue
		}
		if found != nil {
			return nil, permanentKargoPromotionFailure(
				"%w. Multiple Promotions in %s claim Slipramp Promotion %s.",
				errPromotionIdentityConflict, namespace, command.ID,
			)
		}
		found = candidate
	}
	if found == nil {
		return nil, nil
	}
	if err := validateExistingKargoPromotion(found, command); err != nil {
		return nil, err
	}

	return found, nil
}

func kargoPromotionIdentity(
	object *unstructured.Unstructured,
	created bool,
) (PromotionMaterialization, error) {
	name := object.GetName()
	uid := string(object.GetUID())
	if name == "" || uid == "" {
		return PromotionMaterialization{}, errors.New("kargo promotion has no admitted name or Kubernetes UID")
	}

	return PromotionMaterialization{Name: name, UID: uid, Created: created}, nil
}

func validateExistingKargoPromotion(
	existing *unstructured.Unstructured,
	command api.KargoPromotionCreationCommand,
) error {
	annotation := existing.GetAnnotations()[promotionIDAnnotation]
	stage, stageFound, stageErr := unstructured.NestedString(existing.Object, "spec", "stage")
	freight, freightFound, freightErr := unstructured.NestedString(existing.Object, "spec", "freight")
	if stageErr != nil || freightErr != nil || !stageFound || !freightFound ||
		annotation != command.ID.String() || stage != command.Stage || freight != command.Freight {
		return permanentKargoPromotionFailure(
			"%w. Check the annotation, Stage and Freight of %s/%s against Slipramp Promotion %s.",
			errPromotionIdentityConflict,
			existing.GetNamespace(),
			existing.GetName(),
			command.ID,
		)
	}

	return nil
}

func classifyKargoPromotionAPIError(operation string, err error) error {
	wrapped := fmt.Errorf("%s: %w", operation, err)
	if apierrors.IsBadRequest(err) || apierrors.IsForbidden(err) || apierrors.IsInvalid(err) ||
		apierrors.IsUnauthorized(err) || apierrors.IsMethodNotSupported(err) {
		return &permanentKargoPromotionError{err: wrapped}
	}

	return wrapped
}

func BoundedPromotionDiagnostic(value string) string {
	const maximumRunes = 4096
	value = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}

		return character
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) <= maximumRunes {
		return value
	}

	return string(runes[:maximumRunes])
}
