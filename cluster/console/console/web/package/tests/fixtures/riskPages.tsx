import "@/index.css";
import "@mantine/core/styles.layer.css";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import * as VisibilityRiskP from "@/apis/visibilityv1/risk/vriskv1";
import { GetClusterSummaryResponse } from "@/apis/visibilityv1/visibilityv1";
import createRiskRouter from "@/pages/risk/router";
import store from "@/store";
import { queryClient } from "@/utils";
import * as clients from "@/utils/client";
import cssVariablesResolver from "@/utils/theme/cssVariables";
import themeMantine from "@/utils/theme/mantine";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import type { JsonObject } from "@protobuf-ts/runtime";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { QueryClientProvider } from "@tanstack/react-query";
import React from "react";
import { createRoot } from "react-dom/client";
import { Provider } from "react-redux";
import { createMemoryRouter, Outlet, useLocation } from "react-router";
import { RouterProvider } from "react-router/dom";

declare global {
  interface Window {
    riskPages: {
      calls: { method: string; request: any }[];
      updateDetection: (name: string, state?: RiskP.Detection_Status_Triage_Status) => void;
      replaceRule: (name: string) => void;
    };
  }
}

const params = new URLSearchParams(window.location.search);
const calls: { method: string; request: any }[] = [];
window.riskPages = {
  calls,
  updateDetection: (name, state) => {
    const item = detections[name];
    item.metadata!.resourceVersion = "019a3b2c-7d4e-7f10-8a2b-000000000000";
    if (state) item.status!.triage!.status = state;
    queryClient.invalidateQueries();
  },
  replaceRule: (name) => {
    rules[name].metadata!.uid = "uid-replaced";
    queryClient.invalidateQueries();
  },
};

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
const groupRef = (name: string) => ref("core/v1", "Group", name);

const all = (...of: JsonObject[]) => ({ all: { of } });
const any = (...of: JsonObject[]) => ({ any: { of } });
const authentication = (outcome: string) => all({ kind: "AUTHENTICATION" }, { outcome });

const templateSpecs: JsonObject[] = [
  {
    name: "mfa-failures-then-success",
    displayName: "Repeated MFA failures followed by a success",
    category: "AUTHENTICATION",
    description:
      "An Authenticator of a User fails at least 5 times, then succeeds within an hour.",
    spec: {
      severity: "HIGH",
      mitreTechniqueIDs: ["T1110", "T1078"],
      sequence: {
        groupBy: ["USER"],
        first: authentication("FAILURE"),
        minFirstCount: 5,
        last: authentication("SUCCESS"),
        window: { minutes: 60 },
      },
      risk: { target: "USER" },
    },
  },
  {
    name: "many-users-one-ip-failures",
    displayName: "Failed authentications of many Users from one IP address",
    category: "AUTHENTICATION",
    description: "At least 10 distinct Users fail to authenticate from the same IP address within 10 minutes.",
    spec: {
      severity: "HIGH",
      mitreTechniqueIDs: ["T1110"],
      condition: authentication("FAILURE"),
      threshold: {
        groupBy: ["SOURCE_IP"],
        distinctCounts: [{ field: "USER", min: 10 }],
        window: { minutes: 10 },
      },
    },
  },
  {
    name: "impossible-travel",
    displayName: "Impossible travel",
    category: "AUTHENTICATION",
    description:
      "Two successful authentications of a User from locations too far apart for the time between them.",
    spec: {
      severity: "HIGH",
      mitreTechniqueIDs: ["T1078"],
      impossibleTravel: {},
      risk: { target: "USER", behavior: "unusual-location" },
    },
  },
  {
    name: "new-country",
    displayName: "Authentication from a new country",
    category: "AUTHENTICATION",
    description:
      "A User successfully authenticates from a country not seen for that User during the learning period.",
    spec: {
      severity: "MEDIUM",
      mitreTechniqueIDs: ["T1078"],
      condition: authentication("SUCCESS"),
      newValue: { groupBy: ["USER"], fields: ["COUNTRY"] },
      risk: { target: "USER", behavior: "unusual-location" },
    },
  },
  {
    name: "llm-guardrail-violations",
    displayName: "Repeated LLM guardrail violations",
    category: "AI",
    description:
      "A User repeatedly triggers denying guardrails of LLM Services, on either the request or the response.",
    spec: {
      severity: "MEDIUM",
      mitreTechniqueIDs: ["T1699"],
      condition: all({ mode: "LLM" }, { flag: "GUARDRAIL_DENIED" }),
      threshold: { groupBy: ["USER"], minCount: 5, window: { minutes: 60 } },
      risk: { target: "USER" },
    },
  },
  {
    name: "bulk-deletions",
    displayName: "Bulk deletion of Cluster resources",
    category: "ADMINISTRATION",
    description:
      "A User deletes many Cluster resources in a short period of time. A planned cleanup also matches.",
    spec: {
      severity: "HIGH",
      mitreTechniqueIDs: ["T1485"],
      condition: all({ kind: "AUDIT" }, { match: 'ctx.auditLog.entry.method.startsWith("Delete")' }),
      threshold: {
        groupBy: ["USER"],
        minCount: 20,
        window: { minutes: 15 },
      },
      risk: { target: "USER", behavior: "cluster-administration" },
    },
  },
];

const templates = templateSpecs.map((item) => RiskP.DetectionRuleTemplate.fromJson(item));

const rule = (
  name: string,
  displayName: string,
  template: number,
  spec: Record<string, unknown> = {},
) =>
  RiskP.DetectionRule.fromJson({
    apiVersion: "risk/v1",
    kind: "DetectionRule",
    metadata: { ...metadata(name), displayName },
    spec: {
      ...(RiskP.DetectionRule_Spec.toJson(templates[template].spec!) as object),
      ...spec,
    },
  } as any);

const rules: Record<string, RiskP.DetectionRule> = {
  "brute-force-then-success": rule(
    "brute-force-then-success",
    "Brute force followed by a success",
    0,
    {
      condition: {
        not: all(
          { sourceNetwork: "10.20.0.0/16" },
          { userType: "WORKLOAD" },
          { createdAt: { to: at(30 * DAY) } },
        ),
      },
    },
  ),
  "bulk-deletions": rule("bulk-deletions", "Bulk resource deletions", 5, {
    condition: all(
      { kind: "AUDIT" },
      any(
        { match: 'ctx.auditLog.entry.method.startsWith("Delete")' },
        { match: 'ctx.auditLog.entry.method.startsWith("Remove")' },
      ),
      { not: any({ userRef: userRef("terraform") }, { userType: "WORKLOAD" }) },
    ),
    mergePeriod: { hours: 2 },
  }),
  "new-country": rule("new-country", "Authentication from a new country", 3, {
    isDisabled: !params.has("evaluation"),
    risk: null,
  }),
  "llm-guardrail-violations": rule(
    "llm-guardrail-violations",
    "Repeated LLM guardrail violations",
    4,
    {
      risk: { target: "SESSION" },
      threshold: { groupBy: ["SESSION"], minCount: 5, window: { minutes: 60 } },
    },
  ),
  "impossible-travel": rule("impossible-travel", "Impossible travel", 2, {
    impossibleTravel: { maxSpeedKmh: 900, minDistanceKm: 300 },
    exceptions: [
      {
        condition: { sourceNetwork: "192.0.2.0/24" },
        reason: "The egress of the corporate VPN",
      },
      {
        condition: all({ userRef: userRef("alice") }, { country: "JP" }),
        reason: "A business trip",
        expiresAt: at(-2 * DAY),
      },
    ],
  }),
};

