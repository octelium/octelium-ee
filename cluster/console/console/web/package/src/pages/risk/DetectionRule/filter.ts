import * as CoreP from "@/apis/corev1/corev1";
import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { printServiceMode } from "@/utils/pb";
import { EVENT_KIND_META, FLAG_META, OUTCOME_META } from "../common";

export type EventFilter = RiskP.EventFilter;
type FilterType = EventFilter["type"];

export type ConditionField = Exclude<
  NonNullable<FilterType["oneofKind"]>,
  "all" | "any" | "not"
>;

export type MatchOp = "exact" | "prefix" | "suffix" | "contains";
export type MatchField = "reason" | "action" | "target";
export type RefField =
  | "userRef"
  | "groupRef"
  | "sessionRef"
  | "deviceRef"
  | "serviceRef"
  | "namespaceRef";

export type GroupOp = "all" | "any" | "none" | "notAll";

export type ConditionNode = {
  key: string;
  kind: "condition";
  field: ConditionField;
  op: MatchOp;
  negate: boolean;
  values: EventFilter[];
};

export type GroupNode = {
  key: string;
  kind: "group";
  op: GroupOp;
  children: FilterNode[];
};

export type FilterNode = ConditionNode | GroupNode;

export const MAX_FILTER_DEPTH = 8;
export const MAX_FILTER_NODES = 256;
export const MAX_FILTER_STRING = 256;

export const FIELD_SECTIONS: { title: string; fields: ConditionField[] }[] = [
  {
    title: "Event",
    fields: [
      "kind",
      "outcome",
      "reason",
      "action",
      "target",
      "mode",
      "code",
      "flag",
    ],
  },
  {
    title: "Who",
    fields: ["userRef", "groupRef", "userType", "sessionRef", "deviceRef"],
  },
  { title: "Where", fields: ["serviceRef", "namespaceRef"] },
  { title: "From", fields: ["sourceNetwork", "country", "asn"] },
];

export const FILTER_META: Record<
  ConditionField,
  { label: string; hint: string }
> = {
  kind: { label: "Log kind", hint: "Access, authentication or audit logs" },
  outcome: { label: "Outcome", hint: "Allowed, denied, succeeded or failed" },
  reason: { label: "Reason", hint: "The reason of the outcome" },
  action: {
    label: "Action",
    hint: "HTTP methods, Kubernetes verbs, authentication types, API methods",
  },
  target: {
    label: "Target",
    hint: "HTTP paths, MCP tools, LLM models, resources",
  },
  mode: { label: "Service mode", hint: "The Service mode of access logs" },
  code: { label: "Status code", hint: "The HTTP or gRPC status code" },
  flag: { label: "Flag", hint: "LLM guardrails, rate limits and MCP errors" },
  userRef: { label: "User", hint: "Specific Users" },
  groupRef: { label: "Group", hint: "The current members of these Groups" },
  userType: { label: "User type", hint: "Humans or workloads" },
  sessionRef: { label: "Session", hint: "Specific Sessions" },
  deviceRef: { label: "Device", hint: "Specific Devices" },
  serviceRef: { label: "Service", hint: "Specific Services" },
  namespaceRef: {
    label: "Namespace",
    hint: "The Services of these Namespaces",
  },
  sourceNetwork: {
    label: "Source network",
    hint: "The source IP is within these CIDRs",
  },
  country: { label: "Country", hint: "The country of the source IP" },
  asn: { label: "ASN", hint: "The autonomous system of the source IP" },
};

export const REF_KINDS: Record<RefField, string> = {
  userRef: "User",
  groupRef: "Group",
  sessionRef: "Session",
  deviceRef: "Device",
  serviceRef: "Service",
  namespaceRef: "Namespace",
};

export const MATCH_OPS: { value: MatchOp; label: string }[] = [
  { value: "exact", label: "equals" },
  { value: "prefix", label: "starts with" },
  { value: "suffix", label: "ends with" },
  { value: "contains", label: "contains" },
];

export const USER_TYPE_LABEL: Record<number, string> = {
  [CoreP.User_Spec_Type.HUMAN]: "Human",
  [CoreP.User_Spec_Type.WORKLOAD]: "Workload",
};

