import { Anchor, Avatar, Group, Stack, Text, type TextProps } from "@mantine/core";
import type { ReactNode } from "react";
import { Link } from "react-router";

type IdentityProps = {
  avatarSize?: number | string;
  detail?: ReactNode;
  name: string;
  nameProps?: TextProps;
  nameTo?: string;
};

export function Identity({
  avatarSize = 26,
  detail,
  name,
  nameProps,
  nameTo,
}: Readonly<IdentityProps>) {
  const textProps = { fw: 600, lineClamp: 1, size: "sm", ...nameProps } satisfies TextProps;

  return (
    <Group gap="xs" wrap="nowrap">
      <Avatar color="initials" name={name} size={avatarSize} variant="light" />
      <Stack gap={0} style={{ minWidth: 0 }}>
        {nameTo ? (
          <Anchor component={Link} to={nameTo} {...textProps}>
            {name}
          </Anchor>
        ) : (
          <Text {...textProps}>{name}</Text>
        )}
        {detail}
      </Stack>
    </Group>
  );
}
