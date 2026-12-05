package productauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/productidentity"
)

const (
	apiKeyTokenMarker         = "slipramp_key_"
	apiKeyDisplaySecretLength = 12
	apiKeyRotationGracePeriod = 24 * time.Hour
)

type APIKeyCredential struct {
	Key   productidentity.APIKey
	Token string
}

type APIKeyRotation struct {
	TokenPrefix string
	Immediate   bool
	ExpiresAt   *time.Time
}

type accessStore interface {
	CreatePrincipal(context.Context, productidentity.Principal) (productidentity.Principal, error)
	GetPrincipal(context.Context, uuid.UUID) (productidentity.Principal, error)
	ListPrincipals(context.Context) ([]productidentity.Principal, error)
	UpdatePrincipalDisabled(context.Context, uuid.UUID, bool, time.Time) (productidentity.Principal, error)
	CreateAPIKey(context.Context, productidentity.APIKey) (productidentity.APIKey, error)
	GetAPIKey(context.Context, uuid.UUID) (productidentity.APIKey, error)
	AuthenticateAPIKey(
		context.Context,
		productidentity.CredentialDigest,
		time.Time,
	) (productidentity.APIKey, productidentity.Principal, error)
	ListAPIKeys(context.Context, uuid.UUID, bool) ([]productidentity.APIKey, error)
	UpdateAPIKeyScopes(context.Context, uuid.UUID, []productidentity.Scope, time.Time) (productidentity.APIKey, error)
	RotateAPIKey(context.Context, uuid.UUID, string, productidentity.APIKey, time.Time) (productidentity.APIKey, error)
	RetirePreviousAPIKeyToken(context.Context, uuid.UUID, string) error
	RevokeAPIKey(context.Context, uuid.UUID, time.Time) error
	RevokeAPIKeysByPrincipal(context.Context, uuid.UUID, time.Time) error
	DeleteWebSessionsByPrincipal(context.Context, uuid.UUID) error
}

func (s *Service) ListOwnAPIKeys(
	ctx context.Context,
	authentication productidentity.Authentication,
	includeRevoked bool,
) ([]productidentity.APIKey, error) {
	if err := authentication.Validate(); err != nil ||
		!authentication.Authorizes(productidentity.PermissionRead) {
		return nil, ErrForbidden
	}

	return s.listAPIKeys(ctx, authentication.Principal.ID, includeRevoked)
}

func (s *Service) listAPIKeys(
	ctx context.Context,
	principalID uuid.UUID,
	includeRevoked bool,
) ([]productidentity.APIKey, error) {
	if principalID == uuid.Nil {
		return nil, fmt.Errorf("%w: principal ID is required", productidentity.ErrInvalid)
	}

	keys, err := s.store.ListAPIKeys(ctx, principalID, includeRevoked)
	if err != nil {
		return nil, fmt.Errorf("list product API keys: %w", err)
	}

	return keys, nil
}

func (s *Service) GetAPIKey(
	ctx context.Context,
	authentication productidentity.Authentication,
	keyID uuid.UUID,
) (productidentity.APIKey, error) {
	if keyID == uuid.Nil {
		return productidentity.APIKey{}, fmt.Errorf("%w: API key ID is required", productidentity.ErrInvalid)
	}
	if err := authentication.Validate(); err != nil || !authentication.Authorizes(productidentity.PermissionRead) {
		return productidentity.APIKey{}, ErrForbidden
	}

	key, err := s.store.GetAPIKey(ctx, keyID)
	if err != nil {
		return productidentity.APIKey{}, fmt.Errorf("get product API key: %w", err)
	}
	if key.PrincipalID != authentication.Principal.ID && !authentication.Authorizes(productidentity.PermissionAdmin) {
		return productidentity.APIKey{}, ErrForbidden
	}

	return key, nil
}

func (s *Service) CreateUserAPIKey(
	ctx context.Context,
	authentication productidentity.Authentication,
	name string,
	scopes []productidentity.Scope,
	expiresAt *time.Time,
) (APIKeyCredential, error) {
	if err := authentication.Validate(); err != nil ||
		!authentication.Authorizes(productidentity.PermissionRead) ||
		authentication.Method != productidentity.AuthenticationMethodWebSession ||
		authentication.Principal.Kind != productidentity.KindUser {
		return APIKeyCredential{}, ErrForbidden
	}

	return s.createAPIKey(ctx, authentication.Principal.ID, authentication.Principal.ID, name, scopes, expiresAt)
}

