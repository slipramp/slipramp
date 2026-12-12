import { Anchor, Tooltip, UnstyledButton } from "@mantine/core";
import { Link } from "react-router";
import type { RunSource } from "~/api/generated";
import { formatTimestamp } from "~/shared/display";

export function RunSourceLabel({
  source,
  timeZone,
}: Readonly<{ source: RunSource; timeZone: string }>) {
  if (source.type === "dependency") {
    const cause = source.dependency;
    if (!cause) return "Dependency";
    return (
      <Anchor component={Link} fz="inherit" to={`/runs/${cause.producerRunId}`}>
        Dependency · {cause.triggerName}
      </Anchor>
    );
  }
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
  if (source.type === "git" || source.type === "schedule") {
    const label = source.type === "git" ? "Git commit" : "Schedule";
    const trigger = source.type === "git" ? source.git : source.schedule;
    if (!trigger) return label;

    const details = [`Trigger: ${trigger.triggerName}`];
    if (source.type === "schedule" && source.schedule) {
      details.push(`Instance: ${formatTimestamp(source.schedule.scheduledAt, timeZone)}`);
    }

    return (
      <Tooltip
        events={{ focus: true, hover: true, touch: true }}
        label={details.join(" · ")}
        openDelay={350}
        withArrow
      >
        <UnstyledButton
          aria-label={`${label}. ${details.join(". ")}.`}
          fz="inherit"
          style={{ cursor: "help" }}
          type="button"
        >
          {label}
        </UnstyledButton>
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
