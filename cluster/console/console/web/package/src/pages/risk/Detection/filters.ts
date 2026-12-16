import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { CATEGORIES, REVIEW_STATES, ReviewState, SEVERITIES } from "../common";

export const DETECTIONS_PATH = "/risk/detections";
export const INBOX_PAGE_SIZE = 25;

export const OPEN_STATES = [ReviewState.OPEN, ReviewState.ACKNOWLEDGED];

export const REVIEWED_STATES = [
  ReviewState.TRUE_POSITIVE,
  ReviewState.BENIGN_POSITIVE,
  ReviewState.FALSE_POSITIVE,
];

export const REF_FILTERS = [
  { key: "userRef.name", label: "User" },
  { key: "detectionRuleRef.name", label: "Detection Rule" },
  { key: "sessionRef.name", label: "Session" },
  { key: "serviceRef.name", label: "Service" },
  { key: "sourceIP", label: "Source IP" },
] as const;

export const getReviewStates = (value: string | null) => {
  switch (value) {
    case null:
    case "":
      return OPEN_STATES;
    case "all":
      return [];
    case "reviewed":
      return REVIEWED_STATES;
    default: {
      const state = REVIEW_STATES.find((item) => ReviewState[item] === value);
      return state ? [state] : OPEN_STATES;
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
  const categories = params.getAll("categories[]");
  return RiskP.ListDetectionOptions.create({
    common: { page: getPage(params), itemsPerPage: INBOX_PAGE_SIZE },
    userRef: named(params.get("userRef.name")),
    detectionRuleRef: named(params.get("detectionRuleRef.name")),
    sessionRef: named(params.get("sessionRef.name")),
    serviceRef: named(params.get("serviceRef.name")),
    sourceIP: params.get("sourceIP") ?? "",
    severities: SEVERITIES.filter((item) =>
      severities.includes(RiskP.Severity[item]),
    ),
    categories: CATEGORIES.filter((item) =>
      categories.includes(RiskP.DetectionRule_Spec_Category[item]),
    ),
    reviewStates: getReviewStates(params.get("review")),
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