export const isMatchField = (field: ConditionField): field is MatchField =>
  field === "reason" || field === "action" || field === "target";

export const isRefField = (field: ConditionField): field is RefField =>
  field in REF_KINDS;

let keyCounter = 0;

const newKey = () => `filter-${++keyCounter}`;

export const newLeaf = (type: FilterType): EventFilter =>
  RiskP.EventFilter.create({ type });

export const newMatch = (
  field: MatchField,
  op: MatchOp,
  value: string,
): EventFilter => {
  const match = RiskP.EventFilter_StringMatch.create({
    type: {
      oneofKind: op,
      [op]: value,
    } as RiskP.EventFilter_StringMatch["type"],
  });
  return newLeaf({ oneofKind: field, [field]: match } as FilterType);
};

export const newRefLeaf = (
  field: RefField,
  ref: ObjectReference,
): EventFilter => newLeaf({ oneofKind: field, [field]: ref } as FilterType);

export const getMatch = (filter: EventFilter) => {
  const type = filter.type;
  switch (type.oneofKind) {
    case "reason":
      return type.reason;
    case "action":
      return type.action;
    case "target":
      return type.target;
    default:
      return undefined;
  }
};

const matchValue = (match?: RiskP.EventFilter_StringMatch): string => {
  const type = match?.type;
  switch (type?.oneofKind) {
    case "exact":
      return type.exact;
    case "prefix":
      return type.prefix;
    case "suffix":
      return type.suffix;
    case "contains":
      return type.contains;
    default:
      return "";
  }
};

export const getMatchValue = (filter: EventFilter) =>
  matchValue(getMatch(filter));

export const getFilterRef = (
  filter: EventFilter,
): ObjectReference | undefined => {
  const type = filter.type;
  return type.oneofKind && type.oneofKind in REF_KINDS
    ? (type as unknown as Record<string, ObjectReference>)[type.oneofKind]
    : undefined;
};

const getMatchOp = (filter: EventFilter): MatchOp =>
  getMatch(filter)?.type.oneofKind ?? "exact";

export const conditionNode = (
  field: ConditionField,
  values: EventFilter[] = [],
): ConditionNode => ({
  key: newKey(),
  kind: "condition",
  field,
  op: values[0] ? getMatchOp(values[0]) : "exact",
  negate: false,
  values,
});

export const groupNode = (
  op: GroupOp,
  children: FilterNode[] = [],
): GroupNode => ({
  key: newKey(),
  kind: "group",
  op,
  children,
});

const NEGATED: Record<GroupOp, GroupOp> = {
  all: "notAll",
  notAll: "all",
  any: "none",
  none: "any",
};

const isLeaf = (filter: EventFilter) =>
  !!filter.type.oneofKind &&
  !["all", "any", "not"].includes(filter.type.oneofKind);

const mergeLeaves = (filters: EventFilter[]): ConditionNode | undefined => {
  const [first] = filters;
  if (!first || !isLeaf(first) || first.type.oneofKind === "code")
    return undefined;
  const field = first.type.oneofKind as ConditionField;
  const op = getMatchOp(first);
  return filters.every(
    (item) => item.type.oneofKind === field && getMatchOp(item) === op,
  )
    ? conditionNode(
        field,
        filters.map((item) => RiskP.EventFilter.clone(item)),
      )
    : undefined;
};

const parseNode = (filter: EventFilter): FilterNode => {
  const type = filter.type;
  switch (type.oneofKind) {
    case "all":
      return groupNode("all", type.all.of.map(parseNode));
    case "any":
      return (
        mergeLeaves(type.any.of) ?? groupNode("any", type.any.of.map(parseNode))
      );
    case "not": {
      const inner = parseNode(type.not);
      return inner.kind === "condition"
        ? { ...inner, negate: !inner.negate }
        : { ...inner, op: NEGATED[inner.op] };
    }
    case undefined:
      return groupNode("all");
    default:
      return conditionNode(type.oneofKind, [RiskP.EventFilter.clone(filter)]);
  }
};

export const parseFilter = (filter?: EventFilter): GroupNode => {
  if (!filter) return groupNode("all");
  const node = parseNode(filter);
  return node.kind === "group" ? node : groupNode("all", [node]);
};

