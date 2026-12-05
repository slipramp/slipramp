import { Badge, Stack, Text, ThemeIcon, UnstyledButton } from "@mantine/core";
import type { TablerIcon } from "@tabler/icons-react";
import { Timestamp } from "~/shared/display-values";
import styles from "./lifecycle-step.module.css";

export function LifecycleStep({
  icon: Icon,
  label,
  time,
  status,
  color,
  selected,
  complete,
  highlighted,
  onSelect,
  missingTime = "Not reached",
}: Readonly<{
  icon: TablerIcon;
  label: string;
  time?: string;
  status: string;
  color: string;
  selected: boolean;
  complete?: boolean;
  highlighted?: boolean;
  onSelect: () => void;
  missingTime?: string;
}>) {
  const stepColor = complete && !highlighted ? "green" : color;
  const variant = highlighted ? "light" : "outline";

  return (
    <UnstyledButton
      aria-current={selected ? "step" : undefined}
      className={styles.lifecycleStep}
      data-selected={selected || undefined}
      onClick={onSelect}
    >
      <ThemeIcon
        className={styles.lifecycleIcon}
        color={stepColor}
        radius="xl"
        size={28}
        style={{ "--lifecycle-icon-color": `var(--mantine-color-${stepColor}-3)` }}
        variant={variant}
      >
        <Icon aria-hidden size={15} stroke={2.2} />
      </ThemeIcon>
      <Stack gap={0} style={{ flex: 1 }}>
        <Text fw={650} size="sm">
          {label}
        </Text>
        <Text c="dimmed" size="xs">
          {time ? <Timestamp value={time} /> : missingTime}
        </Text>
      </Stack>
      <Badge color={stepColor} size="xs" variant={variant}>
        {status}
      </Badge>
    </UnstyledButton>
  );
}
