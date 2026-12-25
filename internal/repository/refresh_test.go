package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/cli"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/placement"
	"github.com/slipramp/slipramp/internal/testcheck"
)

func TestRefresherRecordsSuccessesAndFailures(t *testing.T) {
	t.Parallel()

	succeededID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	failedID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	succeededCfg := Config{Name: "applications"}
	failedCfg := Config{Name: "infrastructure"}
	repositories := &recordingRefreshStore{
		items: []Repository{
			{ID: succeededID, Config: succeededCfg},
			{ID: failedID, Config: failedCfg},
		},
	}
	cleanupCount := 0
	changedPaths := []string{"infrastructure/network/main.tf"}
	fetcher := &recordingFetcher{
		commits: map[RepositoryID]FetchedCommit{
			succeededID: {
				Commit: Commit{
					RepositoryID: succeededID,
					SHA:          "0123456789abcdef0123456789abcdef01234567",
				},
				ChangedPaths: changedPaths,
				Files:        validCatalogFiles(),
				cleanup: func() error {
					cleanupCount++

					return nil
				},
			},
		},
		errors: map[RepositoryID]error{
			failedID: errors.New("remote branch does not exist"),
		},
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gateEvaluations := &recordingGateEvaluationNotifier{}
	refresher := NewRefresher(
		repositories,
		fetcher,
		testRepositoryPlacements(t),
		time.Minute,
		10*time.Second,
		logger,
		WithCatalogActivationNotifier(gateEvaluations.Notify),
	)
	observer := &recordingRefreshObserver{}
	refresher.observer = observer
	attemptedAt := time.Date(2026, time.October, 16, 12, 0, 0, 0, time.UTC)
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	refresher.now = func() time.Time { return attemptedAt }
	refresher.newID = func() uuid.UUID { return revisionID }

	refresher.refreshAll(context.Background())

	if len(repositories.results) != 2 {
		t.Fatalf("recorded results = %d, want 2", len(repositories.results))
	}

	succeeded := repositories.results[succeededID]
	if succeeded.Commit == nil ||
		succeeded.Commit.SHA != fetcher.commits[succeededID].Commit.SHA ||
		succeeded.Source != RefreshSourcePeriodic ||
		succeeded.FailureReason != nil ||
		!succeeded.AttemptedAt.Equal(attemptedAt) ||
		succeeded.Revision == nil {
		t.Errorf("successful refresh = %#v", succeeded)
	}
	if strings.Join(succeeded.ChangedPaths, "\n") != strings.Join(changedPaths, "\n") {
		t.Errorf("successful refresh changed paths = %#v", succeeded.ChangedPaths)
	}
	if succeeded.Revision != nil &&
		(succeeded.Revision.ID != revisionID ||
			succeeded.Revision.CommitSHA != succeeded.Commit.SHA ||
			!succeeded.Revision.CreatedAt.Equal(attemptedAt) ||
			len(succeeded.Revision.Catalog.Runtimes) != 1 ||
			len(succeeded.Revision.Catalog.Targets) != 1) {
		t.Errorf("catalog revision = %#v", succeeded.Revision)
	}
	if cleanupCount != 1 {
		t.Errorf("fetched commit cleanup count = %d, want 1", cleanupCount)
	}
	if gateEvaluations.calls != 1 {
		t.Errorf("Gate evaluation notifications = %d, want 1", gateEvaluations.calls)
	}

	failed := repositories.results[failedID]
	if failed.Source != RefreshSourcePeriodic || failed.Commit != nil || failed.FailureReason == nil ||
		*failed.FailureReason != "Git fetch failed. Check repository access, branch, and refresh credentials." ||
		!failed.AttemptedAt.Equal(attemptedAt) {
		t.Errorf("failed refresh = %#v", failed)
	}
	if got, want := observer.results, []RefreshAttemptResult{
		RefreshAttemptSucceeded,
		RefreshAttemptFetchFailed,
	}; !slices.Equal(got, want) {
		t.Errorf("refresh metric results = %v, want %v", got, want)
	}
}

func TestRefresherRecordsRequestedAttempt(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.New()
	repositories := &recordingRefreshStore{items: []Repository{{ID: repositoryID, Name: "infrastructure"}}}
	fetcher := &recordingFetcher{commits: map[RepositoryID]FetchedCommit{
		repositoryID: {
			Commit: Commit{RepositoryID: repositoryID, SHA: strings.Repeat("a", 40)},
			Files:  validCatalogFiles(),
		},
	}}
	refresher := NewRefresher(
		repositories,
		fetcher,
		testRepositoryPlacements(t),
		time.Minute,
		10*time.Second,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)

	attempt, err := refresher.RefreshRepository(t.Context(), repositoryID, nil)
	if err != nil {
		t.Fatalf("RefreshRepository() error = %v", err)
	}
	if attempt.Source != RefreshSourceRequested || attempt.Outcome != RefreshOutcomeAccepted ||
		attempt.RepositoryID != repositoryID || attempt.CommitSHA == nil {
		t.Errorf("requested refresh attempt = %#v", attempt)
	}
	if repositories.results[repositoryID].Source != RefreshSourceRequested {
		t.Errorf("persisted refresh source = %q", repositories.results[repositoryID].Source)
	}
}

func TestRefresherValidatesConfiguredGateSources(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		sources  gate.SourceSet
		accepted bool
	}{
		{name: "configured", sources: gate.SourceSet{"homelab": gate.PrometheusSource{}}, accepted: true},
		{name: "not configured", sources: gate.SourceSet{}, accepted: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repositoryID := uuid.New()
			repositories := &recordingRefreshStore{items: []Repository{{ID: repositoryID, Name: "infrastructure"}}}
			files := validCatalogFiles()
			files[".slipramp/gate.yaml"] = &fstest.MapFile{Data: []byte(`
apiVersion: slipramp.com/v1alpha1
kind: Gate
metadata:
  name: maintenance-safe
spec:
  evaluator:
    type: prometheus
    source: homelab
    query: maintenance_active
    condition: {operator: equal, value: 0}
`)}
			fetcher := &recordingFetcher{commits: map[RepositoryID]FetchedCommit{
				repositoryID: {
					Commit: Commit{RepositoryID: repositoryID, SHA: strings.Repeat("a", 40)},
					Files:  files,
				},
			}}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			refresher := NewRefresher(
				repositories,
				fetcher,
				testRepositoryPlacements(t),
				time.Minute,
				10*time.Second,
				logger,
				WithGateSources(test.sources),
			)

			refresher.refreshAll(context.Background())

			result := repositories.results[repositoryID]
			if (result.Revision != nil) != test.accepted {
				t.Fatalf("refresh result = %#v, accepted = %t", result, test.accepted)
			}
			if !test.accepted && (result.FailureReason == nil ||
				!strings.Contains(*result.FailureReason, "catalog.gate.source-not-found")) {
				t.Errorf("failure reason = %v", result.FailureReason)
			}
		})
	}
}

