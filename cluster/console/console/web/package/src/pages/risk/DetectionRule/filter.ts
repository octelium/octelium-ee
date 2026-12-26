import * as CoreP from "@/apis/corev1/corev1";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { looksComplete } from "@/components/Condition/cel";
import { printServiceCriticality, printServiceMode, SERVICE_CRITICALITIES } from "@/utils/pb";
import dayjs from "dayjs";
import { EVENT_KIND_META, FLAG_META, OUTCOME_META } from "../common";
import {
  countNodes,
  createFilterTree,
  getDepth,
  getLeaves,
  hasEmptyGroup,
  MAX_FILTER_DEPTH,
  MAX_FILTER_NODES,
  type ConditionNode as TreeConditionNode,
  type MatchOp,
} from "../filterTree";
import type { FieldMeta } from "../FilterTreeEdit";

export { countNodes, MAX_FILTER_DEPTH, MAX_FILTER_NODES };

export type EventFilter = RiskP.DetectionRule_Spec_Condition;
type FilterType = EventFilter["type"];

export type ConditionField = Exclude<
  NonNullable<FilterType["oneofKind"]>,
  "all" | "any" | "not"
>;

export type MatchField = "reason";
export type RefField =
  | "userRef"
  | "groupRef"
  | "sessionRef"
  | "deviceRef"
  | "serviceRef"
  | "namespaceRef";

export type ConditionNode = TreeConditionNode<EventFilter, ConditionField>;

export const MAX_FILTER_STRING = 256;
export const MAX_MATCH = 8192;
export const MAX_MATCHES = 8;

export const FIELD_SECTIONS: { title: string; fields: ConditionField[] }[] = [
  {
    title: "Event",
    fields: ["kind", "outcome", "reason", "mode", "code", "flag", "createdAt"],
  },
  {
    title: "Who",
    fields: ["userRef", "groupRef", "userType", "sessionRef", "deviceRef"],
  },
  { title: "Where", fields: ["serviceRef", "serviceCriticality", "namespaceRef"] },
  { title: "From", fields: ["sourceNetwork", "country", "asn"] },
  { title: "Advanced", fields: ["match"] },
];

export const EXCEPTION_FIELD_SECTIONS = FIELD_SECTIONS.filter(
  (section) => !section.fields.includes("match"),
);

