import {
  Alert,
  Anchor,
  Badge,
  Button,
  Group,
  Loader,
  Paper,
  SegmentedControl,
  Stack,
  Text,
  Title,
  UnstyledButton,
} from "@mantine/core";
import { IconActivity, IconArrowRight, IconExternalLink, IconRefresh } from "@tabler/icons-react";
import { useEffect } from "react";
import { Link, useFetcher, useLocation, useSearchParams, type To } from "react-router";
import type { WorkloadHealth, WorkloadHealthMetric as Metric } from "~/api/generated";
import { RelativeTime } from "~/shared/display-values";
import {
  canonicalHealthParams,
  healthMetric,
  healthRange,
  metricValue,
  ranges,
  thresholdText,
} from "./health";
import { HealthChart, HealthMarkers, Sparkline } from "./health-chart";
import type { loader } from "./routes/history";
import classes from "./health.module.css";

function tone(state?: string) {
  if (state === "critical") return "red";
  if (state === "warning") return "orange";
  if (state === "healthy") return "green";
  return "gray";
}

function Verdict({ health }: { health: WorkloadHealth }) {
  return (
    <>
      {health.verdict && (
        <Badge color={tone(health.verdict)} variant="light">
          {health.verdict}
        </Badge>
      )}
      {health.incomplete && (
        <Badge color="gray" variant="light">
          {health.state === "configured" ? "Incomplete" : health.state}
        </Badge>
      )}
    </>
  );
}

function Age({ metric }: { metric: Metric }) {
  return metric.evaluatedAt && <RelativeTime value={metric.evaluatedAt} c="dimmed" size="xs" />;
}

export function HealthSummary({ health, to }: { health?: WorkloadHealth; to: To }) {
  const location = useLocation();
  if (!health || health.state === "unconfigured") return null;
  const metrics = health.metrics.toSorted((a, b) => priority(b) - priority(a));
  return (
    <Paper component="section" withBorder p="md">
      <Group justify="space-between" gap="xs">
        <Group gap="xs">
          <IconActivity aria-hidden size={20} className={classes.accent} />
          <Title order={3}>Workload health</Title>
          <Verdict health={health} />
        </Group>
        <Anchor
          component={Link}
          to={typeof to === "string" ? { pathname: to, search: location.search } : to}
          fw={650}
        >
          <Group gap={5}>
            View health <IconArrowRight size={15} aria-hidden />
          </Group>
        </Anchor>
      </Group>
      {health.diagnostic && (
        <Text mt="xs" size="sm">
          {health.diagnostic}
        </Text>
      )}
      {metrics.length > 0 && (
        <Group gap="lg" mt="sm">
          {metrics.slice(0, 3).map((metric) => (
            <Group gap={6} key={metric.name}>
              <Text size="sm">{metric.title ?? metric.name}</Text>
              <Text fw={750} size="sm" c={metric.severity && tone(metric.severity)}>
                {metricValue(metric)}
              </Text>
              <Age metric={metric} />
            </Group>
          ))}
          {metrics.length > 3 && (
            <Text size="sm" c="dimmed">
              +{metrics.length - 3} more
            </Text>
          )}
        </Group>
      )}
    </Paper>
  );
}

function priority(metric: Metric) {
  if (metric.severity === "critical") return 3;
  if (metric.severity === "warning") return 2;
  return metric.state === "fresh" ? 0 : 1;
}

type ViewProps = { health: WorkloadHealth; id: string; kind: "stage" | "target" };