func TestRefresherRecordsCatalogValidationFailure(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	commitSHA := "0123456789abcdef0123456789abcdef01234567"
	repositories := &recordingRefreshStore{
		items: []Repository{{
			ID:   repositoryID,
			Name: "infrastructure",
		}},
	}
	fetcher := &recordingFetcher{
		commits: map[RepositoryID]FetchedCommit{
			repositoryID: {
				Commit: Commit{
					RepositoryID: repositoryID,
					SHA:          commitSHA,
				},
				Files: fstest.MapFS{
					".slipramp/catalog.yaml": {
						Data: []byte("apiVersion: ["),
					},
				},
			},
		},
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	refresher := NewRefresher(repositories, fetcher, testRepositoryPlacements(t), time.Minute, 10*time.Second, logger)
	observer := &recordingRefreshObserver{}
	refresher.observer = observer

	refresher.refreshAll(context.Background())

	result := repositories.results[repositoryID]
	if result.Commit == nil || result.Commit.SHA != commitSHA ||
		result.Revision != nil || result.FailureReason == nil ||
		!strings.Contains(*result.FailureReason, ".slipramp/catalog.yaml") {
		t.Errorf("invalid catalog refresh = %#v", result)
	}
	if !slices.Equal(observer.results, []RefreshAttemptResult{RefreshAttemptCatalogRejected}) {
		t.Errorf("refresh metric results = %v, want catalog rejection", observer.results)
	}
}

func TestRefresherRecordsPersistFailureAfterAttempt(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.New()
	repositories := &recordingRefreshStore{
		items:       []Repository{{ID: repositoryID, Name: "infrastructure"}},
		recordError: errors.New("database unavailable"),
	}
	fetcher := &recordingFetcher{commits: map[RepositoryID]FetchedCommit{
		repositoryID: {
			Commit: Commit{RepositoryID: repositoryID, SHA: strings.Repeat("a", 40)},
			Files:  validCatalogFiles(),
		},
	}}
	observer := &recordingRefreshObserver{}
	refresher := NewRefresher(
		repositories,
		fetcher,
		testRepositoryPlacements(t),
		time.Minute,
		10*time.Second,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		WithRefreshObserver(observer),
	)

	refresher.refreshAll(t.Context())

	if !slices.Equal(observer.results, []RefreshAttemptResult{RefreshAttemptPersistFailed}) {
		t.Errorf("refresh metric results = %v, want persist failure", observer.results)
	}
	if len(repositories.results) != 0 {
		t.Errorf("failed persistence stored results: %v", repositories.results)
	}
}

func TestRefresherDoesNotRecordIdleOrShutdownCancellation(t *testing.T) {
	t.Parallel()

	observer := &recordingRefreshObserver{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	idle := NewRefresher(
		&recordingRefreshStore{},
		&recordingFetcher{},
		placement.Set{},
		time.Minute,
		time.Second,
		logger,
		WithRefreshObserver(observer),
	)
	idle.refreshAll(t.Context())

	ctx, cancel := context.WithCancel(t.Context())
	repositoryID := uuid.New()
	canceled := NewRefresher(
		&recordingRefreshStore{items: []Repository{{ID: repositoryID}}},
		cancelingFetcher{cancel: cancel},
		placement.Set{},
		time.Minute,
		time.Second,
		logger,
		WithRefreshObserver(observer),
	)
	canceled.refreshAll(ctx)

	if len(observer.results) != 0 {
		t.Errorf("idle or canceled refresh recorded metrics: %v", observer.results)
	}
}

func TestRefresherMatchesDeploymentCLIValidation(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		placement      string
		parameter      string
		accepted       bool
		diagnosticCode string
	}{
		"accepted":          {placement: "test", parameter: "3", accepted: true},
		"missing placement": {placement: "missing", parameter: "3", diagnosticCode: "catalog.placement.not-found"},
		"NaN trigger parameter": {
			placement: "test", parameter: ".nan", diagnosticCode: "catalog.trigger.parameters-invalid",
		},
		"positive infinite trigger parameter": {
			placement: "test", parameter: ".inf", diagnosticCode: "catalog.trigger.parameters-invalid",
		},
		"negative infinite trigger parameter": {
			placement: "test", parameter: "-.inf", diagnosticCode: "catalog.trigger.parameters-invalid",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			catalogDirectory := filepath.Join(root, catalog.Directory)
			if err := os.Mkdir(catalogDirectory, 0o755); err != nil {
				t.Fatalf("os.Mkdir() error = %v", err)
			}
			catalogContents := strings.ReplaceAll(parityCatalog, "PLACEMENT", test.placement)
			catalogContents = strings.ReplaceAll(catalogContents, "PARAMETER", test.parameter)
			if err := os.WriteFile(
				filepath.Join(catalogDirectory, "catalog.yaml"),
				[]byte(catalogContents),
				0o600,
			); err != nil {
				t.Fatalf("write catalog: %v", err)
			}
			placementsPath := filepath.Join(root, "placements.yaml")
			if err := os.WriteFile(placementsPath, []byte(parityPlacements), 0o600); err != nil {
				t.Fatalf("write placements: %v", err)
			}

			var stdout bytes.Buffer
			var stderr bytes.Buffer
			cliCode := cli.App{
				Stdout:  &stdout,
				Stderr:  &stderr,
				WorkDir: root,
				Version: "test",
			}.Run([]string{"catalog", "validate", "--placements", placementsPath})
			if stderr.Len() != 0 {
				t.Fatalf("CLI stderr = %q", stderr.String())
			}

			repositoryID := uuid.New()
			repositories := &recordingRefreshStore{items: []Repository{{ID: repositoryID, Name: "test"}}}
			fetcher := &recordingFetcher{commits: map[RepositoryID]FetchedCommit{
				repositoryID: {
					Commit: Commit{
						RepositoryID: repositoryID,
						SHA:          "0123456789abcdef0123456789abcdef01234567",
					},
					Files: os.DirFS(root),
				},
			}}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			refresher := NewRefresher(
				repositories,
				fetcher,
				testRepositoryPlacements(t),
				time.Minute,
				10*time.Second,
				logger,
			)
			refresher.refreshAll(context.Background())

			result := repositories.results[repositoryID]
			serverAccepted := result.Revision != nil
			cliAccepted := cliCode == cli.ExitValid
			if serverAccepted != test.accepted || cliAccepted != test.accepted {
				t.Errorf(
					"acceptance = (Server %t, CLI %t), want %t; CLI output = %q",
					serverAccepted,
					cliAccepted,
					test.accepted,
					stdout.String(),
				)
			}
			if test.diagnosticCode != "" {
				if result.FailureReason == nil || !strings.Contains(*result.FailureReason, test.diagnosticCode) ||
					result.Attempt(repositoryID).Outcome != RefreshOutcomeCatalogRejected {
					t.Errorf("rejected refresh = %#v, want diagnostic %q", result, test.diagnosticCode)
				}
			}

			stdout.Reset()
			stderr.Reset()
			explainCode := cli.App{
				Stdout: &stdout, Stderr: &stderr, WorkDir: root,
			}.Run([]string{"catalog", "explain", "infrastructure", "inspect", "--placements", placementsPath})
			if stderr.Len() != 0 || (explainCode == cli.ExitValid) != serverAccepted {
				t.Errorf("explain exit = %d, stderr = %q; Server accepted = %t", explainCode, stderr.String(), serverAccepted)
			}
		})
	}
}

