import {
  ActionIcon,
  AppShell,
  Badge,
  Box,
  Burger,
  Button,
  Divider,
  Group,
  Menu,
  NavLink,
  ScrollArea,
  Stack,
  Text,
  ThemeIcon,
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
        width: 272,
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
        <Box className="product-header-layout" px={{ base: "xs", sm: "xl" }}>
          <Group className="product-header-identity" gap="xs" wrap="nowrap">
            <Burger
              aria-label={mobileOpened ? "Close navigation" : "Open navigation"}
              hiddenFrom="md"
              onClick={() => setMobileOpened((current) => !current)}
              opened={mobileOpened}
              size="sm"
            />
            <Tooltip label={desktopOpened ? "Unpin navigation" : "Pin navigation"}>
              <ActionIcon
                aria-label={desktopOpened ? "Unpin navigation" : "Pin navigation"}
                onClick={toggleDesktopNavigation}
                variant={desktopOpened ? "light" : "subtle"}
                visibleFrom="md"
              >
                {desktopOpened ? (
                  <IconLayoutSidebarLeftCollapse size={19} stroke={1.8} />
                ) : (
                  <IconLayoutSidebarLeftExpand size={19} stroke={1.8} />
                )}
              </ActionIcon>
            </Tooltip>
            <Link aria-label="Slipramp home" className="product-brand" to="/">
              <span aria-hidden="true" className="product-mark" />
              <span className="product-name">Slipramp</span>
            </Link>
            <Text c="dimmed" className="product-tagline" size="sm" visibleFrom="sm">
              Infrastructure control plane
            </Text>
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
            <Stack gap="xs">
              <Group justify="space-between" wrap="nowrap">
                <Identity
                  avatarSize={30}
                  detail={
                    <Text c="dimmed" size="xs">
                      Signed in
                    </Text>
                  }
                  name={principal.displayName}
                />
                <Badge variant="light">{principal.role}</Badge>
              </Group>
              <Form action="/logout" method="post">
                <Button
                  fullWidth
                  leftSection={<IconLogout size={16} stroke={1.8} />}
                  size="compact-sm"
                  type="submit"
                  variant="subtle"
                >
                  Log out
                </Button>
              </Form>
            </Stack>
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
    <Stack gap={4}>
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
            className="navigation-link"
            component={Link}
            key={item.to}
            label={item.label}
            leftSection={
              <ThemeIcon size={28} variant={active ? "filled" : "light"}>
                <ItemIcon size={17} stroke={1.9} />
              </ThemeIcon>
            }
            onClick={closeMobile}
            to={item.to}
            variant="light"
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
