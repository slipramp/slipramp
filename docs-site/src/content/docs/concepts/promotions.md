---
title: Promotions
description: Promote exact Kargo Freight with optional Slipramp review and previews.
---

Slipramp inventories every Kargo Stage in a namespace assigned to a configured
integration. Every non-control-flow Stage can be promoted when Kargo reports
exact eligible Freight. The Stage does not need Slipramp annotations, a mapped
Repository, an inferred environment, or a known branch.

Native promotion snapshots the Stage name and Kubernetes UID, the selected
Freight, requesting operator, and effective policy. Slipramp then asks the
responsible Controller to create a Kargo Promotion using only Stage and Freight
identity. Kargo remains responsible for admission, its promotion template,
verification, promotion windows, rendering, and downstream reconciliation.

## Compare image versions

In Pipelines, Stage details, and the Promotion dialog, hover over or focus
the 12-character digest to see the full value. For images from the same
Warehouse and repository, **Image rebuild** means the tag matches and Kargo
reported two different digests. **Application upgrade** means the tags differ.
A tag can also move to an existing image, and a tag change can be a rollback.
Check the digests to identify the exact builds. Freight alignment still uses
the Kargo origin and Freight name.

## Optional enrichment

Stage annotations and Server review configuration can add a resolved
Repository, Application, environment, target branch, and source paths. Complete
enrichment enables Slipramp change review, Git and Argo CD previews, links, and
branch-drift information. These are separate capabilities: missing enrichment
does not disable native promotion.

The default policy is `automatic`. An operator-created automatic Promotion is
approved immediately; Kargo object delivery and Kargo's eventual outcome remain
separate status facts. The callback used by review-oriented Kargo templates is
optional for automatic Promotions.

Before the first creation delivery of an automatic Promotion, Slipramp checks
global and destination Stage locks and weekly windows together with any
repository Gates attached to the Stage. Review-required Promotions can reach
Kargo for preparation and check those Gates on the approved callback.
Kargo-originated Promotions that call Slipramp use the same callback check.
Open **Details** on the Promotion to see the scope, policy version, and
observation for each Gate. After release you can inspect the frozen evidence
and any override used, including who recorded it and why.
Promotions that run entirely in Kargo bypass Slipramp Gates.

Open a Stage’s **Gates** tab to see its repository Gate attachments and the
global and Stage release policies. Operators can create or release a Stage lock
and edit the weekly schedule there. Administrators manage installation-wide
policy under **Administer → Global Gates**. An active global lock also appears
across signed-in pages with its reason, actor, and expiry.

## Requiring review temporarily

Select the Stage’s **Auto** or **Review required** badge, then select
**Review required** to see the duration options. Choose **1 hour**, **4 hours**,
**24 hours**, or **1 week**, then select **Save policy**. The duration starts
when you save. You can also choose **Custom** to set an end time in UTC or
**No expiry** to require review until you change the policy.

When the review period ends, new Promotions use **Automatic**. Promotions
already awaiting review still need a decision.

You can select **Review required** only when the Stage has complete review
context. If a Stage loses that context, Slipramp preserves the policy and
blocks new Promotions while review is required. An operator can restore the
context or switch to **Automatic** before the review period ends.

## Reading Promotion status

A Promotion shows the following facts.

- Review state records automatic approval or the preparation, pending, and
  operator-decision lifecycle.
- Creation delivery shows whether a Slipramp-originated Kargo object is waiting,
  delivered, stopped by cancellation, or terminally failed.
- Kargo execution reports reconciliation and the exact terminal `Succeeded`,
  `Failed`, `Errored`, or `Aborted` phase.
- Cancellation records who requested it, when, and whether it is waiting,
  blocked, completed, or overtaken by another outcome.

A failed Kargo execution does not rewrite an automatic approval as a review
failure. A native Promotion without review context also omits Repository,
branch, and preview sections instead of displaying placeholder values.

## Canceling a Promotion

Open the Promotion and choose **Cancel Promotion**. This stops pending review
and gate work and asks any linked preparation Run to cancel. If delivery has
never started, the Promotion shows **Canceled** immediately. An active Kargo
Promotion shows **Canceling** while the Controller requests an abort and waits
for Kargo's result. If Kargo finishes first, Slipramp shows its actual outcome
alongside the cancellation request.

Cancellation preserves earlier decisions and any changes Kargo steps already
made. The Promotion detail shows the Kargo outcome once verified.

### Cancellation blocked

If the Controller cannot verify the Kargo Promotion's identity, Slipramp
stops automatic cancellation attempts and shows the conflict on the
Promotion. Use the **Cancellation blocked** filter to find these requests.

1. Open the Promotion in Kargo. Check its project, Stage, Kubernetes UID,
   and `slipramp.com/promotion-id` annotation against the Slipramp record.
2. If another Slipramp installation owns the object, check which Server
   receives the Stage's callback. Use the owning installation to manage the
   object. Do not change another installation's annotation to force an abort.
3. Once the identity conflict is resolved, choose **Retry cancellation**.
   The Controller checks ownership again. If Kargo already finished, Slipramp
   records the verified outcome.
