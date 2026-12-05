package controller

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
)

type kargoStageSnapshotterFunc func(context.Context) (api.KargoStageSnapshot, error)

func (f kargoStageSnapshotterFunc) Snapshot(ctx context.Context) (api.KargoStageSnapshot, error) {
	return f(ctx)
}

type kargoStageSnapshotReporterFunc func(context.Context, string, api.KargoStageSnapshot) error

func (f kargoStageSnapshotReporterFunc) ReplaceKargoStageSnapshot(
	ctx context.Context,
	integration string,
	snapshot api.KargoStageSnapshot,
) error {
	return f(ctx, integration, snapshot)
}

func TestKargoStageObserverRetries(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name             string
		snapshotErr      error
		reportErr        error
		wantObservations int
		wantReports      int
	}{
		{
			name: "discard partial observation", snapshotErr: errors.New("namespace listing failed"),
			wantObservations: 2, wantReports: 1,
		},
		{
			name: "resend snapshot after ambiguous report", reportErr: errors.New("ambiguous network failure"),
			wantObservations: 1, wantReports: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Allow the initial attempt and one retry on the production interval.
				ctx, cancel := context.WithTimeout(t.Context(), kargoStageObservationPeriod+time.Second)
				defer cancel()
				complete := api.KargoStageSnapshot{
					SnapshotID: uuid.New(), ObservedAt: time.Now(),
					Stages: []api.PromotionStageObservation{{Project: "kargo-core", Name: "external-dns-prod"}},
				}
				observations, reports := 0, 0
				observer := &kargoStageObserver{
					integration: "prod",
					snapshotter: kargoStageSnapshotterFunc(func(context.Context) (api.KargoStageSnapshot, error) {
						observations++
						if observations == 1 && tc.snapshotErr != nil {
							partial := complete
							partial.Stages = nil
							return partial, tc.snapshotErr
						}
						return complete, nil
					}),
					reporter: kargoStageSnapshotReporterFunc(func(
						_ context.Context, integration string, got api.KargoStageSnapshot,
					) error {
						reports++
						if integration != "prod" || !reflect.DeepEqual(got, complete) {
							t.Fatalf("report %d = %q %+v, want prod %+v", reports, integration, got, complete)
						}
						if reports == 1 {
							return tc.reportErr
						}
						return nil
					}),
					logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
				}
				if err := observer.Run(ctx); err != nil {
					t.Fatal(err)
				}
				if observations != tc.wantObservations || reports != tc.wantReports {
					t.Errorf("observations = %d, reports = %d, want %d and %d",
						observations, reports, tc.wantObservations, tc.wantReports)
				}
			})
		})
	}
}
