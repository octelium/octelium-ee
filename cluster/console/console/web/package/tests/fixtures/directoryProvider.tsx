import "@/index.css";
import "@mantine/core/styles.layer.css";
import * as CoreP from "@/apis/corev1/corev1";
import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import ResourceEditPage from "@/components/ResourceLayout/ResourceEdit";
import ResourceItemDrawer from "@/components/ResourceLayout/ResourceItemDrawer";
import ResourceItemMainPage from "@/components/ResourceLayout/ResourceItemMainPage";
import ResourceListPage from "@/components/ResourceLayout/ResourceList";
import DirectoryProviderEdit from "@/pages/enterprise/DirectoryProvider/Edit";
import directoryProviderInfo from "@/pages/enterprise/DirectoryProvider/router";
import store from "@/store";
import * as clients from "@/utils/client";
import cssVariablesResolver from "@/utils/theme/cssVariables";
import themeMantine from "@/utils/theme/mantine";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import React from "react";
import { createRoot } from "react-dom/client";
import { Provider } from "react-redux";
import { createMemoryRouter, Outlet } from "react-router";
import { RouterProvider } from "react-router/dom";

declare global {
  interface Window {
    directoryProvider: {
      calls: { method: string; request: any }[];
      value?: any;
    };
  }
}

const params = new URLSearchParams(window.location.search);
const calls: { method: string; request: any }[] = [];
window.directoryProvider = { calls };

const at = (seconds: number) =>
  new Date(Date.now() + seconds * 1000).toISOString();

const HOUR = 3600;
const DAY = 24 * HOUR;

const directoryProvider = (
  name: string,
  spec: Record<string, unknown>,
  status: Record<string, unknown>,
) =>
  EnterpriseP.DirectoryProvider.fromJson({
    apiVersion: "enterprise/v1",
    kind: "DirectoryProvider",
    metadata: {
      name,
      uid: `uid-${name}`,
      resourceVersion: "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b",
      createdAt: at(-30 * DAY),
      updatedAt: at(-HOUR),
    },
    spec,
    status,
  });

const session = (name: string, createdAgo: number, setAgo: number) =>
  CoreP.Session.fromJson({
    apiVersion: "core/v1",
    kind: "Session",
    metadata: { name, uid: `uid-${name}`, createdAt: at(-createdAgo) },
    spec: { expiresAt: at(180 * DAY - createdAgo) },
    status: {
      authentication: {
        setAt: at(-setAgo),
        tokenID: `token-${name}`,
        accessTokenDuration: { months: 6 },
      },
    },
  });

const sessions: Record<string, CoreP.Session> = {
  "dp-okta": session("dp-okta", 20 * DAY, 2 * DAY),
  "dp-entra": session("dp-entra", 175 * DAY, DAY),
};

const scimStatus = (name: string, sessionName?: string) => ({
  id: `c6a1f0e2-91d2-4a1e-8f1b-${name.padEnd(12, "0").slice(0, 12)}`,
  userRef: {
    apiVersion: "core/v1",
    kind: "User",
    name: `octelium-dirsync-${name}`,
    uid: `uid-user-${name}`,
  },
  ...(sessionName
    ? {
        sessionRef: {
          apiVersion: "core/v1",
          kind: "Session",
          name: sessionName,
          uid: `uid-${sessionName}`,
        },
      }
    : {}),
});

const providers: Record<string, EnterpriseP.DirectoryProvider> = {
  okta: directoryProvider("okta", { scim: {} }, scimStatus("okta", "dp-okta")),
  entra: directoryProvider(
    "entra",
    { scim: {} },
    scimStatus("entra", "dp-entra"),
  ),
  expired: directoryProvider(
    "expired",
    { scim: {} },
    scimStatus("expired", "dp-expired"),
  ),
  fresh: directoryProvider("fresh", { scim: {} }, { id: "" }),
  google: directoryProvider(
    "google",
    {
      googleWorkspace: {
        customer: "C03az79cb",
        impersonateSubject: "admin@example.com",
        serviceAccount: { fromSecret: "gws-service-account" },
        polling: { interval: { minutes: 15 } },
      },
    },
    {
      id: "dp-google",
      synchronization: {
        state: "SUCCESS",
        createdAt: at(-14 * 60),
        completedAt: at(-13 * 60),
      },
    },
  ),
  "google-draft": directoryProvider(
    "google-draft",
    {
      googleWorkspace: {
        impersonateSubject: "admin@example.com",
        serviceAccount: { fromSecret: "missing-key" },
        polling: { interval: { minutes: 1 } },
      },
    },
    { id: "dp-google-draft" },
  ),
  keycloak: directoryProvider(
    "keycloak",
    {
      keycloak: {
        url: "https://sso.example.com/auth",
        realm: "acme",
        clientID: "octelium-dirsync",
        clientSecret: { fromSecret: "keycloak-client-secret" },
      },
    },
    {
      id: "dp-keycloak",
      synchronization: {
        state: "FAILED",
        createdAt: at(-30 * 60),
        completedAt: at(-27 * 60),
      },
    },
  ),
};

