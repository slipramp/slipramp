package store

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/slipramp/slipramp/internal/repository"
)

func TestRepositoryRefreshAttemptHistoryIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC)
	repositoryID := createRefreshHistoryRepository(t, database, "refresh-attempts", createdAt)

	for index := range 48 {
		diagnostic := fmt.Sprintf("Git fetch failed safely %d", index)
		result := repository.RefreshResult{
			AttemptID:     uuid.New(),
			Source:        repository.RefreshSourcePeriodic,
			AttemptedAt:   createdAt.Add(time.Duration(index+1) * time.Minute),
			Duration:      time.Duration(index) * time.Millisecond,
			FailureReason: &diagnostic,
		}
		if err := database.RecordRepositoryRefresh(ctx, repositoryID, result); err != nil {
			t.Fatalf("record fetch failure %d: %v", index, err)
		}
	}

	commitSHA := strings.Repeat("a", 40)
	acceptedAt := createdAt.Add(49 * time.Minute)
	accepted := successfulCatalogRefresh(commitSHA, acceptedAt, uuid.New())
	accepted.Duration = 950 * time.Millisecond
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, accepted); err != nil {
		t.Fatalf("record accepted refresh: %v", err)
	}

	rejectionDiagnostic := ".slipramp/catalog.yaml:1:1: deployment placement is missing"
	rejectedAt := createdAt.Add(50 * time.Minute)
	rejected := repository.RefreshResult{
		AttemptID:     uuid.New(),
		Source:        repository.RefreshSourcePeriodic,
		Commit:        &repository.Commit{SHA: strings.Repeat("b", 40)},
		AttemptedAt:   rejectedAt,
		Duration:      1100 * time.Millisecond,
		FailureReason: &rejectionDiagnostic,
	}
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, rejected); err != nil {
		t.Fatalf("record rejected refresh: %v", err)
	}

	requestedDiagnostic := "Git fetch failed. Check repository access, branch, and refresh credentials."
	requestedAt := createdAt.Add(51 * time.Minute)
	requestedID := uuid.New()
	requested := repository.RefreshResult{
		AttemptID:     requestedID,
		Source:        repository.RefreshSourceRequested,
		AttemptedAt:   requestedAt,
		Duration:      1250 * time.Millisecond,
		FailureReason: &requestedDiagnostic,
	}
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, requested); err != nil {
		t.Fatalf("record requested refresh: %v", err)
	}

	page, err := database.ListRepositoryRefreshAttempts(ctx, repositoryID, 10, 0)
	if err != nil {
		t.Fatalf("ListRepositoryRefreshAttempts() error = %v", err)
	}
	if page.Total != repository.RefreshAttemptRetentionLimit || len(page.Items) != 10 {
		t.Fatalf("refresh attempt page = %d of %d", len(page.Items), page.Total)
	}
	latest := page.Items[0]
	if latest.ID != requestedID || latest.Source != repository.RefreshSourceRequested ||
		latest.Outcome != repository.RefreshOutcomeFetchFailed || latest.CommitSHA != nil ||
		latest.Duration != 1250*time.Millisecond || latest.Diagnostic == nil ||
		*latest.Diagnostic != requestedDiagnostic {
		t.Errorf("latest requested attempt = %#v", latest)
	}
	rejection := page.Items[1]
	if rejection.Outcome != repository.RefreshOutcomeCatalogRejected || rejection.CommitSHA == nil ||
		*rejection.CommitSHA != strings.Repeat("b", 40) {
		t.Errorf("catalog rejection attempt = %#v", rejection)
	}
	acceptance := page.Items[2]
	if acceptance.Outcome != repository.RefreshOutcomeAccepted || acceptance.CommitSHA == nil ||
		*acceptance.CommitSHA != commitSHA || acceptance.Diagnostic != nil {
		t.Errorf("accepted attempt = %#v", acceptance)
	}
}

