import {
  Accordion,
  Anchor,
  Code,
  CopyButton,
  Group,
  Paper,
  Stack,
  Text,
  Title,
  Tooltip,
  UnstyledButton,
} from "@mantine/core";
import { IconArrowRight, IconCheck, IconCopy } from "@tabler/icons-react";
import type { ReactNode } from "react";
import { Link, type To } from "react-router";
import { shortIdentifier } from "~/shared/display";

type PageHeaderProps = {
  actions?: ReactNode;
  badges?: ReactNode;
  back?: ReactNode;
  description?: ReactNode;
  details?: ReactNode;
  title: ReactNode;
};

export function PageHeader({
  actions,
  back,
  badges,
  description,
  details,
  title,
}: Readonly<PageHeaderProps>) {
  return (
    <Stack className="page-header" gap="xs">
      {back}
      <Group gap="md" justify="space-between">
        <Stack gap={2} miw={0}>
          <Group gap="sm">
            <Title order={1}>{title}</Title>
            {badges}
          </Group>
          {typeof description === "string" ? (
            <Text c="dimmed" size="sm">
              {description}
            </Text>
          ) : (
            description
          )}
        </Stack>
        {!details && actions}
      </Group>
      {details ? (
        <Group align="center" gap="md" wrap="wrap">
          {details}
          {actions ? (
            <Group gap="sm" justify="flex-end" ml="auto" wrap="wrap">
              {actions}
            </Group>
          ) : null}
        </Group>
      ) : null}
    </Stack>
  );
}

export function PageHeaderFacts({ children }: Readonly<{ children: ReactNode }>) {
  return (
    <Group align="flex-start" className="page-header-facts" gap="xl" wrap="wrap">
      {children}
    </Group>
  );
}

export function PageHeaderFact({
  children,
  label,
}: Readonly<{ children: ReactNode; label: string }>) {
  return (
    <Stack gap={0}>
      <Text c="dimmed" size="xs" tt="uppercase">
        {label}
      </Text>
      <Text component="div" size="sm">
        {children}
      </Text>
    </Stack>
  );
}

export function CopyableIdFact({ label, value }: Readonly<{ label: string; value: string }>) {
  return (
    <CopyButton key={value} timeout={2_000} value={value}>
      {({ copy, copied }) => (
        <Tooltip label={copied ? "Copied" : `Copy full ${label}`} withArrow>
          <UnstyledButton
            aria-label={copied ? `${label} copied` : `Copy full ${label}`}
            onClick={copy}
            type="button"
          >
            <Text c="dimmed" component="span" display="block" size="xs" tt="uppercase">
              {label}
            </Text>
            <Group component="span" gap={4} wrap="nowrap">
              <Code>{shortIdentifier(value)}</Code>
              {copied ? <IconCheck aria-hidden size={14} /> : <IconCopy aria-hidden size={14} />}
            </Group>
          </UnstyledButton>
        </Tooltip>
      )}
    </CopyButton>
  );
}

export function SectionHeader({
  actions,
  badges,
  description,
  title,
}: Readonly<{
  actions?: ReactNode;
  badges?: ReactNode;
  description?: ReactNode;
  title: ReactNode;
}>) {
  return (
    <Group align="flex-end" justify="space-between" wrap="wrap">
      <Stack gap={2}>
        {badges ? (
          <Group gap="sm">
            <Title className="section-status-title" order={2}>
              {title}
            </Title>
            {badges}
          </Group>
        ) : (
          <Title order={2}>{title}</Title>
        )}
        {description ? <Text c="dimmed">{description}</Text> : null}
      </Stack>
      {actions}
    </Group>
  );
}

export function SectionLink({ children, to }: Readonly<{ children: string; to: To }>) {
  return (
    <Anchor component={Link} fw={650} size="sm" to={to}>
      <Group component="span" gap={5} mih={30} wrap="nowrap">
        {children}
        <IconArrowRight aria-hidden size={15} />
      </Group>
    </Anchor>
  );
}

export function EmptyState({
  action,
  description,
  title,
}: Readonly<{ action?: ReactNode; description: ReactNode; title?: ReactNode }>) {
  return (
    <Paper className="empty-state" p="xl" withBorder>
      <Stack align="flex-start" gap="xs">
        {title ? <Text fw={650}>{title}</Text> : null}
        <Text c="dimmed" size="sm">
          {description}
        </Text>
        {action}
      </Stack>
    </Paper>
  );
}

export function DetailSection({
  children,
  defaultExpanded = false,
  title,
}: Readonly<{ children: ReactNode; defaultExpanded?: boolean; title: ReactNode }>) {
  return (
    <Accordion
      classNames={{ item: "detail-section-item" }}
      defaultValue={defaultExpanded ? "section" : null}
      order={2}
      styles={{ label: { fontWeight: 700 } }}
    >
      <Accordion.Item value="section">
        <Accordion.Control>{title}</Accordion.Control>
        <Accordion.Panel>{children}</Accordion.Panel>
      </Accordion.Item>
    </Accordion>
  );
}