const inventory: Record<string, { users: number; groups: number }> = {
  okta: { users: 128, groups: 9 },
  entra: { users: 41, groups: 3 },
  google: { users: 310, groups: 22 },
};

const secrets = new Set(["gws-service-account", "keycloak-client-secret"]);

const count = (request: any, key: "users" | "groups") => ({
  items: [],
  listResponseMeta: {
    totalCount: inventory[request?.directoryProviderRef?.name]?.[key] ?? 0,
    itemsPerPage: 1,
    page: 0,
  },
});

const handlers: Record<string, (request: any) => unknown> = {
  getDirectoryProvider: (request) => providers[request?.name],
  listDirectoryProvider: () =>
    EnterpriseP.DirectoryProviderList.create({
      apiVersion: "enterprise/v1",
      kind: "DirectoryProviderList",
      items: (params.get("names") ?? "okta")
        .split(",")
        .map((name) => providers[name])
        .filter(Boolean),
      listResponseMeta: { totalCount: 1, itemsPerPage: 25, page: 0 },
    }),
  getDirectoryProviderSummary: () => ({
    totalNumber: 3,
    totalDisabled: 0,
    totalSCIM: 1,
    totalGoogleWorkspace: 1,
    totalKeycloak: 1,
    totalSynchronizing: 0,
    totalSynchronizationSuccess: 1,
    totalSynchronizationFailed: 1,
    totalUser: 479,
    totalGroup: 34,
  }),
  listDirectoryProviderUser: (request) => count(request, "users"),
  listDirectoryProviderGroup: (request) => count(request, "groups"),
  getSession: (request) => sessions[request?.name],
  getSecret: (request) =>
    secrets.has(request?.name)
      ? {
          apiVersion: "enterprise/v1",
          kind: "Secret",
          metadata: { name: request.name },
        }
      : undefined,
  generateDirectoryProviderCredential: () => ({
    type: { oneofKind: "bearer", bearer: { accessToken: "scim-token-value" } },
  }),
  synchronizeDirectoryProvider: () => ({}),
  updateDirectoryProvider: (request) => request,
};

for (const client of [
  clients.getClientEnterprise(),
  clients.getClientVisibilityEnterprise(),
  clients.getClientCore(),
  clients.getClientVisibilityCore(),
]) {
  for (const method of client.methods) {
    Object.getPrototypeOf(client)[method.localName] = async (request: any) => {
      calls.push({ method: method.localName, request });
      const handler = handlers[method.localName];
      if (handler) {
        const response = handler(request);
        if (!response) throw new RpcError("Not found", "NOT_FOUND");
        return { response };
      }
      return { response: method.O.create() };
    };
  }
}

const EditOnly = () => {
  const item = providers[params.get("name") ?? "okta"];
  return (
    <div
      className="mx-auto p-6"
      style={{ maxWidth: Number(params.get("width") ?? 896) }}
    >
      <DirectoryProviderEdit
        item={item}
        onUpdate={(next: EnterpriseP.DirectoryProvider) => {
          window.directoryProvider.value =
            EnterpriseP.DirectoryProvider.toJson(next);
        }}
      />
    </div>
  );
};

const router = createMemoryRouter(
  [
    {
      path: "/",
      element: <Outlet />,
      children: [
        { path: "edit-only", element: <EditOnly /> },
        {
          path: "enterprise/directoryproviders",
          element: (
            <div className="mx-auto max-w-6xl p-4">
              <ResourceListPage info={directoryProviderInfo} />
            </div>
          ),
          children: [
            {
              path: ":name",
              element: <ResourceItemDrawer />,
              children: [
                {
                  path: "",
                  element: (
                    <ResourceItemMainPage
                      infoComponent={directoryProviderInfo.infoItemsGetter}
                    />
                  ),
                },
                {
                  path: "edit",
                  element: (
                    <ResourceEditPage
                      specComponent={directoryProviderInfo.Item.Edit!}
                    />
                  ),
                },
              ],
            },
          ],
        },
      ],
    },
  ],
  { initialEntries: [params.get("path") ?? "/edit-only"] },
);

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <Provider store={store}>
      <MantineProvider
        theme={themeMantine}
        cssVariablesResolver={cssVariablesResolver}
        forceColorScheme={params.get("theme") === "dark" ? "dark" : "light"}
      >
        <Notifications />
        <QueryClientProvider client={queryClient}>
          <React.Suspense fallback={null}>
            <RouterProvider router={router} />
          </React.Suspense>
        </QueryClientProvider>
      </MantineProvider>
    </Provider>
  </React.StrictMode>,
);