func TestRefresherBoundsEachFetch(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	cfg := Config{Name: "infrastructure"}
	repositories := &recordingRefreshStore{
		items: []Repository{{
			ID:     repositoryID,
			Config: cfg,
		}},
	}
	fetcher := blockingFetcher{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	refresher := NewRefresher(repositories, fetcher, placement.Set{}, time.Minute, 10*time.Millisecond, logger)

	refresher.refreshAll(context.Background())

	result := repositories.results[repositoryID]
	if result.FailureReason == nil ||
		*result.FailureReason != "Git fetch failed. Check repository access, branch, and refresh credentials." {
		t.Errorf("timeout result = %#v", result)
	}
}

func TestValidateRefreshResult(t *testing.T) {
	t.Parallel()

	attemptedAt := time.Date(2026, time.October, 16, 12, 0, 0, 0, time.UTC)
	commitSHA := "0123456789abcdef0123456789abcdef01234567"
	failureReason := "catalog is invalid"
	oversizedFailure := strings.Repeat("x", MaximumRefreshDiagnosticLength+1)
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	validRevision := &catalog.Revision{
		ID:        revisionID,
		CommitSHA: commitSHA,
		CreatedAt: attemptedAt,
	}
	validCommit := &Commit{SHA: commitSHA}

	tests := []struct {
		name      string
		result    RefreshResult
		wantError string
	}{
		{
			name: "accepted catalog",
			result: RefreshResult{
				AttemptID:   revisionID,
				Source:      RefreshSourcePeriodic,
				Commit:      validCommit,
				AttemptedAt: attemptedAt,
				Revision:    validRevision,
			},
		},
		{
			name: "fetch failure",
			result: RefreshResult{
				AttemptID:     revisionID,
				Source:        RefreshSourcePeriodic,
				AttemptedAt:   attemptedAt,
				FailureReason: &failureReason,
			},
		},
		{
			name: "catalog rejection",
			result: RefreshResult{
				AttemptID:     revisionID,
				Source:        RefreshSourcePeriodic,
				Commit:        validCommit,
				AttemptedAt:   attemptedAt,
				FailureReason: &failureReason,
			},
		},
		{
			name: "oversized failure diagnostic",
			result: RefreshResult{
				AttemptID:     revisionID,
				Source:        RefreshSourcePeriodic,
				AttemptedAt:   attemptedAt,
				FailureReason: &oversizedFailure,
			},
			wantError: "at most",
		},
		{
			name: "success without revision",
			result: RefreshResult{
				AttemptID:   revisionID,
				Source:      RefreshSourcePeriodic,
				Commit:      validCommit,
				AttemptedAt: attemptedAt,
			},
			wantError: "catalog revision",
		},
		{
			name: "failure with revision",
			result: RefreshResult{
				AttemptID:     revisionID,
				Source:        RefreshSourcePeriodic,
				Commit:        validCommit,
				AttemptedAt:   attemptedAt,
				FailureReason: &failureReason,
				Revision:      validRevision,
			},
			wantError: "failed refresh",
		},
		{
			name: "mismatched revision commit",
			result: RefreshResult{
				AttemptID:   revisionID,
				Source:      RefreshSourcePeriodic,
				Commit:      validCommit,
				AttemptedAt: attemptedAt,
				Revision: &catalog.Revision{
					ID:        revisionID,
					CommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					CreatedAt: attemptedAt,
				},
			},
			wantError: "must match",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			testcheck.ErrorContains(t, ValidateRefreshResult(test.result), test.wantError)
		})
	}
}

