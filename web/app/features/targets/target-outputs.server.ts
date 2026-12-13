import type { TargetOutputs } from "~/api/generated";

// Terraform numbers can exceed JavaScript precision. Use the original numeric
// tokens when formatting JSON for display and copying, including nested values.
export function displayTargetOutputs(body: unknown) {
  if (typeof body !== "string") return undefined;
  const { rawJSON } = JSON as JSON & { rawJSON: (source: string) => unknown };
  const outputs: TargetOutputs = JSON.parse(
    body,
    (_key: string, value: unknown, context?: { source?: string }) =>
      typeof value === "number" && context?.source ? rawJSON(context.source) : value,
  );
  return {
    publication: outputs.publication,
    items: outputs.items.map(({ key, sensitive, value }) => ({
      key,
      text: sensitive ? null : typeof value === "string" ? value : JSON.stringify(value, null, 2),
    })),
  };
}
