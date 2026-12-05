package repository

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitFetcherFetchesExactTrackedBranch(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is not installed")
	}

	workingDirectory := filepath.Join(t.TempDir(), "working")
	remoteDirectory := filepath.Join(t.TempDir(), "remote.git")
	runTestGit(t, "init", "--initial-branch=main", workingDirectory)
	runTestGit(t, "-C", workingDirectory, "config", "user.name", "Slipramp Test")
	runTestGit(t, "-C", workingDirectory, "config", "user.email", "slipramp@example.com")

	trackedFile := filepath.Join(workingDirectory, "tracked.txt")
	if err := os.WriteFile(trackedFile, []byte("main\n"), 0o600); err != nil {
		t.Fatalf("write tracked file: %v", err)
	}

	runTestGit(t, "-C", workingDirectory, "add", "tracked.txt")
	runTestGit(t, "-C", workingDirectory, "commit", "--quiet", "-m", "main")
	mainCommit := strings.TrimSpace(runTestGit(t, "-C", workingDirectory, "rev-parse", "HEAD"))

	runTestGit(t, "-C", workingDirectory, "switch", "--quiet", "-c", "other")
	if err := os.WriteFile(trackedFile, []byte("other\n"), 0o600); err != nil {
		t.Fatalf("update tracked file: %v", err)
	}

	runTestGit(t, "-C", workingDirectory, "commit", "--quiet", "-am", "other")
	runTestGit(t, "clone", "--quiet", "--bare", workingDirectory, remoteDirectory)

	gitConfigFile := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(gitConfigFile, nil, 0o600); err != nil {
		t.Fatalf("write Git config: %v", err)
	}

	credentialName := "local-test"
	fetcher := NewGitFetcher(RefreshCredentials{credentialName: gitConfigFile})
	cfg := Config{
		CloneURL:              remoteDirectory,
		Branch:                "main",
		CommitIndexing:        CommitIndexingObservedHeads,
		RefreshCredentialName: &credentialName,
	}
	fetched, err := fetcher.Fetch(context.Background(), Repository{Config: cfg})
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}

	if fetched.Commit.SHA != mainCommit {
		t.Errorf("Fetch() commit = %q, want %q", fetched.Commit.SHA, mainCommit)
	}
	if fetched.Commit.Title == nil || *fetched.Commit.Title != "main" ||
		fetched.Commit.AuthorName == nil || *fetched.Commit.AuthorName != "Slipramp Test" ||
		fetched.Commit.AuthoredAt == nil || fetched.Commit.CommittedAt == nil {
		t.Errorf("Fetch() commit metadata = %#v", fetched.Commit)
	}

	contents, err := fs.ReadFile(fetched.Files, "tracked.txt")
	if err != nil {
		t.Fatalf("read fetched file: %v", err)
	}
	if string(contents) != "main\n" {
		t.Errorf("fetched file = %q, want %q", contents, "main\\n")
	}

	if err := fetched.Close(); err != nil {
		t.Fatalf("FetchedCommit.Close() error = %v", err)
	}
	if _, err := fs.ReadFile(fetched.Files, "tracked.txt"); err == nil {
		t.Fatal("read fetched file after Close() error = nil")
	}

	cfg.CommitIndexing = CommitIndexingDisabled
	disabled, err := fetcher.Fetch(context.Background(), Repository{Config: cfg})
	if err != nil {
		t.Fatalf("Fetch() with disabled indexing error = %v", err)
	}
	defer func() {
		if closeErr := disabled.Close(); closeErr != nil {
			t.Errorf("disabled FetchedCommit.Close() error = %v", closeErr)
		}
	}()
	if disabled.Commit.Title != nil || disabled.Commit.AuthorName != nil ||
		disabled.Commit.AuthoredAt != nil || disabled.Commit.CommittedAt != nil {
		t.Errorf("disabled commit metadata = %#v", disabled.Commit)
	}
}

func TestGitConnectionTesterResolvesExactTrackedBranch(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is not installed")
	}

	workingDirectory := filepath.Join(t.TempDir(), "working")
	remoteDirectory := filepath.Join(t.TempDir(), "remote.git")
	runTestGit(t, "init", "--initial-branch=main", workingDirectory)
	runTestGit(t, "-C", workingDirectory, "config", "user.name", "Slipramp Test")
	runTestGit(t, "-C", workingDirectory, "config", "user.email", "slipramp@example.com")
	writeTestFile(t, workingDirectory, "README.md", "test\n")
	runTestGit(t, "-C", workingDirectory, "add", "README.md")
	runTestGit(t, "-C", workingDirectory, "commit", "--quiet", "-m", "initial")
	wantCommit := strings.TrimSpace(runTestGit(t, "-C", workingDirectory, "rev-parse", "HEAD"))
	runTestGit(t, "clone", "--quiet", "--bare", workingDirectory, remoteDirectory)

	tester := NewGitConnectionTester(nil)
	commitSHA, err := tester.TestConnection(t.Context(), ConnectionConfig{
		CloneURL: remoteDirectory,
		Branch:   "main",
	})
	if err != nil {
		t.Fatalf("TestConnection() error = %v", err)
	}
	if commitSHA != wantCommit {
		t.Errorf("commit SHA = %q, want %q", commitSHA, wantCommit)
	}

	_, err = tester.TestConnection(t.Context(), ConnectionConfig{
		CloneURL: remoteDirectory,
		Branch:   "missing",
	})
	if !errors.Is(err, ErrBranchNotFound) {
		t.Errorf("missing branch error = %v, want %v", err, ErrBranchNotFound)
	}
}

