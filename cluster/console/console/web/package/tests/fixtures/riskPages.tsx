import "@/index.css";
import "@mantine/core/styles.layer.css";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as RiskP from "@/apis/riskv1/riskv1";
import createRiskRouter from "@/pages/risk/router";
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
import { createMemoryRouter, Outlet, useLocation } from "react-router";
import { RouterProvider } from "react-router/dom";

declare global {
  interface Window {
    riskPages: {
      calls: { method: string; request: any }[];
    };
  }
}

const params = new URLSearchParams(window.location.search);
const calls: { method: string; request: any }[] = [];
window.riskPages = { calls };

const MINUTE = 60;
const HOUR = 3600;
const DAY = 24 * HOUR;

const at = (seconds: number) => new Date(Date.now() + seconds * 1000).toISOString();

const metadata = (name: string, createdAgo = 20 * DAY) => ({
  name,
  uid: `uid-${name}`,
  resourceVersion: "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b",
  createdAt: at(-createdAgo),
  updatedAt: at(-HOUR),
});

const ref = (apiVersion: string, kind: string, name: string) => ({
  apiVersion,
  kind,
  name,
  uid: `uid-${name}`,
});

const userRef = (name: string) => ref("core/v1", "User", name);
const sessionRef = (name: string) => ref("core/v1", "Session", name);

const templates = [
  {
    name: "brute-force-then-success",
    displayName: "Brute force followed by a success",
    description:
      "Repeated authentication failures of a User followed by a successful authentication within an hour.",
    spec: {
      severity: "HIGH",
      category: "AUTHENTICATION",
      interval: { minutes: 5 },
      sequence: {
        groupBy: ["USER"],
        steps: [
          { filter: { kinds: ["AUTHENTICATION"], outcomes: ["FAILURE"] }, minCount: 5 },
          { filter: { kinds: ["AUTHENTICATION"], outcomes: ["SUCCESS"] } },
        ],
        maxSpan: { minutes: 60 },
      },
    },
  },
  {
    name: "password-spray",
    displayName: "Password spray from a single source",
    description: "Authentication failures against many distinct Users from the same source IP address.",
    spec: {
      severity: "HIGH",
      category: "AUTHENTICATION",
      interval: { minutes: 10 },
      filter: { kinds: ["AUTHENTICATION"], outcomes: ["FAILURE"] },
      threshold: {
        groupBy: ["SOURCE_IP"],
        conditions: [{ aggregation: "DISTINCT_COUNT", field: "USER", min: 10 }],
      },
    },
  },
  {
    name: "impossible-travel",
    displayName: "Impossible travel",
    description:
      "Two successful authentications of a User from locations too far apart for the time between them.",
    spec: {
      severity: "HIGH",
      category: "AUTHENTICATION",
      interval: { minutes: 5 },
      impossibleTravel: {},
    },
  },
  {
    name: "new-country",
    displayName: "Authentication from a new country",
    description:
      "A User successfully authenticates from a country not seen for that User during the learning period.",
    spec: {
      severity: "MEDIUM",
      category: "AUTHENTICATION",
      interval: { minutes: 10 },
      filter: { kinds: ["AUTHENTICATION"], outcomes: ["SUCCESS"] },
      newValue: { groupBy: ["USER"], fields: ["COUNTRY"] },
    },
  },
  {
    name: "llm-guardrail-violations",
    displayName: "Repeated LLM guardrail violations",
    description:
      "A User repeatedly triggers denying guardrails of LLM Services, on either the request or the response.",
    spec: {
      severity: "MEDIUM",
      category: "AI",
      interval: { minutes: 60 },
      filter: { kinds: ["ACCESS"], modes: ["LLM"], flags: ["GUARDRAIL_DENIED"] },
      threshold: { groupBy: ["USER"], conditions: [{ aggregation: "COUNT", min: 5 }] },
    },
  },
  {
    name: "bulk-deletions",
    displayName: "Bulk resource deletions",
    description: "A User deletes many distinct Cluster resources in a short period of time.",
    spec: {
      severity: "HIGH",
      category: "ADMINISTRATION",
      interval: { minutes: 15 },
      filter: { kinds: ["AUDIT"], actions: ["Delete*"] },
      threshold: {
        groupBy: ["USER"],
        conditions: [{ aggregation: "DISTINCT_COUNT", field: "TARGET", min: 20 }],
      },
    },
  },
].map((item) => RiskP.DetectionTemplate.fromJson(item));