func (s *Service) ListPrincipals(ctx context.Context) ([]productidentity.Principal, error) {
	principals, err := s.store.ListPrincipals(ctx)
	if err != nil {
		return nil, fmt.Errorf("list product principals: %w", err)
	}

	return principals, nil
}

func (s *Service) GetPrincipal(
	ctx context.Context,
	principalID uuid.UUID,
) (productidentity.Principal, error) {
	if principalID == uuid.Nil {
		return productidentity.Principal{}, fmt.Errorf("%w: principal ID is required", productidentity.ErrInvalid)
	}

	principal, err := s.store.GetPrincipal(ctx, principalID)
	if err != nil {
		return productidentity.Principal{}, fmt.Errorf("get product principal: %w", err)
	}

	return principal, nil
}

func (s *Service) UpdatePrincipalDisabled(
	ctx context.Context,
	principalID uuid.UUID,
	disabled bool,
) (productidentity.Principal, error) {
	if principalID == uuid.Nil {
		return productidentity.Principal{}, fmt.Errorf("%w: principal ID is required", productidentity.ErrInvalid)
	}

	principal, err := s.store.UpdatePrincipalDisabled(ctx, principalID, disabled, s.now().UTC())
	if err != nil {
		return productidentity.Principal{}, fmt.Errorf("update product principal state: %w", err)
	}

	return principal, nil
}