func TestRepositoryRefreshAttemptHistoryKeepsOnlyChangesIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC)
	repositoryID := createRefreshHistoryRepository(t, database, "refresh-changes", createdAt)
	firstCommit := strings.Repeat("a", 40)
	secondCommit := strings.Repeat("b", 40)
	thirdCommit := strings.Repeat("c", 40)
	attempts := []struct {
		commit     string
		diagnostic string
		keep       bool
	}{
		{commit: firstCommit, keep: true},
		{commit: firstCommit},
		{commit: secondCommit, keep: true},
		{commit: secondCommit, diagnostic: "Missing Placement", keep: true},
		{commit: secondCommit, diagnostic: "Missing Placement"},
		{commit: secondCommit, diagnostic: "Unknown Runtime", keep: true},
		{commit: thirdCommit, diagnostic: "Unknown Runtime", keep: true},
		{diagnostic: "Git fetch failed", keep: true},
		{diagnostic: "Git fetch failed"},
		{commit: secondCommit, diagnostic: "Unknown Runtime", keep: true},
		{commit: secondCommit, keep: true},
		{commit: secondCommit},
	}

	var expected []uuid.UUID
	for index, attempt := range attempts {
		attemptedAt := createdAt.Add(time.Duration(index+1) * time.Minute)
		result := repository.RefreshResult{
			AttemptID:   uuid.New(),
			Source:      repository.RefreshSourcePeriodic,
			AttemptedAt: attemptedAt,
		}
		if attempt.diagnostic == "" {
			result = successfulCatalogRefresh(attempt.commit, attemptedAt, uuid.New())
		} else {
			result.FailureReason = &attempt.diagnostic
			if attempt.commit != "" {
				result.Commit = &repository.Commit{SHA: attempt.commit}
			}
		}
		if attempt.keep {
			expected = append(expected, result.AttemptID)
		} else {
			result.Source = repository.RefreshSourceRequested
			result.Duration = time.Second
		}
		if err := database.RecordRepositoryRefresh(ctx, repositoryID, result); err != nil {
			t.Fatalf("record refresh %d: %v", index, err)
		}
		current, err := database.GetRepository(ctx, repositoryID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Refresh.AttemptedAt == nil || !current.Refresh.AttemptedAt.Equal(attemptedAt) {
			t.Errorf("refresh %d: last attempted at = %v, want %v", index, current.Refresh.AttemptedAt, attemptedAt)
		}
		if result.Revision != nil &&
			(current.Refresh.SucceededAt == nil || !current.Refresh.SucceededAt.Equal(attemptedAt)) {
			t.Errorf("refresh %d: last succeeded at = %v, want %v", index, current.Refresh.SucceededAt, attemptedAt)
		}
	}

	slices.Reverse(expected)
	assertRefreshHistoryIDs(t, database, repositoryID, expected)
}

func TestRepositoryRefreshAttemptHistoryDeduplicationMigrationIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	migrations, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	adapter := stdlib.OpenDBFromPool(database.pool)
	defer func() {
		if err := adapter.Close(); err != nil {
			t.Error(err)
		}
	}()
	provider, err := goose.NewProvider(goose.DialectPostgres, adapter, migrations, goose.WithTableName(migrationTable))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 84); err != nil {
		t.Fatal(err)
	}

	createdAt := time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC)
	firstRepo := createRefreshHistoryRepository(t, database, "legacy-refresh", createdAt)
	otherRepo := createRefreshHistoryRepository(t, database, "other-refresh", createdAt)
	commit := strings.Repeat("a", 40)
	var ids []uuid.UUID
	for index, outcome := range []string{"accepted", "accepted", "catalog-rejected", "catalog-rejected", "accepted", "accepted"} {
		repositoryID := firstRepo
		if index == 5 {
			repositoryID = otherRepo
		}
		var diagnostic *string
		if outcome == "catalog-rejected" {
			message := "Missing Placement"
			diagnostic = &message
		}
		id := uuid.New()
		_, err := database.pool.Exec(ctx, `
			INSERT INTO repository_refresh_attempts
			    (id, repository_id, source, outcome, started_at, duration_milliseconds, commit_sha, diagnostic)
			VALUES ($1, $2, 'periodic', $3, $4, 100, $5, $6)
		`, id, repositoryID, outcome, createdAt.Add(time.Duration(index+1)*time.Minute), commit, diagnostic)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}

	assertRefreshHistoryIDs(t, database, firstRepo, []uuid.UUID{ids[4], ids[2], ids[0]})
	assertRefreshHistoryIDs(t, database, otherRepo, []uuid.UUID{ids[5]})
}

func createRefreshHistoryRepository(t *testing.T, database *Database, name string, createdAt time.Time) uuid.UUID {
	t.Helper()

	item, err := database.CreateRepository(t.Context(), repository.Repository{
		ID:             uuid.New(),
		Name:           name,
		CloneURL:       "https://github.com/example/" + name + ".git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}

	return item.ID
}

func assertRefreshHistoryIDs(t *testing.T, database *Database, repositoryID uuid.UUID, expected []uuid.UUID) {
	t.Helper()

	page, err := database.ListRepositoryRefreshAttempts(t.Context(), repositoryID, repository.RefreshAttemptRetentionLimit, 0)
	if err != nil {
		t.Fatal(err)
	}
	var actual []uuid.UUID
	for _, attempt := range page.Items {
		actual = append(actual, attempt.ID)
	}
	if page.Total != len(expected) || !slices.Equal(actual, expected) {
		t.Errorf("refresh history = %v (%d total), want %v", actual, page.Total, expected)
	}
}
