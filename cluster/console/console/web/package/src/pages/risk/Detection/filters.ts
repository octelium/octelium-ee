import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import {
  DETECTION_STATES,
  DetectionState,
  SEVERITIES,
  TRIAGE_STATUSES,
  TriageStatus,
  VERDICTS,
  Verdict,
} from "../common";
import { parseMitreTechniques } from "../mitre";

export const DETECTIONS_PATH = "/risk/detections";
export const INBOX_PAGE_SIZE = 25;

export const DETECTION_RANGES = [
  { value: "24h", label: "24 hours", seconds: 24 * 3600 },
  { value: "7d", label: "7 days", seconds: 7 * 24 * 3600 },
  { value: "30d", label: "30 days", seconds: 30 * 24 * 3600 },
];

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

const named = (name: string | null) =>
  name ? ObjectReference.create({ name }) : undefined;

export const getPage = (params: URLSearchParams) =>
  Math.max(0, Math.floor(Number(params.get("page") ?? 0)) || 0);

export const getListOptions = (
  params: URLSearchParams,
): RiskP.ListDetectionOptions => {
  const severities = params.getAll("severities[]");
  const states = params.getAll("states[]");
  const verdicts = params.getAll("verdicts[]");
  const kind = params.get("entityRef.kind");
  const name = params.get("entityRef.name");
  return RiskP.ListDetectionOptions.create({
    common: { page: getPage(params), itemsPerPage: INBOX_PAGE_SIZE },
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