func (s *Service) CreateServiceAccount(
	ctx context.Context,
	displayName string,
	role productidentity.Role,
) (productidentity.Principal, error) {
	now := s.now().UTC()
	principal := productidentity.Principal{
		ID:          s.newID(),
		Kind:        productidentity.KindServiceAccount,
		DisplayName: displayName,
		Role:        role,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := principal.Validate(); err != nil {
		return productidentity.Principal{}, err
	}

	created, err := s.store.CreatePrincipal(ctx, principal)
	if err != nil {
		return productidentity.Principal{}, fmt.Errorf("create product service account: %w", err)
	}

	return created, nil
}

func (s *Service) ListPrincipalAPIKeys(
	ctx context.Context,
	principalID uuid.UUID,
	includeRevoked bool,
) ([]productidentity.APIKey, error) {
	if _, err := s.GetPrincipal(ctx, principalID); err != nil {
		return nil, err
	}

	return s.listAPIKeys(ctx, principalID, includeRevoked)
}

func (s *Service) CreatePrincipalAPIKey(
	ctx context.Context,
	principalID uuid.UUID,
	createdByPrincipalID uuid.UUID,
	name string,
	scopes []productidentity.Scope,
	expiresAt *time.Time,
) (APIKeyCredential, error) {
	principal, err := s.GetPrincipal(ctx, principalID)
	if err != nil {
		return APIKeyCredential{}, err
	}
	if principal.Kind != productidentity.KindServiceAccount {
		return APIKeyCredential{}, ErrForbidden
	}

	return s.createAPIKey(ctx, principalID, createdByPrincipalID, name, scopes, expiresAt)
}

func (s *Service) RevokePrincipalAPIKeys(ctx context.Context, principalID uuid.UUID) error {
	if _, err := s.GetPrincipal(ctx, principalID); err != nil {
		return err
	}
	if err := s.store.RevokeAPIKeysByPrincipal(ctx, principalID, s.now().UTC()); err != nil {
		return fmt.Errorf("revoke product principal API keys: %w", err)
	}

	return nil
}

func (s *Service) RevokePrincipalSessions(ctx context.Context, principalID uuid.UUID) error {
	if _, err := s.GetPrincipal(ctx, principalID); err != nil {
		return err
	}
	if err := s.store.DeleteWebSessionsByPrincipal(ctx, principalID); err != nil {
		return fmt.Errorf("revoke product principal sessions: %w", err)
	}

	return nil
}

func (s *Service) UpdateAPIKeyScopes(
	ctx context.Context,
	authentication productidentity.Authentication,
	keyID uuid.UUID,
	scopes []productidentity.Scope,
) (productidentity.APIKey, error) {
	key, err := s.editableAPIKey(ctx, authentication, keyID)
	if err != nil {
		return productidentity.APIKey{}, err
	}

	key.Scopes = normalizedAPIKeyScopes(scopes)
	if err := key.Validate(); err != nil {
		return productidentity.APIKey{}, err
	}

	updated, err := s.store.UpdateAPIKeyScopes(ctx, key.ID, key.Scopes, s.now().UTC())
	if err != nil {
		return productidentity.APIKey{}, fmt.Errorf("update product API key scopes: %w", err)
	}

	return updated, nil
}

func (s *Service) editableAPIKey(
	ctx context.Context,
	authentication productidentity.Authentication,
	keyID uuid.UUID,
) (productidentity.APIKey, error) {
	if authentication.Method != productidentity.AuthenticationMethodWebSession {
		return productidentity.APIKey{}, ErrForbidden
	}

	key, err := s.GetAPIKey(ctx, authentication, keyID)
	if err != nil {
		return productidentity.APIKey{}, err
	}
	if key.PrincipalID != authentication.Principal.ID {
		principal, err := s.GetPrincipal(ctx, key.PrincipalID)
		if err != nil {
			return productidentity.APIKey{}, err
		}
		if principal.Kind != productidentity.KindServiceAccount {
			return productidentity.APIKey{}, ErrForbidden
		}
	}

	if key.RevokedAt != nil {
		return productidentity.APIKey{}, productidentity.ErrCredentialNotFound
	}

	return key, nil
}

func (s *Service) RotateAPIKey(
	ctx context.Context,
	authentication productidentity.Authentication,
	keyID uuid.UUID,
	rotation APIKeyRotation,
) (APIKeyCredential, error) {
	key, err := s.editableAPIKey(ctx, authentication, keyID)
	if err != nil {
		return APIKeyCredential{}, err
	}
	if err := checkAPIKeyTokenPrefix(key, rotation.TokenPrefix); err != nil {
		return APIKeyCredential{}, err
	}

	now := s.now().UTC()
	if rotation.ExpiresAt != nil {
		if !rotation.ExpiresAt.After(now) || !rotation.ExpiresAt.After(key.CreatedAt) {
			return APIKeyCredential{}, fmt.Errorf("%w: the new expiry must be in the future", productidentity.ErrInvalid)
		}
	} else if key.ExpiresAt != nil && !key.ExpiresAt.After(now) {
		return APIKeyCredential{}, fmt.Errorf("%w: an expired key requires a new expiry", productidentity.ErrInvalid)
	}

	var previousTokenValidUntil *time.Time
	if !rotation.Immediate {
		if key.PreviousTokenValidUntil != nil && key.PreviousTokenValidUntil.After(now) {
			return APIKeyCredential{}, fmt.Errorf("%w: a planned rotation is already in progress", productidentity.ErrCredentialChanged)
		}
		deadline := now.Add(apiKeyRotationGracePeriod)
		previousTokenValidUntil = &deadline
	}

	for range maximumCreateTries {
		token, prefix, digest, err := s.newAPIKeyToken()
		if err != nil {
			return APIKeyCredential{}, err
		}
		if prefix == key.TokenPrefix {
			continue
		}

		replacement := productidentity.APIKey{
			TokenPrefix:             prefix,
			TokenDigest:             digest,
			ExpiresAt:               cloneTime(rotation.ExpiresAt),
			PreviousTokenValidUntil: previousTokenValidUntil,
		}
		rotated, err := s.store.RotateAPIKey(ctx, key.ID, key.TokenPrefix, replacement, now)
		if errors.Is(err, productidentity.ErrCredentialConflict) {
			continue
		}
		if err != nil {
			return APIKeyCredential{}, fmt.Errorf("rotate product API key: %w", err)
		}

		return APIKeyCredential{Key: rotated, Token: token}, nil
	}

	return APIKeyCredential{}, productidentity.ErrCredentialConflict
}

func (s *Service) RetirePreviousAPIKeyToken(
	ctx context.Context,
	authentication productidentity.Authentication,
	keyID uuid.UUID,
	tokenPrefix string,
) error {
	key, err := s.editableAPIKey(ctx, authentication, keyID)
	if err != nil {
		return err
	}
	if err := checkAPIKeyTokenPrefix(key, tokenPrefix); err != nil {
		return err
	}

	return s.store.RetirePreviousAPIKeyToken(ctx, key.ID, tokenPrefix)
}

func checkAPIKeyTokenPrefix(key productidentity.APIKey, tokenPrefix string) error {
	if tokenPrefix == "" {
		return fmt.Errorf("%w: current token prefix is required", productidentity.ErrInvalid)
	}
	if key.TokenPrefix != tokenPrefix {
		return productidentity.ErrCredentialChanged
	}

	return nil
}

func (s *Service) RevokeAPIKey(
	ctx context.Context,
	authentication productidentity.Authentication,
	keyID uuid.UUID,
) error {
	if keyID == uuid.Nil {
		return fmt.Errorf("%w: API key ID is required", productidentity.ErrInvalid)
	}
	if err := authentication.Validate(); err != nil ||
		!authentication.Authorizes(productidentity.PermissionAPIKeyRevoke) {
		return ErrForbidden
	}

	key, err := s.store.GetAPIKey(ctx, keyID)
	if err != nil {
		return fmt.Errorf("get product API key: %w", err)
	}
	if key.PrincipalID != authentication.Principal.ID &&
		!authentication.Authorizes(productidentity.PermissionAdmin) {
		return ErrForbidden
	}

	if err := s.store.RevokeAPIKey(ctx, keyID, s.now().UTC()); err != nil {
		return fmt.Errorf("revoke product API key: %w", err)
	}

	return nil
}

func (s *Service) createAPIKey(
	ctx context.Context,
	principalID uuid.UUID,
	createdByPrincipalID uuid.UUID,
	name string,
	scopes []productidentity.Scope,
	expiresAt *time.Time,
) (APIKeyCredential, error) {
	for range maximumCreateTries {
		token, prefix, digest, err := s.newAPIKeyToken()
		if err != nil {
			return APIKeyCredential{}, err
		}

		now := s.now().UTC()
		record := productidentity.APIKey{
			ID:                   s.newID(),
			PrincipalID:          principalID,
			CreatedByPrincipalID: createdByPrincipalID,
			Name:                 name,
			TokenPrefix:          prefix,
			TokenDigest:          digest,
			Scopes:               normalizedAPIKeyScopes(scopes),
			CreatedAt:            now,
			ExpiresAt:            cloneTime(expiresAt),
		}
		if err := record.Validate(); err != nil {
			return APIKeyCredential{}, err
		}

		created, err := s.store.CreateAPIKey(ctx, record)
		if errors.Is(err, productidentity.ErrCredentialConflict) {
			continue
		}
		if err != nil {
			return APIKeyCredential{}, fmt.Errorf("create product API key: %w", err)
		}

		return APIKeyCredential{Key: created, Token: token}, nil
	}

	return APIKeyCredential{}, productidentity.ErrCredentialConflict
}

func (s *Service) newAPIKeyToken() (string, string, productidentity.CredentialDigest, error) {
	secret, err := s.randomSecret()
	if err != nil {
		return "", "", productidentity.CredentialDigest{}, fmt.Errorf("generate product API key: %w", err)
	}
	token := apiKeyTokenMarker + secret
	digest, err := apiKeyDigest(token)
	if err != nil {
		return "", "", productidentity.CredentialDigest{}, fmt.Errorf("digest product API key: %w", err)
	}

	return token, token[:len(apiKeyTokenMarker)+apiKeyDisplaySecretLength], digest, nil
}

func (s *Service) AuthenticateAPIKey(ctx context.Context, token string) (productidentity.Authentication, error) {
	digest, err := apiKeyDigest(token)
	if err != nil {
		return productidentity.Authentication{}, productidentity.ErrUnauthenticated
	}

	key, principal, err := s.store.AuthenticateAPIKey(ctx, digest, s.now().UTC())
	if errors.Is(err, productidentity.ErrCredentialNotFound) {
		return productidentity.Authentication{}, productidentity.ErrUnauthenticated
	}
	if err != nil {
		return productidentity.Authentication{}, fmt.Errorf("authenticate product API key: %w", err)
	}

	authentication := productidentity.Authentication{
		Principal:       principal,
		Method:          productidentity.AuthenticationMethodAPIKey,
		CredentialID:    key.ID,
		CredentialLabel: key.Name,
		Scopes:          slices.Clone(key.Scopes),
	}
	if err := authentication.Validate(); err != nil {
		return productidentity.Authentication{}, fmt.Errorf("validate product API key authentication: %w", err)
	}

	return authentication, nil
}

func apiKeyDigest(token string) (productidentity.CredentialDigest, error) {
	secret, found := strings.CutPrefix(token, apiKeyTokenMarker)
	if !found {
		return productidentity.CredentialDigest{}, errors.New("invalid API key prefix")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(decoded) != randomSecretBytes {
		return productidentity.CredentialDigest{}, errors.New("invalid API key secret")
	}

	return productidentity.CredentialDigest(sha256.Sum256([]byte(token))), nil
}

func normalizedAPIKeyScopes(scopes []productidentity.Scope) []productidentity.Scope {
	result := slices.Clone(scopes)
	slices.Sort(result)

	return result
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}

	cloned := value.UTC()

	return &cloned
}