const detection = (name: string, displayName: string, spec: Record<string, unknown>) =>
  RiskP.Detection.fromJson({
    apiVersion: "risk/v1",
    kind: "Detection",
    metadata: { ...metadata(name), displayName },
    spec,
  });

const detections: Record<string, RiskP.Detection> = {
  "brute-force-then-success": detection("brute-force-then-success", "Brute force followed by a success", {
    ...(RiskP.Detection_Spec.toJson(templates[0].spec!) as object),
    riskTarget: "USER",
    exceptions: [{ sourceNetworks: ["10.20.0.0/16"], userTypes: ["WORKLOAD"] }],
  }),
  "bulk-deletions": detection("bulk-deletions", "Bulk resource deletions", {
    ...(RiskP.Detection_Spec.toJson(templates[5].spec!) as object),
    riskTarget: "USER",
    suppression: { hours: 2 },
  }),
  "new-country": detection("new-country", "Authentication from a new country", {
    ...(RiskP.Detection_Spec.toJson(templates[3].spec!) as object),
    isDisabled: true,
  }),
  "llm-guardrail-violations": detection("llm-guardrail-violations", "Repeated LLM guardrail violations", {
    ...(RiskP.Detection_Spec.toJson(templates[4].spec!) as object),
    riskTarget: "SESSION",
    filter: { kinds: ["ACCESS"], modes: ["LLM"], flags: ["GUARDRAIL_DENIED"] },
    threshold: { groupBy: ["SESSION"], conditions: [{ aggregation: "COUNT", min: 5 }] },
  }),
  "impossible-travel": detection("impossible-travel", "Impossible travel", {
    ...(RiskP.Detection_Spec.toJson(templates[2].spec!) as object),
    riskTarget: "USER",
    impossibleTravel: { maxSpeedKmh: 900, minDistanceKm: 300 },
  }),
};

const event = (
  id: string,
  ago: number,
  fields: Record<string, unknown>,
) => ({
  id,
  createdAt: at(-ago),
  userRef: userRef("alice"),
  sessionRef: sessionRef("alice-laptop"),
  sourceIP: "203.0.113.7",
  country: "NL",
  asn: "64500",
  ...fields,
});

const signal = (
  name: string,
  detectionName: string,
  fields: Record<string, unknown>,
  status: Record<string, unknown> = {},
) =>
  RiskP.Signal.fromJson({
    apiVersion: "risk/v1",
    kind: "Signal",
    metadata: metadata(name, 2 * HOUR),
    spec: {
      detectionRef: ref("risk/v1", "Detection", detectionName),
      severity: "HIGH",
      category: "AUTHENTICATION",
      userRef: userRef("alice"),
      sessionRef: sessionRef("alice-laptop"),
      sourceIP: "203.0.113.7",
      firstEventAt: at(-70 * MINUTE),
      lastEventAt: at(-52 * MINUTE),
      matchCount: 1,
      ...fields,
    },
    status: {
      state: "ACTIVE",
      coverage: "COMPLETE",
      expiresAt: at(23 * HOUR),
      caseRef: ref("risk/v1", "Case", "case-alice"),
      ...status,
    },
  });