const compileAny = (of: EventFilter[]) =>
  of.length === 1 ? of[0] : newLeaf({ oneofKind: "any", any: { of } });

const compileNot = (filter: EventFilter) =>
  newLeaf({ oneofKind: "not", not: filter });

const compileNode = (node: FilterNode): EventFilter => {
  if (node.kind === "condition") {
    const ret = compileAny(
      node.values.map((item) => RiskP.EventFilter.clone(item)),
    );
    return node.negate ? compileNot(ret) : ret;
  }
  const of = node.children.map(compileNode);
  switch (node.op) {
    case "any":
      return newLeaf({ oneofKind: "any", any: { of } });
    case "none":
      return compileNot(newLeaf({ oneofKind: "any", any: { of } }));
    case "notAll":
      return compileNot(newLeaf({ oneofKind: "all", all: { of } }));
    default:
      return newLeaf({ oneofKind: "all", all: { of } });
  }
};

export const compileFilter = (root: GroupNode): EventFilter | undefined => {
  if (root.children.length === 0) return undefined;
  if (root.children.length === 1 && (root.op === "all" || root.op === "any")) {
    return compileNode(root.children[0]);
  }
  return compileNode(root);
};

export const replaceNode = (
  root: GroupNode,
  key: string,
  next?: FilterNode,
): GroupNode => ({
  ...root,
  children: root.children.flatMap((child): FilterNode[] => {
    if (child.key === key) return next ? [next] : [];
    return [child.kind === "group" ? replaceNode(child, key, next) : child];
  }),
});

const getChildren = (filter: EventFilter): EventFilter[] => {
  const type = filter.type;
  switch (type.oneofKind) {
    case "all":
      return type.all.of;
    case "any":
      return type.any.of;
    case "not":
      return [type.not];
    default:
      return [];
  }
};

export const countNodes = (filter?: EventFilter): number =>
  filter
    ? getChildren(filter).reduce((total, child) => total + countNodes(child), 1)
    : 0;

const getDepth = (filter: EventFilter): number =>
  1 + Math.max(0, ...getChildren(filter).map(getDepth));

const getLeaves = (filter: EventFilter): EventFilter[] =>
  isLeaf(filter) ? [filter] : getChildren(filter).flatMap(getLeaves);

const isIPv4 = (value: string) => {
  const parts = value.split(".");
  return (
    parts.length === 4 &&
    parts.every(
      (part) => /^(0|[1-9][0-9]{0,2})$/.test(part) && Number(part) <= 255,
    )
  );
};

const isIPv6 = (value: string) => {
  if (!value.includes(":") || !/^[0-9a-fA-F:.]+$/.test(value)) return false;
  try {
    return new URL(`http://[${value}]/`).hostname.length > 2;
  } catch {
    return false;
  }
};

export const isValidNetwork = (value: string) => {
  const [addr, bits, ...rest] = value.split("/");
  if (rest.length > 0) return false;
  const v4 = isIPv4(addr);
  if (!v4 && !isIPv6(addr)) return false;
  if (bits === undefined) return true;
  if (!/^(0|[1-9][0-9]{0,2})$/.test(bits)) return false;
  return Number(bits) <= (v4 ? 32 : 128);
};

export const isValidCountry = (value: string) => /^[A-Z]{2}$/.test(value);

const hasEmptyGroup = (filter: EventFilter): boolean =>
  !isLeaf(filter) &&
  (getChildren(filter).length === 0 || getChildren(filter).some(hasEmptyGroup));

