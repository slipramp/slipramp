import { Alert, Anchor, Group, Paper, Stack, Text, Title, Tooltip } from "@mantine/core";
import { IconArrowUpRight } from "@tabler/icons-react";
import { useState } from "react";
import { Link } from "react-router";
import type {
  WorkloadHealthHistory as History,
  WorkloadHealthMetric as Metric,
  WorkloadHealthSeries as Series,
  WorkloadHealthMarker as Marker,
} from "~/api/generated";
import { formatTimestamp, shortIdentifier } from "~/shared/display";
import { Timestamp } from "~/shared/display-values";
import { useTimeZone } from "~/shared/time-zone-preference";
import { healthValue, segments } from "./health";
import classes from "./health.module.css";

function bounds(values: number[]) {
  const low = Math.min(...values);
  const high = Math.max(...values);
  const pad = (high - low || Math.abs(high) || 1) * 0.1;
  return { low: low - pad, high: high + pad };
}

function Plot({
  values,
  low,
  high,
  mini = false,
}: {
  values: Series["values"];
  low: number;
  high: number;
  mini?: boolean;
}) {
  const width = mini ? 84 : 900;
  const height = mini ? 36 : 220;
  const x = (i: number) => (width * i) / Math.max(1, values.length - 1);
  const y = (v: number) => (height * (high - v)) / (high - low);
  return (
    <svg
      viewBox={`0 0 ${width} ${height}`}
      width="100%"
      height="100%"
      preserveAspectRatio="none"
      aria-hidden
    >
      {segments(values).map((path) => {
        const first = path[0]!;
        const points = path.map(({ index, value }) => `${x(index)},${y(value)}`).join(" ");
        if (path.length === 1)
          return (
            <circle
              key={first.index}
              cx={x(first.index)}
              cy={y(first.value)}
              r={3}
              fill="currentColor"
            />
          );
        return (
          <g key={first.index}>
            <polygon
              points={`${x(first.index)},${height} ${points} ${x(path.at(-1)!.index)},${height}`}
              opacity={0.09}
              fill="currentColor"
            />
            <polyline
              points={points}
              fill="none"
              vectorEffect="non-scaling-stroke"
              stroke="currentColor"
              strokeWidth={mini ? 1.65 : 2.25}
              strokeLinejoin="round"
            />
          </g>
        );
      })}
    </svg>
  );
}

export function Sparkline({ values }: { values: Series["values"] }) {
  const samples = values.filter((v) => v !== null);
  if (samples.length === 0) return null;
  return (
    <div className={classes.spark}>
      <Plot values={values} {...bounds(samples)} mini />
    </div>
  );
}

function markerLabel(marker: Marker) {
  return marker.type === "run-finished"
    ? `Run finished · ${marker.action}`
    : "Promotion outcome observed";
}

function markerTone(marker: Marker) {
  if (marker.outcome === "succeeded") return "green";
  if (marker.outcome === "failed" || marker.outcome === "errored") return "red";
  return "gray";
}