export const FILTER_META: Record<ConditionField, FieldMeta> = {
  kind: { label: "Log kind", hint: "Access, authentication or audit logs" },
  outcome: { label: "Outcome", hint: "Allowed, denied, succeeded or failed" },
  reason: { label: "Reason", hint: "The reason of the outcome" },
  createdAt: {
    label: "Time",
    hint: "The Event happened in a period of time",
    verbs: ["is within", "is not within"],
  },
  match: {
    label: "Log expression",
    hint: "Match the log with CEL without using the current time",
    verbs: ["is true", "is false"],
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
  serviceCriticality: {
    label: "Service criticality",
    hint: "The criticality recorded at the time of access",
  },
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
  field === "reason";

export const isRefField = (field: ConditionField): field is RefField =>
  field in REF_KINDS;

export const newLeaf = (type: FilterType): EventFilter =>
  RiskP.DetectionRule_Spec_Condition.create({ type });

export const newMatch = (
  field: MatchField,
  op: MatchOp,
  value: string,
): EventFilter => {
  const match = RiskP.DetectionRule_Spec_Condition_StringMatch.create({
    type: {
      oneofKind: op,
      [op]: value,
    } as RiskP.DetectionRule_Spec_Condition_StringMatch["type"],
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
    default:
      return undefined;
  }
};

const matchValue = (match?: RiskP.DetectionRule_Spec_Condition_StringMatch): string => {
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

export const {
  condition: conditionNode,
  parse: parseFilter,
  compile: compileFilter,
} = createFilterTree<EventFilter, ConditionField>({
  create: newLeaf,
  clone: (filter) => RiskP.DetectionRule_Spec_Condition.clone(filter),
  getOp: getMatchOp,
  singleFields: ["code", "createdAt", "match"],
});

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

const lowerFirst = (value: string) =>
  value.charAt(0).toLowerCase() + value.slice(1);

export const getMatches = (filter?: EventFilter): string[] =>
  filter
    ? getLeaves(filter).flatMap((leaf) =>
        leaf.type.oneofKind === "match" ? [leaf.type.match.trim()] : [],
      )
    : [];

const formatTime = (value?: Timestamp) =>
  value ? dayjs(Timestamp.toDate(value)).format("MMM D, YYYY · h:mm A") : "";

export const timeRangeText = (range: RiskP.DetectionRule_Spec_Condition_TimeRange) => {
  if (range.from && range.to)
    return `${formatTime(range.from)} – ${formatTime(range.to)}`;
  return range.from
    ? `after ${formatTime(range.from)}`
    : `before ${formatTime(range.to)}`;
};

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
    } else if (type.oneofKind === "serviceCriticality") {
      if (!SERVICE_CRITICALITIES.some((item) => item.value === type.serviceCriticality))
        issues.push(`${label} has an invalid Service criticality`);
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
    } else if (type.oneofKind === "createdAt") {
      const { from, to } = type.createdAt;
      if (!from && !to) {
        issues.push(`${label} needs the start or the end of a time`);
      } else if (
        from &&
        to &&
        Timestamp.toDate(to).getTime() <= Timestamp.toDate(from).getTime()
      ) {
        issues.push(`${label} needs a time that ends after it starts`);
      }
    } else if (type.oneofKind === "match") {
      if (!looksComplete(type.match)) {
        issues.push(`Complete the log expression of ${lowerFirst(label)}`);
      } else if (new TextEncoder().encode(type.match).length > MAX_MATCH) {
        issues.push(
          `A log expression must not exceed ${MAX_MATCH.toLocaleString()} bytes`,
        );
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

export const ACCESS = 1 << RiskP.Event_Kind.ACCESS;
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
    case "serviceCriticality":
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
    case "serviceCriticality":
      return printServiceCriticality(type.serviceCriticality);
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
    case "createdAt":
      return timeRangeText(type.createdAt);
    case "match":
      return type.match;
    default:
      return "";
  }
};

export const conditionVerb = (node: ConditionNode) => {
  if (isMatchField(node.field) && node.op !== "exact") {
    const label = MATCH_OPS.find((item) => item.value === node.op)!.label;
    return node.negate ? `not: ${label}` : label;
  }
  return (FILTER_META[node.field].verbs ?? ["is", "is not"])[
    node.negate ? 1 : 0
  ];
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
): EventFilter | undefined => {
  const value = item.value;
  const refLeaf = (field: RefField) => {
    const target =
      core(REF_KINDS[field], item.ref) ??
      core(REF_KINDS[field], ObjectReference.create({ name: value }));
    return target ? newRefLeaf(field, target) : undefined;
  };
  if (!value) return undefined;
  switch (item.field) {
    case RiskP.Event_Field.USER:
      return refLeaf("userRef");
    case RiskP.Event_Field.SESSION:
      return refLeaf("sessionRef");
    case RiskP.Event_Field.DEVICE:
      return refLeaf("deviceRef");
    case RiskP.Event_Field.SERVICE:
      return refLeaf("serviceRef");
    case RiskP.Event_Field.NAMESPACE:
      return refLeaf("namespaceRef");
    case RiskP.Event_Field.SOURCE_IP:
      return newLeaf({ oneofKind: "sourceNetwork", sourceNetwork: value });
    case RiskP.Event_Field.COUNTRY:
      return newLeaf({ oneofKind: "country", country: value });
    case RiskP.Event_Field.ASN:
      return newLeaf({ oneofKind: "asn", asn: Number(value) });
    case RiskP.Event_Field.REASON:
      return newMatch("reason", "exact", value);
    default:
      return undefined;
  }
};

const getExceptionFilter = (
  item: RiskP.Detection,
): EventFilter | undefined => {
  const status = item.status;
  if (!status) return undefined;
  const of = status.groupBy.map((value) => groupLeaf(value));
  const type = status.type;
  if (type.oneofKind === "newValue") {
    of.push(
      ...(type.newValue.values[0]?.fields ?? []).map((value) =>
        groupLeaf(value),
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

export const getException = (
  item: RiskP.Detection,
): RiskP.DetectionRule_Spec_Exception | undefined => {
  const condition = getExceptionFilter(item);
  return (
    condition &&
    RiskP.DetectionRule_Spec_Exception.create({
      condition,
      reason:
        item.status?.triage?.reason || `Detection ${item.metadata?.name}`,
    })
  );
};
