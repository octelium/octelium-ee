import "@/index.css";
import "@mantine/core/styles.layer.css";
import "@mantine/notifications/styles.layer.css";
import * as CoreP from "@/apis/corev1/corev1";
import { CommonListOptions } from "@/apis/metav1/metav1";
import { CommandPaletteProvider, CommandPaletteTrigger } from "@/components/CommandPalette";
import PageHeader from "@/components/PageHeader";
import { PageHeaderProvider } from "@/components/PageHeader/context";
import coreRouter from "@/pages/core/router";
import store from "@/store";
import { queryClient } from "@/utils";
import * as clients from "@/utils/client";
import cssVariablesResolver from "@/utils/theme/cssVariables";
import themeMantine from "@/utils/theme/mantine";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import { JsonValue } from "@protobuf-ts/runtime";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { QueryClientProvider } from "@tanstack/react-query";
import React from "react";
import { createRoot } from "react-dom/client";
import { Provider } from "react-redux";
import { createMemoryRouter, Link, Outlet, useLocation } from "react-router";
import { RouterProvider } from "react-router/dom";

const params = new URLSearchParams(window.location.search);
const scenario = params.get("scenario");
const state = {
  calls: [] as { service: string; method: string; request: JsonValue }[],
  created: [] as JsonValue[],
  updated: [] as JsonValue[],
  deleted: [] as string[],
  cluster: undefined as JsonValue | undefined,
};
declare global {
  interface Window {
    configResource: typeof state;
  }
}
window.configResource = state;

const configs = new Map<string, CoreP.Config>();
for (const [index, name] of ["brand-icon", "country-database", "site-settings"].entries()) {
  configs.set(name, CoreP.Config.create({
    apiVersion: "core/v1",
    kind: "Config",
    metadata: { name, uid: `config-${name}`, resourceVersion: "1", displayName: index === 2 ? "Site configuration" : "", description: index === 2 ? "Public appearance and site settings" : "", createdAt: { seconds: 1700000000 + index, nanos: 0 } },
    spec: {},
    data: { type: { oneofKind: "value", value: "Stored configuration" } },
  }));
}
if (scenario === "empty") configs.clear();
if (scenario === "many") {
  for (let index = 0; index < 125; index++) {
    const name = `config-${String(index).padStart(3, "0")}`;
    configs.set(name, CoreP.Config.create({ apiVersion: "core/v1", kind: "Config", metadata: { name, uid: name, resourceVersion: "1" }, spec: {} }));
  }
  configs.set("zz-target", CoreP.Config.create({ apiVersion: "core/v1", kind: "Config", metadata: { name: "zz-target", uid: "target", displayName: "Far away configuration" }, spec: {} }));
}

const publicConfig = (item: CoreP.Config) => {
  const next = CoreP.Config.clone(item);
  next.data = undefined;
  return next;
};
let cluster = CoreP.ClusterConfig.create({
  apiVersion: "core/v1",
  kind: "ClusterConfig",
  metadata: { name: "cluster", uid: "cluster-config", resourceVersion: "1" },
  spec: {
    authentication: {
      login: { icon: { type: { oneofKind: "fromConfig", fromConfig: "brand-icon" } } },
      geolocation: { type: { oneofKind: "mmdb", mmdb: { type: { oneofKind: "fromConfig", fromConfig: "country-database" } } } },
    },
    ingress: { useForwardedForHeader: true, xffNumTrustedHops: 2 },
  },
});
let listCount = 0;

