package prpreview

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
)

type PathFetcher interface {
	PullRequestPaths(context.Context, repository.Repository, string, string) ([]string, error)
}

type Service struct {
	paths        PathFetcher
	fetchTimeout time.Duration
	db           Store
	runs         RunCreator
	github       *client
	secret       []byte
	publicURL    string
	wake         chan struct{}
	logger       *slog.Logger
}

func New(
	cfg Config, db Store, runs RunCreator, paths PathFetcher, fetchTimeout time.Duration, logger *slog.Logger,
) (*Service, error) {
	github, secret, err := newClient(cfg)
	if err != nil {
		return nil, err
	}
	return &Service{
		paths:        paths,
		fetchTimeout: fetchTimeout,
		db:           db,
		runs:         runs,
		github:       github,
		secret:       secret,
		publicURL:    strings.TrimRight(cfg.PublicURL, "/"),
		wake:         make(chan struct{}, 1),
		logger:       logger.With("component", "pull-request-previews"),
	}, nil
}

// ServeHTTP verifies a GitHub delivery before waking discovery. The worker reads
// the current PR from GitHub and computes the diff from its confirmed commits.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sig, ok := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
	expected, err := hex.DecodeString(sig)
	if !ok || err != nil || len(expected) != sha256.Size {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	mac := hmac.New(sha256.New, s.secret)
	if _, err := io.Copy(mac, http.MaxBytesReader(w, r.Body, 25<<20)); err != nil {
		http.Error(w, "invalid delivery", http.StatusBadRequest)
		return
	}
	if !hmac.Equal(mac.Sum(nil), expected) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	if r.Header.Get("X-GitHub-Event") == "pull_request" {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Service) Run(ctx context.Context) {
	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	var nextScan time.Time
	for ctx.Err() == nil {
		select {
		case <-s.wake:
			nextScan = time.Time{}
		default:
		}
		if !time.Now().Before(nextScan) {
			if err := s.discover(ctx); err != nil && ctx.Err() == nil {
				s.logger.ErrorContext(ctx, "discover pull requests", "error", err)
			}
			nextScan = time.Now().Add(2 * time.Minute)
		}
		if err := s.deliver(ctx); err != nil && ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "deliver pull request previews", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
	}
}

func (s *Service) discover(ctx context.Context) error {
	repos, err := s.db.ListRepositories(ctx)
	if err != nil {
		return err
	}
	type branchKey struct{ name, branch string }
	registrations := map[branchKey]int{}
	for _, repo := range repos {
		registrations[branchKey{githubName(repo.CloneURL), repo.Branch}]++
	}
	for _, repo := range repos {
		name := githubName(repo.CloneURL)
		if name == "" || repo.ActiveCatalogCommitSHA == nil {
			continue
		}
		if registrations[branchKey{name, repo.Branch}] > 1 {
			s.logger.ErrorContext(ctx, "ambiguous GitHub preview Repository registration", "repository", repo.ID, "branch", repo.Branch)
			continue
		}
		if err := s.discoverRepository(ctx, repo, name); err != nil {
			s.logger.ErrorContext(ctx, "reconcile GitHub repository", "repository", repo.ID, "error", err)
		}
	}
	return nil
}

func optedIn(rev catalog.Revision) bool {
	for _, t := range rev.Catalog.Targets {
		for _, a := range t.Spec.Actions {
			for _, trigger := range a.Triggers {
				if trigger.PullRequest != nil {
					return true
				}
			}
		}
	}
	return false
}

func (s *Service) discoverRepository(ctx context.Context, repo repository.Repository, name string) error {
	rev, err := s.db.GetActiveCatalogRevision(ctx, repo.ID)
	if err != nil {
		return err
	}
	tracked, err := s.db.OpenPreviews(ctx, repo.ID)
	if err != nil {
		return err
	}
	enabled := optedIn(rev)
	if len(tracked) == 0 && !enabled {
		return nil
	}
	token, err := s.github.token(ctx, name, 0)
	if err != nil {
		return err
	}
	open := map[int]pull{}
	list := "/repos/" + name + "/pulls?state=open&base=" + url.QueryEscape(repo.Branch)
	err = pages(ctx, s.github, token, list, func(pr pull) {
		if eligible(pr, name, repo.Branch) {
			open[pr.Number] = pr
		}
	})
	if err != nil {
		return err
	}
	known := map[int]Preview{}
	for _, p := range tracked {
		known[p.Number] = p
		if _, ok := open[p.Number]; !ok {
			// Confirm the absence independently of pagination while other PRs change.
			var pr pull
			path := fmt.Sprintf("/repos/%s/pulls/%d", name, p.Number)
			if err := s.github.call(ctx, token, "GET", path, nil, &pr); err != nil {
				s.logger.ErrorContext(ctx, "verify tracked pull request", "repository", repo.ID, "number", p.Number, "error", err)
				continue
			}
			if eligible(pr, name, repo.Branch) {
				open[p.Number] = pr
				continue
			}
			p.Closed = true
			if err := s.db.ReplacePreview(ctx, p, nil); err != nil {
				return err
			}
		}
	}
	for _, pr := range open {
		previous, exists := known[pr.Number]
		if !enabled && !exists {
			continue
		}
		sameCommits := previous.HeadSHA == pr.Head.SHA && previous.BaseSHA == pr.Base.SHA
		if exists && sameCommits && previous.RevisionID == rev.ID && previous.Notice == "" {
			continue
		}
		if err := s.match(ctx, repo, rev, name, token, pr); err != nil {
			s.logger.ErrorContext(ctx, "match pull request", "repository", repo.ID, "number", pr.Number, "error", err)
		}
	}
	return nil
}

func eligible(pr pull, name, branch string) bool {
	trusted := pr.Association == "OWNER" || pr.Association == "MEMBER" || pr.Association == "COLLABORATOR"
	sameRepo := pr.Base.Repo.ID > 0 && pr.Head.Repo.ID == pr.Base.Repo.ID && strings.EqualFold(pr.Base.Repo.FullName, name)
	return trusted && sameRepo && pr.Number > 0 && pr.State == "open" && pr.Base.Ref == branch &&
		repository.ValidCommitSHA(pr.Head.SHA) && repository.ValidCommitSHA(pr.Base.SHA)
}

func (s *Service) match(
	ctx context.Context, repo repository.Repository, rev catalog.Revision, name, token string, listed pull,
) error {
	path := fmt.Sprintf("/repos/%s/pulls/%d", name, listed.Number)
	var pr pull
	if err := s.github.call(ctx, token, "GET", path, nil, &pr); err != nil {
		return err
	}
	if !eligible(pr, name, repo.Branch) || pr.Number != listed.Number {
		return nil
	}
	p := Preview{
		RepositoryID: repo.ID,
		Number:       pr.Number,
		FullName:     name,
		GitHubID:     pr.Base.Repo.ID,
		BaseSHA:      pr.Base.SHA,
		HeadSHA:      pr.Head.SHA,
		RevisionID:   rev.ID,
	}
	if pr.Base.SHA != rev.CommitSHA {
		p.Notice = "Waiting for the base catalog."
		return s.db.ReplacePreview(ctx, p, nil)
	}
	p.Notice = "Matching changed files."
	if err := s.db.ReplacePreview(ctx, p, nil); err != nil {
		return err
	}
	fetchCtx, cancel := context.WithTimeout(ctx, s.fetchTimeout)
	paths, err := s.paths.PullRequestPaths(fetchCtx, repo, pr.Base.SHA, pr.Head.SHA)
	cancel()
	if err != nil {
		p.Notice = "Could not compare the PR commits. Slipramp will retry."
		p.Announce = true
		return errors.Join(err, s.db.ReplacePreview(ctx, p, nil))
	}
	var current pull
	if err := s.github.call(ctx, token, "GET", path, nil, &current); err != nil {
		return err
	}
	if !eligible(current, name, repo.Branch) || pr.Base != current.Base || pr.Head != current.Head {
		return nil
	}
	matches, err := requests(ctx, s.db, repo.ID, rev, paths)
	if err != nil {
		return err
	}
	p.Notice = ""
	return s.db.ReplacePreview(ctx, p, matches)
}

func (s *Service) deliver(ctx context.Context) error {
	pending, err := s.db.PendingPreviews(ctx)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if err := s.deliverPreview(ctx, p); err != nil {
			s.logger.ErrorContext(ctx, "deliver preview", "repository", p.RepositoryID, "number", p.Number, "error", err)
			if err := s.db.DelayPreview(ctx, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) deliverPreview(ctx context.Context, p Preview) error {
	rows, err := s.db.PreviewResults(ctx, p)
	if err != nil {
		return err
	}
	for i, r := range rows {
		if r.RunID != nil || r.Status == "creation failed" {
			continue
		}
		if p.Closed {
			rows[i].Status = "canceled"
			continue
		}
		if !r.Eligible {
			continue
		}
		created, err := s.runs.CreateRun(ctx, r.request(p))
		if err != nil {
			permanent := errors.Is(err, run.ErrInvalidRequest) || errors.Is(err, run.ErrInvalidParameters) ||
				errors.Is(err, run.ErrTargetNotFound) || errors.Is(err, run.ErrPlacementNotFound)
			s.logger.ErrorContext(ctx, "create preview Run", "delivery", r.ID, "error", err)
			failed, recordErr := s.db.FailPreviewAction(ctx, r.ID, permanent)
			if recordErr != nil {
				return recordErr
			}
			if failed {
				rows[i].Status = "creation failed"
			}
			continue
		}
		rows[i].RunID = &created.ID
		rows[i].Status = string(created.Phase)
	}
	body, final := comment(p, rows, s.publicURL)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	id := p.CommentID
	if digest != p.PublishedDigest || id == 0 {
		id, err = s.github.publish(ctx, p, body)
		if err != nil {
			return err
		}
	}
	return s.db.RecordPreviewComment(ctx, p, id, digest, final)
}
