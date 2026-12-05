package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/slipramp/slipramp/internal/prpreview"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/runreport/infrastructure"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

func previews(rows []storedb.PullRequestPreview, err error) ([]prpreview.Preview, error) {
	if err != nil {
		return nil, err
	}
	results := make([]prpreview.Preview, 0, len(rows))
	for _, r := range rows {
		results = append(results, prpreview.Preview{
			RepositoryID:    r.RepositoryID.Bytes,
			Number:          int(r.Number),
			FullName:        r.FullName,
			GitHubID:        r.GithubID,
			BaseSHA:         r.BaseSha,
			HeadSHA:         r.HeadSha,
			RevisionID:      r.CatalogRevisionID.Bytes,
			Closed:          r.Closed,
			Notice:          r.Notice,
			CommentID:       r.CommentID,
			PublishedDigest: r.PublishedDigest,
		})
	}
	return results, nil
}

func (d *Database) OpenPreviews(ctx context.Context, repo uuid.UUID) ([]prpreview.Preview, error) {
	return previews(d.queries.OpenPreviews(ctx, databaseUUID(repo)))
}

func (d *Database) PendingPreviews(ctx context.Context) ([]prpreview.Preview, error) {
	return previews(d.queries.PendingPreviews(ctx))
}

func (d *Database) ReplacePreview(ctx context.Context, p prpreview.Preview, actions []prpreview.Action) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		q := d.queries.WithTx(tx)
		repo := databaseUUID(p.RepositoryID)
		number := int32(p.Number)
		changed, err := q.ReplacePreview(ctx, storedb.ReplacePreviewParams{
			RepositoryID:      repo,
			Number:            number,
			FullName:          p.FullName,
			GithubID:          p.GitHubID,
			BaseSha:           p.BaseSHA,
			HeadSha:           p.HeadSHA,
			CatalogRevisionID: databaseUUID(p.RevisionID),
			Closed:            p.Closed,
			Notice:            p.Notice,
			Announce:          len(actions) > 0 || p.Announce,
		})
		if err != nil || changed == 0 {
			return err
		}
		if err := q.CancelQueuedPreviews(ctx, storedb.CancelQueuedPreviewsParams{RepositoryID: repo, Number: number}); err != nil {
			return err
		}
		if p.Closed {
			return nil
		}
		if err := q.ClearPreviewActions(ctx, storedb.ClearPreviewActionsParams{RepositoryID: repo, Number: number}); err != nil {
			return err
		}
		for _, a := range actions {
			params, err := json.Marshal(a.Parameters)
			if err != nil {
				return err
			}
			if err := q.AddPreviewAction(ctx, storedb.AddPreviewActionParams{
				ID:           databaseUUID(a.ID),
				RepositoryID: repo,
				Number:       number,
				TargetID:     databaseUUID(a.TargetID),
				TargetName:   a.Target,
				ActionName:   a.Name,
				TriggerName:  a.Trigger,
				Parameters:   params,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func linkPreviewRun(ctx context.Context, q *storedb.Queries, r run.Run) error {
	pr := r.Source.PullRequest
	if pr == nil {
		return nil
	}
	changed, err := q.LinkPreviewRun(ctx, storedb.LinkPreviewRunParams{
		ID:                databaseUUID(pr.DeliveryID),
		RunID:             databaseUUID(r.ID),
		RepositoryID:      databaseUUID(r.RepositoryID),
		Number:            int32(pr.Number),
		TargetID:          databaseUUID(r.TargetID),
		ActionName:        r.ActionName,
		TriggerName:       pr.TriggerName,
		CatalogRevisionID: databaseUUID(r.CatalogRevisionID),
		HeadSha:           r.CommitSHA,
	})
	if err != nil {
		return err
	}
	if changed != 1 {
		return errors.New("pull request preview is no longer eligible")
	}
	return nil
}

func (d *Database) PreviewResults(ctx context.Context, p prpreview.Preview) ([]prpreview.Result, error) {
	rows, err := d.queries.PreviewResults(ctx, storedb.PreviewResultsParams{RepositoryID: databaseUUID(p.RepositoryID), Number: int32(p.Number)})
	if err != nil {
		return nil, err
	}
	results := make([]prpreview.Result, 0, len(rows))
	for _, r := range rows {
		action := prpreview.Action{
			ID:       r.ID.Bytes,
			TargetID: r.TargetID.Bytes,
			Target:   r.TargetName,
			Name:     r.ActionName,
			Trigger:  r.TriggerName,
		}
		item := prpreview.Result{Action: action, RunID: applicationUUID(r.RunID), Status: r.Status, Eligible: r.Eligible}
		if err := json.Unmarshal(r.Parameters, &item.Parameters); err != nil {
			return nil, err
		}
		if len(r.Summary) > 0 {
			var counts []infrastructure.InfrastructureActionCounts
			if err := json.Unmarshal(r.Summary, &counts); err != nil {
				return nil, err
			}
			item.ReportCount = len(counts)
			if len(counts) == 1 {
				item.Counts = &counts[0]
			}
		}
		results = append(results, item)
	}
	return results, nil
}

func (d *Database) FailPreviewAction(ctx context.Context, id uuid.UUID, permanent bool) (bool, error) {
	return d.queries.FailPreviewAction(ctx, storedb.FailPreviewActionParams{ID: databaseUUID(id), Permanent: permanent})
}

func (d *Database) RecordPreviewComment(ctx context.Context, p prpreview.Preview, id int64, digest string, final bool) error {
	return d.queries.RecordPreviewComment(ctx, storedb.RecordPreviewCommentParams{
		RepositoryID:    databaseUUID(p.RepositoryID),
		Number:          int32(p.Number),
		CommentID:       id,
		PublishedDigest: digest,
		PublishedFinal:  final,
	})
}

func (d *Database) DelayPreview(ctx context.Context, p prpreview.Preview) error {
	return d.queries.DelayPreview(ctx, storedb.DelayPreviewParams{RepositoryID: databaseUUID(p.RepositoryID), Number: int32(p.Number)})
}
