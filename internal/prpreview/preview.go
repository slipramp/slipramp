// Package prpreview reconciles GitHub pull requests with ordinary preview Runs.
package prpreview

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/runreport/infrastructure"
)

type Preview struct {
	RepositoryID     uuid.UUID
	Number           int
	FullName         string
	GitHubID         int64
	BaseSHA, HeadSHA string
	RevisionID       uuid.UUID
	Announce         bool
	Closed           bool
	Notice           string
	CommentID        int64
	PublishedDigest  string
}

type Action struct {
	ID, TargetID          uuid.UUID
	Target, Name, Trigger string
	Parameters            map[string]any
}

type Result struct {
	Action
	RunID       *uuid.UUID
	Eligible    bool
	Status      string
	ReportCount int
	Counts      *infrastructure.InfrastructureActionCounts
}

type Store interface {
	ListRepositories(context.Context) ([]repository.Repository, error)
	GetActiveCatalogRevision(context.Context, uuid.UUID) (catalog.Revision, error)
	GetActiveTargetByName(context.Context, uuid.UUID, string) (catalog.TargetSummary, error)
	OpenPreviews(context.Context, uuid.UUID) ([]Preview, error)
	ReplacePreview(context.Context, Preview, []Action) error
	PendingPreviews(context.Context) ([]Preview, error)
	PreviewResults(context.Context, Preview) ([]Result, error)
	RecordPreviewComment(context.Context, Preview, int64, string, bool) error
	FailPreviewAction(context.Context, uuid.UUID, bool) (bool, error)
	DelayPreview(context.Context, Preview) error
}

type RunCreator interface {
	CreateRun(context.Context, run.CreateRequest) (run.Run, error)
}

func requests(ctx context.Context, db Store, repo uuid.UUID, rev catalog.Revision, paths []string) ([]Action, error) {
	var actions []Action
	for _, t := range rev.Catalog.Targets {
		if !catalog.TargetAffected(t, paths) {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(t.Spec.Actions)) {
			for _, trigger := range t.Spec.Actions[name].Triggers {
				if trigger.PullRequest == nil {
					continue
				}
				target, err := db.GetActiveTargetByName(ctx, repo, t.Metadata.Name)
				if err != nil {
					return nil, err
				}
				if target.CatalogRevisionID != rev.ID {
					return nil, fmt.Errorf("catalog changed during preview matching")
				}
				actions = append(actions, Action{
					ID:         uuid.New(),
					TargetID:   target.ID,
					Target:     t.Metadata.Name,
					Name:       name,
					Trigger:    trigger.Name,
					Parameters: trigger.Parameters,
				})
			}
		}
	}
	return actions, nil
}

func (a Action) request(p Preview) run.CreateRequest {
	key := a.ID.String()
	return run.CreateRequest{
		TargetID:          a.TargetID,
		ActionName:        a.Name,
		Parameters:        a.Parameters,
		CatalogRevisionID: &p.RevisionID,
		IdempotencyKey:    &key,
		Source: run.Source{
			Type: run.SourceTypePullRequest, PullRequest: &run.PullRequestRunSource{
				TriggerName: a.Trigger,
				Number:      p.Number,
				BaseSHA:     p.BaseSHA,
				HeadSHA:     p.HeadSHA,
				DeliveryID:  a.ID,
			},
		},
	}
}

func marker(p Preview) string {
	return fmt.Sprintf("<!-- slipramp-preview:%d:%d -->", p.GitHubID, p.Number)
}

func comment(p Preview, rows []Result, publicURL string) (string, bool) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n### Slipramp preview · `%.12s`\n\n", marker(p), p.HeadSHA)
	if p.Closed {
		b.WriteString("Preview closed.\n\n")
	}
	if p.Notice != "" {
		b.WriteString(p.Notice + "\n")
		return b.String(), true
	}
	if len(rows) == 0 {
		b.WriteString("No affected preview Targets.\n")
		return b.String(), true
	}
	b.WriteString("| Target / Action | Run | Resource changes |\n|---|---|---|\n")
	terminal := true
	omitted := 0
	for _, r := range rows {
		status := r.Status
		summary := "—"
		switch status {
		case "succeeded":
			summary = "Summary unavailable"
			if r.ReportCount > 1 {
				summary = fmt.Sprintf("%d plan reports · see Run", r.ReportCount)
			}
			if c := r.Counts; c != nil {
				summary = fmt.Sprintf("%d create, %d update, %d replace, %d delete", c.Create, c.Update, c.Replace, c.Delete)
				if c.Forget > 0 {
					summary += fmt.Sprintf(", %d forget", c.Forget)
				}
				if c.Read > 0 {
					summary += fmt.Sprintf(", %d read", c.Read)
				}
			}
		case "canceled", "failed", "timed-out", "creation failed":
		default:
			terminal = false
		}
		if r.RunID != nil {
			status = fmt.Sprintf("[%s](%s/runs/%s)", status, publicURL, r.RunID.String())
		}
		row := fmt.Sprintf("| `%s` / `%s` | %s | %s |\n", r.Target, r.Name, status, summary)
		if b.Len()+len(row) > 60000 {
			omitted++
			continue
		}
		b.WriteString(row)
	}
	if omitted > 0 {
		fmt.Fprintf(&b, "\n%d more previews. [Run history](%s/runs?repositoryId=%s&source=pull-request)\n", omitted, publicURL, p.RepositoryID)
	}
	return b.String(), terminal
}
