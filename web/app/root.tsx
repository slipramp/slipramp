import "@fontsource-variable/geist-mono/wght.css";
import "@fontsource-variable/manrope/wght.css";
import "@mantine/core/styles.css";
import "@mantine/notifications/styles.css";
import "./app.css";

import {
  Button,
  Center,
  ColorSchemeScript,
  MantineProvider,
  Modal,
  Paper,
  Stack,
  Text,
  Title,
} from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import { useCallback, useEffect, type ReactNode } from "react";
import {
  isRouteErrorResponse,
  Links,
  Meta,
  Outlet,
  replace,
  Scripts,
  ScrollRestoration,
  useRouteError,
  useRevalidator,
} from "react-router";

import { csrfProtectionMiddleware } from "~/api/csrf.server";
import { createServerAPIClient } from "~/api/client.server";
import { getClientCompatibility } from "~/api/generated";
import { shouldAutomaticallyBeginOIDCLogin } from "~/api/request-auth.server";
import { shouldRevalidateAPIKeyRotation } from "~/features/access/api-key-form";
import {
  getProductAuthentication,
  productAuthenticationMiddleware,
} from "~/features/auth/product-authentication.server";
import {
  claimOIDCLogin,
  clearOIDCLoginClaim,
  oidcLoginLeaseStorageKey,
} from "~/features/auth/oidc-login-coordination";
import { canonicalSearchPaletteLocation } from "~/features/search/search-state";
import { ProductShell } from "~/features/shell/product-shell";
import { LockWarning } from "~/features/gates/lock-warning";
import { loadLockStatus } from "~/features/gates/gate-policy.server";
import { pageTitle } from "~/shared/page-title";
import { serverPerformanceMiddleware } from "~/features/performance/performance.server";
import { sliprampTheme } from "~/features/shell/theme";
import { ThemePresetScript } from "~/features/shell/theme-preset";

import type { Route } from "./+types/root";

export const middleware: Route.MiddlewareFunction[] = [
  csrfProtectionMiddleware,
  serverPerformanceMiddleware,
  productAuthenticationMiddleware,
];

export const shouldRevalidate = shouldRevalidateAPIKeyRotation;

export function meta() {
  return [{ title: pageTitle() }];
}

export function headers() {
  return {
    "Cache-Control": "private, no-store",
    "Referrer-Policy": "same-origin",
    "X-Content-Type-Options": "nosniff",
    "X-Frame-Options": "DENY",
  };
}

export async function loader({ context, request }: Route.LoaderArgs) {
  const canonical = canonicalSearchPaletteLocation(new URL(request.url));
  if (canonical) throw replace(canonical);
  const [authentication, compatibility, globalLock] = await Promise.all([
    getProductAuthentication(context),
    getClientCompatibility({ client: createServerAPIClient(request, context) }),
    loadLockStatus({ context, request }, { kind: "global" }),
  ]);
  return {
    ...authentication,
    globalLock,
    automaticOIDCLogin:
      authentication.authentication === "required" && shouldAutomaticallyBeginOIDCLogin(request),
    kargoEnabled: compatibility.data?.kargoEnabled ?? true,
  };
}

export function Layout({ children }: Readonly<{ children: ReactNode }>) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <meta charSet="utf-8" />
        <meta content="width=device-width, initial-scale=1" name="viewport" />
        <link href="/favicon.ico" rel="icon" sizes="any" />
        <link href="/apple-touch-icon.png" rel="apple-touch-icon" />
        <ColorSchemeScript defaultColorScheme="auto" />
        <ThemePresetScript />
        <Meta />
        <Links />
      </head>
      <body>
        <MantineProvider defaultColorScheme="auto" theme={sliprampTheme}>
          <Notifications position="top-right" />
          {children}
        </MantineProvider>
        <ScrollRestoration />
        <Scripts />
      </body>
    </html>
  );
}

export default function App({ loaderData }: Route.ComponentProps) {
  if (loaderData.authentication === "required") {
    return <LoginPrompt automatic={loaderData.automaticOIDCLogin} />;
  }
  if (loaderData.authentication === "unavailable") {
    return <AuthenticationUnavailable />;
  }

  return (
    <>
      <AuthenticationSync />
      <Modal.Stack>
        <ProductShell kargoEnabled={loaderData.kargoEnabled} principal={loaderData.principal}>
          {loaderData.principal && (
            <LockWarning
              key={loaderData.principal.principalId}
              initial={loaderData.globalLock}
              owner={{ kind: "global" }}
              gatesPath="/gates"
            />
          )}
          <Outlet />
        </ProductShell>
      </Modal.Stack>
    </>
  );
}

export function ErrorBoundary() {
  const error = useRouteError();
  const responseError = isRouteErrorResponse(error) ? error : undefined;
  const title = responseError
    ? `${responseError.status} ${responseError.statusText || "Request failed"}`
    : "Something went wrong";
  const message =
    responseError && typeof responseError.data === "string"
      ? responseError.data
      : "Slipramp could not render this page. Try again, or return to the target index.";

  return (
    <Center mih="100vh" p="md">
      <Paper maw={520} p="xl" shadow="sm" withBorder>
        <Stack align="flex-start" gap="md">
          <Stack gap={4}>
            <Title order={1}>{title}</Title>
            <Text c="dimmed">{message}</Text>
          </Stack>
          <Button component="a" href="/">
            Return to targets
          </Button>
        </Stack>
      </Paper>
    </Center>
  );
}

function LoginPrompt({ automatic }: Readonly<{ automatic: boolean }>) {
  const revalidator = useRevalidator();
  const startLogin = useCallback(async (force: boolean) => {
    const storage = browserLocalStorage();
    const claim = storage
      ? await claimOIDCLogin(storage, window.navigator.locks, { force })
      : force
        ? "claimed"
        : "unsupported";
    if (claim === "claimed") {
      window.location.assign("/api/v1/auth/login");
    }
  }, []);

  useEffect(() => {
    if (automatic) void startLogin(false);
  }, [automatic, startLogin]);

  useEffect(() => {
    const handleStorage = (event: StorageEvent) => {
      if (event.key === oidcLoginLeaseStorageKey && event.newValue === null) {
        void revalidator.revalidate();
      }
    };

    window.addEventListener("storage", handleStorage);
    return () => window.removeEventListener("storage", handleStorage);
  }, [revalidator]);

  return (
    <Center mih="100vh" p="md">
      <Paper maw={420} p="xl" shadow="sm" withBorder>
        <Stack align="flex-start" gap="md">
          <Stack gap={4}>
            <Title order={1}>Sign in to Slipramp</Title>
            <Text c="dimmed">
              Continue with the identity provider configured for this installation. If another tab
              is already signing in, this tab will reconnect when it finishes.
            </Text>
          </Stack>
          <Button onClick={() => void startLogin(true)}>Sign in here</Button>
        </Stack>
      </Paper>
    </Center>
  );
}

function AuthenticationSync() {
  useEffect(() => {
    const storage = browserLocalStorage();
    if (storage) clearOIDCLoginClaim(storage);
  }, []);

  return null;
}

function browserLocalStorage() {
  try {
    return window.localStorage;
  } catch {
    return undefined;
  }
}

function AuthenticationUnavailable() {
  return (
    <Center mih="100vh" p="md">
      <Paper maw={420} p="xl" shadow="sm" withBorder>
        <Stack gap={4}>
          <Title order={1}>Slipramp is unavailable</Title>
          <Text c="dimmed">
            The web application could not verify your session with the Slipramp Server.
          </Text>
        </Stack>
      </Paper>
    </Center>
  );
}
