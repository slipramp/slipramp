package store

import (
	"errors"
	"testing"
	"time"

	"github.com/slipramp/slipramp/internal/cancellation"
	"github.com/slipramp/slipramp/internal/promotion"
)

func TestCancelUndispatchedPromotionIntegration(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	fixture := newPromotionIntegrationFixture(t, now)
	record := createDispatchablePromotion(t, fixture, now.Add(2*time.Minute))
	at := record.CreatedAt.Add(time.Second)
	for _, attempt := range []time.Time{at, at.Add(time.Minute)} {
		got, _, err := fixture.database.CancelPromotion(fixture.ctx, record.ID, attempt, fixture.actor)
		if err != nil {
			t.Fatal(err)
		}
		if got.CancellationState() != cancellation.Completed || !got.Cancellation.RequestedAt.Equal(at) ||
			got.Cancellation.RequestedBy.PrincipalID != fixture.actor.PrincipalID || got.KargoExecution.Outcome != nil ||
			got.Lifecycle.State != promotion.LifecycleApproved {
			t.Fatalf("unexpected canceled Promotion: %#v", got)
		}
	}
	_, err := fixture.database.claimPromotionCreationAt(fixture.ctx, promotion.CreationDispatchClaim{
		ClusterName:            fixture.stage.ClusterName,
		GateEvaluatorProcessID: fixture.principal.ID,
		ClaimedAt:              at.Add(time.Hour),
		RetryDelays:            []time.Duration{time.Minute},
		ExhaustedMessage:       "delivery failed",
	})
	if !errors.Is(err, promotion.ErrNoCreationDispatch) {
		t.Fatalf("canceled creation claim = %v", err)
	}
}

func TestPromotionCancellationDuringPreparationIntegration(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	fixture := newPromotionIntegrationFixture(t, now)
	preparation := preparePromotionForCompletion(t, fixture, "cancel-preparing", now.Add(2*time.Minute))
	at := preparation.completedAt
	record, _, err := fixture.database.CancelPromotion(fixture.ctx, preparation.record.ID, at, fixture.actor)
	if err != nil || record.CancellationState() != cancellation.Requested {
		t.Fatalf("request cancellation during preparation: %v, %v", record.CancellationState(), err)
	}
	linked, err := fixture.database.GetRun(fixture.ctx, preparation.runID)
	if err != nil || linked.CanceledBy == nil || linked.CanceledBy.PrincipalID != fixture.actor.PrincipalID ||
		linked.CancellationRequestedAt == nil || !linked.CancellationRequestedAt.Equal(at) {
		t.Fatalf("linked Run cancellation: %#v, %v", linked.CancellationRequestedAt, err)
	}
	_, err = fixture.database.GetPromotionWithFinishedPreparation(fixture.ctx, at)
	if !errors.Is(err, promotion.ErrNoPreparationWork) {
		t.Fatalf("canceled preparation remained eligible: %v", err)
	}
	claimed, err := fixture.database.ClaimPromotionCancellation(fixture.ctx, fixture.stage.ClusterName, at, at.Add(time.Minute))
	if err != nil || claimed.ID != record.ID {
		t.Fatalf("claim cancellation: %v", err)
	}
	outcome := promotion.KargoPhaseSucceeded
	record, err = fixture.database.ReportPromotionReconciliation(fixture.ctx, promotion.ReconciliationReport{
		PromotionID: record.ID, ClusterName: fixture.stage.ClusterName, KargoName: record.ExternalPromotionID,
		KargoUID: "observed-uid", Phase: &outcome, ObservedAt: at.Add(time.Second),
	})
	if err != nil || record.CancellationState() != cancellation.Overtaken || record.Lifecycle.State != promotion.LifecyclePreparing {
		t.Fatalf("record competing Kargo outcome: %v, %v", record.CancellationState(), err)
	}
}

