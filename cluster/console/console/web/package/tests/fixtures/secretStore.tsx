import "@/index.css";
import "@mantine/core/styles.layer.css";
import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import ResourceEditPage from "@/components/ResourceLayout/ResourceEdit";
import ResourceItemDrawer from "@/components/ResourceLayout/ResourceItemDrawer";
import ResourceItemMainPage from "@/components/ResourceLayout/ResourceItemMainPage";
import ResourceListPage from "@/components/ResourceLayout/ResourceList";
import SecretStoreEdit from "@/pages/enterprise/SecretStore/Edit";
import secretStoreInfo from "@/pages/enterprise/SecretStore/router";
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
    secretStore: {
      calls: { method: string; request: any }[];
      value?: any;
    };
  }
}

const params = new URLSearchParams(window.location.search);
const calls: { method: string; request: any }[] = [];
window.secretStore = { calls };

const at = (seconds: number) =>
  new Date(Date.now() + seconds * 1000).toISOString();

const HOUR = 3600;
const DAY = 24 * HOUR;

const secretStore = (
  name: string,
  spec: Record<string, unknown>,
  status: Record<string, unknown>,
  updatedAt: string,
) =>
  EnterpriseP.SecretStore.fromJson({
    apiVersion: "enterprise/v1",
    kind: "SecretStore",
    metadata: {
      name,
      uid: `uid-${name}`,
      resourceVersion: "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b",
      createdAt: at(-30 * DAY),
      updatedAt,
    },
    spec,
    status,
  });

const vaultSync = {
  state: "SUCCESS",
  createdAt: at(-3 * HOUR),
  completedAt: at(-3 * HOUR + 14),
};

const stores: Record<string, EnterpriseP.SecretStore> = {
  default: secretStore(
    "default",
    { kubernetes: {} },
    { type: "KUBERNETES", state: "OK" },
    at(-30 * DAY),
  ),
  vault: secretStore(
    "vault",
    {
      hashicorpVault: {
        address: "https://vault.example.com:8200",
        role: "octelium-secretman",
        key: "octelium-kek",
      },
    },
    {
      type: "TYPE_HASHICORP_VAULT",
      state: "OK",
      synchronization: vaultSync,
      lastSynchronizations: [
        vaultSync,
        {
          state: "FAILED",
          createdAt: at(-2 * DAY),
          completedAt: at(-2 * DAY + 4),
        },
      ],
    },
    at(-3 * HOUR + 14),
  ),
  aws: secretStore(
    "aws",
    {
      awsKeyManagementService: {
        keyID:
          "arn:aws:kms:eu-west-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
        region: "eu-west-1",
      },
    },
    {
      type: "TYPE_AWS_KMS",
      state: "OK",
      synchronization: {
        state: "SUCCESS",
        createdAt: at(-2 * DAY),
        completedAt: at(-2 * DAY + 9),
      },
    },
    at(-HOUR),
  ),
  "aws-china": secretStore(
    "aws-china",
    {
      awsKeyManagementService: {
        keyID:
          "arn:aws-cn:kms:cn-north-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
        region: "cn-north-1",
      },
    },
    { type: "TYPE_AWS_KMS", state: "OK" },
    at(-HOUR),
  ),
  gcp: secretStore(
    "gcp",
    {
      googleCloudKeyManagementService: {
        project: "acme-security",
        location: "europe-west1",
        keyRing: "octelium",
        key: "octelium-kek",
      },
    },
    {
      type: "TYPE_GCP_KMS",
      state: "OK",
      synchronization: {
        state: "FAILED",
        createdAt: at(-20 * 60),
        completedAt: at(-20 * 60 + 3),
      },
    },
    at(-20 * 60 + 3),
  ),
  azure: secretStore(
    "azure",
    {
      azureKeyVault: {
        clientID: "6f1d2b9c-7a51-4c4e-9a0f-2d8f2f4f8b11",
        tenantID: "0b3f1e7a-24c4-4a42-8e0e-7c1c2f9e5d21",
        vaultURL: "https://acme-octelium.vault.azure.net",
        key: "octelium-kek",
      },
    },
    {
      type: "TYPE_AZURE_KEY_VAULT",
      state: "LOADING",
      synchronization: { state: "SYNCING", createdAt: at(-30) },
    },
    at(-30),
  ),
};

const handlers: Record<string, (request: any) => unknown> = {
  getSecretStore: (request) => stores[request?.name],
  listSecretStore: () =>
    EnterpriseP.SecretStoreList.create({
      apiVersion: "enterprise/v1",
      kind: "SecretStoreList",
      items: (params.get("names") ?? "default")
        .split(",")
        .map((name) => stores[name])
        .filter(Boolean),
      listResponseMeta: { totalCount: 1, itemsPerPage: 25, page: 0 },
    }),
  getSecretStoreSummary: () => ({
    totalNumber: 1,
    totalKubernetes: 1,
    totalAzureKeyVault: 0,
    totalHashicorpVault: 0,
    totalGCPKMS: 0,
    totalAWSKMS: 0,
    totalOK: 1,
    totalLoading: 0,
    totalSynchronizing: 0,
    totalSynchronizationSuccess: 0,
    totalSynchronizationFailed: 0,
  }),
  updateSecretStore: (request) => request,
  synchronizeSecretStore: () => ({}),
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
  const item = stores[params.get("name") ?? "default"];
  return (
    <div
      className="mx-auto p-6"
      style={{ maxWidth: Number(params.get("width") ?? 896) }}
    >
      <SecretStoreEdit
        item={item}
        onUpdate={(next: EnterpriseP.SecretStore) => {
          window.secretStore.value = EnterpriseP.SecretStore.toJson(next);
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
          path: "enterprise/secretstores",
          element: (
            <div className="mx-auto max-w-6xl p-4">
              <ResourceListPage info={secretStoreInfo} />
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
                      infoComponent={secretStoreInfo.infoItemsGetter}
                      unDeletable
                    />
                  ),
                },
                {
                  path: "edit",
                  element: (
                    <ResourceEditPage
                      specComponent={secretStoreInfo.Item.Edit!}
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