const authenticationLog = (id: string, status: string, info: Record<string, unknown>) => ({
  metadata: { id },
  entry: { status, authentication: { info } },
});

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
  asn: 64500,
  ...fields,
});

const evidence: Record<string, RiskP.EventList> = {};

const detection = (
  name: string,
  ruleName: string,
  { events = [], ...status }: Record<string, unknown>,
) => {
  const active = !status.state || status.state === "ACTIVE";
  const triage = status.triage ?? (status.manual
    ? { status: "INVESTIGATING", verdict: "TRUE_POSITIVE", assigneeRef: userRef("root") }
    : { status: "OPEN" });
  const confirmed = triage.verdict === "TRUE_POSITIVE" && triage.status !== "CLOSED";
  evidence[name] = RiskP.EventList.fromJson({ items: events } as any);
  return RiskP.Detection.fromJson({
    apiVersion: "risk/v1",
    kind: "Detection",
    metadata: metadata(name, 2 * HOUR),
    spec: {},
    status: {
      detectionRuleRef: ruleName ? ref("risk/v1", "DetectionRule", ruleName) : null,
      severity: "HIGH",
      mitreTechniqueIDs: ["T1110", "T1078"],
      groupBy: [{ field: "USER", value: "alice", ref: userRef("alice") }],
      userRef: userRef("alice"),
      entityRef: userRef("alice"),
      firstMatchAt: at(-70 * MINUTE),
      lastMatchAt: at(-52 * MINUTE),
      matchCount: 2,
      state: "ACTIVE",
      activeAt: at(-70 * MINUTE),
      expiresAt: confirmed ? null : at(23 * HOUR),
      confidence: 80,
      baseScore: 65,
      score: active ? 65 : 0,
      level: active ? "HIGH" : "LEVEL_UNSET",
      scoreExpiresAt: active && !confirmed ? at(8 * MINUTE) : null,
      triage,
      ...status,
    },
  } as any);
};

const detections: Record<string, RiskP.Detection> = {
  "brute-force-then-success-7k2qd": detection(
    "brute-force-then-success-7k2qd",
    "brute-force-then-success",
    {
      sequence: { firstCount: 9, firstAt: at(-75 * MINUTE) },
      responses: [
        {
          responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk"),
          responseActionRefs: [ref("risk/v1", "ResponseAction", "restrict-high-risk-alice-1")],
          createdAt: at(-HOUR),
        },
        {
          responsePolicyRef: ref("risk/v1", "ResponsePolicy", "revoke-on-travel"),
          skipReason: "RATE_LIMITED",
          createdAt: at(-HOUR),
        },
      ],
      events: [
        event("01JF8W2S0FAIL1", 70 * MINUTE, {
          kind: "AUTHENTICATION",
          outcome: "FAILURE",
          reason: "INVALID_CREDENTIAL",
        }),
        event("01JF8W2S0FAIL2", 66 * MINUTE, {
          kind: "AUTHENTICATION",
          outcome: "FAILURE",
          reason: "INVALID_CREDENTIAL",
          authenticationLog: authenticationLog("01JF8W2S0FAIL2", "FAILURE", {
            type: "CREDENTIAL",
            credential: { credentialRef: ref("core/v1", "Credential", "alice-password") },
          }),
        }),
        event("01JF8W2S0SUCC1", 52 * MINUTE, {
          kind: "AUTHENTICATION",
          outcome: "SUCCESS",
          authenticationLog: authenticationLog("01JF8W2S0SUCC1", "SUCCESS", {
            type: "IDENTITY_PROVIDER",
            identityProvider: {
              identityProviderRef: ref("core/v1", "IdentityProvider", "github"),
            },
          }),
        }),
      ],
    },
  ),
  "impossible-travel-p9x3m": detection("impossible-travel-p9x3m", "impossible-travel", {
    mitreTechniqueIDs: ["T1078"],
    state: "EXPIRED",
    triage: {
      status: "INVESTIGATING",
      assigneeRef: userRef("root"),
      reason: "Asking alice about the trip.",
      userRef: userRef("root"),
      updatedAt: at(-30 * MINUTE),
    },
    impossibleTravel: {
      from: { createdAt: at(-90 * MINUTE), sourceIP: "203.0.113.7", country: "NL" },
      to: {
        createdAt: at(-45 * MINUTE),
        sourceIP: "198.51.100.23",
        country: "SG",
        coordinates: { latitude: 1.35, longitude: 103.82 },
      },
      distanceKm: 10512,
      speedKmh: 14016,
    },
    events: [
      event("01JF8X1TRAVEL1", 45 * MINUTE, {
        kind: "AUTHENTICATION",
        outcome: "SUCCESS",
        sourceIP: "198.51.100.23",
        country: "SG",
      }),
    ],
  }),
  "bulk-deletions-q1w8e": detection("bulk-deletions-q1w8e", "bulk-deletions", {
    mitreTechniqueIDs: ["T1485"],
    groupBy: [{ field: "USER", value: "bob", ref: userRef("bob") }],
    userRef: userRef("bob"),
    entityRef: userRef("bob"),
    state: "CLOSED",
    closedAt: at(-HOUR),
    threshold: { count: 36 },
    triage: {
      status: "CLOSED",
      verdict: "BENIGN_POSITIVE",
      reason: "Planned cleanup of the staging Namespace.",
      userRef: userRef("root"),
      updatedAt: at(-HOUR),
    },
    events: [
      event("01JF8Y5AUDIT01", 3 * HOUR, {
        kind: "AUDIT",
        outcome: "SUCCESS",
        userRef: userRef("bob"),
        auditLog: {
          metadata: { id: "01JF8Y5AUDIT01", createdAt: at(-3 * HOUR) },
          entry: {
            userRef: userRef("bob"),
            method: "DeleteService",
            resourceRef: ref("core/v1", "Service", "payments.production"),
          },
        },
      }),
    ],
  }),
  "llm-guardrail-violations-z5v6b": detection(
    "llm-guardrail-violations-z5v6b",
    "llm-guardrail-violations",
    {
      severity: "MEDIUM",
      mitreTechniqueIDs: ["T1699"],
      groupBy: [{ field: "SESSION", value: "carol-cli", ref: sessionRef("carol-cli") }],
      userRef: userRef("carol"),
      sessionRef: sessionRef("carol-cli"),
      entityRef: sessionRef("carol-cli"),
      baseScore: 40,
      score: 40,
      level: "MEDIUM",
      expiresAt: at(20 * HOUR),
      scoreExpiresAt: at(20 * HOUR),
      threshold: { count: 12 },
      events: [
        event("01JF8Z9LLM0001", 20 * MINUTE, {
          kind: "ACCESS",
          outcome: "DENIED",
          reason: "GUARDRAIL_DENIED",
          mode: "LLM",
          serviceCriticality: "HIGH",
          code: 403,
          accessLog: {
            metadata: { id: "01JF8Z9LLM0001", createdAt: at(-20 * MINUTE) },
            entry: {
              common: { status: "DENIED", userRef: userRef("carol"), serviceCriticality: "HIGH" },
              info: {
                llm: { operation: "GENERATE", model: { requested: "gpt-4.1" } },
              },
            },
          },
          flags: ["GUARDRAIL_DENIED"],
          userRef: userRef("carol"),
          serviceRef: ref("core/v1", "Service", "openai.default"),
        }),
      ],
    },
  ),
  "new-country-h4t2c": detection("new-country-h4t2c", "new-country", {
    severity: "MEDIUM",
    mitreTechniqueIDs: ["T1078"],
    state: "CLOSED",
    closedAt: at(-HOUR),
    newValue: { values: [{ fields: [{ field: "COUNTRY", value: "BR" }] }] },
    triage: { status: "CLOSED", verdict: "FALSE_POSITIVE", userRef: userRef("root"), updatedAt: at(-HOUR) },
  }),
  "brute-force-then-success-m3r8t": detection(
    "brute-force-then-success-m3r8t",
    "brute-force-then-success",
    {
      state: "RETRACTED",
      userRef: userRef("erin"),
      sequence: { firstCount: 5 },
      triage: { status: "CLOSED", verdict: "TRUE_POSITIVE" },
    },
  ),
};