const signals: Record<string, RiskP.Signal> = {
  "brute-force-then-success-7k2qd": signal("brute-force-then-success-7k2qd", "brute-force-then-success", {
    measures: [{ name: "first_step_count", value: 9 }],
    labels: [{ name: "user", value: "alice" }],
    evidence: [
      event("01JF8W2S0FAIL1", 70 * MINUTE, {
        kind: "AUTHENTICATION",
        outcome: "FAILURE",
        reason: "INVALID_CREDENTIAL",
        action: "CREDENTIAL",
        target: "alice-password",
      }),
      event("01JF8W2S0FAIL2", 66 * MINUTE, {
        kind: "AUTHENTICATION",
        outcome: "FAILURE",
        reason: "INVALID_CREDENTIAL",
        action: "CREDENTIAL",
        target: "alice-password",
      }),
      event("01JF8W2S0SUCC1", 52 * MINUTE, {
        kind: "AUTHENTICATION",
        outcome: "SUCCESS",
        action: "IDENTITY_PROVIDER",
        target: "github",
      }),
      { id: "01JF8W2S0GONE1" },
    ],
  }),
  "impossible-travel-p9x3m": signal(
    "impossible-travel-p9x3m",
    "impossible-travel",
    {
      sourceIP: "198.51.100.23",
      measures: [
        { name: "distance_km", value: 6210.4 },
        { name: "elapsed_seconds", value: 2700 },
        { name: "speed_kmh", value: 8280.5 },
      ],
      labels: [
        { name: "user", value: "alice" },
        { name: "fromCountry", value: "NL" },
        { name: "toCountry", value: "SG" },
        { name: "fromSourceIP", value: "203.0.113.7" },
        { name: "toSourceIP", value: "198.51.100.23" },
      ],
      evidence: [
        event("01JF8X1TRAVEL1", 45 * MINUTE, {
          kind: "AUTHENTICATION",
          outcome: "SUCCESS",
          action: "IDENTITY_PROVIDER",
          target: "github",
          sourceIP: "198.51.100.23",
          country: "SG",
        }),
      ],
    },
    { coverage: "PARTIAL" },
  ),
  "bulk-deletions-q1w8e": signal(
    "bulk-deletions-q1w8e",
    "bulk-deletions",
    {
      category: "ADMINISTRATION",
      userRef: userRef("bob"),
      sessionRef: sessionRef("bob-cli"),
      measures: [{ name: "distinct_target", value: 34 }],
      labels: [{ name: "user", value: "bob" }],
      matchCount: 3,
      evidence: [
        event("01JF8Y5AUDIT01", 3 * HOUR, {
          kind: "AUDIT",
          outcome: "SUCCESS",
          action: "DeleteService",
          target: "core/v1/Service/payments.production",
          userRef: userRef("bob"),
        }),
      ],
    },
    {
      dismissal: { createdAt: at(-HOUR), reason: "Planned cleanup of the staging Namespace." },
      caseRef: ref("risk/v1", "Case", "case-bob"),
    },
  ),
  "llm-guardrail-violations-z5v6b": signal("llm-guardrail-violations-z5v6b", "llm-guardrail-violations", {
    severity: "MEDIUM",
    category: "AI",
    userRef: userRef("carol"),
    sessionRef: sessionRef("carol-cli"),
    serviceRef: ref("core/v1", "Service", "openai.default"),
    measures: [{ name: "count", value: 12 }],
    labels: [{ name: "session", value: "carol-cli" }],
    evidence: [
      event("01JF8Z9LLM0001", 20 * MINUTE, {
        kind: "ACCESS",
        outcome: "DENIED",
        reason: "GUARDRAIL_DENIED",
        mode: "LLM",
        action: "POST",
        target: "gpt-4.1",
        code: 403,
        flags: ["GUARDRAIL_DENIED"],
        userRef: userRef("carol"),
        serviceRef: ref("core/v1", "Service", "openai.default"),
      }),
    ],
  }, { caseRef: ref("risk/v1", "Case", "case-carol") }),
};

const caseItem = (name: string, status: Record<string, unknown>) =>
  RiskP.Case.fromJson({
    apiVersion: "risk/v1",
    kind: "Case",
    metadata: metadata(name, 3 * HOUR),
    status: {
      firstEventAt: at(-70 * MINUTE),
      lastEventAt: at(-45 * MINUTE),
      ...status,
    },
  });

const cases: Record<string, RiskP.Case> = {
  "case-alice": caseItem("case-alice", {
    state: "OPEN",
    severity: "HIGH",
    userRef: userRef("alice"),
    signalCount: 2,
    categories: ["AUTHENTICATION"],
  }),
  "case-carol": caseItem("case-carol", {
    state: "ACKNOWLEDGED",
    severity: "MEDIUM",
    userRef: userRef("carol"),
    signalCount: 1,
    categories: ["AI"],
    reason: "Looking into the prompts with the AI platform team.",
  }),
  "case-bob": caseItem("case-bob", {
    state: "RESOLVED",
    disposition: "BENIGN_POSITIVE",
    severity: "HIGH",
    userRef: userRef("bob"),
    signalCount: 1,
    categories: ["ADMINISTRATION"],
    reason: "Planned cleanup of the staging Namespace.",
    resolvedAt: at(-HOUR),
  }),
  "case-spray": caseItem("case-spray", {
    state: "OPEN",
    severity: "CRITICAL",
    sourceIP: "192.0.2.44",
    signalCount: 4,
    categories: ["AUTHENTICATION"],
  }),
};

