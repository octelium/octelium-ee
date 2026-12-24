import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { CommonListOptions_OrderBy_Mode as Mode } from "@/apis/visibilityv1/meta/vmetav1";
import {
  ListDetectionOptions,
  ListDetectionOptions_OrderBy,
  ListDetectionOptions_OrderBy_Type as OrderByType,
  ListDetectionOptions_Origin as Origin,
} from "@/apis/visibilityv1/risk/vriskv1";
import { periodLabel } from "@/utils/visibility";
import {
  DETECTION_STATES,
  DetectionState,
  RULE_MODE_META,
  RULE_MODES,
  RuleMode,
  SEVERITIES,
  TRIAGE_STATUSES,
  TriageStatus,
  VERDICTS,
  Verdict,
} from "../common";
import { parseMitreTechniques } from "../mitre";

export const DETECTIONS_PATH = "/risk/detections";
export const INBOX_PAGE_SIZE = 25;

const MAX_RANGE_MINUTES = 365 * 24 * 60;

export const DETECTION_RANGES = [60, 360, 1440, 4320, 10080, 20160, 43200];

export const rangeLabel = (minutes: number) =>
  periodLabel(minutes) ||
  (minutes % 1440 === 0
    ? `${minutes / 1440}d`
    : minutes % 60 === 0
      ? `${minutes / 60}h`
      : `${minutes}m`);

export const getRange = (params: URLSearchParams) => {
  const minutes = Number(params.get("range"));
  return Number.isInteger(minutes) && minutes > 0 && minutes <= MAX_RANGE_MINUTES
    ? minutes
    : undefined;
};

export const DETECTION_SORTS = [
  { value: "", label: "Latest match" },
  { value: "score", label: "Highest score" },
  { value: "severity", label: "Highest severity" },
  { value: "matches", label: "Most matches" },
  { value: "oldest", label: "Oldest first" },
];

const getOrderBy = (value: string | null) => {
  switch (value) {
    case "score":
      return ListDetectionOptions_OrderBy.create({
        type: OrderByType.SCORE,
        mode: Mode.DESC,
      });
    case "severity":
      return ListDetectionOptions_OrderBy.create({
        type: OrderByType.SEVERITY,
        mode: Mode.DESC,
      });
    case "matches":
      return ListDetectionOptions_OrderBy.create({
        type: OrderByType.MATCH_COUNT,
        mode: Mode.DESC,
      });
    case "oldest":
      return ListDetectionOptions_OrderBy.create({
        type: OrderByType.FIRST_MATCH_AT,
        mode: Mode.ASC,
      });
    default:
      return undefined;
  }
};

export const FLAG_FILTERS = [
  { key: "isUnassigned", label: "Without an assignee" },
  { key: "isStale", label: "Open for over 24 hours" },
  { key: "isManual", label: "Created by a User" },
  { key: "isResponded", label: "Handled by a Response Policy" },
] as const;

export const getSort = (params: URLSearchParams) =>
  DETECTION_SORTS.find((item) => item.value === params.get("sort"))?.value ?? "";

export const OPEN_STATUSES = [TriageStatus.OPEN, TriageStatus.INVESTIGATING];

export const REF_FILTERS = [
  { key: "userRef.name", label: "User" },
  { key: "detectionRuleRef.name", label: "Detection Rule" },
  { key: "sessionRef.name", label: "Session" },
  { key: "entityRef.name", label: "Risk target" },
  { key: "assigneeRef.name", label: "Assignee" },
  { key: "serviceRef.name", label: "Service" },
  { key: "sourceIP", label: "Source IP" },
] as const;

export const getTriageStatuses = (value: string | null) => {
  switch (value) {
    case null:
    case "":
      return OPEN_STATUSES;
    case "all":
      return [];
    case "closed":
      return [TriageStatus.CLOSED];
    default: {
      const status = TRIAGE_STATUSES.find(
        (item) => TriageStatus[item] === value,
      );
      return status ? [status] : OPEN_STATUSES;
    }
  }
};

export const ALL_MODES = "all";

export const MODE_FILTERS = [
  { value: "", label: `${RULE_MODE_META[RuleMode.ALERT].label}s` },
  ...[RuleMode.SIGNAL, RuleMode.TEST].map((mode) => ({
    value: RuleMode[mode],
    label: `${RULE_MODE_META[mode].label}s`,
  })),
  { value: ALL_MODES, label: "Any mode" },
];

export const getMode = (params: URLSearchParams) =>
  MODE_FILTERS.find((item) => item.value === params.get("mode"))?.value ?? "";

export const getModes = (params: URLSearchParams) => {
  const value = getMode(params);
  return value === ALL_MODES
    ? RULE_MODES
    : RULE_MODES.filter((mode) => RuleMode[mode] === value);
};

const named = (name: string | null) =>
  name ? ObjectReference.create({ name }) : undefined;

export const getPage = (params: URLSearchParams) =>
  Math.max(0, Math.floor(Number(params.get("page") ?? 0)) || 0);

export const getListOptions = (
  params: URLSearchParams,
): ListDetectionOptions => {
  const severities = params.getAll("severities[]");
  const states = params.getAll("states[]");
  const verdicts = params.getAll("verdicts[]");
  const kind = params.get("entityRef.kind");
  const name = params.get("entityRef.name");
  return ListDetectionOptions.create({
    common: {
      page: getPage(params),
      itemsPerPage: INBOX_PAGE_SIZE,
      query: params.get("query")?.trim() ?? "",
    },
    userRef: named(params.get("userRef.name")),
    detectionRuleRef: named(params.get("detectionRuleRef.name")),
    sessionRef: named(params.get("sessionRef.name")),
    entityRef:
      name && (kind === "User" || kind === "Session")
        ? ObjectReference.create({ apiVersion: "core/v1", kind, name })
        : undefined,
    assigneeRef: named(params.get("assigneeRef.name")),
    serviceRef: named(params.get("serviceRef.name")),
    sourceIP: params.get("sourceIP") ?? "",
    modes: getModes(params),
    severities: SEVERITIES.filter((item) =>
      severities.includes(RiskP.Severity[item]),
    ),
    mitreTechniqueIDs: parseMitreTechniques(
      params.getAll("mitreTechniqueIDs[]"),
    ),
    states: DETECTION_STATES.filter((item) =>
      states.includes(DetectionState[item]),
    ),
    verdicts: VERDICTS.filter((item) => verdicts.includes(Verdict[item])),
    triageStatuses: getTriageStatuses(params.get("triage")),
    isUnassigned: params.get("isUnassigned") === "true",
    isStale: params.get("isStale") === "true",
    isResponded: params.get("isResponded") === "true",
    origin: params.get("isManual") === "true" ? Origin.MANUAL : undefined,
    orderBy: getOrderBy(params.get("sort")),
  });
};

export const getListSearch = (arg: {
  pathname: string;
  search: string;
  returnTo?: unknown;
}) => {
  const isDrawer = arg.pathname.split("/").filter(Boolean).length > 2;
  if (!isDrawer || typeof arg.returnTo !== "string") return arg.search;
  const index = arg.returnTo.indexOf("?");
  const path = index >= 0 ? arg.returnTo.slice(0, index) : arg.returnTo;
  return path === DETECTIONS_PATH && index >= 0
    ? arg.returnTo.slice(index)
    : arg.search;
};
