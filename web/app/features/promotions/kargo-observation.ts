import type { PromotionProjectStage } from "~/api/generated";

export const kargoObservationWarningThresholdMilliseconds = 60_000;

export function kargoObservationIsLate(value: string, now = new Date()) {
  const observedAt = new Date(value).getTime();
  if (!Number.isFinite(observedAt)) return false;

  return now.getTime() - observedAt > kargoObservationWarningThresholdMilliseconds;
}

export function stageAutoPromotionPresentation(
  stage: Pick<PromotionProjectStage, "autoPromotionEnabled" | "observationStale">,
) {
  const state = stage.autoPromotionEnabled ? "Enabled" : "Disabled";
  return {
    color: stage.autoPromotionEnabled && !stage.observationStale ? "green" : "gray",
    label: stage.observationStale ? `${state} (stale)` : state,
  };
}
