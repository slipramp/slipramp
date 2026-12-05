package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/slipramp/slipramp/internal/catalog"
)

var errDivergentRange = errors.New("accepted head is outside the new first-parent history")

// Deepen the pinned head until the first parent of the oldest fetched commit
// reaches the baseline. A merge's other parents never become delivery entries.
func firstParentRange(ctx context.Context, env []string, dir, remote, base, head string) ([]string, error) {
	for depth := 1; ; depth *= 2 {
		if depth > 1 {
			depthArg := fmt.Sprintf("--depth=%d", depth)
			if _, err := runGit(ctx, env, "-C", dir, "fetch", "--quiet", "--no-tags", depthArg, "--", remote, head); err != nil {
				return nil, err
			}
		}
		history, err := runGit(ctx, env, "-C", dir, "rev-list", "--first-parent", head)
		if err != nil {
			return nil, err
		}
		commits := strings.Fields(history)
		if i := slices.Index(commits, base); i >= 0 {
			commits = commits[:i]
			slices.Reverse(commits)
			return commits, nil
		}
		if len(commits) == 0 {
			return nil, errors.New("empty first-parent history")
		}
		raw, err := runGit(ctx, env, "-C", dir, "cat-file", "commit", commits[len(commits)-1])
		if err != nil {
			return nil, err
		}
		headers, _, _ := strings.Cut(raw, "\n\n")
		_, parents, found := strings.Cut(headers, "\nparent ")
		if !found {
			return nil, errDivergentRange
		}
		parent, _, _ := strings.Cut(parents, "\n")
		if parent == base {
			slices.Reverse(commits)
			return commits, nil
		}
	}
}

func visitGitRange(
	ctx context.Context,
	env []string,
	dir string,
	repo Repository,
	head Commit,
	netChanges []string,
	visit func(FetchedCommit) error,
) error {
	base := *repo.ActiveCatalogCommitSHA
	commits, err := firstParentRange(ctx, env, dir, repo.CloneURL, base, head.SHA)
	if err != nil {
		return err
	}
	if len(commits) == 1 {
		return visit(FetchedCommit{Commit: head, Files: os.DirFS(dir), ChangedPaths: netChanges})
	}
	for _, sha := range commits {
		patch, err := runGit(ctx, env, "-C", dir, "diff", "--name-only", "--no-renames", "-z", base, sha, "--")
		if err != nil {
			return err
		}
		if _, err := runGit(ctx, env, "-C", dir, "checkout", "--quiet", "--detach", sha); err != nil {
			return err
		}
		commit := Commit{RepositoryID: repo.ID, SHA: sha}
		if sha == head.SHA {
			commit = head
		}
		entry := FetchedCommit{Commit: commit, ChangedPaths: splitNullTerminatedPaths(patch), Files: os.DirFS(dir)}
		if err := visit(entry); err != nil {
			return err
		}
		base = sha
	}
	return nil
}

func (r *Refresher) collectOrderedCommits(
	ctx context.Context,
	repo Repository,
	head FetchedCommit,
	result *RefreshResult,
) error {
	ordered := repo.PerCommitGit || result.Revision.Catalog.HasPerCommitDelivery()
	visit := func(commit FetchedCommit) error {
		revision := result.Revision
		if commit.Commit.SHA != head.Commit.SHA {
			checked, err := catalog.Process(commit.Files, catalog.Options{Placements: &r.placements, GateSources: &r.gateSources})
			if err != nil {
				return err
			}
			if checked.Diagnostics.HasErrors() {
				result.Ordered = append(result.Ordered, OrderedCommit{
					Commit: commit.Commit, Diagnostic: boundedRefreshDiagnostic(checked.Diagnostics.ErrorSummary()),
				})
				return nil
			}
			revision = &catalog.Revision{
				ID: r.newID(), CommitSHA: commit.Commit.SHA, CreatedAt: result.AttemptedAt, Catalog: checked.Catalog,
			}
		}
		if revision.Catalog.HasPerCommitDelivery() {
			ordered = true
			for _, target := range revision.Catalog.Targets {
				if target.Spec.HasGitDelivery(catalog.DeliveryPerCommit) && catalog.TargetAffected(target, commit.ChangedPaths) {
					result.Ordered = append(result.Ordered, OrderedCommit{
						Commit: commit.Commit, Revision: revision, ChangedPaths: commit.ChangedPaths,
					})
					break
				}
			}
		}
		return nil
	}
	if head.visitRange == nil {
		return errors.New("fetched branch does not provide a first-parent range")
	}
	err := head.visitRange(ctx, visit)
	if !ordered {
		result.Ordered = nil
		if errors.Is(err, errDivergentRange) {
			return nil
		}
	}
	return err
}