export const filterIssues = (filter?: EventFilter, label = "The filter") => {
  if (!filter) return [];
  const issues: string[] = [];
  if (hasEmptyGroup(filter))
    issues.push(`${label} has a condition without a value`);
  if (getDepth(filter) > MAX_FILTER_DEPTH) {
    issues.push(`${label} has too many nested groups`);
  }

  const countries: string[] = [];
  const networks: string[] = [];
  for (const leaf of getLeaves(filter)) {
    const type = leaf.type;
    const name =
      FILTER_META[type.oneofKind as ConditionField].label.toLowerCase();
    const ref = getFilterRef(leaf);
    if (getMatch(leaf)) {
      const value = getMatchValue(leaf);
      if (
        !value ||
        new TextEncoder().encode(value).length > MAX_FILTER_STRING
      ) {
        issues.push(`${label} has an empty or too long ${name}`);
      }
    } else if (ref) {
      if (!ref.name && !ref.uid) issues.push(`${label} has an empty ${name}`);
    } else if (type.oneofKind === "country") {
      if (!isValidCountry(type.country)) countries.push(type.country);
    } else if (type.oneofKind === "sourceNetwork") {
      if (!isValidNetwork(type.sourceNetwork))
        networks.push(type.sourceNetwork);
    } else if (type.oneofKind === "code") {
      if (type.code.min > type.code.max) {
        issues.push(
          `${label} needs a lowest status code below the highest one`,
        );
      }
    } else if (type.oneofKind === "asn") {
      if (!Number.isSafeInteger(type.asn) || type.asn <= 0) {
        issues.push(`${label} has an invalid ASN`);
      }
    }
  }
  if (countries.length > 0) {
    issues.push(
      `Use two-letter country codes such as US or DE (${countries.join(", ")})`,
    );
  }
  if (networks.length > 0) {
    issues.push(`Use IP addresses or CIDRs (${networks.join(", ")})`);
  }
  return [...new Set(issues)];
};

const ACCESS = 1 << RiskP.Event_Kind.ACCESS;
const AUTHENTICATION = 1 << RiskP.Event_Kind.AUTHENTICATION;
const AUDIT = 1 << RiskP.Event_Kind.AUDIT;

export const ALL_KINDS = ACCESS | AUTHENTICATION | AUDIT;

type Kinds = { may: number; must: number };

const getFilterKindSets = (filter: EventFilter): Kinds => {
  const type = filter.type;
  switch (type.oneofKind) {
    case "all":
      return type.all.of
        .map(getFilterKindSets)
        .reduce(
          (ret, cur) => ({ may: ret.may & cur.may, must: ret.must & cur.must }),
          { may: ALL_KINDS, must: ALL_KINDS },
        );
    case "any":
      return type.any.of
        .map(getFilterKindSets)
        .reduce(
          (ret, cur) => ({ may: ret.may | cur.may, must: ret.must | cur.must }),
          { may: 0, must: 0 },
        );
    case "not": {
      const cur = getFilterKindSets(type.not);
      return { may: ALL_KINDS & ~cur.must, must: ALL_KINDS & ~cur.may };
    }
    case "kind": {
      const kind = (1 << type.kind) & ALL_KINDS;
      return { may: kind, must: kind };
    }
    case "outcome":
      switch (type.outcome) {
        case RiskP.Event_Outcome.ALLOWED:
        case RiskP.Event_Outcome.DENIED:
          return { may: ACCESS, must: 0 };
        case RiskP.Event_Outcome.FAILURE:
          return { may: AUTHENTICATION, must: 0 };
        default:
          return { may: AUTHENTICATION | AUDIT, must: 0 };
      }
    case "mode":
    case "code":
    case "flag":
    case "serviceRef":
    case "namespaceRef":
      return { may: ACCESS, must: 0 };
    case "reason":
    case "sourceNetwork":
    case "country":
    case "asn":
      return { may: ACCESS | AUTHENTICATION, must: 0 };
    default:
      return { may: ALL_KINDS, must: 0 };
  }
};

export const getFilterKinds = (filter?: EventFilter) =>
  filter ? getFilterKindSets(filter).may : ALL_KINDS;

export const getFieldKinds = (field: RiskP.Event_Field) => {
  switch (field) {
    case RiskP.Event_Field.SERVICE:
    case RiskP.Event_Field.NAMESPACE:
      return ACCESS;
    case RiskP.Event_Field.SOURCE_IP:
    case RiskP.Event_Field.COUNTRY:
    case RiskP.Event_Field.ASN:
    case RiskP.Event_Field.REASON:
      return ACCESS | AUTHENTICATION;
    default:
      return ALL_KINDS;
  }
};

