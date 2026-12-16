import type {
  PromotionPolicyMode,
  PromotionStageCapabilities,
  PromotionStagePolicy,
  PromotionStagePolicyUpdate,
} from "~/api/generated";
import { formValue, optionalFormValue } from "../../shared/form-data.ts";

export const reviewDurations = [
  { value: "1h", label: "1 hour", hours: 1 },
  { value: "4h", label: "4 hours", hours: 4 },
  { value: "24h", label: "24 hours", hours: 24 },
  { value: "1w", label: "1 week", hours: 7 * 24 },
  { value: "custom", label: "Custom" },
  { value: "indefinite", label: "No expiry" },
] as const;

export type ReviewDuration = (typeof reviewDurations)[number]["value"];

export function reviewExpiry(duration: string, customExpiry: string | undefined, now: number) {
  if (duration === "custom") {
    return customExpiry && Number.isFinite(Date.parse(customExpiry)) ? customExpiry : undefined;
  }
  const preset = reviewDurations.find((item) => item.value === duration);
  if (!preset || !("hours" in preset)) return undefined;
  return new Date(now + preset.hours * 3_600_000).toISOString();
}

export function readStagePolicyUpdate(
  form: FormData,
  now = Date.now(),
): PromotionStagePolicyUpdate | { error: string } {
  const mode = formValue(form, "policyMode");
  const reason = optionalFormValue(form, "reason");
  if (mode === "automatic") return { mode, reason };
  if (mode !== "review-required") return { error: "Choose a review policy." };

  const duration = formValue(form, "reviewDuration");
  if (duration === "indefinite") return { mode, reason };

  const expiresAt = reviewExpiry(duration, optionalFormValue(form, "expiresAt"), now);
  if (!expiresAt) return { error: "Choose a duration or enter a valid end date and time." };
  if (Date.parse(expiresAt) <= now) return { error: "Choose an end time in the future." };
  return { mode, reason, expiresAt };
}

export function promotionStagePolicyColor(mode: PromotionPolicyMode) {
  return mode === "review-required" ? "yellow" : "gray";
}

type PromotionStagePolicyPresentationInput = Readonly<{
  capabilities: Pick<PromotionStageCapabilities, "promotion" | "review">;
  policy: Pick<PromotionStagePolicy, "effectiveMode">;
}>;

export function promotionStagePolicyPresentation(stage: PromotionStagePolicyPresentationInput) {
  const editable = stage.capabilities.promotion.status === "ready";
  const reviewRequired = stage.policy.effectiveMode === "review-required";

  return {
    editable,
    label: editable ? (reviewRequired ? "Review required" : "Auto") : "Not promotable",
    reviewRequiredDisabled: !editable || stage.capabilities.review.status !== "ready",
  };
}