func TestGitFetcherComputesChangedPathsFromAcceptedCommit(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is not installed")
	}

	workingDirectory := filepath.Join(t.TempDir(), "working")
	remoteDirectory := filepath.Join(t.TempDir(), "remote.git")
	runTestGit(t, "init", "--initial-branch=main", workingDirectory)
	runTestGit(t, "-C", workingDirectory, "config", "user.name", "Slipramp Test")
	runTestGit(t, "-C", workingDirectory, "config", "user.email", "slipramp@example.com")

	writeTestFile(t, workingDirectory, "docs/README.md", "unchanged\n")
	writeTestFile(t, workingDirectory, "terraform/main.tf", "version = 1\n")
	runTestGit(t, "-C", workingDirectory, "add", ".")
	runTestGit(t, "-C", workingDirectory, "commit", "--quiet", "-m", "initial")
	acceptedCommit := strings.TrimSpace(runTestGit(t, "-C", workingDirectory, "rev-parse", "HEAD"))

	writeTestFile(t, workingDirectory, "terraform/main.tf", "version = 2\n")
	writeTestFile(t, workingDirectory, "terraform/modules/network/main.tf", "module {}\n")
	runTestGit(t, "-C", workingDirectory, "add", ".")
	runTestGit(t, "-C", workingDirectory, "commit", "--quiet", "-m", "update")
	wantCommit := strings.TrimSpace(runTestGit(t, "-C", workingDirectory, "rev-parse", "HEAD"))
	runTestGit(t, "clone", "--quiet", "--bare", workingDirectory, remoteDirectory)

	fetcher := NewGitFetcher(nil)
	fetched, err := fetcher.Fetch(
		context.Background(),
		Repository{
			CloneURL:               remoteDirectory,
			Branch:                 "main",
			ActiveCatalogCommitSHA: &acceptedCommit,
		},
	)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	t.Cleanup(func() {
		if err := fetched.Close(); err != nil {
			t.Errorf("FetchedCommit.Close() error = %v", err)
		}
	})

	if fetched.Commit.SHA != wantCommit {
		t.Errorf("Fetch() commit = %q, want %q", fetched.Commit.SHA, wantCommit)
	}
	wantPaths := []string{
		"terraform/main.tf",
		"terraform/modules/network/main.tf",
	}
	if strings.Join(fetched.ChangedPaths, "\n") != strings.Join(wantPaths, "\n") {
		t.Errorf("Fetch() changed paths = %#v, want %#v", fetched.ChangedPaths, wantPaths)
	}
}

func TestGitFetcherRejectsUnknownCredential(t *testing.T) {
	t.Parallel()

	credentialName := "missing"
	fetcher := NewGitFetcher(nil)
	cfg := Config{
		CloneURL:              "https://example.com/repository.git",
		Branch:                "main",
		RefreshCredentialName: &credentialName,
	}
	_, err := fetcher.Fetch(context.Background(), Repository{Config: cfg})
	if !errors.Is(err, ErrUnknownRefreshCredential) {
		t.Fatalf("Fetch() error = %v, want %v", err, ErrUnknownRefreshCredential)
	}
}

func TestGitEnvironmentRemovesAmbientGitOverrides(t *testing.T) {
	t.Parallel()

	environment := removeGitOverrides([]string{
		"PATH=/usr/bin",
		"GIT_DIR=/tmp/untrusted",
		"GIT_CONFIG_COUNT=1",
		"HTTPS_PROXY=http://proxy.example.com",
	})
	joined := strings.Join(environment, "\n")
	if strings.Contains(joined, "GIT_") {
		t.Errorf("filtered environment contains a Git override: %q", joined)
	}

	if !strings.Contains(joined, "PATH=") ||
		!strings.Contains(joined, "HTTPS_PROXY=") {
		t.Errorf("filtered environment dropped unrelated values: %q", joined)
	}
}

func TestRunGitDoesNotReturnStandardError(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is not installed")
	}

	const sensitiveOutput = "credential-secret-marker"
	_, err := runGit(context.Background(), gitEnvironment(""), sensitiveOutput)
	if err == nil {
		t.Fatal("runGit() error = nil, want an error")
	}

	if strings.Contains(err.Error(), sensitiveOutput) {
		t.Errorf("runGit() exposed standard error: %v", err)
	}
}

func runTestGit(t *testing.T, arguments ...string) string {
	t.Helper()

	command := exec.CommandContext(context.Background(), "git", arguments...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", arguments, err, output)
	}

	return string(output)
}

func writeTestFile(t *testing.T, root, name, contents string) {
	t.Helper()

	filePath := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(filePath), 0o700); err != nil {
		t.Fatalf("create test file directory: %v", err)
	}
	if err := os.WriteFile(filePath, []byte(contents), 0o600); err != nil {
		t.Fatalf("write test file: %v", err)
	}
}

func TestPullRequestPathsUseMergeBaseAndBothSidesOfRename(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		return strings.TrimSpace(runTestGit(t, append([]string{"-C", dir}, args...)...))
	}
	git("init", "--initial-branch=main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	writeTestFile(t, dir, "old.tf", "module {}\n")
	git("add", ".")
	git("commit", "-m", "initial")
	git("switch", "-c", "feature")
	git("mv", "old.tf", "new.tf")
	git("commit", "-m", "rename")
	head := git("rev-parse", "HEAD")
	git("switch", "main")
	writeTestFile(t, dir, "base-only.tf", "base only\n")
	git("add", ".")
	git("commit", "-m", "advance main")
	paths, err := NewGitFetcher(nil).PullRequestPaths(t.Context(), Repository{CloneURL: dir}, git("rev-parse", "HEAD"), head)
	if err != nil || strings.Join(paths, ",") != "new.tf,old.tf" {
		t.Fatalf("PR paths %v, error %v", paths, err)
	}
}
