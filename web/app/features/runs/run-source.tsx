import { Anchor, Tooltip, UnstyledButton } from "@mantine/core";
import { Link } from "react-router";
import type { RunSource } from "~/api/generated";
import { formatTimestamp } from "~/shared/display";

export function RunSourceLabel({
  source,
  timeZone,
}: Readonly<{ source: RunSource; timeZone: string }>) {
  if (source.type === "pull-request") {
    const pr = source.pullRequest;
    if (!pr) return "Pull request";
    const label = `PR #${pr.number}`;
    return pr.url ? (
      <Anchor fz="inherit" href={pr.url} rel="noreferrer" target="_blank">
        {label}
      </Anchor>
    ) : (
      label
    );
  }
  if (source.type === "dependency" || source.type === "git" || source.type === "schedule") {
    const label = { dependency: "Dependency", git: "Git commit", schedule: "Schedule" }[
      source.type
    ];
    const trigger = source[source.type];
    if (!trigger) return label;

    const details = [`Trigger: ${trigger.triggerName}`];
    if ("scheduledAt" in trigger) {
      details.push(`Instance: ${formatTimestamp(trigger.scheduledAt, timeZone)}`);
    }
    const ariaLabel = `${label}. ${details.join(". ")}.`;

    return (
      <Tooltip
        events={{ focus: true, hover: true, touch: true }}
        label={details.join(" · ")}
        openDelay={350}
        withArrow
      >
        {"producerRunId" in trigger ? (
          <Anchor
            aria-label={ariaLabel}
            component={Link}
            fz="inherit"
            to={`/runs/${trigger.producerRunId}`}
          >
            {label}
          </Anchor>
        ) : (
          <UnstyledButton
            aria-label={ariaLabel}
            fz="inherit"
            style={{ cursor: "help" }}
            type="button"
          >
            {label}
          </UnstyledButton>
        )}
      </Tooltip>
    );
  }

  if (source.type === "promotion") {
    return source.promotion
      ? `Promotion · ${source.promotion.promotionId.slice(0, 8)}`
      : "Promotion";
  }

  if (source.type === "api") return "API";
  return source.type === "mcp" ? "MCP" : "Manual";
}
