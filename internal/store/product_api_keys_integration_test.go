package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/productidentity"
)

func TestAPIKeyRotationIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	now := time.Now().UTC().Truncate(time.Microsecond)
	principal, err := database.CreatePrincipal(ctx, productidentity.Principal{
		ID: uuid.New(), Kind: productidentity.KindServiceAccount, Role: productidentity.RoleOperator,
		DisplayName: "Deployment automation", CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	oldExpiry := now.Add(time.Hour)
	key, err := database.CreateAPIKey(ctx, productidentity.APIKey{
		ID: uuid.New(), PrincipalID: principal.ID, CreatedByPrincipalID: principal.ID,
		Name: "deployment key", CreatedAt: now, ExpiresAt: &oldExpiry,
		Scopes:      []productidentity.Scope{productidentity.ScopeRead},
		TokenPrefix: "original", TokenDigest: productidentity.CredentialDigest{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.AuthenticateAPIKey(ctx, key.TokenDigest, now); err != nil {
		t.Fatal(err)
	}

	rotationTime := now.Add(time.Minute)
	graceUntil := rotationTime.Add(24 * time.Hour)
	newExpiry := rotationTime.Add(48 * time.Hour)
	secondToken := productidentity.APIKey{
		TokenPrefix: "second", TokenDigest: productidentity.CredentialDigest{2},
		ExpiresAt: &newExpiry, PreviousTokenValidUntil: &graceUntil,
	}
	rotated, err := database.RotateAPIKey(ctx, key.ID, key.TokenPrefix, secondToken, rotationTime)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.ID != key.ID || rotated.Name != key.Name || rotated.PrincipalID != key.PrincipalID ||
		!slices.Equal(rotated.Scopes, key.Scopes) || rotated.LastUsedAt != nil ||
		rotated.ExpiresAt == nil || !rotated.ExpiresAt.Equal(newExpiry) ||
		rotated.PreviousTokenPrefix == nil || *rotated.PreviousTokenPrefix != key.TokenPrefix ||
		rotated.PreviousTokenLastUsedAt == nil || !rotated.PreviousTokenLastUsedAt.Equal(now) ||
		rotated.PreviousTokenValidUntil == nil || !rotated.PreviousTokenValidUntil.Equal(oldExpiry) {
		t.Fatalf("unexpected rotated key: %#v", rotated)
	}
	if _, err := database.RotateAPIKey(ctx, key.ID, key.TokenPrefix, secondToken, rotationTime); !errors.Is(err, productidentity.ErrCredentialChanged) {
		t.Fatalf("concurrent rotation with stale prefix: %v", err)
	}

	scopes := []productidentity.Scope{productidentity.ScopeRunsWrite}
	if _, err := database.UpdateAPIKeyScopes(ctx, key.ID, scopes, rotationTime); err != nil {
		t.Fatal(err)
	}
	oldResult, _, err := database.AuthenticateAPIKey(ctx, key.TokenDigest, rotationTime)
	if err != nil || oldResult.ID != key.ID || oldResult.LastUsedAt != nil ||
		oldResult.PreviousTokenLastUsedAt == nil || !oldResult.PreviousTokenLastUsedAt.Equal(rotationTime) ||
		!slices.Equal(oldResult.Scopes, scopes) {
		t.Fatalf("previous token authenticated as %#v, error %v", oldResult, err)
	}
	newUsedAt := rotationTime.Add(time.Minute)
	newResult, _, err := database.AuthenticateAPIKey(ctx, rotated.TokenDigest, newUsedAt)
	if err != nil || newResult.ID != key.ID || newResult.LastUsedAt == nil || !newResult.LastUsedAt.Equal(newUsedAt) ||
		newResult.PreviousTokenLastUsedAt == nil || !newResult.PreviousTokenLastUsedAt.Equal(rotationTime) ||
		!slices.Equal(newResult.Scopes, scopes) {
		t.Fatalf("replacement token authenticated as %#v, error %v", newResult, err)
	}
	if _, _, err := database.AuthenticateAPIKey(ctx, key.TokenDigest, oldExpiry); !errors.Is(err, productidentity.ErrCredentialNotFound) {
		t.Fatalf("previous token at original expiry: %v", err)
	}
	if err := database.RetirePreviousAPIKeyToken(ctx, key.ID, key.TokenPrefix); !errors.Is(err, productidentity.ErrCredentialChanged) {
		t.Fatalf("retirement with stale prefix: %v", err)
	}
	for range 2 {
		if err := database.RetirePreviousAPIKeyToken(ctx, key.ID, rotated.TokenPrefix); err != nil {
			t.Fatal(err)
		}
	}
	retired, err := database.GetAPIKey(ctx, key.ID)
	if err != nil || retired.PreviousTokenPrefix != nil || retired.PreviousTokenLastUsedAt != nil ||
		retired.PreviousTokenValidUntil != nil {
		t.Fatalf("key after retirement: %#v, error %v", retired, err)
	}
	if _, _, err := database.AuthenticateAPIKey(ctx, key.TokenDigest, rotationTime); !errors.Is(err, productidentity.ErrCredentialNotFound) {
		t.Fatalf("previous token after retirement: %v", err)
	}

	thirdToken := productidentity.APIKey{
		TokenPrefix: "third", TokenDigest: productidentity.CredentialDigest{3}, PreviousTokenValidUntil: &graceUntil,
	}
	third, err := database.RotateAPIKey(ctx, key.ID, rotated.TokenPrefix, thirdToken, rotationTime)
	if err != nil || third.PreviousTokenValidUntil == nil || !third.PreviousTokenValidUntil.Equal(graceUntil) {
		t.Fatalf("second planned rotation key=%#v, error=%v", third, err)
	}
	fourthToken := productidentity.APIKey{TokenPrefix: "fourth", TokenDigest: productidentity.CredentialDigest{4}}
	fourth, err := database.RotateAPIKey(ctx, key.ID, third.TokenPrefix, fourthToken, rotationTime)
	if err != nil || fourth.PreviousTokenValidUntil != nil {
		t.Fatalf("immediate rotation key=%#v, error=%v", fourth, err)
	}
	for _, token := range []productidentity.APIKey{rotated, third} {
		if _, _, err := database.AuthenticateAPIKey(ctx, token.TokenDigest, rotationTime); !errors.Is(err, productidentity.ErrCredentialNotFound) {
			t.Fatalf("token %q after immediate rotation: %v", token.TokenPrefix, err)
		}
	}
	if _, _, err := database.AuthenticateAPIKey(ctx, fourth.TokenDigest, rotationTime); err != nil {
		t.Fatalf("replacement after immediate rotation: %v", err)
	}

	fifthToken := productidentity.APIKey{
		TokenPrefix: "fifth", TokenDigest: productidentity.CredentialDigest{5}, PreviousTokenValidUntil: &graceUntil,
	}
	if _, err := database.RotateAPIKey(ctx, key.ID, fourth.TokenPrefix, fifthToken, rotationTime); err != nil {
		t.Fatal(err)
	}
	if err := database.RevokeAPIKeysByPrincipal(ctx, principal.ID, rotationTime); err != nil {
		t.Fatal(err)
	}
	for _, token := range []productidentity.APIKey{fourth, fifthToken} {
		if _, _, err := database.AuthenticateAPIKey(ctx, token.TokenDigest, rotationTime); !errors.Is(err, productidentity.ErrCredentialNotFound) {
			t.Fatalf("token %q after revocation: %v", token.TokenPrefix, err)
		}
	}
	keys, err := database.ListAPIKeys(ctx, principal.ID, false)
	if err != nil || len(keys) != 0 {
		t.Fatalf("default key list = %#v, error=%v", keys, err)
	}
	keys, err = database.ListAPIKeys(ctx, principal.ID, true)
	if err != nil || len(keys) != 1 || keys[0].ID != key.ID || keys[0].RevokedAt == nil || keys[0].PreviousTokenValidUntil != nil {
		t.Fatalf("key history = %#v, error=%v", keys, err)
	}
}