const responsePolicies: Record<string, RiskP.ResponsePolicy> = {
  "restrict-high-risk": RiskP.ResponsePolicy.fromJson({
    apiVersion: "risk/v1",
    kind: "ResponsePolicy",
    metadata: { ...metadata("restrict-high-risk"), displayName: "Restrict high-risk Users" },
    spec: {
      mode: "REQUIRE_APPROVAL",
      trigger: { riskLevel: { entityKind: "USER", minLevel: "HIGH" } },
      excludedGroups: ["sre-oncall"],
      actions: [
        {
          restrictAccess: { duration: { hours: 4 }, services: ["payments.production"] },
          reason: "High risk",
        },
      ],
    },
  }),
  "revoke-on-travel": RiskP.ResponsePolicy.fromJson({
    apiVersion: "risk/v1",
    kind: "ResponsePolicy",
    metadata: metadata("revoke-on-travel"),
    spec: {
      mode: "AUTOMATIC",
      trigger: { signal: { detections: ["impossible-travel"], minSeverity: "HIGH" } },
      actions: [{ revokeSession: {} }, { restrictAccess: { duration: { hours: 1 } } }],
      maxActionsPerHour: 10,
    },
  }),
};

const action = (name: string, spec: Record<string, unknown>, status: Record<string, unknown>) =>
  RiskP.Action.fromJson({
    apiVersion: "risk/v1",
    kind: "Action",
    metadata: metadata(name, HOUR),
    spec,
    status,
  });

const actions: Record<string, RiskP.Action> = {
  "restrict-high-risk-alice-1": action(
    "restrict-high-risk-alice-1",
    {
      user: "alice",
      reason: "High risk",
      restrictAccess: { duration: { hours: 4 }, services: ["payments.production"] },
    },
    {
      state: "PENDING_APPROVAL",
      responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk"),
      userRef: userRef("alice"),
      approvalExpiresAt: at(50 * MINUTE),
    },
  ),
  "revoke-on-travel-alice-1": action(
    "revoke-on-travel-alice-1",
    { session: "alice-laptop", user: "alice", restrictAccess: { duration: { hours: 1 } } },
    {
      state: "APPLIED",
      message: "Restricted by revoke-on-travel",
      responsePolicyRef: ref("risk/v1", "ResponsePolicy", "revoke-on-travel"),
      userRef: userRef("alice"),
      sessionRef: sessionRef("alice-laptop"),
      policyTriggerRef: { name: "risk-action-revoke-on-travel-alice-1" },
      appliedAt: at(-20 * MINUTE),
      expiresAt: at(40 * MINUTE),
    },
  ),
  "manual-carol-revoke": action(
    "manual-carol-revoke",
    { session: "carol-cli", user: "carol", revokeSession: {}, reason: "Leaked token" },
    {
      state: "COMPLETED",
      userRef: userRef("carol"),
      sessionRef: sessionRef("carol-cli"),
      appliedAt: at(-3 * HOUR),
    },
  ),
};

const entityRisks = [
  {
    entityRef: userRef("alice"),
    level: "HIGH",
    computedLevel: "HIGH",
    signalRefs: [ref("risk/v1", "Signal", "brute-force-then-success-7k2qd")],
    expiresAt: at(23 * HOUR),
    updatedAt: at(-50 * MINUTE),
  },
  {
    entityRef: userRef("dave"),
    level: "CRITICAL",
    computedLevel: "LOW",
    override: {
      level: "CRITICAL",
      reason: "Confirmed phishing victim: keep restricted until the password reset.",
      createdAt: at(-2 * HOUR),
      expiresAt: at(22 * HOUR),
    },
    updatedAt: at(-2 * HOUR),
  },
  {
    entityRef: sessionRef("carol-cli"),
    userRef: userRef("carol"),
    level: "MEDIUM",
    computedLevel: "MEDIUM",
    signalRefs: [ref("risk/v1", "Signal", "llm-guardrail-violations-z5v6b")],
    expiresAt: at(20 * HOUR),
    updatedAt: at(-20 * MINUTE),
  },
].map((item) => RiskP.EntityRisk.fromJson(item));

