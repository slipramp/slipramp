import {
  Alert,
  Button,
  Fieldset,
  Group,
  Modal,
  Radio,
  SimpleGrid,
  Stack,
  Text,
  TextInput,
} from "@mantine/core";
import { useInterval } from "@mantine/hooks";
import { IconClock } from "@tabler/icons-react";
import { useEffect, useEffectEvent, useState } from "react";
import { useFetcher, useNavigate, useRevalidator, useSearchParams } from "react-router";

import type { PromotionPolicyMode, PromotionProjectStage } from "~/api/generated";
import {
  promotionStagePolicyPresentation,
  reviewDurations,
  reviewExpiry,
  type ReviewDuration,
} from "~/features/promotions/promotion-policy";
import type { submitPromotionProjectAction } from "~/features/promotions/promotion-project-action.server";
import { useActionSuccessToast } from "~/shared/action-notifications";
import { formatTimestamp } from "~/shared/display";
import { Timestamp } from "~/shared/display-values";
import { useTimeZone } from "~/shared/time-zone-preference";

type PolicyStage = Pick<PromotionProjectStage, "id" | "name" | "policy" | "capabilities">;

export function StagePolicyDialog({ stage }: Readonly<{ stage?: PolicyStage }>) {
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();

  function closePolicy() {
    const next = new URLSearchParams(searchParams);
    next.delete("policy");
    return navigate(
      { search: next.toString() },
      { defaultShouldRevalidate: false, preventScrollReset: true, replace: true },
    );
  }

  return (
    <Modal
      centered
      onClose={closePolicy}
      opened={stage !== undefined}
      size="32rem"
      stackId="stage-policy"
      styles={{ title: { fontWeight: 600, overflowWrap: "anywhere" } }}
      title={stage ? `Stage policy · ${stage.name}` : "Stage policy"}
    >
      {stage && <PolicyForm key={stage.id} onClose={closePolicy} stage={stage} />}
    </Modal>
  );
}

function PolicyForm({
  onClose,
  stage,
}: Readonly<{ onClose: () => void | Promise<void>; stage: PolicyStage }>) {
  const fetcher = useFetcher<typeof submitPromotionProjectAction>();
  const { revalidate } = useRevalidator();
  const submitting = fetcher.state !== "idle";
  const saved = fetcher.data && "policy" in fetcher.data ? fetcher.data.policy : undefined;
  const error = fetcher.data && "error" in fetcher.data ? fetcher.data.error : undefined;
  const { timeZone } = useTimeZone();
  const { reviewRequiredDisabled } = promotionStagePolicyPresentation(stage);
  const reviewUnavailableReason = reviewRequiredDisabled
    ? stage.capabilities.review.reason
    : undefined;
  const [mode, setMode] = useState(stage.policy.effectiveMode);
  const reviewRequired = mode === "review-required";
  const [customExpiry, setCustomExpiry] = useState(
    reviewRequired ? stage.policy.expiresAt : undefined,
  );
  const [duration, setDuration] = useState<ReviewDuration>(customExpiry ? "custom" : "indefinite");
  const [now, setNow] = useState(Date.now);
  useInterval(() => setNow(Date.now()), 10_000, { autoInvoke: true });

  const expiresAt = reviewRequired ? reviewExpiry(duration, customExpiry, now) : undefined;
  const expired = expiresAt !== undefined && Date.parse(expiresAt) <= now;

  useActionSuccessToast(
    saved,
    `${stage.name} policy updated`,
    saved?.expiresAt
      ? `Review required until ${formatTimestamp(saved.expiresAt, timeZone)}.`
      : saved?.effectiveMode === "review-required"
        ? "Review required with no expiry."
        : "New Promotions can proceed without manual review.",
  );

  // Closing the dialog navigates and can cancel a refresh that is already in flight.
  const closeAfterSave = useEffectEvent(async () => {
    await onClose();
    await revalidate();
  });
  useEffect(() => {
    if (saved) void closeAfterSave();
  }, [saved]);

  function selectDuration(value: ReviewDuration) {
    setDuration(value);
    setNow(Date.now());
  }

  return (
    <fetcher.Form method="post" defaultShouldRevalidate={false}>
      <Stack gap="md">
        {error && fetcher.state !== "submitting" && (
          <Alert color="red" title="Policy could not be saved">
            {error}
          </Alert>
        )}
        <input name="stageId" type="hidden" value={stage.id} />
        <Radio.Group<PromotionPolicyMode> name="policyMode" onChange={setMode} value={mode}>
          <Stack gap="md">
            <Radio label="Automatic" value="automatic" />
            <Radio
              label="Review required"
              aria-description={reviewUnavailableReason}
              disabled={reviewRequiredDisabled}
              value="review-required"
              wrapperProps={{ title: reviewUnavailableReason }}
            />
          </Stack>
        </Radio.Group>
        {reviewRequired && (
          <Stack gap="xs" aria-live="polite">
            <input name="reviewDuration" type="hidden" value={duration} />
            {reviewRequiredDisabled ? (
              <Text c="dimmed" size="sm">
                The current policy stays in effect until you change it or it expires.
              </Text>
            ) : (
              <ReviewDurationButtons selected={duration} onSelect={selectDuration} />
            )}
            {duration === "custom" && !reviewRequiredDisabled && (
              <>
                <TextInput
                  label="End date and time (UTC)"
                  type="datetime-local"
                  max="9999-12-31T23:59"
                  required
                  error={expired && "Choose an end time in the future."}
                  value={expiresAt ? new Date(expiresAt).toISOString().slice(0, 16) : ""}
                  onChange={(event) => {
                    const value = event.currentTarget.value;
                    setCustomExpiry(value ? value + ":00Z" : undefined);
                  }}
                />
                <input name="expiresAt" type="hidden" value={expiresAt ?? ""} />
              </>
            )}
            {expiresAt && !expired && (
              <Group gap="xs" wrap="nowrap">
                <IconClock aria-hidden size={17} />
                <Text component="div" size="sm">
                  Automatic resumes <Timestamp fw={600} inherit value={expiresAt} />.
                </Text>
              </Group>
            )}
            {duration === "indefinite" && (
              <Text size="sm">Review stays on until you change this policy.</Text>
            )}
          </Stack>
        )}
        <TextInput
          defaultValue={stage.policy.reason}
          label="Reason (optional)"
          maxLength={4096}
          name="reason"
        />
        <Group justify="flex-end">
          <Button disabled={submitting} onClick={onClose} type="button" variant="default">
            Cancel
          </Button>
          <Button
            disabled={reviewRequired && (reviewRequiredDisabled || expired)}
            loading={submitting}
            type="submit"
          >
            Save policy
          </Button>
        </Group>
      </Stack>
    </fetcher.Form>
  );
}

function ReviewDurationButtons({
  selected,
  onSelect,
}: Readonly<{ selected: ReviewDuration; onSelect: (duration: ReviewDuration) => void }>) {
  return (
    <Fieldset variant="unstyled" aria-label="Require review for">
      <SimpleGrid cols={3} spacing="xs">
        {reviewDurations.map(({ value, label }) => (
          <Button
            aria-pressed={selected === value}
            key={value}
            onClick={() => onSelect(value)}
            px={4}
            type="button"
            variant={selected === value ? "filled" : "default"}
          >
            {label}
          </Button>
        ))}
      </SimpleGrid>
    </Fieldset>
  );
}