func TestBlockedPromotionCancellationIntegration(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	fixture := newPromotionIntegrationFixture(t, now)
	ctx, db := fixture.ctx, fixture.database
	cluster := fixture.stage.ClusterName
	request := fixture.acceptance(t, fixture.request("conflicting-promotion"), now.Add(time.Minute))
	record, err := db.AcceptPromotionRequest(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	at := record.CreatedAt.Add(time.Second)
	reason := "Kargo Promotion has a different slipramp.com/promotion-id."
	conflict := promotion.ReconciliationReport{
		PromotionID: record.ID, ClusterName: cluster, KargoName: record.ExternalPromotionID,
		ObservedAt: at.Add(time.Second), CancellationConflict: &reason,
	}
	if _, err := db.ReportPromotionReconciliation(ctx, conflict); !errors.Is(err, promotion.ErrReconciliationConflict) {
		t.Fatalf("conflict without a cancellation request = %v", err)
	}
	if _, _, err := db.CancelPromotion(ctx, record.ID, at, fixture.actor); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimPromotionCancellation(ctx, cluster, at, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := db.ReportPromotionReconciliation(ctx, conflict)
		if err != nil || got.CancellationState() != cancellation.Blocked || got.Cancellation.BlockedReason == nil ||
			*got.Cancellation.BlockedReason != reason || got.KargoExecution.PromotionUID != nil ||
			got.KargoExecution.Outcome != nil || got.Lifecycle.State != record.Lifecycle.State {
			t.Fatalf("blocked cancellation = %#v, %v", got, err)
		}
	}
	later := at.Add(time.Hour)
	if _, err := db.ClaimPromotionCancellation(ctx, cluster, later, later.Add(time.Minute)); !errors.Is(err, promotion.ErrNoCancellation) {
		t.Fatalf("blocked cancellation remained scheduled: %v", err)
	}
	for state, count := range map[cancellation.State]int{cancellation.Blocked: 1, cancellation.Requested: 0} {
		page, err := db.ListPromotionReviews(ctx, promotion.PromotionListFilter{CancellationState: state, Limit: 10})
		if err != nil || page.Total != count || len(page.Items) != count {
			t.Fatalf("filter %s returned %d of %d, %v", state, len(page.Items), page.Total, err)
		}
	}
	retried, _, err := db.CancelPromotion(ctx, record.ID, later, fixture.actor)
	if err != nil || retried.CancellationState() != cancellation.Requested || retried.Cancellation.BlockedReason != nil ||
		!retried.Cancellation.RequestedAt.Equal(at) || retried.Cancellation.RequestedBy.PrincipalID != fixture.actor.PrincipalID {
		t.Fatalf("retry = %#v, %v", retried.Cancellation, err)
	}
	if claimed, err := db.ClaimPromotionCancellation(ctx, cluster, later, later.Add(time.Minute)); err != nil || claimed.ID != record.ID {
		t.Fatalf("retry claim = %v, %v", claimed.ID, err)
	}
	terminal := promotion.ReconciliationReport{
		PromotionID: record.ID, ClusterName: cluster, KargoName: record.ExternalPromotionID,
		KargoUID: "verified-uid", Phase: new(promotion.KargoPhaseAborted),
		CancellationAcknowledged: true, ObservedAt: later.Add(time.Second),
	}
	for _, report := range []promotion.ReconciliationReport{terminal, conflict} {
		got, err := db.ReportPromotionReconciliation(ctx, report)
		if err != nil || got.CancellationState() != cancellation.Completed || got.Cancellation.BlockedReason != nil {
			t.Fatalf("terminal cancellation = %#v, %v", got.Cancellation, err)
		}
	}
}

func TestCancelPromotionWithUnreportedCreationIntegration(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	fixture := newPromotionIntegrationFixture(t, now)
	ctx, database := fixture.ctx, fixture.database
	record := createDispatchablePromotion(t, fixture, now.Add(2*time.Minute))
	at := record.CreatedAt.Add(time.Second)
	_, err := database.claimPromotionCreationAt(ctx, promotion.CreationDispatchClaim{
		ClusterName:            fixture.stage.ClusterName,
		GateEvaluatorProcessID: fixture.principal.ID,
		ClaimedAt:              at,
		RetryDelays:            []time.Duration{time.Minute},
		ExhaustedMessage:       "delivery failed",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Admission assigned a different object name. A callback can race both the
	// creation receipt and the operator's cancellation request.
	name := "admitted-name"
	callback := fixture.acceptance(t, fixture.request(name), at.Add(time.Second))
	if _, err := database.AcceptPromotionRequest(ctx, callback); !errors.Is(err, promotion.ErrCreationIdentityPending) {
		t.Fatalf("callback before receipt: %v", err)
	}
	if _, _, err := database.CancelPromotion(ctx, record.ID, at.Add(2*time.Second), fixture.actor); err != nil {
		t.Fatal(err)
	}
	report := promotion.CreationDispatchReport{
		PromotionID: record.ID,
		ClusterName: fixture.stage.ClusterName,
		Attempt:     1,
		Result:      promotion.CreationDispatchAbsent,
		ReportedAt:  at.Add(3 * time.Second),
	}
	absent, err := database.ReportPromotionCreation(ctx, report)
	if err != nil || absent.CancellationState() != cancellation.Completed {
		t.Fatalf("confirm missing object: %v, %v", absent.CancellationState(), err)
	}
	report.Result = promotion.CreationDispatchCreated
	report.KargoName = &name
	report.KargoUID = new("recovered-uid")
	report.ReportedAt = at.Add(4 * time.Second)
	recovered, err := database.ReportPromotionCreation(ctx, report)
	if err != nil || recovered.CancellationState() != cancellation.Requested || recovered.ExternalPromotionID != name {
		t.Fatalf("late receipt: %v, %v", recovered.CancellationState(), err)
	}
	callback.AcceptedAt = at.Add(5 * time.Second)
	repeated, err := database.AcceptPromotionRequest(ctx, callback)
	if err != nil || repeated.ID != record.ID || repeated.CancellationState() != cancellation.Requested {
		t.Fatalf("callback matched Promotion %s: %v", repeated.ID, err)
	}
}
