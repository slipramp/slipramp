import {
  ActionIcon,
  AppShell,
  Box,
  Burger,
  Divider,
  Group,
  Menu,
  NavLink,
  ScrollArea,
  Stack,
  Text,
  Tooltip,
  isMantineColorScheme,
  useMantineColorScheme,
} from "@mantine/core";
import {
  IconArrowsDiff,
  IconCheck,
  IconDatabase,
  IconDeviceDesktop,
  IconFolder,
  IconGitBranch,
  IconGitCommit,
  IconHistory,
  IconInbox,
  IconKey,
  IconLayoutSidebarLeftCollapse,
  IconLayoutSidebarLeftExpand,
  IconListDetails,
  IconLock,
  IconLogout,
  IconMapPin,
  IconMoon,
  IconNotification,
  IconRocket,
  IconRoute,
  IconServer2,
  IconSparkles,
  IconSun,
  IconTargetArrow,
  IconUsers,
  type TablerIcon,
} from "@tabler/icons-react";
import { useEffect, useState, type ReactNode } from "react";
import { Form, Link, useLocation, useNavigation } from "react-router";

import type { ProductPrincipal } from "~/api/generated";
import { ActivityRefreshControl, ActivityRefreshProvider } from "~/features/shell/activity-refresh";
import { GlobalSearch } from "~/features/search/global-search";
import { HeaderPattern } from "~/features/shell/header-pattern";
import { Identity } from "~/shared/identity";
import { PerformanceFooter } from "~/features/performance/performance-footer";
import { TimeZoneControl } from "~/features/shell/time-zone-control";
import { useThemePreset } from "~/features/shell/theme-preset";

type NavigationItem = {
  icon: TablerIcon;
  label: string;
  to: string;
};

const navigationGroups: Array<{
  feature?: "kargo";
  label: string;
  items: NavigationItem[];
}> = [
  {
    items: [
      { icon: IconInbox, label: "Inbox", to: "/" },
      { icon: IconTargetArrow, label: "Targets", to: "/targets" },
      { icon: IconHistory, label: "Runs", to: "/runs" },
      { icon: IconGitCommit, label: "Commits", to: "/commits" },
      { icon: IconNotification, label: "Notifications", to: "/notification-deliveries" },
    ],
    label: "Operate",
  },
  {
    feature: "kargo",
    items: [
      { icon: IconFolder, label: "Projects", to: "/promotion-projects" },
      { icon: IconListDetails, label: "Stages", to: "/promotion-stages" },
      { icon: IconRoute, label: "Pipelines", to: "/promotion-pipelines" },
      { icon: IconRocket, label: "Promotions", to: "/promotions" },
      {
        icon: IconArrowsDiff,
        label: "Branch drift",
        to: "/promotion-branch-drift?status=drifted",
      },
    ],
    label: "Promote",
  },
  {
    items: [
      { icon: IconGitBranch, label: "Repositories", to: "/repositories" },
      { icon: IconServer2, label: "Clusters", to: "/clusters" },
      { icon: IconMapPin, label: "Placements", to: "/placements" },
      { icon: IconDatabase, label: "Artifact storage", to: "/artifact-storage" },
    ],
    label: "Inventory",
  },
];

export function ProductShell({
  children,
  kargoEnabled,
  principal,
}: Readonly<{ children: ReactNode; kargoEnabled: boolean; principal?: ProductPrincipal }>) {
  return (
    <ActivityRefreshProvider>
      <ProductShellLayout kargoEnabled={kargoEnabled} principal={principal}>
        {children}
      </ProductShellLayout>
    </ActivityRefreshProvider>
  );
}