type recordingRefreshStore struct {
	items       []Repository
	results     map[RepositoryID]RefreshResult
	recordError error
}

type recordingRefreshObserver struct {
	results []RefreshAttemptResult
}

type recordingGateEvaluationNotifier struct {
	calls int
}

func (n *recordingGateEvaluationNotifier) Notify() {
	n.calls++
}

func (o *recordingRefreshObserver) ObserveRepositoryRefresh(
	_ context.Context,
	result RefreshAttemptResult,
	_ time.Duration,
) {
	o.results = append(o.results, result)
}

func (s *recordingRefreshStore) ListRepositories(context.Context) ([]Repository, error) {
	return s.items, nil
}

func (s *recordingRefreshStore) GetRepository(_ context.Context, repositoryID uuid.UUID) (Repository, error) {
	for _, item := range s.items {
		if item.ID == repositoryID {
			return item, nil
		}
	}

	return Repository{}, ErrNotFound
}

func (s *recordingRefreshStore) RecordRepositoryRefresh(
	_ context.Context,
	repositoryID RepositoryID,
	result RefreshResult,
) error {
	if s.recordError != nil {
		return s.recordError
	}
	if s.results == nil {
		s.results = map[RepositoryID]RefreshResult{}
	}

	s.results[repositoryID] = result

	return nil
}

