import type {
  WorkloadHealth,
  WorkloadHealthMetric as Metric,
  WorkloadHealthThreshold,
} from "../../api/generated/types.gen.ts";

export const ranges = ["1h", "6h", "24h", "7d"] as const;
export type HealthRange = (typeof ranges)[number];
export const defaultRange: HealthRange = "6h";

export function healthRange(params: URLSearchParams): HealthRange {
  return ranges.find((value) => value === params.get("range")) ?? defaultRange;
}

export function healthMetric(params: URLSearchParams, health: WorkloadHealth) {
  return health.metrics.find((item) => item.name === params.get("metric")) ?? health.metrics[0];
}

export function canonicalHealthParams(current: URLSearchParams, health: WorkloadHealth) {
  const next = new URLSearchParams(current);
  const range = healthRange(current);
  const metric = healthMetric(current, health);
  if (range === defaultRange) next.delete("range");
  else next.set("range", range);
  if (!metric || metric === health.metrics[0]) next.delete("metric");
  else next.set("metric", metric.name);
  return next;
}

const decimal = new Intl.NumberFormat("en", { maximumSignificantDigits: 4 });

export function healthValue(value: number, unit: Metric["unit"]) {
  if (unit === "ratio") return decimal.format(value * 100) + "%";
  if (unit === "seconds") {
    if (value !== 0 && Math.abs(value) < 1) return decimal.format(value * 1000) + " ms";
    return decimal.format(value) + " s";
  }
  if (unit === "bytes") {
    const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
    const scale = Math.min(
      units.length - 1,
      Math.floor(Math.log2(Math.max(1, Math.abs(value))) / 10),
    );
    return decimal.format(value / 1024 ** scale) + " " + units[scale];
  }
  return decimal.format(value);
}

export function thresholdText(bound: WorkloadHealthThreshold, unit: Metric["unit"]) {
  if (bound.above !== undefined) return "above " + healthValue(bound.above, unit);
  return "below " + healthValue(bound.below!, unit);
}

export function metricValue(metric: Metric) {
  if (metric.state === "fresh" && metric.value !== undefined)
    return healthValue(metric.value, metric.unit);
  return metric.state.charAt(0).toUpperCase() + metric.state.slice(1);
}

// Preserve a separate segment for every contiguous run, including isolated points.
export function segments(values: (number | null)[]) {
  const paths: { index: number; value: number }[][] = [];
  values.forEach((value, index) => {
    if (value === null) return;
    if (index === 0 || values[index - 1] === null) paths.push([]);
    paths[paths.length - 1]!.push({ index, value });
  });
  return paths;
}