export const valueText = (filter: EventFilter): string => {
  const type = filter.type;
  const ref = getFilterRef(filter);
  if (ref) return ref.name || ref.uid;
  if (getMatch(filter)) return getMatchValue(filter);
  switch (type.oneofKind) {
    case "kind":
      return EVENT_KIND_META[type.kind]?.short ?? `${type.kind}`;
    case "outcome":
      return OUTCOME_META[type.outcome]?.label ?? `${type.outcome}`;
    case "mode":
      return printServiceMode(type.mode);
    case "flag":
      return FLAG_META[type.flag] ?? `${type.flag}`;
    case "userType":
      return USER_TYPE_LABEL[type.userType] ?? `${type.userType}`;
    case "code":
      return type.code.min === type.code.max
        ? `${type.code.min}`
        : `${type.code.min}–${type.code.max}`;
    case "country":
      return type.country;
    case "sourceNetwork":
      return type.sourceNetwork;
    case "asn":
      return `AS${type.asn}`;
    default:
      return "";
  }
};

export const conditionVerb = (node: ConditionNode) => {
  if (isMatchField(node.field) && node.op !== "exact") {
    const label = MATCH_OPS.find((item) => item.value === node.op)!.label;
    return node.negate ? `not: ${label}` : label;
  }
  return node.negate ? "is not" : "is";
};

const core = (kind: string, ref?: ObjectReference) =>
  ref && (ref.uid || ref.name)
    ? ObjectReference.create({
        apiVersion: "core/v1",
        kind,
        uid: ref.uid,
        name: ref.name,
      })
    : undefined;

const groupLeaf = (
  item: RiskP.Detection_Status_FieldValue,
  status: RiskP.Detection_Status,
): EventFilter | undefined => {
  const value = item.value;
  const refLeaf = (field: RefField, ref?: ObjectReference) => {
    const target =
      core(REF_KINDS[field], ref) ??
      core(REF_KINDS[field], ObjectReference.create({ name: value }));
    return target ? newRefLeaf(field, target) : undefined;
  };
  if (!value) return undefined;
  switch (item.field) {
    case RiskP.Event_Field.USER:
      return refLeaf("userRef", status.userRef);
    case RiskP.Event_Field.SESSION:
      return refLeaf("sessionRef", status.sessionRef);
    case RiskP.Event_Field.DEVICE:
      return refLeaf("deviceRef", status.deviceRef);
    case RiskP.Event_Field.SERVICE:
      return refLeaf("serviceRef", status.serviceRef);
    case RiskP.Event_Field.NAMESPACE:
      return refLeaf("namespaceRef");
    case RiskP.Event_Field.SOURCE_IP:
      return newLeaf({ oneofKind: "sourceNetwork", sourceNetwork: value });
    case RiskP.Event_Field.COUNTRY:
      return newLeaf({ oneofKind: "country", country: value });
    case RiskP.Event_Field.ASN:
      return newLeaf({ oneofKind: "asn", asn: Number(value) });
    case RiskP.Event_Field.ACTION:
      return newMatch("action", "exact", value);
    case RiskP.Event_Field.TARGET:
      return newMatch("target", "exact", value);
    case RiskP.Event_Field.REASON:
      return newMatch("reason", "exact", value);
    default:
      return undefined;
  }
};

export const getExceptionFilter = (
  item: RiskP.Detection,
): EventFilter | undefined => {
  const status = item.status;
  if (!status) return undefined;
  const of = status.groupBy.map((value) => groupLeaf(value, status));
  const type = status.type;
  if (type.oneofKind === "newValue") {
    of.push(
      ...(type.newValue.values[0]?.fields ?? []).map((value) =>
        groupLeaf(value, status),
      ),
    );
  }
  if (
    type.oneofKind === "impossibleTravel" &&
    type.impossibleTravel.to?.sourceIP
  ) {
    of.push(
      newLeaf({
        oneofKind: "sourceNetwork",
        sourceNetwork: type.impossibleTravel.to.sourceIP,
      }),
    );
  }
  const leaves = of.filter((leaf): leaf is EventFilter => !!leaf);
  return leaves.length <= 1
    ? leaves[0]
    : newLeaf({ oneofKind: "all", all: { of: leaves } });
};
