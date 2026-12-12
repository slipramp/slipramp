package store

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/prpreview"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/runreport/infrastructure"
)

// Exercise the App's normal REST calls in-process. A lost response on the
// first comment create simulates a crash between GitHub and PostgreSQL.
type previewGitHub struct {
	sync.Mutex
	base, head, body string
	creates, edits   int
}

func (g *previewGitHub) RoundTrip(req *http.Request) (*http.Response, error) {
	g.Lock()
	defer g.Unlock()
	if req.URL.Host != "api.github.com" {
		return nil, fmt.Errorf("unexpected HTTP host %s", req.URL.Host)
	}
	w := httptest.NewRecorder()
	path := req.URL.Path
	ref := func(sha, branch string) map[string]any {
		return map[string]any{"sha": sha, "ref": branch, "repo": map[string]any{"full_name": "acme/infra", "id": 42}}
	}
	pr := map[string]any{
		"number":             7,
		"state":              "open",
		"author_association": "MEMBER",
		"base":               ref(g.base, "main"),
		"head":               ref(g.head, "feature"),
	}
	var response any
	switch {
	case path == "/repos/acme/infra/installation":
		response = map[string]any{"id": 2, "app_slug": "slipramp"}
	case path == "/app/installations/2/access_tokens":
		response = map[string]any{"token": "test-token", "expires_at": time.Now().Add(time.Hour)}
	case path == "/repos/acme/infra/pulls":
		response = []any{pr}
	case path == "/repos/acme/infra/pulls/7":
		response = pr
	case path == "/repos/acme/infra/issues/7/comments" && req.Method == "GET":
		entries := []any{}
		if g.creates > 0 {
			// A human copying the marker cannot take ownership of the comment.
			entries = append(entries, map[string]any{"id": 41, "body": g.body, "user": map[string]string{"type": "User", "login": "human"}},
				map[string]any{"id": 99, "body": g.body, "user": map[string]string{"type": "Bot", "login": "slipramp[bot]"}})
		}
		response = entries
	case path == "/repos/acme/infra/issues/7/comments" && req.Method == "POST",
		path == "/repos/acme/infra/issues/comments/99" && req.Method == "PATCH":
		var body struct{ Body string }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		g.body = body.Body
		if req.Method == "POST" {
			g.creates++
			return nil, io.ErrUnexpectedEOF
		}
		g.edits++
		response = map[string]any{"id": 99}
	default:
		return nil, fmt.Errorf("unexpected GitHub request %s %s", req.Method, path)
	}
	if err := json.NewEncoder(w).Encode(response); err != nil {
		return nil, err
	}
	return w.Result(), nil
}

type previewChangedPaths struct{}

func (previewChangedPaths) PullRequestPaths(context.Context, repository.Repository, string, string) ([]string, error) {
	return []string{"infrastructure/network/main.tf"}, nil
}

func TestPullRequestPreviewRecoveryIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	repoID, revisionID := uuid.New(), uuid.New()
	base := strings.Repeat("a", 40)
	at := time.Now().UTC()
	_, err := db.CreateRepository(ctx, repository.Repository{
		ID:             repoID,
		Name:           "infra",
		CloneURL:       "https://github.com/acme/infra.git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		CreatedAt:      at,
	})
	if err != nil {
		t.Fatal(err)
	}
	refresh := successfulCatalogRefresh(base, at, revisionID)
	refresh.Revision.Catalog = persistedCatalog("1.12.0")
	target := refresh.Revision.Catalog.Targets[0]
	action := target.Spec.Actions["preview"]
	action.Gates = nil
	action.Outputs = &catalog.ActionOutputs{}
	action.Artifacts = map[string]catalog.Artifact{"report": {
		Path: "/artifacts/plan.json", MediaType: infrastructure.TerraformPlanMediaType, Sensitive: true, Publish: true,
	}}
	action.Triggers = []catalog.Trigger{{Name: "preview-on-pr", PullRequest: &catalog.PullRequestTrigger{}}}
	target.Spec.Actions["preview"] = action
	if err := db.RecordRepositoryRefresh(ctx, repoID, refresh); err != nil {
		t.Fatal(err)
	}

	gh := &previewGitHub{base: base, head: strings.Repeat("b", 40)}
	transport := http.DefaultTransport
	http.DefaultTransport = gh
	defer func() { http.DefaultTransport = transport }()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := prpreview.Config{
		AppID:             1,
		PublicURL:         "https://slipramp.example.org",
		PrivateKeyFile:    filepath.Join(root, "key"),
		WebhookSecretFile: filepath.Join(root, "secret"),
	}
	encoded := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(cfg.PrivateKeyFile, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.WebhookSecretFile, []byte("test-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	runs, _ := newGitTriggerTestServices(t, db)

	// Each step starts a fresh Server worker with only the database and GitHub state.
	reconcile := func(check func() bool) {
		t.Helper()
		worker, err := prpreview.New(cfg, db, runs, previewChangedPaths{}, time.Second, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		workerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); worker.Run(workerCtx) }()
		defer func() { cancel(); <-done }()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("timed out waiting for preview state")
	}
	shows := func(parts ...string) bool {
		gh.Lock()
		defer gh.Unlock()
		for _, s := range parts {
			if !strings.Contains(gh.body, s) {
				return false
			}
		}
		return true
	}
	setHead := func(sha string) { gh.Lock(); defer gh.Unlock(); gh.head = sha }
	reconcile(func() bool { return shows("bbbbbbbbbbbb", "[queued]") })
	first := claimTestExecution(t, db)
	if first.CommitSHA != strings.Repeat("b", 40) || first.CatalogRevisionID != revisionID || first.Source.PullRequest.BaseSHA != base {
		t.Fatalf("unexpected preview provenance %+v", first.Source)
	}
	reconcile(func() bool { return shows("[assigned]") })
	setHead(strings.Repeat("c", 40))
	reconcile(func() bool { return shows("cccccccccccc", "[queued]") })
	views, err := db.OpenPreviews(ctx, repoID)
	if err != nil || len(views) != 1 {
		t.Fatalf("open previews: %v, %v", views, err)
	}
	results, err := db.PreviewResults(ctx, views[0])
	if err != nil || len(results) != 1 || results[0].RunID == nil {
		t.Fatalf("current Runs: %v, %v", results, err)
	}
	queuedID := *results[0].RunID
	setHead(strings.Repeat("d", 40))
	reconcile(func() bool { return shows("dddddddddddd", "[queued]") })
	if stale := getTestRun(t, db, queuedID); stale.Outcome == nil || *stale.Outcome != run.OutcomeCanceled {
		t.Fatal("stale queued preview survived")
	}
	reportExecutionOutcome(t, runs, first, run.OutcomeFailed)
	newest := claimTestExecution(t, db)
	sealed := time.Now().UTC()
	objectKey := "previews/plan.json"
	digest := strings.Repeat("e", 64)
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          newest.ID,
		Name:           "report",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      infrastructure.TerraformPlanMediaType,
		SizeBytes:      512,
		SHA256:         &digest,
		Sensitive:      true,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      sealed,
		SealedAt:       &sealed,
	}
	report := testArtifactReport(t, record.ID, "previews/projected.json", sealed)
	if _, err := db.CreateArtifactWithReport(ctx, record, report); err != nil {
		t.Fatal(err)
	}
	record.ID = uuid.New()
	record.Name = catalog.TargetOutputsArtifact
	record.ObjectKey = new("previews/outputs.json")
	record.MediaType = "application/json"
	record.OutputSensitivity = json.RawMessage(`{"preview":false}`)
	if _, err := db.CreateArtifact(ctx, record); err != nil {
		t.Fatal(err)
	}
	reportExecutionOutcome(t, runs, newest, run.OutcomeSucceeded)
	if current, err := db.GetTargetOutputSet(ctx, newest.TargetID); err != nil || current != nil {
		t.Fatalf("preview published structured outputs: %v, %v", current, err)
	}
	var unpublished bool
	err = db.pool.QueryRow(ctx, `SELECT artifact_id IS NULL FROM target_outputs
		WHERE target_id = $1 AND action_name = 'preview' AND output_name = 'report'`, newest.TargetID).Scan(&unpublished)
	if err != nil || !unpublished {
		t.Fatalf("expected the publication to stay empty after an off-branch preview: %v", err)
	}
	reconcile(func() bool {
		return shows("dddddddddddd", "[succeeded]", "1 create, 0 update, 0 replace, 0 delete", newest.ID.String())
	})
	gh.Lock()
	defer gh.Unlock()
	if gh.creates != 1 || gh.edits < 3 || strings.Contains(gh.body, first.ID.String()) {
		t.Fatalf("creates=%d edits=%d final=%s", gh.creates, gh.edits, gh.body)
	}
	all, err := runs.ListRuns(ctx, run.RunListFilter{SourceType: run.SourceTypePullRequest, TriggerName: "preview-on-pr"})
	if err != nil || all.Total != 3 {
		t.Fatalf("Run count = %d, err %v", all.Total, err)
	}
}