type recordingFetcher struct {
	commits map[RepositoryID]FetchedCommit
	errors  map[RepositoryID]error
}

func (f *recordingFetcher) Fetch(_ context.Context, repository Repository) (FetchedCommit, error) {
	commit := f.commits[repository.ID]
	commit.visitRange = func(_ context.Context, visit func(FetchedCommit) error) error { return visit(commit) }
	return commit, f.errors[repository.ID]
}

type blockingFetcher struct{}

func (blockingFetcher) Fetch(ctx context.Context, _ Repository) (FetchedCommit, error) {
	<-ctx.Done()

	return FetchedCommit{}, ctx.Err()
}

type cancelingFetcher struct {
	cancel context.CancelFunc
}

func (f cancelingFetcher) Fetch(context.Context, Repository) (FetchedCommit, error) {
	f.cancel()

	return FetchedCommit{}, context.Canceled
}

func validCatalogFiles() fstest.MapFS {
	return fstest.MapFS{
		".slipramp/catalog.yaml": {Data: []byte(`
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: tools
spec:
  image: example.com/tools:1
---
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: infrastructure
spec:
  runtime: tools
  placement: test
  actions:
    inspect:
      intent: preview
      command: [inspect]
`)},
	}
}

func testRepositoryPlacements(t *testing.T) placement.Set {
	t.Helper()

	configured, err := placement.NewSet(map[string]placement.Config{
		"test": {
			ClusterName:  "test",
			JobNamespace: "test",
		},
	})
	if err != nil {
		t.Fatalf("placement.NewSet() error = %v", err)
	}

	return configured
}

const parityCatalog = `
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: tools
spec:
  image: example.com/tools:1
---
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: infrastructure
spec:
  runtime: tools
  placement: PLACEMENT
  watch: [".slipramp/**"]
  actions:
    inspect:
      intent: preview
      command: [inspect]
      parameters:
        retries:
          type: number
          environment: RETRIES
      triggers:
        - name: changed
          git: {}
          parameters:
            retries: PARAMETER
`

const parityPlacements = `
apiVersion: slipramp.com/v1alpha1
kind: PlacementConfig
placements:
  test:
    cluster: test
    jobNamespace: test
`