export function HealthView({ health, id, kind }: ViewProps) {
  const [params, setParams] = useSearchParams();
  const canonical = canonicalHealthParams(params, health).toString();
  const current = params.toString();
  useEffect(() => {
    if (canonical !== current) setParams(canonical, { replace: true, preventScrollReset: true });
  }, [current, canonical, setParams]);

  const range = healthRange(params);
  const selected = healthMetric(params, health);
  function select(key: "range" | "metric", value: string) {
    const next = new URLSearchParams(params);
    next.set(key, value);
    setParams(canonicalHealthParams(next, health), { preventScrollReset: true });
  }
  const { data, load, state } = useFetcher<typeof loader>();
  const path = `/resources/health/${kind}/${encodeURIComponent(id)}?range=${range}`;
  const available = health.state === "configured";
  useEffect(() => {
    if (!available || !health.catalogRevisionId || !health.definitionDigest) return;
    const refresh = () => {
      if (document.visibilityState === "visible") void load(path);
    };
    refresh();
    const timer = window.setInterval(refresh, 60_000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [available, health.catalogRevisionId, health.definitionDigest, load, path]);
  const response = data?.id === id && data.kind === kind && data.range === range ? data : undefined;
  const history =
    available &&
    response?.history?.definitionDigest === health.definitionDigest &&
    response?.history?.catalogRevisionId === health.catalogRevisionId
      ? response?.history
      : undefined;
  const series = history?.series.find((item) => item.name === selected?.name);
  return (
    <Stack gap="md">
      <Group justify="space-between" gap="sm">
        <Group gap="xs">
          <Title order={2}>Workload health</Title>
          <Verdict health={health} />
        </Group>
        {available && (
          <Group gap="sm">
            <SegmentedControl
              aria-label="History range"
              size="sm"
              data={[...ranges]}
              value={range}
              onChange={(value) => select("range", value)}
            />
            <Button
              size="compact-sm"
              variant="subtle"
              loading={state !== "idle"}
              leftSection={<IconRefresh aria-hidden size={16} />}
              onClick={() => void load(path)}
            >
              Refresh
            </Button>
          </Group>
        )}
      </Group>
      {health.diagnostic && (
        <Alert color="gray" title="Metrics unavailable">
          {health.diagnostic}
        </Alert>
      )}
      {selected && (
        <Paper withBorder className={classes.panel}>
          <section className={classes.metrics} aria-label="Workload metrics">
            {health.metrics.map((metric) => (
              <UnstyledButton
                key={metric.name}
                className={classes.metric}
                aria-pressed={metric === selected}
                onClick={() => select("metric", metric.name)}
              >
                <Group gap="xs" justify="space-between">
                  <Text size="sm" fw={650}>
                    {metric.title ?? metric.name}
                  </Text>
                  {metric.severity && (
                    <Badge size="xs" color={tone(metric.severity)} variant="light">
                      {metric.severity}
                    </Badge>
                  )}
                </Group>
                <Group justify="space-between" gap="xs">
                  <Stack gap={0}>
                    <Text size="lg" fw={750}>
                      {metricValue(metric)}
                    </Text>
                    <Age metric={metric} />
                  </Stack>
                  <Sparkline
                    values={history?.series.find((item) => item.name === metric.name)?.values ?? []}
                  />
                </Group>
              </UnstyledButton>
            ))}
          </section>
          <Stack gap="md" p="lg" miw={0}>
            <Group justify="space-between" align="start" gap="xs">
              <Stack gap={2}>
                <Title order={3}>{selected.title ?? selected.name}</Title>
                <Group gap="xs">
                  <Text fw={800} size="xl">
                    {metricValue(selected)}
                  </Text>
                  <Age metric={selected} />
                </Group>
              </Stack>
              <Group gap="md">
                {series?.prometheusUrl && (
                  <ViewerLink url={series.prometheusUrl} label="Prometheus" />
                )}
                {history?.grafanaUrl && <ViewerLink url={history.grafanaUrl} label="Grafana" />}
              </Group>
            </Group>
            {selected.diagnostic && (
              <Text size="sm" c="dimmed">
                {selected.diagnostic}
              </Text>
            )}
            {available &&
              (history && series ? (
                <HealthChart
                  key={range + ":" + selected.name}
                  history={history}
                  metric={selected}
                  series={series}
                />
              ) : !response || state !== "idle" ? (
                <Group mih={210} justify="center">
                  <Loader size="sm" />
                  <Text c="dimmed" size="sm">
                    Loading history…
                  </Text>
                </Group>
              ) : (
                <Alert color="gray" title="History unavailable">
                  Refresh to try again. The readings above come from the latest observations.
                </Alert>
              ))}
            <Group gap="md">
              {(["warning", "critical"] as const).map((level) => {
                const bound = selected[level];
                return (
                  bound && (
                    <Group gap={6} key={level}>
                      <span className={classes.threshold} data-level={level} />
                      <Text size="sm">
                        {level === "warning" ? "Warning" : "Critical"}{" "}
                        {thresholdText(bound, selected.unit)}
                      </Text>
                    </Group>
                  )
                );
              })}
              {!selected.warning && !selected.critical && (
                <Text c="dimmed" size="sm">
                  No thresholds configured
                </Text>
              )}
            </Group>
          </Stack>
        </Paper>
      )}
      {history && <HealthMarkers history={history} kind={kind} />}
    </Stack>
  );
}

function ViewerLink({ url, label }: { url: string; label: string }) {
  return (
    <Anchor href={url} target="_blank" rel="noreferrer" fw={600}>
      <Group gap={4}>
        {label}
        <IconExternalLink size={14} aria-hidden />
      </Group>
    </Anchor>
  );
}