export function HealthChart({
  metric,
  series,
  history,
}: {
  metric: Metric;
  series: Series;
  history: History;
}) {
  const { timeZone } = useTimeZone();
  const [cursor, setCursor] = useState<number>();
  const { values } = series;
  const samples = values.filter((value) => value !== null);
  if (!samples.length)
    return (
      <Alert color="gray" title="No history available">
        {series.diagnostic ?? "No samples were recorded in this window."}
      </Alert>
    );
  const thresholds = [metric.warning, metric.critical].map((bound) => bound?.above ?? bound?.below);
  const { low, high } = bounds([...samples, ...thresholds.filter((t) => t !== undefined)]);
  const start = Date.parse(history.start);
  const duration = Date.parse(history.end) - start;
  const axis = new Intl.DateTimeFormat("en", {
    timeZone,
    ...(duration > 86400000
      ? { month: "short", day: "numeric" }
      : { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }),
  });
  const value = (v: number) => healthValue(v, metric.unit);
  const index = cursor ?? values.length - 1;
  const reading = values[index];
  const label =
    formatTimestamp(new Date(start + index * history.stepSeconds * 1000), timeZone, true) +
    " · " +
    (reading == null ? "No sample" : value(reading));
  return (
    <Stack gap={6}>
      <Group justify="space-between" gap={4}>
        <Text size="xs" fw={600}>
          {label}
        </Text>
        <Text size="xs" c="dimmed">
          {timeZone}
        </Text>
      </Group>
      <div className={classes.plot}>
        <div className={classes.yAxis} aria-hidden>
          {[4, 3, 2, 1, 0].map((i) => (
            <span key={i}>{value(low + ((high - low) * i) / 4)}</span>
          ))}
        </div>
        <div className={classes.canvas}>
          {thresholds.map((v, i) =>
            v === undefined ? null : (
              <span
                key={i}
                className={classes.rule}
                data-level={i ? "critical" : "warning"}
                style={{ top: `${(100 * (high - v)) / (high - low)}%` }}
              />
            ),
          )}
          <Plot values={values} low={low} high={high} />
          <input
            className={classes.scrub}
            type="range"
            min={0}
            max={values.length - 1}
            value={index}
            aria-label={`Inspect ${metric.title ?? metric.name} samples`}
            aria-valuetext={label}
            onChange={(event) => setCursor(event.currentTarget.valueAsNumber)}
            onPointerMove={(event) => {
              const rect = event.currentTarget.getBoundingClientRect();
              setCursor(
                Math.round(
                  Math.min(1, Math.max(0, (event.clientX - rect.left) / rect.width)) *
                    (values.length - 1),
                ),
              );
            }}
            onPointerLeave={() => setCursor(undefined)}
          />
          {cursor !== undefined && (
            <span
              className={classes.cursor}
              style={{ left: `${(100 * index) / (values.length - 1)}%` }}
            >
              {reading != null && (
                <span style={{ top: `${(100 * (high - reading)) / (high - low)}%` }} />
              )}
            </span>
          )}
          {history.markers.map((marker) => {
            const text = `${markerLabel(marker)} · ${marker.outcome} · ${formatTimestamp(marker.time, timeZone, true)}`;
            return (
              <Tooltip key={marker.link} label={text} withArrow>
                <Link
                  to={marker.link}
                  aria-label={text}
                  className={classes.marker}
                  style={{
                    left: `${(100 * (Date.parse(marker.time) - start)) / duration}%`,
                    color: `var(--mantine-color-${markerTone(marker)}-6)`,
                  }}
                />
              </Tooltip>
            );
          })}
        </div>
        <div className={classes.xAxis} aria-hidden>
          {[0, 1, 2, 3, 4].map((i) => (
            <span key={i}>{axis.format(start + (duration * i) / 4)}</span>
          ))}
        </div>
      </div>
      <Text size="xs" c="dimmed">
        {samples.length} of {values.length} samples · Min {value(Math.min(...samples))} · Max{" "}
        {value(Math.max(...samples))} · Current query over this window
      </Text>
    </Stack>
  );
}

export function HealthMarkers({ history, kind }: { history: History; kind: "target" | "stage" }) {
  const target = kind === "target";
  return (
    <Stack component="section" gap="xs">
      <Title order={3}>{target ? "Run completions" : "Promotion outcomes"}</Title>
      {!target && (
        <Text size="sm" c="dimmed">
          Times show when Kargo outcomes were observed. Traffic may have shifted at a different
          time.
        </Text>
      )}
      {history.markersTruncated && <Text size="sm">Showing the 100 most recent events.</Text>}
      {history.markers.length === 0 ? (
        <Text c="dimmed" size="sm">
          No {target ? "Runs finished" : "Promotion outcomes were observed"} in this window.
        </Text>
      ) : (
        <Paper withBorder className={classes.events}>
          {history.markers.map((marker) => (
            <div key={marker.link} className={classes.event}>
              <Anchor component={Link} to={marker.link} fw={650}>
                <Group gap={6}>
                  {marker.action ?? "Promotion"} · {shortIdentifier(marker.link.split("/").at(-1)!)}
                  <IconArrowUpRight aria-hidden size={14} />
                </Group>
              </Anchor>
              <Text size="sm" fw={600} c={markerTone(marker)} tt="capitalize">
                {marker.outcome}
              </Text>
              <Timestamp size="sm" c="dimmed" showSeconds value={marker.time} />
            </div>
          ))}
        </Paper>
      )}
    </Stack>
  );
}