type Request = CoreP.Config & { name?: string; uid?: string; common?: CommonListOptions };
for (const client of [clients.getClientCore(), clients.getClientVisibilityCore(), clients.getClientEnterprise()]) {
  for (const method of client.methods) {
    Object.getPrototypeOf(client)[method.localName] = async (request: Request) => {
      state.calls.push({ service: client.typeName, method: method.localName, request: method.I.toJson(method.I.create(request)) });
      if (method.localName === "listConfig") {
        listCount++;
        if (scenario === "list-error" && listCount === 1) throw new RpcError("Config access denied", "PERMISSION_DENIED");
        const common = request.common;
        const page = common?.page ?? 0;
        const size = common?.itemsPerPage || 25;
        const items = [...configs.values()].sort((a, b) => {
          const compared = common?.orderBy?.type === 1
            ? a.metadata!.name.localeCompare(b.metadata!.name)
            : (a.metadata!.createdAt?.seconds ?? 0) - (b.metadata!.createdAt?.seconds ?? 0);
          return common?.orderBy?.mode === 2 ? -compared : compared;
        });
        return { response: CoreP.ConfigList.create({
          apiVersion: "core/v1", kind: "ConfigList",
          items: items.slice(page * size, (page + 1) * size).map(publicConfig),
          listResponseMeta: { page, itemsPerPage: size, totalCount: items.length, hasMore: (page + 1) * size < items.length },
        }) };
      }
      if (method.localName === "getConfig") {
        const item = request.uid
          ? [...configs.values()].find((item) => item.metadata?.uid === request.uid)
          : configs.get(request.name ?? "");
        if (!item) throw new RpcError("Config does not exist", "NOT_FOUND");
        return { response: publicConfig(item) };
      }
      if (method.localName === "createConfig" || method.localName === "updateConfig") {
        if (scenario === "save-error") throw new RpcError("Config update rejected", "INVALID_ARGUMENT");
        if (!request.data?.type.oneofKind) throw new RpcError("Empty Config data", "INVALID_ARGUMENT");
        const next = CoreP.Config.clone(request);
        next.metadata!.uid ||= `config-${next.metadata!.name}`;
        next.metadata!.resourceVersion = String(Number(next.metadata!.resourceVersion || "0") + 1);
        configs.set(next.metadata!.name, next);
        (method.localName === "createConfig" ? state.created : state.updated).push(CoreP.Config.toJson(next));
        return { response: publicConfig(next) };
      }
      if (method.localName === "deleteConfig") {
        const item = [...configs.values()].find((item) => item.metadata?.uid === request.uid);
        if (item) {
          state.deleted.push(item.metadata!.name);
          configs.delete(item.metadata!.name);
        }
      }
      if (method.localName === "getClusterConfig") return { response: CoreP.ClusterConfig.clone(cluster) };
      if (method.localName === "updateClusterConfig") {
        cluster = CoreP.ClusterConfig.clone(request as unknown as CoreP.ClusterConfig);
        cluster.metadata!.resourceVersion = String(Number(cluster.metadata!.resourceVersion) + 1);
        state.cluster = CoreP.ClusterConfig.toJson(cluster);
        return { response: CoreP.ClusterConfig.clone(cluster) };
      }
      return { response: method.O.create() };
    };
  }
}

const Layout = () => {
  const location = useLocation();
  return (
    <PageHeaderProvider>
      <CommandPaletteProvider>
        <main className="mx-auto min-w-0 max-w-6xl px-4 pb-4 pt-24 sm:px-6 sm:pb-6">
          <div className="flex min-w-0 items-center justify-between gap-3">
            <nav className="flex gap-3 text-xs"><Link to="/core/configs">Configs</Link><Link to="/core/clusterconfig">ClusterConfig</Link><Link to="/elsewhere">Leave page</Link></nav>
            <CommandPaletteTrigger />
          </div>
          <PageHeader />
          <output data-testid="location" className="sr-only">{location.pathname}{location.search}</output>
          <Outlet />
        </main>
      </CommandPaletteProvider>
    </PageHeaderProvider>
  );
};

const router = createMemoryRouter([
  { path: "/", element: <Layout />, children: [coreRouter(), { path: "elsewhere", element: <span>Another page</span> }] },
], { initialEntries: [params.get("path") ?? "/core/configs"] });
queryClient.setDefaultOptions({ queries: { retry: false } });

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <Provider store={store}>
      <MantineProvider theme={themeMantine} cssVariablesResolver={cssVariablesResolver} forceColorScheme={params.get("theme") === "dark" ? "dark" : "light"}>
        <Notifications />
        <QueryClientProvider client={queryClient}>
          <RouterProvider router={router} />
        </QueryClientProvider>
      </MantineProvider>
    </Provider>
  </React.StrictMode>,
);
