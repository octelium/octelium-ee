import "@/index.css";
import "@mantine/core/styles.layer.css";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as RiskP from "@/apis/riskv1/riskv1";
import createRiskRouter from "@/pages/risk/router";
import store from "@/store";
import { queryClient } from "@/utils";
import * as clients from "@/utils/client";
import cssVariablesResolver from "@/utils/theme/cssVariables";
import themeMantine from "@/utils/theme/mantine";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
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
      updateDetection: (name: string, state?: RiskP.Detection_Status_Review_State) => void;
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
    if (state) item.status!.review!.state = state;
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

const all = (...of: object[]) => ({ all: { of } });
const any = (...of: object[]) => ({ any: { of } });
const authentication = (outcome: string) => all({ kind: "AUTHENTICATION" }, { outcome });

const templates = [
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
      filter: authentication("FAILURE"),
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
      risk: { target: "USER" },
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
      filter: authentication("SUCCESS"),
      newValue: { groupBy: ["USER"], fields: ["COUNTRY"] },
      risk: { target: "USER" },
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
      filter: all({ mode: "LLM" }, { flag: "GUARDRAIL_DENIED" }),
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
      filter: all({ kind: "AUDIT" }, { match: 'ctx.auditLog.entry.method.startsWith("Delete")' }),
      threshold: {
        groupBy: ["USER"],
        minCount: 20,
        window: { minutes: 15 },
      },
      risk: { target: "USER" },
    },
  },
].map((item) => RiskP.DetectionRuleTemplate.fromJson(item));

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
      filter: {
        not: all(
          { sourceNetwork: "10.20.0.0/16" },
          { userType: "WORKLOAD" },
          { createdAt: { to: at(30 * DAY) } },
        ),
      },
    },
  ),
  "bulk-deletions": rule("bulk-deletions", "Bulk resource deletions", 5, {
    filter: all(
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
    isDisabled: true,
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

const detection = (
  name: string,
  ruleName: string,
  status: Record<string, unknown>,
) =>
  RiskP.Detection.fromJson({
    apiVersion: "risk/v1",
    kind: "Detection",
    metadata: metadata(name, 2 * HOUR),
    spec: {},
    status: {
      detectionRuleRef: ref("risk/v1", "DetectionRule", ruleName),
      severity: "HIGH",
      mitreTechniqueIDs: ["T1110", "T1078"],
      groupBy: [{ field: "USER", value: "alice" }],
      userRef: userRef("alice"),
      sessionRef: sessionRef("alice-laptop"),
      sourceIP: "203.0.113.7",
      firstEventAt: at(-70 * MINUTE),
      lastEventAt: at(-52 * MINUTE),
      risk: { entityRef: userRef("alice"), expiresAt: at(23 * HOUR) },
      review: { state: "OPEN" },
      ...status,
    },
  } as any);

const detections: Record<string, RiskP.Detection> = {
  "brute-force-then-success-7k2qd": detection(
    "brute-force-then-success-7k2qd",
    "brute-force-then-success",
    {
      sequence: { firstCount: 9 },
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
    sourceIP: "198.51.100.23",
    isPartial: true,
    risk: null,
    review: {
      state: "ACKNOWLEDGED",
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
    groupBy: [{ field: "USER", value: "bob" }],
    userRef: userRef("bob"),
    sessionRef: sessionRef("bob-cli"),
    risk: { entityRef: userRef("bob"), expiresAt: at(23 * HOUR) },
    threshold: { count: 36 },
    review: {
      state: "BENIGN_POSITIVE",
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
      groupBy: [{ field: "SESSION", value: "carol-cli" }],
      userRef: userRef("carol"),
      sessionRef: sessionRef("carol-cli"),
      serviceRef: ref("core/v1", "Service", "openai.default"),
      risk: { entityRef: sessionRef("carol-cli"), expiresAt: at(20 * HOUR) },
      threshold: { count: 12 },
      events: [
        event("01JF8Z9LLM0001", 20 * MINUTE, {
          kind: "ACCESS",
          outcome: "DENIED",
          reason: "GUARDRAIL_DENIED",
          mode: "LLM",
          code: 403,
          accessLog: {
            metadata: { id: "01JF8Z9LLM0001", createdAt: at(-20 * MINUTE) },
            entry: {
              common: { status: "DENIED", userRef: userRef("carol") },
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
    risk: null,
    newValue: { values: [{ fields: [{ field: "COUNTRY", value: "BR" }] }] },
    review: { state: "FALSE_POSITIVE", userRef: userRef("root"), updatedAt: at(-HOUR) },
  }),
  "brute-force-then-success-m3r8t": detection(
    "brute-force-then-success-m3r8t",
    "brute-force-then-success",
    {
      isRetracted: true,
      userRef: userRef("erin"),
      sequence: { firstCount: 5 },
      review: { state: "TRUE_POSITIVE" },
    },
  ),
};

const responsePolicies: Record<string, RiskP.ResponsePolicy> = {
  "restrict-high-risk": RiskP.ResponsePolicy.fromJson({
    apiVersion: "risk/v1",
    kind: "ResponsePolicy",
    metadata: { ...metadata("restrict-high-risk"), displayName: "Restrict high-risk Users" },
    spec: {
      mode: "REQUIRE_APPROVAL",
      trigger: {
        riskLevel: {
          kind: "USER",
          minLevel: "HIGH",
          filter: all(
            { not: any({ groupRef: groupRef("sre-oncall") }, { groupRef: groupRef("break-glass") }) },
            any(
              { userType: "HUMAN" },
              { match: "size(ctx.entityRisk.contributions) >= 2" },
            ),
          ),
        },
      },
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
      trigger: {
        detection: {
          filter: all(
            { detectionRuleRef: ref("risk/v1", "DetectionRule", "impossible-travel") },
            { minSeverity: "HIGH" },
          ),
        },
      },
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
      detectionRefs: [ref("risk/v1", "Detection", "brute-force-then-success-7k2qd")],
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
      effect: { restrictAccess: { allServices: true } },
    },
    {
      state: "CANCELLED",
      message: "The risk of the Session has fallen below the level of the ResponsePolicy",
      responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk"),
      triggerRef: sessionRef("bob-cli"),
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

const contribution = (name: string, ruleName: string, level: string) => ({
  detectionRef: ref("risk/v1", "Detection", name),
  detectionRuleRef: ref("risk/v1", "DetectionRule", ruleName),
  level,
  expiresAt: at(20 * HOUR),
});

const entityRisks = [
  {
    entityRef: userRef("alice"),
    level: "HIGH",
    computedLevel: "HIGH",
    contributions: [
      contribution("brute-force-then-success-7k2qd", "brute-force-then-success", "HIGH"),
    ],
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
      userRef: userRef("root"),
      createdAt: at(-2 * HOUR),
      expiresAt: at(22 * HOUR),
      resourceVersion: "version-dave-1",
    },
    updatedAt: at(-2 * HOUR),
  },
  {
    entityRef: sessionRef("carol-cli"),
    userRef: userRef("carol"),
    level: "MEDIUM",
    computedLevel: "MEDIUM",
    contributions: [
      contribution("llm-guardrail-violations-z5v6b", "llm-guardrail-violations", "MEDIUM"),
    ],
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
      lastError: "Binder Error: Referenced column \"target\" not found",
    },
    {
      detectionRuleRef: ref("risk/v1", "DetectionRule", "impossible-travel"),
      evaluatedThrough: at(-5 * MINUTE),
      lastRunAt: at(-30),
      lastRunDuration: { milliseconds: 31 },
    },
  ],
  responsePolicies: [
    { responsePolicyRef: ref("risk/v1", "ResponsePolicy", "restrict-high-risk") },
  ],
} as any);

let clusterConfig = RiskP.ClusterConfig.fromJson({
  apiVersion: "risk/v1",
  kind: "ClusterConfig",
  metadata: metadata("default", 60 * DAY),
  spec: { response: { protectedUserRefs: [userRef("root")] } },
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

const filterDetections = (request: RiskP.ListDetectionOptions) =>
  Object.values(detections).filter(
    (item) =>
      (!request.detectionRuleRef?.name ||
        item.status?.detectionRuleRef?.name === request.detectionRuleRef.name) &&
      (!request.userRef?.name || item.status?.userRef?.name === request.userRef.name) &&
      (request.severities.length === 0 || request.severities.includes(item.status!.severity)) &&
      (request.mitreTechniqueIDs.length === 0 ||
        request.mitreTechniqueIDs.some((id) =>
          item.status!.mitreTechniqueIDs.some((cur) => cur === id || cur.startsWith(`${id}.`)),
        )) &&
      (request.reviewStates.length === 0 ||
        request.reviewStates.includes(item.status!.review!.state)),
  );

const handlers: Record<string, (request: any) => unknown> = {
  listDetectionRule: (request) => list("DetectionRule", Object.values(rules), request),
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
    }),
  listDetection: (request) => list("Detection", filterDetections(request), request),
  getDetection: (request) => byRef(detections, request),
  reviewDetection: (request) => {
    for (const item of request.detectionRefs) {
      const found = byRef(detections, item)!;
      if (item.resourceVersion !== found.metadata!.resourceVersion) {
        throw new RpcError(
          `The Detection ${found.metadata!.name} has changed. Please try again`,
          "FAILED_PRECONDITION",
        );
      }
    }
    const items = request.detectionRefs.map((item: any) => {
      const found = byRef(detections, item)!;
      found.status!.review = RiskP.Detection_Status_Review.fromJson({
        state: RiskP.Detection_Status_Review_State[request.state],
        reason: request.reason,
        userRef: userRef("root"),
        updatedAt: at(0),
      });
      return found;
    });
    return { apiVersion: "risk/v1", kind: "DetectionList", items };
  },
  getDetectionSummary: () =>
    RiskP.GetDetectionSummaryResponse.fromJson({
      totalCount: 41,
      severities: [
        { severity: "LOW", count: 22 },
        { severity: "MEDIUM", count: 13 },
        { severity: "HIGH", count: 5 },
        { severity: "CRITICAL", count: 1 },
      ],
      topDetectionRules: [
        { ref: ref("risk/v1", "DetectionRule", "brute-force-then-success"), count: 14 },
        { ref: ref("risk/v1", "DetectionRule", "llm-guardrail-violations"), count: 9 },
        { ref: ref("risk/v1", "DetectionRule", "impossible-travel"), count: 3 },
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
          (!request.kind || item.entityRef?.kind === (request.kind === 1 ? "User" : "Session")) &&
          (!request.minLevel || item.level >= request.minLevel),
      ),
      request,
    ),
  getEntityRisk: (request) =>
    entityRisks.find((item) => item.entityRef?.name === request.entityRef?.name) ?? {
      entityRef: request.entityRef,
    },
  setRiskOverride: (request) => ({ ...entityRisks[0], level: request.level }),
  clearRiskOverride: () => entityRisks[0],
  listResponsePolicy: (request) => list("ResponsePolicy", Object.values(responsePolicies), request),
  getResponsePolicy: (request) => byRef(responsePolicies, request),
  createResponsePolicy: (request) => request,
  updateResponsePolicy: (request) => request,
  listResponseAction: (request) =>
    list(
      "ResponseAction",
      Object.values(actions).filter(
        (item) => !request.state || item.status?.state === request.state,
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
