import { Badge, Code, Group, RadioCardContext, Stack, Text, Tooltip } from "@mantine/core";
import { use } from "react";

import type { PromotionFreightAlignment, PromotionFreightItem } from "~/api/generated";
import {
  freightArtifactVersion,
  freightOriginLabel,
  freightSourceKindLabel,
  freightVersionParts,
  type FreightVersion,
} from "~/features/promotions/promotion-freight";
import { shortIdentifier } from "~/shared/display";
import { RelativeTime } from "~/shared/display-values";

export function FreightIdentifier({ freight }: Readonly<{ freight: PromotionFreightItem }>) {
  return (
    <Stack align="flex-start" gap={4}>
      <Tooltip label={freight.name} openDelay={350}>
        <Code style={{ width: "fit-content" }}>{shortIdentifier(freight.name)}</Code>
      </Tooltip>
      {freight.discoveredAt ? (
        <RelativeTime c="dimmed" size="xs" value={freight.discoveredAt} />
      ) : (
        <Text c="dimmed" size="xs">
          Unknown
        </Text>
      )}
    </Stack>
  );
}

export function FreightVersionDisplay({ value }: Readonly<{ value: FreightVersion }>) {
  const { version, shortDigest } = freightVersionParts(value);
  const radioCard = use(RadioCardContext);

  return (
    <>
      <Code style={{ overflowWrap: "anywhere", width: "fit-content" }}>
        {version}
        {version && shortDigest ? " · " : null}
        {shortDigest ? (
          <Tooltip
            events={{ focus: true, hover: true, touch: true }}
            ff="monospace"
            interactive
            label={value.digest}
            maw="min(28rem, calc(100vw - 2rem))"
            multiline
            styles={{ tooltip: { overflowWrap: "anywhere" } }}
            withArrow
          >
            <span
              style={{
                cursor: "help",
                textDecoration: "underline dotted",
                textUnderlineOffset: "3px",
              }}
              tabIndex={radioCard ? undefined : 0}
            >
              {shortDigest}
            </span>
          </Tooltip>
        ) : null}
      </Code>
      {value.changes?.map((change) => (
        <Text
          c="var(--mantine-primary-color-light-color)"
          fw={600}
          key={change}
          size="xs"
          style={{ overflowWrap: "anywhere" }}
        >
          {change}
        </Text>
      ))}
    </>
  );
}

export function FreightContents({
  freight,
  comparedWith,
  alignments,
}: Readonly<{
  freight: PromotionFreightItem;
  comparedWith?: PromotionFreightItem;
  alignments?: PromotionFreightAlignment[];
}>) {
  return (
    <Stack gap={4}>
      {freight.artifacts.length > 0 ? (
        freight.artifacts.map((artifact) => (
          <Group
            align="center"
            gap="xs"
            key={JSON.stringify([
              artifact.kind,
              artifact.repository,
              artifact.version,
              artifact.digest,
            ])}
            wrap="wrap"
          >
            <Badge size="xs" variant="light">
              {freightSourceKindLabel(artifact.kind)}
            </Badge>
            <Text size="xs" style={{ overflowWrap: "anywhere" }}>
              {artifact.repository ?? freightOriginLabel(freight.origin)}
            </Text>
            <FreightVersionDisplay
              value={freightArtifactVersion(freight, artifact, { alignments, comparedWith })}
            />
          </Group>
        ))
      ) : (
        <Text c="dimmed" size="xs">
          No versioned artifacts
        </Text>
      )}
    </Stack>
  );
}