const dataPoints = Array.from({ length: 24 }, (_, index) => ({
  timestamp: at(-(24 - index) * HOUR),
  low: (index * 7) % 3,
  medium: index % 5 === 0 ? 2 : index % 3 === 0 ? 1 : 0,
  high: index === 22 ? 2 : index === 15 ? 1 : 0,
  critical: index === 23 ? 1 : 0,
}));

const status = RiskP.GetStatusResponse.fromJson({
  sources: [
    {
      kind: "ACCESS",
      watermark: at(-40),
      lastReadAt: at(-10),
      isCaughtUp: true,
      eventCount: "1284312",
      lateCount: "12",
    },
    {
      kind: "AUTHENTICATION",
      watermark: at(-35),
      lastReadAt: at(-12),
      isCaughtUp: true,
      eventCount: "48211",
      gaps: [{ reason: "RETENTION", from: at(-3 * DAY), to: at(-3 * DAY + HOUR), detectedAt: at(-2 * DAY) }],
    },
    {
      kind: "AUDIT",
      watermark: at(-6 * MINUTE),
      lastReadAt: at(-30),
      isCaughtUp: false,
      pendingCount: "1820",
      eventCount: "9120",
    },
  ],
  detections: [
    {
      detectionRef: ref("risk/v1", "Detection", "brute-force-then-success"),
      evaluatedThrough: at(-5 * MINUTE),
      lastRunAt: at(-40),
      lastRunDurationMs: 84,
      activeSignalCount: "1",
      activeFrom: at(-20 * DAY),
    },
    {
      detectionRef: ref("risk/v1", "Detection", "bulk-deletions"),
      evaluatedThrough: at(-15 * MINUTE),
      lastRunAt: at(-60),
      lastRunDurationMs: 2140,
      lastError: "Binder Error: Referenced column \"target\" not found",
      consecutiveFailures: 3,
      activeSignalCount: "0",
      activeFrom: at(-20 * DAY),
    },
    {
      detectionRef: ref("risk/v1", "Detection", "impossible-travel"),
      evaluatedThrough: at(-5 * MINUTE),
      lastRunAt: at(-30),
      lastRunDurationMs: 31,
      activeSignalCount: "1",
      activeFrom: at(-2 * DAY),
    },
  ],
  oldestEventAt: at(-14 * DAY),
});

let clusterConfig = RiskP.ClusterConfig.fromJson({
  apiVersion: "risk/v1",
  kind: "ClusterConfig",
  metadata: metadata("default", 60 * DAY),
  spec: { protectedUsers: ["root"] },
});

const list = <T,>(kind: string, items: T[], request: any) => {
  const page = request?.common?.page ?? 0;
  const itemsPerPage = request?.common?.itemsPerPage || 25;
  return {
    apiVersion: "risk/v1",
    kind: `${kind}List`,
    items: items.slice(page * itemsPerPage, (page + 1) * itemsPerPage),
    listResponseMeta: {
      totalCount: items.length,
      itemsPerPage,
      page,
      hasMore: (page + 1) * itemsPerPage < items.length,
    },
  };
};

const byRef = <T extends { metadata?: { name: string; uid: string } }>(
  items: Record<string, T>,
  request: any,
) =>
  Object.values(items).find(
    (item) => item.metadata?.name === request?.name || item.metadata?.uid === request?.uid,
  );

const filterSignals = (request: RiskP.ListSignalOptions) =>
  Object.values(signals).filter(
    (item) =>
      (!request.detectionRef?.name || item.spec?.detectionRef?.name === request.detectionRef.name) &&
      (!request.userRef?.name || item.spec?.userRef?.name === request.userRef.name) &&
      (request.severities.length === 0 || request.severities.includes(item.spec!.severity)),
  );