detections["manual-dave"] = detection("manual-dave", "", {
  groupBy: [],
  userRef: userRef("dave"),
  entityRef: userRef("dave"),
  severity: "CRITICAL",
  baseScore: 90,
  score: 90,
  level: "CRITICAL",
  manual: { userRef: userRef("root"), reason: "Confirmed phishing victim" },
});

const responsePolicies: Record<string, RiskP.ResponsePolicy> = {
  "restrict-high-risk": RiskP.ResponsePolicy.fromJson({
    apiVersion: "risk/v1",
    kind: "ResponsePolicy",
    metadata: { ...metadata("restrict-high-risk"), displayName: "Restrict high-risk Users" },
    spec: {
      mode: "REQUIRE_APPROVAL",
      condition: all(
        { not: any({ groupRef: groupRef("sre-oncall") }, { groupRef: groupRef("break-glass") }) },
        any({ userType: "HUMAN" }, { match: "ctx.detection.status.score >= 70" }),
        { minSeverity: "HIGH" },
      ),
      target: "USER",
      effects: [
        {
          restrictAccess: {
            duration: { hours: 4 },
            serviceRefs: [ref("core/v1", "Service", "payments.production")],
          },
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
      condition: all(
        { detectionRuleRef: ref("risk/v1", "DetectionRule", "impossible-travel") },
        { minSeverity: "HIGH" },
      ),
      target: "USER",
      effects: [
        { revokeSessions: {} },
        { restrictAccess: { duration: { hours: 1 }, allServices: true } },
      ],
      maxActionsPerHour: 10,
    },
  }),
};

const action = (name: string, spec: Record<string, unknown>, status: Record<string, unknown>) =>
  RiskP.ResponseAction.fromJson({
    apiVersion: "risk/v1",
    kind: "ResponseAction",
    metadata: metadata(name, HOUR),
    spec,
    status,
  } as any);

const actions: Record<string, RiskP.ResponseAction> = {
  "restrict-high-risk-alice-1": action(
    "restrict-high-risk-alice-1",
    {
      entityRef: userRef("alice"),
      reason: "High risk",
      effect: {
        restrictAccess: {
          duration: { hours: 4 },
          serviceRefs: [ref("core/v1", "Service", "payments.production")],
        },
      },
      detectionRef: ref("risk/v1", "Detection", "brute-force-then-success-7k2qd"),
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
    {
      entityRef: sessionRef("alice-laptop"),
      effect: { restrictAccess: { duration: { hours: 1 }, allServices: true } },
    },
    {
      state: "APPLIED",
      responsePolicyRef: ref("risk/v1", "ResponsePolicy", "revoke-on-travel"),
      userRef: userRef("alice"),
      approval: {
        userRef: userRef("root"),
        reason: "Confirmed with alice",
        createdAt: at(-21 * MINUTE),
      },
      appliedAt: at(-20 * MINUTE),
      expiresAt: at(40 * MINUTE),
    },
  ),
  "restrict-high-risk-bob-1": action(
    "restrict-high-risk-bob-1",
    {
      entityRef: userRef("bob"),
      detectionRef: ref("risk/v1", "Detection", "bulk-deletions-q1w8e"),
      effect: { restrictAccess: { allServices: true } },
    },
    {
      state: "CANCELLED",
      message: "The Detection was closed before the effect was applied",
      responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk"),
      userRef: userRef("bob"),
    },
  ),
  "manual-carol-revoke": action(
    "manual-carol-revoke",
    {
      entityRef: sessionRef("carol-cli"),
      effect: { revokeSessions: {} },
      reason: "Leaked token",
    },
    {
      state: "COMPLETED",
      userRef: userRef("carol"),
      creatorRef: userRef("root"),
      appliedAt: at(-3 * HOUR),
    },
  ),
};

if (params.get("ongoing") === "true") {
  const hourMs = HOUR * 1000;
  const lastHour = Math.floor(Date.now() / hourMs) * hourMs;
  const hour = (offset: number, seconds = 0) =>
    new Date(lastHour + (offset * HOUR + seconds) * 1000).toISOString();
  const failure = { kind: "AUTHENTICATION", outcome: "FAILURE" };
  const success = { kind: "AUTHENTICATION", outcome: "SUCCESS" };
  detections["failed-authentications-c8n4s"] = detection("failed-authentications-c8n4s", "brute-force-then-success", {
    firstMatchAt: hour(-11, 5 * MINUTE),
    lastMatchAt: hour(0, 1),
    mergeExpiresAt: hour(13, 5 * MINUTE),
    matchCount: 153,
    matchBuckets: [12, 41, 0, 8, 7, 0, 0, 24, 30, 16, 9, 6]
      .map((count, index) => ({ startAt: hour(index - 11), count }))
      .filter((bucket) => bucket.count > 0),
    sequence: { firstCount: 6, firstAt: hour(0, -5 * MINUTE) },
    responses: [
      {
        responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk"),
        skipReason: "ALREADY_RESPONDED",
        responseActionRefs: [ref("risk/v1", "ResponseAction", "revoke-on-travel-alice-1")],
        createdAt: at(-11 * HOUR),
      },
      {
        responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk"),
        responseActionRefs: [ref("risk/v1", "ResponseAction", "restrict-high-risk-alice-1")],
        createdAt: at(-2 * HOUR),
      },
    ],
    events: [
      event("01JF8Z0FIRST1", 0, { ...failure, createdAt: hour(-11, 3 * MINUTE) }),
      event("01JF8Z0FIRST2", 0, { ...success, createdAt: hour(-11, 5 * MINUTE) }),
      event("01JF8Z0LAST01", 0, { ...failure, createdAt: hour(0, -4 * MINUTE) }),
      event("01JF8Z0LAST02", 0, { ...success, createdAt: hour(0, 1) }),
    ],
  });
}

if (params.get("modes") === "true") {
  for (const [name, mode, template, user] of [
    ["denied-request-burst", "SIGNAL", 5, "erin"],
    ["new-admin-tool", "TEST", 5, "frank"],
  ] as const) {
    rules[name] = rule(name, name, template, { mode, severity: "LOW" });
    detections[`${name}-a1b2c`] = detection(`${name}-a1b2c`, name, {
      mode,
      severity: "LOW",
      baseScore: 15,
      score: 15,
      level: "LOW",
      threshold: { count: mode === "SIGNAL" ? 61 : 27 },
      groupBy: [{ field: "USER", value: user, ref: userRef(user) }],
      userRef: userRef(user),
      entityRef: mode === "SIGNAL" ? userRef(user) : null,
    });
  }
}

if (params.get("sums") === "true") {
  templates.push(
    RiskP.DetectionRuleTemplate.fromJson({
      name: "large-downloads",
      displayName: "Large amount of downloaded data",
      category: "NETWORK",
      description: "A HUMAN User downloads at least 5 GiB from all the Services together within an hour.",
      spec: {
        severity: "MEDIUM",
        mitreTechniqueIDs: ["T1213"],
        condition: all({ userType: "HUMAN" }, { not: { mode: "RDP" } }),
        threshold: {
          groupBy: ["USER"],
          sums: [{ measure: "SENT_BYTES", min: `${5 * 1024 ** 3}` }],
          window: { minutes: 60 },
        },
        risk: { target: "USER", behavior: "data-export" },
      },
    } as any),
  );
  rules["large-downloads"] = rule(
    "large-downloads",
    "Large amount of downloaded data",
    templates.length - 1,
  );
  detections["large-downloads-d4t4x"] = detection("large-downloads-d4t4x", "large-downloads", {
    severity: "MEDIUM",
    mitreTechniqueIDs: ["T1213"],
    threshold: {
      count: 4210,
      windowStartAt: at(-2 * HOUR),
      sums: [{ measure: "SENT_BYTES", value: "6657199309" }],
    },
    events: [
      event("01JF8ZDOWNLOAD1", 80 * MINUTE, {
        kind: "ACCESS",
        outcome: "ALLOWED",
        mode: "HTTP",
        code: 200,
        serviceRef: ref("core/v1", "Service", "files.default"),
        sentBytes: "1610612736",
        receivedBytes: "2048",
        accessLog: {
          metadata: { id: "01JF8ZDOWNLOAD1", createdAt: at(-80 * MINUTE) },
          entry: {
            common: { status: "ALLOWED", userRef: userRef("alice") },
            info: { http: { request: { method: "GET", path: "/exports/customers.csv" }, response: { code: 200 } } },
          },
        },
      }),
      event("01JF8ZLLMTOKENS", 75 * MINUTE, {
        kind: "ACCESS",
        outcome: "ALLOWED",
        mode: "LLM",
        serviceRef: ref("core/v1", "Service", "openai.default"),
        sentBytes: "900",
        tokens: "125000",
      }),
      event("01JF8ZNOTHING01", 74 * MINUTE, {
        kind: "ACCESS",
        outcome: "ALLOWED",
        mode: "SSH",
        serviceRef: ref("core/v1", "Service", "bastion.default"),
      }),
    ],
  });
}

if (params.get("behaviors") === "true") {
  for (const [name, score, behavior] of [
    ["travel", 65, "unusual-location"],
    ["denied-breadth", 40, "denied-access"],
    ["denied-burst", 40, "denied-access"],
    ["first-country", 40, "unusual-location"],
    ["dns-tunneling", 40, ""],
  ] as const) {
    const level = score === 65 ? "HIGH" : "MEDIUM";
    rules[name] = rule(name, name, 2, { risk: { target: "USER", behavior } });
    detections[`${name}-a1b2c`] = detection(`${name}-a1b2c`, name, {
      severity: level,
      baseScore: score,
      score,
      level,
      threshold: { count: 5 },
      groupBy: [{ field: "USER", value: "grace", ref: userRef("grace") }],
      userRef: userRef("grace"),
      entityRef: userRef("grace"),
    });
  }
}

const entityRisks = () => {
  const { isHighestOnly } = clusterConfig.spec?.scoring ?? {};
  const risks = new Map<string, RiskP.EntityRisk>();
  const active = Object.values(detections)
    .filter((item) => item.status?.state === RiskP.Detection_Status_State.ACTIVE && item.status.entityRef)
    .sort((a, b) => b.status!.score - a.status!.score);
  for (const item of active) {
    const { entityRef, userRef, score, level, scoreExpiresAt, expiresAt, detectionRuleRef } = item.status!;
    const entity = risks.get(entityRef!.uid) ?? RiskP.EntityRisk.create({ entityRef, userRef, expiresAt });
    const behavior = rules[detectionRuleRef?.name ?? ""]?.spec?.risk?.behavior ?? "";
    const isCounted = !entity.contributions.some((cur) =>
      behavior
        ? cur.behavior === behavior
        : !cur.behavior && cur.detectionRuleRef?.name === detectionRuleRef?.name,
    );
    const highest = entity.contributions[0]?.score;
    const points = highest
      ? isCounted && !isHighestOnly
        ? Math.min(Math.floor(score * 0.15), Math.min(highest + 25, 100) - entity.score)
        : 0
      : score;
    entity.score += points;
    entity.contributions.push(RiskP.EntityRisk_Contribution.create({
      detectionRef: ref("risk/v1", "Detection", item.metadata!.name),
      detectionRuleRef,
      behavior,
      score,
      points,
      level,
      scoreExpiresAt,
      expiresAt,
      mode: item.status!.mode,
    }));
    entity.contributionCount++;
    risks.set(entityRef!.uid, entity);
  }
  for (const entity of risks.values()) {
    entity.contributions.sort((a, b) => b.points - a.points || b.score - a.score);
    entity.level = Math.ceil(entity.score / 25);
    entity.scoreExpiresAt = entity.contributions[0].scoreExpiresAt;
  }
  return [...risks.values()].sort((a, b) => b.score - a.score);
};

const SEVERITY_COUNTS: Record<string, (index: number) => number> = {
  LOW: (index) => (index * 7) % 3,
  MEDIUM: (index) => (index % 5 === 0 ? 2 : index % 3 === 0 ? 1 : 0),
  HIGH: (index) => (index === 22 ? 2 : index === 15 ? 1 : 0),
  CRITICAL: (index) => (index === 23 ? 1 : 0),
};

const EFFECT_COUNTS: Record<string, (index: number) => number> = {
  RESTRICT_ACCESS: (index) => (index % 6 === 0 ? 2 : 0),
  REVOKE_SESSIONS: (index) => (index % 8 === 3 ? 1 : 0),
  REQUIRE_REAUTHENTICATION: (index) => (index === 20 ? 3 : 0),
};

const dataPointResponse = (
  request: any,
  counts: Record<string, (index: number) => number>,
) => {
  const from = Timestamp.toDate(request.from).getTime();
  const step = (Timestamp.toDate(request.to).getTime() - from) / 24;
  const points = (count: (index: number) => number) =>
    Array.from({ length: 24 }, (_, index) => ({
      timestamp: new Date(from + index * step).toISOString(),
      count: count(index),
    }));
  const sum = (count: (index: number) => number) =>
    points(count).reduce((total, point) => total + point.count, 0);
  return VisibilityRiskP.GetDataPointResponse.fromJson({
    datapoints: points((index) =>
      Object.values(counts).reduce((total, count) => total + count(index), 0),
    ),
    series: request.groupBy
      ? Object.entries(counts).map(([key, count]) => ({
          key,
          total: `${sum(count)}`,
          datapoints: points(count),
        }))
      : [],
  });
};

const countBy = <T,>(items: T[], filter: (item: T) => boolean) =>
  `${items.filter(filter).length}`;

const DetectionState = RiskP.Detection_Status_State;
const TriageStatus = RiskP.Detection_Status_Triage_Status;
const Verdict = RiskP.Detection_Status_Triage_Verdict;
const ActionState = RiskP.ResponseAction_Status_State;

const detectionSummary = () => {
  const items = Object.values(detections);
  const isOpen = (item: RiskP.Detection) =>
    item.status!.triage!.status !== TriageStatus.CLOSED;
  const severity = (value: RiskP.Severity) =>
    countBy(items, (item) => item.status!.severity === value);
  const verdict = (value: RiskP.Detection_Status_Triage_Verdict) =>
    countBy(items, (item) => item.status!.triage!.verdict === value);
  const triage = (value: RiskP.Detection_Status_Triage_Status) =>
    countBy(items, (item) => item.status!.triage!.status === value);
  return {
    totalNumber: `${items.length}`,
    totalActive: countBy(items, (item) => item.status!.state === DetectionState.ACTIVE),
    totalExpired: countBy(items, (item) => item.status!.state === DetectionState.EXPIRED),
    totalSeverityLow: severity(RiskP.Severity.LOW),
    totalSeverityMedium: severity(RiskP.Severity.MEDIUM),
    totalSeverityHigh: severity(RiskP.Severity.HIGH),
    totalSeverityCritical: severity(RiskP.Severity.CRITICAL),
    totalTriageOpen: triage(TriageStatus.OPEN),
    totalTriageInvestigating: triage(TriageStatus.INVESTIGATING),
    totalTriageClosed: triage(TriageStatus.CLOSED),
    totalTruePositive: verdict(Verdict.TRUE_POSITIVE),
    totalBenignPositive: verdict(Verdict.BENIGN_POSITIVE),
    totalFalsePositive: verdict(Verdict.FALSE_POSITIVE),
    totalUndetermined: verdict(Verdict.UNDETERMINED),
    totalConfirmed: countBy(
      items,
      (item) => isOpen(item) && item.status!.triage!.verdict === Verdict.TRUE_POSITIVE,
    ),
    totalOpenHigh: countBy(
      items,
      (item) => isOpen(item) && item.status!.severity === RiskP.Severity.HIGH,
    ),
    totalOpenCritical: countBy(
      items,
      (item) => isOpen(item) && item.status!.severity === RiskP.Severity.CRITICAL,
    ),
    totalUnassigned: countBy(
      items,
      (item) => isOpen(item) && !item.status!.triage!.assigneeRef,
    ),
    totalStale: "1",
    oldestOpenAt: at(-30 * HOUR),
    totalMatch: "96",
    totalDetectionRule: "4",
    totalUser: "3",
  };
};

const detectionRangeSummary = () => ({
  totalNumber: "41",
  totalActive: "14",
  totalExpired: "2",
  totalSeverityLow: "22",
  totalSeverityMedium: "13",
  totalSeverityHigh: "5",
  totalSeverityCritical: "1",
  totalTriageOpen: "14",
  totalTriageInvestigating: "6",
  totalTriageClosed: "21",
  totalTruePositive: "6",
  totalBenignPositive: "10",
  totalFalsePositive: "4",
  totalUndetermined: "1",
  totalManual: "2",
  totalResponded: "9",
  totalMatch: "312",
  totalDetectionRule: "5",
  totalUser: "12",
  triageTime: { count: "24", averageSeconds: 5100, p50Seconds: 2700, p90Seconds: 14400, maxSeconds: 39600 },
  previous: {
    totalNumber: "30",
    totalTruePositive: "3",
    totalBenignPositive: "9",
    totalFalsePositive: "8",
    totalMatch: "250",
    totalUser: "9",
    triageTime: { count: "18", averageSeconds: 6200, p50Seconds: 3600, p90Seconds: 21600, maxSeconds: 50400 },
  },
});

const actionSummary = () => {
  const items = Object.values(actions);
  const state = (value: RiskP.ResponseAction_Status_State) =>
    countBy(items, (item) => item.status!.state === value);
  return {
    totalNumber: `${items.length}`,
    totalPendingApproval: state(ActionState.PENDING_APPROVAL),
    totalApplied: state(ActionState.APPLIED),
    totalCompleted: state(ActionState.COMPLETED),
    totalCancelled: state(ActionState.CANCELLED),
    totalFailed: state(ActionState.FAILED),
    totalWasApplied: countBy(items, (item) => !!item.status!.appliedAt),
    totalFromUser: countBy(items, (item) => !item.status!.responsePolicyRef),
    totalApprovalExpiringSoon: "1",
    oldestPendingApprovalAt: at(-50 * MINUTE),
  };
};

const actionRangeSummary = () => ({
  totalNumber: "14",
  totalPendingApproval: "2",
  totalApplied: "3",
  totalCompleted: "4",
  totalFailed: "1",
  totalRejected: "1",
  totalReverted: "1",
  totalSimulated: "2",
  totalWasApplied: "8",
  totalUser: "6",
  totalFromUser: "3",
  approvalTime: { count: "7", averageSeconds: 700, p50Seconds: 420, p90Seconds: 1500, maxSeconds: 2100 },
});

const ruleSummary = () => {
  const items = Object.values(rules);
  const type = (value: string) =>
    countBy(items, (item) => item.spec!.type.oneofKind === value);
  const mode = (value: RiskP.DetectionRule_Spec_Mode) =>
    countBy(items, (item) => ruleMode(item.spec!.mode) === value);
  return {
    totalNumber: `${items.length}`,
    totalDisabled: countBy(items, (item) => item.spec!.isDisabled),
    totalAlert: mode(RiskP.DetectionRule_Spec_Mode.ALERT),
    totalSignal: mode(RiskP.DetectionRule_Spec_Mode.SIGNAL),
    totalTest: mode(RiskP.DetectionRule_Spec_Mode.TEST),
    totalThreshold: type("threshold"),
    totalNewValue: type("newValue"),
    totalSequence: type("sequence"),
    totalImpossibleTravel: type("impossibleTravel"),
    totalSeverityCritical: countBy(items, (item) => item.spec!.severity === RiskP.Severity.CRITICAL),
    totalNoTarget: countBy(items, (item) => !item.spec!.risk?.target),
    totalMitreTechnique: "3",
    totalNoMitreTechnique: countBy(items, (item) => item.spec!.mitreTechniqueIDs.length === 0),
  };
};

const policySummary = () => {
  const items = Object.values(responsePolicies);
  const mode = (value: RiskP.ResponsePolicy_Spec_Mode) =>
    countBy(items, (item) => item.spec!.mode === value);
  return {
    totalNumber: `${items.length}`,
    totalDisabled: countBy(items, (item) => item.spec!.isDisabled),
    totalReportOnly: mode(RiskP.ResponsePolicy_Spec_Mode.REPORT_ONLY),
    totalRequireApproval: mode(RiskP.ResponsePolicy_Spec_Mode.REQUIRE_APPROVAL),
    totalAutomatic: mode(RiskP.ResponsePolicy_Spec_Mode.AUTOMATIC),
    totalEnforced: "2",
    totalRestrictAccess: countBy(items, (item) =>
      item.spec!.effects.some((effect) => effect.type.oneofKind === "restrictAccess"),
    ),
    totalRevokeSessions: countBy(items, (item) =>
      item.spec!.effects.some((effect) => effect.type.oneofKind === "revokeSessions"),
    ),
  };
};

const topDetections: Record<number, any> = {
  [VisibilityRiskP.ListDetectionTopRequest_Dimension.DETECTION_RULE]: [
    {
      key: "uid-brute-force-then-success",
      ref: ref("risk/v1", "DetectionRule", "brute-force-then-success"),
      displayName: "Brute force, then a successful login",
      count: 14,
      totalActive: 6,
      totalOpen: 5,
      totalTruePositive: 4,
      totalBenignPositive: 1,
      maxSeverity: "HIGH",
      lastMatchAt: at(-10 * MINUTE),
    },
    {
      key: "uid-llm-guardrail-violations",
      ref: ref("risk/v1", "DetectionRule", "llm-guardrail-violations"),
      count: 9,
      totalTruePositive: 1,
      totalBenignPositive: 2,
      totalFalsePositive: 5,
      maxSeverity: "MEDIUM",
      lastMatchAt: at(-2 * HOUR),
    },
    {
      key: "uid-impossible-travel",
      ref: ref("risk/v1", "DetectionRule", "impossible-travel"),
      count: 3,
      totalActive: 3,
      totalOpen: 3,
      maxSeverity: "HIGH",
      lastMatchAt: at(-4 * HOUR),
    },
  ],
  [VisibilityRiskP.ListDetectionTopRequest_Dimension.USER]: [
    { key: "uid-alice", ref: userRef("alice"), displayName: "Alice Moreau", count: 11, maxSeverity: "HIGH" },
    { key: "uid-carol", ref: userRef("carol"), count: 9, maxSeverity: "MEDIUM" },
  ],
  [VisibilityRiskP.ListDetectionTopRequest_Dimension.SERVICE]: [
    { key: "uid-payments", ref: ref("core/v1", "Service", "payments.production"), count: 7, maxSeverity: "CRITICAL" },
    { key: "uid-gitlab", ref: ref("core/v1", "Service", "gitlab.default"), count: 4, maxSeverity: "LOW" },
  ],
  [VisibilityRiskP.ListDetectionTopRequest_Dimension.SOURCE_IP]: [
    { key: "203.0.113.7", count: 12, maxSeverity: "HIGH" },
    { key: "2001:db8:85a3::8a2e:370:7334", count: 2, maxSeverity: "LOW" },
  ],
  [VisibilityRiskP.ListDetectionTopRequest_Dimension.MITRE_TECHNIQUE]: [
    { key: "T1110", count: 14, maxSeverity: "HIGH" },
    { key: "T1078.004", count: 6, maxSeverity: "CRITICAL" },
  ],
};

const topActions: Record<number, any> = {
  [VisibilityRiskP.ListResponseActionTopRequest_Dimension.RESPONSE_POLICY]: [
    { ref: ref("risk/v1", "ResponsePolicy", "restrict-high-risk"), count: 8 },
    { ref: ref("risk/v1", "ResponsePolicy", "revoke-on-travel"), count: 3 },
  ],
  [VisibilityRiskP.ListResponseActionTopRequest_Dimension.USER]: [
    { ref: userRef("alice"), displayName: "Alice Moreau", count: 6 },
    { ref: userRef("bob"), count: 2 },
  ],
};

const matchError = {
  match: "ctx.accessLog.entry.common.isPublic > 1",
  error: "no such overload",
  createdAt: at(-10 * MINUTE),
};

const status = RiskP.GetStatusResponse.fromJson({
  sources: [
    { kind: "ACCESS", readThrough: at(-40), isCaughtUp: true, eventCount: "1284312" },
    {
      kind: "AUTHENTICATION",
      readThrough: at(-35),
      isCaughtUp: true,
      eventCount: "48211",
      gaps: [{ reason: "RETENTION", from: at(-3 * DAY), to: at(-3 * DAY + HOUR) }],
    },
    {
      kind: "AUDIT",
      readThrough: at(-6 * MINUTE),
      isCaughtUp: false,
      pendingCount: "1820",
      eventCount: "9120",
    },
  ],
  detectionRules: [
    {
      detectionRuleRef: ref("risk/v1", "DetectionRule", "brute-force-then-success"),
      evaluatedThrough: at(-5 * MINUTE),
      lastRunAt: at(-40),
      lastRunDuration: { milliseconds: 84 },
    },
    {
      detectionRuleRef: ref("risk/v1", "DetectionRule", "bulk-deletions"),
      evaluatedThrough: at(-15 * MINUTE),
      lastRunAt: at(-60),
      lastRunDuration: { milliseconds: 2140 },
      droppedCount: 12,
      lastDroppedAt: at(-HOUR),
      lastError: "Binder Error: Referenced column \"target\" not found",
    },
    {
      detectionRuleRef: ref("risk/v1", "DetectionRule", "impossible-travel"),
      evaluatedThrough: at(-5 * MINUTE),
      lastRunAt: at(-30),
      lastRunDuration: { milliseconds: 31 },
    },
    ...(params.get("evaluation") === "learning"
      ? [
          {
            detectionRuleRef: ref("risk/v1", "DetectionRule", "new-country"),
            evaluatedThrough: at(-5 * MINUTE),
            learningEndsAt: at(3 * DAY),
          },
        ]
      : []),
    ...(params.get("evaluation") === "errors"
      ? [
          {
            detectionRuleRef: ref("risk/v1", "DetectionRule", "new-country"),
            evaluatedThrough: at(-5 * MINUTE),
            learningEndsAt: at(3 * DAY),
            matchErrors: [matchError],
          },
        ]
      : []),
  ],
  responseState: {
    pendingCount: 2,
    oldestPendingAt: at(-10 * MINUTE),
    lastRunAt: at(-MINUTE),
    lastError: "Response evaluation timed out",
  },
  responsePolicies: [
    { responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk") },
  ],
} as any);

let clusterConfig = RiskP.ClusterConfig.fromJson({
  apiVersion: "risk/v1",
  kind: "ClusterConfig",
  metadata: metadata("default", 60 * DAY),
  spec: { response: { protectedUserRefs: [userRef("root")] } },
  status: { responseEnabledAt: at(-DAY) },
});

const matches = (request: any, ...values: (string | undefined)[]) => {
  const query = request?.common?.query?.toLowerCase();
  return !query || values.some((value) => value?.toLowerCase().includes(query));
};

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

const ruleMode = (mode?: RiskP.DetectionRule_Spec_Mode) =>
  mode || RiskP.DetectionRule_Spec_Mode.ALERT;

const filterDetections = (request: VisibilityRiskP.ListDetectionOptions) =>
  Object.values(detections).filter(
    (item) =>
      matches(
        request,
        item.metadata?.name,
        item.status?.detectionRuleRef?.name,
        item.status?.userRef?.name,
      ) &&
      (request.modes.length
        ? request.modes
        : [RiskP.DetectionRule_Spec_Mode.ALERT]
      ).includes(ruleMode(item.status?.mode)) &&
      (!request.isUnassigned || !item.status?.triage?.assigneeRef) &&
      (request.origin !== VisibilityRiskP.ListDetectionOptions_Origin.MANUAL ||
        item.status?.type.oneofKind === "manual") &&
      (!request.detectionRuleRef?.name ||
        item.status?.detectionRuleRef?.name === request.detectionRuleRef.name) &&
      (!request.userRef?.name || item.status?.userRef?.name === request.userRef.name) &&
      (request.severities.length === 0 || request.severities.includes(item.status!.severity)) &&
      (request.mitreTechniqueIDs.length === 0 ||
        request.mitreTechniqueIDs.some((id) =>
          item.status!.mitreTechniqueIDs.some((cur) => cur === id || cur.startsWith(`${id}.`)),
        )) &&
      (!request.entityRef || (
        item.status?.entityRef?.kind === request.entityRef.kind &&
        item.status?.entityRef?.name === request.entityRef.name
      )) &&
      (!request.assigneeRef?.name || item.status?.triage?.assigneeRef?.name === request.assigneeRef.name) &&
      (!request.states.length || request.states.includes(item.status!.state)) &&
      (!request.verdicts.length || request.verdicts.includes(item.status!.triage!.verdict)) &&
      (!request.triageStatuses.length || request.triageStatuses.includes(item.status!.triage!.status)),
  );

const triageValue = (triage?: RiskP.Detection_Status_Triage) =>
  RiskP.DetectionActivity_Triage_Value.create({
    status: triage?.status,
    verdict: triage?.verdict,
    assigneeRef: triage?.assigneeRef,
  });

const activities: Record<string, RiskP.DetectionActivity[]> = {
  "bulk-deletions-q1w8e": [
    {
      uid: "activity-3",
      createdAt: at(-HOUR),
      userRef: userRef("root"),
      triage: {
        oldValue: { status: "INVESTIGATING", assigneeRef: userRef("root") },
        newValue: { status: "CLOSED", verdict: "BENIGN_POSITIVE", assigneeRef: userRef("root") },
        reason: "Planned cleanup of the staging Namespace.",
      },
    },
    {
      uid: "activity-2",
      createdAt: at(-90 * MINUTE),
      userRef: userRef("alice"),
      comment: {
        text: "Asked bob about it.\nThe cleanup is in the ticket OPS-1204: https://tickets.example.com/browse/OPS-1204?focusedCommentId=1838274&page=com.atlassian.jira.plugin.system.issuetabpanels",
      },
    },
    {
      uid: "activity-1",
      createdAt: at(-2 * HOUR),
      userRef: userRef("alice"),
      triage: {
        oldValue: { status: "OPEN" },
        newValue: { status: "INVESTIGATING", assigneeRef: userRef("root") },
        reason: "On call this week.",
      },
    },
  ].map((item) => RiskP.DetectionActivity.fromJson(item)),
  "llm-guardrail-violations-z5v6b": Array.from({ length: 60 }, (_, index) =>
    RiskP.DetectionActivity.fromJson({
      uid: `comment-${60 - index}`,
      createdAt: at(-(index + 1) * MINUTE),
      userRef: userRef("root"),
      comment: { text: `Note ${60 - index}` },
    }),
  ),
};

const activitiesOf = (item: RiskP.Detection) =>
  (activities[item.metadata!.name] ??= []);

const addActivity = (
  item: RiskP.Detection,
  type: RiskP.DetectionActivity["type"],
) => {
  const ret = RiskP.DetectionActivity.create({
    uid: crypto.randomUUID(),
    createdAt: Timestamp.fromDate(new Date()),
    userRef: ObjectReference.fromJson(userRef("root")),
    type,
  });
  activitiesOf(item).unshift(ret);
  return ret;
};

const handlers: Record<string, (request: any) => unknown> = {
  listSession: () => ({
    items: [{ apiVersion: "core/v1", kind: "Session", metadata: metadata("alice-laptop") }],
  }),
  listDetectionRule: (request) =>
    list(
      "DetectionRule",
      Object.values(rules).filter(
        (item) =>
          matches(request, item.metadata?.name, item.metadata?.displayName) &&
          (!request.isDisabled || item.spec?.isDisabled) &&
          (!request.isEnabled || !item.spec?.isDisabled) &&
          (!request.severity || item.spec?.severity === request.severity) &&
          (!request.mode || ruleMode(item.spec?.mode) === request.mode) &&
          (request.type !== VisibilityRiskP.ListDetectionRuleOptions_Type.IMPOSSIBLE_TRAVEL ||
            item.spec?.type.oneofKind === "impossibleTravel"),
      ),
      request,
    ),
  getDetectionRule: (request) => byRef(rules, request),
  createDetectionRule: (request) => request,
  updateDetectionRule: (request) => request,
  listDetectionRuleTemplate: () => ({
    apiVersion: "risk/v1",
    kind: "DetectionRuleTemplateList",
    items: templates,
  }),
  previewDetectionRule: () =>
    RiskP.PreviewDetectionRuleResponse.create({
      items: [detections["brute-force-then-success-7k2qd"]],
      totalCount: 3,
      from: Timestamp.fromDate(new Date(Date.now() - DAY * 1000)),
      to: Timestamp.fromDate(new Date()),
      isPartial: params.get("partial") === "true",
      ...(params.get("partial") === "true" && {
        learningEndsAt: Timestamp.fromDate(new Date(Date.now() + 2 * DAY * 1000)),
        matchErrors: [RiskP.MatchError.fromJson(matchError)],
      }),
    }),
  listDetection: (request) => list("Detection", filterDetections(request), request),
  getDetection: (request) => byRef(detections, request),
  listDetectionEvent: (request) => evidence[byRef(detections, request.detectionRef)!.metadata!.name],
  listDetectionActivity: (request: RiskP.ListDetectionActivityOptions) => {
    if (params.get("activity") === "error") {
      throw new RpcError("The riskman is unavailable", "UNAVAILABLE");
    }
    const items = activitiesOf(byRef(detections, request.detectionRef)!);
    const page = request.common?.page ?? 0;
    const itemsPerPage = request.common?.itemsPerPage || 50;
    return RiskP.DetectionActivityList.create({
      apiVersion: "risk/v1",
      kind: "DetectionActivityList",
      items: items.slice(page * itemsPerPage, (page + 1) * itemsPerPage),
      listResponseMeta: {
        page,
        itemsPerPage,
        totalCount: items.length,
        hasMore: items.length > (page + 1) * itemsPerPage,
      },
    });
  },
  createDetectionComment: (request: RiskP.CreateDetectionCommentRequest) => {
    if (request.text === "fail") {
      throw new RpcError("The riskman is unavailable", "UNAVAILABLE");
    }
    return addActivity(byRef(detections, request.detectionRef)!, {
      oneofKind: "comment",
      comment: { text: request.text },
    });
  },
  createDetection: (request: RiskP.CreateDetectionRequest) => {
    const score = request.baseScore || request.severity * 25 - 10;
    detections.manual = detection("manual", "", {
      groupBy: [],
      entityRef: request.entityRef,
      sessionRef: request.entityRef?.kind === "Session" ? request.entityRef : null,
      level: request.severity,
      ...(request.duration
        ? {
            scoreExpiresAt: at(HOUR),
            expiresAt: at(HOUR),
            triage: { status: "INVESTIGATING", assigneeRef: userRef("root") },
          }
        : {}),
      severity: request.severity,
      baseScore: score,
      score,
      manual: { userRef: userRef("root"), reason: request.reason },
    });
    return detections.manual;
  },
  triageDetection: (request: RiskP.TriageDetectionRequest) => {
    for (const item of request.detectionRefs) {
      const found = byRef(detections, item)!;
      if (item.resourceVersion !== found.metadata!.resourceVersion) {
        throw new RpcError(
          `The User alice has already changed the triage of the Detection ${found.metadata!.name}. Please try again`,
          "FAILED_PRECONDITION",
        );
      }
    }
    const detectionRefs = request.detectionRefs.map((item) => {
      const found = byRef(detections, item)!;
      const status = found.status!;
      const triage = status.triage!;
      const oldValue = triageValue(triage);
      triage.status = request.status || triage.status;
      if (request.verdict) triage.verdict = request.verdict;
      if (request.assigneeRef || request.unassign) triage.assigneeRef = request.assigneeRef;
      if (request.status || request.verdict) {
        triage.reason = request.reason;
        triage.userRef = ObjectReference.fromJson(userRef("root"));
        triage.updatedAt = Timestamp.fromDate(new Date());
      }
      if (triage.status === RiskP.Detection_Status_Triage_Status.CLOSED) {
        status.closedAt ??= Timestamp.fromDate(new Date());
        status.state = RiskP.Detection_Status_State.CLOSED;
        status.score = 0;
        status.level = 0;
        status.scoreExpiresAt = undefined;
      } else if (status.state === RiskP.Detection_Status_State.CLOSED) {
        status.state = RiskP.Detection_Status_State.ACTIVE;
        status.score = status.baseScore;
        status.level = Math.ceil(status.score / 25);
        status.scoreExpiresAt = status.expiresAt;
        if (triage.verdict !== RiskP.Detection_Status_Triage_Verdict.TRUE_POSITIVE) {
          triage.verdict = RiskP.Detection_Status_Triage_Verdict.VERDICT_UNSET;
        }
      }
      if (
        triage.verdict === RiskP.Detection_Status_Triage_Verdict.TRUE_POSITIVE &&
        triage.status !== RiskP.Detection_Status_Triage_Status.CLOSED
      ) {
        status.state = RiskP.Detection_Status_State.ACTIVE;
        status.score = status.baseScore;
        status.level = Math.ceil(status.score / 25);
        status.scoreExpiresAt = undefined;
        status.expiresAt = undefined;
      }
      addActivity(found, {
        oneofKind: "triage",
        triage: { oldValue, newValue: triageValue(triage), reason: request.reason },
      });
      found.metadata!.resourceVersion = crypto.randomUUID();
      return { ...item, resourceVersion: found.metadata!.resourceVersion };
    });
    return RiskP.TriageDetectionResponse.create({ detectionRefs });
  },
  getClusterSummary: (request) => {
    if (params.get("summary") === "empty") {
      return GetClusterSummaryResponse.fromJson({
        risk: { detectionRule: {}, detection: {}, responsePolicy: {}, responseAction: {} },
      });
    }
    return GetClusterSummaryResponse.fromJson({
      risk: {
        detectionRule: request.common ? { totalNumber: "2" } : ruleSummary(),
        detection: request.common ? detectionRangeSummary() : detectionSummary(),
        responsePolicy: request.common ? { totalNumber: "1" } : policySummary(),
        ...(params.get("summary") === "partial"
          ? {}
          : {
              responseAction: request.common ? actionRangeSummary() : actionSummary(),
            }),
      },
      unavailables:
        params.get("summary") === "partial"
          ? [{ kind: "RISK_RESPONSE_ACTION", message: "The riskman is unavailable" }]
          : [],
    });
  },
  getDetectionRuleSummary: () =>
    VisibilityRiskP.GetDetectionRuleSummaryResponse.fromJson(ruleSummary()),
  getDetectionSummary: () =>
    VisibilityRiskP.GetDetectionSummaryResponse.fromJson(detectionRangeSummary()),
  getResponsePolicySummary: () =>
    VisibilityRiskP.GetResponsePolicySummaryResponse.fromJson(policySummary()),
  getResponseActionSummary: (request) =>
    VisibilityRiskP.GetResponseActionSummaryResponse.fromJson(
      request.common ? actionRangeSummary() : actionSummary(),
    ),
  getEntityRiskSummary: () => {
    const items = entityRisks();
    const level = (value: number) => items.filter((item) => item.level === value).length;
    return {
      totalNumber: items.length,
      totalUser: items.filter((item) => item.entityRef?.kind === "User").length,
      totalSession: items.filter((item) => item.entityRef?.kind === "Session").length,
      totalLevelLow: level(1),
      totalLevelMedium: level(2),
      totalLevelHigh: level(3),
      totalLevelCritical: level(4),
      maxScore: Math.max(0, ...items.map((item) => item.score)),
      totalDetection: items.reduce((total, item) => total + item.contributionCount, 0),
    };
  },
  getDetectionDataPoint: (request) => dataPointResponse(request, SEVERITY_COUNTS),
  listDetectionTop: (request) =>
    VisibilityRiskP.ListDetectionTopResponse.fromJson({
      items: topDetections[request.dimension] ?? [],
      totalCount: `${(topDetections[request.dimension] ?? []).length + 2}`,
      totalOther: "3",
    }),
  getResponseActionDataPoint: (request) => dataPointResponse(request, EFFECT_COUNTS),
  listResponseActionTop: (request) =>
    VisibilityRiskP.ListResponseActionTopResponse.fromJson({
      items: topActions[request.dimension] ?? [],
      totalCount: `${(topActions[request.dimension] ?? []).length}`,
    }),
  getStatus: () => status,
  listEntityRisk: (request) =>
    list(
      "EntityRisk",
      entityRisks().filter(
        (item) =>
          matches(request, item.entityRef?.name, item.userRef?.name) &&
          (!request.detectionRuleRef?.name ||
            item.contributions.some(
              (cur) => cur.detectionRuleRef?.name === request.detectionRuleRef.name,
            )) &&
          (!request.kind || item.entityRef?.kind === (request.kind === 1 ? "User" : "Session")) &&
          (!request.minLevel || item.level >= request.minLevel),
      ),
      request,
    ),
  getEntityRisk: (request) =>
    entityRisks().find((item) => item.entityRef?.name === request.entityRef?.name) ?? {
      entityRef: request.entityRef,
    },
  listResponsePolicy: (request) => list("ResponsePolicy", Object.values(responsePolicies), request),
  getResponsePolicy: (request) => byRef(responsePolicies, request),
  createResponsePolicy: (request) => request,
  updateResponsePolicy: (request) => request,
  listResponseAction: (request) =>
    list(
      "ResponseAction",
      Object.values(actions).filter(
        (item) =>
          (!request.state || item.status?.state === request.state) &&
          (!request.responsePolicyRef?.name ||
            item.status?.responsePolicyRef?.name === request.responsePolicyRef.name) &&
          (request.origin !== VisibilityRiskP.ListResponseActionOptions_Origin.USER ||
            !item.status?.responsePolicyRef),
      ),
      request,
    ),
  getResponseAction: (request) => byRef(actions, request),
  createResponseAction: (request) => request,
  approveResponseAction: (request) => byRef(actions, request.responseActionRef),
  rejectResponseAction: (request) => byRef(actions, request.responseActionRef),
  revertResponseAction: (request) => byRef(actions, request.responseActionRef),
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
  clients.getClientVisibilityRisk(),
  clients.getClientVisibilityCluster(),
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

queryClient.setDefaultOptions({
  queries: { ...queryClient.getDefaultOptions().queries, retry: false },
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