function ProductShellLayout({
  children,
  kargoEnabled,
  principal,
}: Readonly<{ children: ReactNode; kargoEnabled: boolean; principal?: ProductPrincipal }>) {
  const [mobileOpened, setMobileOpened] = useState(false);
  const [desktopOpened, setDesktopOpened] = useState(true);
  const navigation = useNavigation();
  const loading = navigation.state !== "idle";

  function toggleDesktopNavigation() {
    setDesktopOpened((current) => !current);
  }

  return (
    <AppShell
      className="product-shell"
      header={{ height: 64 }}
      navbar={{
        breakpoint: "md",
        collapsed: { desktop: !desktopOpened, mobile: !mobileOpened },
        width: 236,
      }}
      padding={{ base: "md", sm: "xl" }}
    >
      <Box
        aria-hidden={!loading}
        aria-label="Loading page"
        className="global-loading-bar"
        component="output"
        data-active={loading || undefined}
      >
        <Box component="span" />
      </Box>

      <AppShell.Header className="product-header">
        <HeaderPattern />
        <Box className="product-header-layout" px={{ base: "xs", sm: "lg" }}>
          <Group className="product-header-identity" gap="xs" wrap="nowrap">
            <Burger
              aria-label={mobileOpened ? "Close navigation" : "Open navigation"}
              hiddenFrom="md"
              onClick={() => setMobileOpened((current) => !current)}
              opened={mobileOpened}
              size="sm"
            />
            <Link aria-label="Slipramp home" className="product-brand" to="/">
              <span aria-hidden="true" className="product-mark" />
              <span className="product-name">Slipramp</span>
            </Link>
            <Tooltip label={desktopOpened ? "Unpin navigation" : "Pin navigation"}>
              <ActionIcon
                aria-label={desktopOpened ? "Unpin navigation" : "Pin navigation"}
                onClick={toggleDesktopNavigation}
                size="lg"
                variant="subtle"
                visibleFrom="md"
              >
                {desktopOpened ? (
                  <IconLayoutSidebarLeftCollapse size={19} stroke={1.8} />
                ) : (
                  <IconLayoutSidebarLeftExpand size={19} stroke={1.8} />
                )}
              </ActionIcon>
            </Tooltip>
          </Group>
          <GlobalSearch kargoEnabled={kargoEnabled} />
          <Group className="product-header-controls" gap="xs" h="100%" wrap="nowrap">
            <ActivityRefreshControl />
            <TimeZoneControl />
            <ThemeControl />
          </Group>
        </Box>
      </AppShell.Header>

      <AppShell.Navbar className="product-navbar" p="sm">
        <AppShell.Section component={ScrollArea} grow>
          <Stack gap="md">
            {navigationGroups
              .filter((group) => group.feature !== "kargo" || kargoEnabled)
              .map((group) => (
                <NavigationGroup
                  closeMobile={() => setMobileOpened(false)}
                  group={group}
                  key={group.label}
                />
              ))}
            {principal ? (
              <NavigationGroup
                closeMobile={() => setMobileOpened(false)}
                group={{
                  items: [
                    { icon: IconLock, label: "Global Gates", to: "/gates" },
                    { icon: IconKey, label: "Personal API keys", to: "/access" },
                    ...(principal.role === "admin"
                      ? [
                          {
                            icon: IconUsers,
                            label: "Principals",
                            to: "/principals",
                          },
                        ]
                      : []),
                  ],
                  label: "Administer",
                }}
              />
            ) : null}
          </Stack>
        </AppShell.Section>

        {principal ? (
          <AppShell.Section>
            <Divider mb="sm" />
            <Group gap="xs" justify="space-between" px={4} wrap="nowrap">
              <Identity
                avatarSize={34}
                detail={
                  <Text c="dimmed" size="xs" tt="capitalize">
                    {principal.role}
                  </Text>
                }
                name={principal.displayName}
              />
              <Form action="/logout" method="post">
                <Tooltip label="Log out">
                  <ActionIcon aria-label="Log out" size="lg" type="submit" variant="subtle">
                    <IconLogout size={18} stroke={1.8} />
                  </ActionIcon>
                </Tooltip>
              </Form>
            </Group>
          </AppShell.Section>
        ) : null}
      </AppShell.Navbar>

      <AppShell.Main className="product-main">
        <Box className="page-surface">
          <Box className="page-content">{children}</Box>
          <PerformanceFooter />
        </Box>
      </AppShell.Main>
    </AppShell>
  );
}

function NavigationGroup({
  closeMobile,
  group,
}: Readonly<{
  closeMobile: () => void;
  group: { label: string; items: NavigationItem[] };
}>) {
  const location = useLocation();

  return (
    <Stack gap={2}>
      <Text c="dimmed" className="navigation-label" fw={700} size="xs" tt="uppercase">
        {group.label}
      </Text>
      {group.items.map((item) => {
        const ItemIcon = item.icon;
        const queryIndex = item.to.indexOf("?");
        const itemPathname = queryIndex === -1 ? item.to : item.to.slice(0, queryIndex);
        const active =
          itemPathname === "/"
            ? location.pathname === "/"
            : location.pathname === itemPathname ||
              location.pathname.startsWith(`${itemPathname}/`);

        return (
          <NavLink
            active={active}
            aria-current={active ? "page" : undefined}
            className="navigation-link"
            component={Link}
            key={item.to}
            label={item.label}
            leftSection={<ItemIcon aria-hidden size={18} stroke={active ? 2 : 1.75} />}
            onClick={closeMobile}
            to={item.to}
            variant="filled"
          />
        );
      })}
    </Stack>
  );
}

const themeOptions = [
  { icon: IconSun, label: "Light", value: "light" },
  { icon: IconMoon, label: "Dark", value: "dark" },
  { icon: IconSparkles, label: "Kawaii", value: "kawaii" },
  { icon: IconDeviceDesktop, label: "System", value: "auto" },
];

function ThemeControl() {
  const { colorScheme, setColorScheme } = useMantineColorScheme();
  const { setThemePreset, themePreset } = useThemePreset();
  const activeTheme = themePreset === "kawaii" ? "kawaii" : colorScheme;

  useEffect(() => {
    if (themePreset === "kawaii" && colorScheme !== "light") {
      setColorScheme("light");
    }
  }, [colorScheme, setColorScheme, themePreset]);

  function selectTheme(value: string) {
    if (value === "kawaii") {
      setColorScheme("light");
      setThemePreset("kawaii");
    } else if (isMantineColorScheme(value)) {
      setThemePreset("standard");
      setColorScheme(value);
    }
  }

  return (
    <Menu
      checkIcon={<IconCheck size={15} stroke={2} />}
      position="bottom-end"
      shadow="md"
      width={180}
    >
      <Menu.Target>
        <ActionIcon aria-label="Choose theme" size="lg" title="Choose theme" variant="light">
          {themePreset === "kawaii" ? (
            <IconSparkles size={19} stroke={1.8} />
          ) : (
            <>
              <IconMoon className="mantine-light-hidden" size={19} stroke={1.8} />
              <IconSun className="mantine-dark-hidden" size={19} stroke={1.8} />
            </>
          )}
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown>
        <Menu.Label>Theme</Menu.Label>
        <Menu.RadioGroup onChange={selectTheme} value={activeTheme}>
          {themeOptions.map(({ icon: Icon, label, value }) => (
            <Menu.RadioItem
              closeMenuOnClick
              key={value}
              rightSection={<Icon size={16} stroke={1.8} />}
              value={value}
            >
              {label}
            </Menu.RadioItem>
          ))}
        </Menu.RadioGroup>
      </Menu.Dropdown>
    </Menu>
  );
}
