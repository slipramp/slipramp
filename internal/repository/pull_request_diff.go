package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// PullRequestPaths compares the head to the merge base using immutable objects.
// Fetching into a bare repository needs no checkout or execution of PR files.
func (f *GitFetcher) PullRequestPaths(ctx context.Context, repo Repository, base, head string) ([]string, error) {
	if !ValidCommitSHA(base) || !ValidCommitSHA(head) {
		return nil, errors.New("invalid pull request commit")
	}
	config, err := f.credentials.gitConfigFile(repo.RefreshCredentialName)
	if err != nil {
		return nil, err
	}
	env := gitEnvironment(config)
	dir, err := os.MkdirTemp("", "slipramp-pr-diff-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err := runGit(ctx, env, "init", "--quiet", "--bare", dir); err != nil {
		return nil, err
	}
	_, err = runGit(ctx, env, "-C", dir, "fetch", "--quiet", "--no-tags", "--filter=blob:none", "--", repo.CloneURL, base, head)
	if err != nil {
		return nil, fmt.Errorf("fetch pull request commits: %w", err)
	}
	output, err := runGit(ctx, env, "-C", dir, "diff",
		"--no-ext-diff", "--name-only", "--no-renames", "-z", base+"..."+head, "--",
	)
	if err != nil {
		return nil, fmt.Errorf("compare pull request commits: %w", err)
	}
	return splitNullTerminatedPaths(output), nil
}
