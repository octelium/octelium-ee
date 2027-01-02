import "@/index.css";
import "@mantine/core/styles.layer.css";
import "@mantine/notifications/styles.layer.css";
import * as CoreP from "@/apis/corev1/corev1";
import clusterConfigRouter from "@/pages/core/ClusterConfig/router";
import store from "@/store";
import { queryClient } from "@/utils";
import * as clients from "@/utils/client";
import cssVariablesResolver from "@/utils/theme/cssVariables";
import themeMantine from "@/utils/theme/mantine";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import { JsonValue } from "@protobuf-ts/runtime";
import { QueryClientProvider } from "@tanstack/react-query";
import React from "react";
import { createRoot } from "react-dom/client";
import { Provider } from "react-redux";
import { createMemoryRouter, Outlet } from "react-router";
import { RouterProvider } from "react-router/dom";

declare global {
  interface Window {
    coreConfig: {
      calls: { service: string; method: string; request: JsonValue }[];
      saved?: JsonValue;
    };
  }
}

const params = new URLSearchParams(window.location.search);
const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="24" fill="#2563eb"/></svg>';
const certificate = "-----BEGIN CERTIFICATE-----\ncm9vdA==\n-----END CERTIFICATE-----";
window.coreConfig = { calls: [] };

let config = CoreP.ClusterConfig.create({
  apiVersion: "core/v1",
  kind: "ClusterConfig",
  metadata: { name: "cluster", uid: "core-cluster-config", resourceVersion: "1" },
  spec: {
    dns: {
      fallbackZone: { servers: ["1.1.1.1"], domains: ["fallback.example.com"], cacheDuration: { type: { oneofKind: "seconds", seconds: 30 } } },
      zones: [{ domains: ["internal.example.com"], servers: ["10.0.0.53"], cacheDuration: { type: { oneofKind: "minutes", minutes: 5 } } }],
    },
    authenticator: {
      enablePasskeyLogin: true,
      fido: { userVerification: CoreP.ClusterConfig_Spec_Authenticator_FIDO_UserVerification.PREFERRED },
      tpm: { endorsementTrust: { mode: CoreP.ClusterConfig_Spec_Authenticator_TPM_EndorsementTrust_Mode.VERIFY_IF_PRESENT, trustedCAs: [certificate], intermediateCAs: [certificate.replace("cm9vdA==", "aW50ZXJtZWRpYXRl")] } },
    },
    authentication: {
      login: { icon: { type: { oneofKind: "inline", inline: svg } } },
      geolocation: {
        type: {
          oneofKind: "mmdb",
          mmdb: { type: { oneofKind: "upstream", upstream: { url: "https://geo.example.com/country.mmdb", auth: { type: { oneofKind: "basic", basic: { username: "geo", password: { type: { oneofKind: "fromSecret", fromSecret: "geo-password" } } } } } } } },
        },
      },
    },
    ingress: { useForwardedForHeader: true, xffNumTrustedHops: 2 },
    session: { human: { maxPerUser: 12 } },
  },
});

if (params.get("scenario") === "empty") config.spec = undefined;
if (params.get("scenario") === "bytes") {
  config.spec!.authentication!.login!.icon!.type = {
    oneofKind: "inlineBytes",
    inlineBytes: new TextEncoder().encode(svg),
  };
}
if (params.get("scenario") === "rules") {
  const condition = (match: string) => CoreP.Condition.create({ type: { oneofKind: "match", match } });
  config.spec!.authenticator!.postAuthenticationRules = [
    CoreP.ClusterConfig_Spec_Authenticator_Rule.create({ name: "fido-only", effect: CoreP.ClusterConfig_Spec_Authenticator_Rule_Effect.ALLOW, condition: condition('ctx.authenticator.status.type == "FIDO"') }),
  ];
  config.spec!.authenticator!.authenticationEnforcementRules = [
    CoreP.ClusterConfig_Spec_Authenticator_EnforcementRule.create({ effect: CoreP.ClusterConfig_Spec_Authenticator_EnforcementRule_Effect.ENFORCE, condition: condition("size(ctx.authenticatorList.items) > 0") }),
  ];
  config.spec!.authenticator!.registrationEnforcementRules = [
    CoreP.ClusterConfig_Spec_Authenticator_EnforcementRule.create({ effect: CoreP.ClusterConfig_Spec_Authenticator_EnforcementRule_Effect.RECOMMEND, condition: condition("size(ctx.authenticatorList.items) == 0") }),
  ];
  config.spec!.authentication!.login!.defaultServiceRules = [
    CoreP.ClusterConfig_Spec_Authentication_Login_DefaultServiceRule.create({ name: "wiki.team", condition: condition('"admins" in ctx.user.spec.groups') }),
  ];
}
if (params.get("scenario") === "config") {
  config.spec!.authentication!.login!.icon!.type = { oneofKind: "fromConfig", fromConfig: "brand-icon" };
  config.spec!.authentication!.login!.defaultServiceRules = [
    CoreP.ClusterConfig_Spec_Authentication_Login_DefaultServiceRule.create({ name: "dashboard.default", condition: { type: { oneofKind: "matchAny", matchAny: true } } }),
  ];
  config.spec!.authentication!.geolocation!.type = { oneofKind: "mmdb", mmdb: { type: { oneofKind: "fromConfig", fromConfig: "geo-database" } } };
}

const configs = ["brand-icon", "geo-database"].map((name) => CoreP.Config.create({
  apiVersion: "core/v1",
  kind: "Config",
  metadata: { name, uid: `config-${name}` },
}));

const services = ["dashboard.default", "wiki.team"].map((name) => CoreP.Service.create({
  apiVersion: "core/v1",
  kind: "Service",
  metadata: { name, uid: `service-${name}` },
  spec: { mode: CoreP.Service_Spec_Mode.WEB, isPublic: true },
}));

for (const client of [clients.getClientCore(), clients.getClientVisibilityCore()]) {
  for (const method of client.methods) {
    Object.getPrototypeOf(client)[method.localName] = async (request: CoreP.ClusterConfig) => {
      window.coreConfig.calls.push({ service: client.typeName, method: method.localName, request: method.I.toJson(request) });
      if (method.localName === "getClusterConfig") return { response: CoreP.ClusterConfig.clone(config) };
      if (method.localName === "updateClusterConfig") {
        config = CoreP.ClusterConfig.clone(request);
        config.metadata!.resourceVersion = String(Number(config.metadata!.resourceVersion) + 1);
        window.coreConfig.saved = CoreP.ClusterConfig.toJson(config);
        return { response: CoreP.ClusterConfig.clone(config) };
      }
      if (method.localName === "listService") return { response: CoreP.ServiceList.create({ items: services }) };
      if (method.localName === "listConfig") return { response: CoreP.ConfigList.create({ items: configs }) };
      return { response: method.O.create() };
    };
  }
}

const router = createMemoryRouter([
  {
    path: "/core",
    element: <main className="mx-auto min-w-0 max-w-6xl p-3 sm:p-6"><Outlet /></main>,
    children: [clusterConfigRouter()],
  },
], { initialEntries: ["/core/clusterconfig"] });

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