const handlers: Record<string, (request: any) => unknown> = {
  listDetection: (request) => list("Detection", Object.values(detections), request),
  getDetection: (request) => byRef(detections, request),
  createDetection: (request) => request,
  updateDetection: (request) => request,
  listDetectionTemplate: () => ({ apiVersion: "risk/v1", kind: "DetectionTemplateList", items: templates }),
  previewDetection: () =>
    RiskP.PreviewDetectionResponse.create({
      items: [signals["brute-force-then-success-7k2qd"]],
      totalCount: 3,
      matchCount: 5,
      from: Timestamp.fromDate(new Date(Date.now() - DAY * 1000)),
      to: Timestamp.fromDate(new Date()),
      isPartial: params.get("partial") === "true",
    }),
  listSignal: (request) => list("Signal", filterSignals(request), request),
  getSignal: (request) => byRef(signals, request),
  dismissSignal: (request) => byRef(signals, request.signalRef),
  getSignalSummary: () =>
    RiskP.GetSignalSummaryResponse.fromJson({
    totalCount: 41,
    severities: [
      { severity: "LOW", count: 22 },
      { severity: "MEDIUM", count: 13 },
      { severity: "HIGH", count: 5 },
      { severity: "CRITICAL", count: 1 },
    ],
    categories: [
      { category: "AUTHENTICATION", count: 26 },
      { category: "AI", count: 9 },
      { category: "ADMINISTRATION", count: 6 },
    ],
    topDetections: [
      { ref: ref("risk/v1", "Detection", "brute-force-then-success"), count: 14 },
      { ref: ref("risk/v1", "Detection", "llm-guardrail-violations"), count: 9 },
      { ref: ref("risk/v1", "Detection", "impossible-travel"), count: 3 },
    ],
    topUsers: [
      { ref: userRef("alice"), count: 11 },
      { ref: userRef("carol"), count: 9 },
    ],
    dataPoints,
  }),
  getStatus: () => status,
  listEntityRisk: (request) =>
    list(
      "EntityRisk",
      entityRisks.filter(
        (item) =>
          (!request.entityKind ||
            item.entityRef?.kind === (request.entityKind === 1 ? "User" : "Session")) &&
          (!request.minLevel || item.level >= request.minLevel),
      ),
      request,
    ),
  getEntityRisk: (request) =>
    entityRisks.find((item) => item.entityRef?.name === request.entityRef?.name),
  setEntityRisk: (request) => entityRisks[0] && { ...entityRisks[0], level: request.level },
  clearEntityRisk: () => entityRisks[0],
  listCase: (request) => list("Case", Object.values(cases), request),
  getCase: (request) => byRef(cases, request),
  acknowledgeCase: (request) => byRef(cases, request.caseRef),
  resolveCase: (request) => byRef(cases, request.caseRef),
  reopenCase: (request) => byRef(cases, request.caseRef),
  listResponsePolicy: (request) => list("ResponsePolicy", Object.values(responsePolicies), request),
  getResponsePolicy: (request) => byRef(responsePolicies, request),
  createResponsePolicy: (request) => request,
  updateResponsePolicy: (request) => request,
  listAction: (request) => list("Action", Object.values(actions), request),
  getAction: (request) => byRef(actions, request),
  createAction: (request) => request,
  approveAction: (request) => byRef(actions, request.actionRef),
  rejectAction: (request) => byRef(actions, request.actionRef),
  revertAction: (request) => byRef(actions, request.actionRef),
  getClusterConfig: () => clusterConfig,
  updateClusterConfig: (request) => {
    clusterConfig = RiskP.ClusterConfig.clone(request);
    return clusterConfig;
  },
};

for (const client of [
  clients.getClientRisk(),
  clients.getClientCore(),
  clients.getClientVisibilityCore(),
  clients.getClientVisibilityAccess(),
]) {
  for (const method of client.methods) {
    Object.getPrototypeOf(client)[method.localName] = async (request: any) => {
      calls.push({
        method: method.localName,
        request: method.I.toJson(method.I.create(request)),
      });
      const handler = handlers[method.localName];
      if (handler) {
        const response = handler(request);
        if (!response) throw new RpcError("Not found", "NOT_FOUND");
        return { response: method.O.create(response as any) };
      }
      return { response: method.O.create() };
    };
  }
}

const Location = () => {
  const location = useLocation();
  return (
    <span data-testid="location" className="sr-only">
      {location.pathname}
      {location.search}
    </span>
  );
};

const router = createMemoryRouter(
  [
    {
      path: "/",
      element: (
        <div className="mx-auto max-w-7xl p-4">
          <Location />
          <Outlet />
        </div>
      ),
      children: [createRiskRouter()],
    },
  ],
  { initialEntries: [params.get("path") ?? "/risk"] },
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
