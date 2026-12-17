import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { looksComplete } from "@/components/Condition/cel";
import { severityLabel } from "../common";
import { USER_TYPE_LABEL } from "../DetectionRule/filter";
import {
  countNodes,
  createFilterTree,
  getDepth,
  getLeaves,
  hasEmptyGroup,
  MAX_FILTER_DEPTH,
  MAX_FILTER_NODES,
  type ConditionNode as TreeConditionNode,
} from "../filterTree";
import type { FieldMeta } from "../FilterTreeEdit";

export type TriggerFilter = RiskP.ResponsePolicy_Spec_Trigger_Filter;
type FilterType = TriggerFilter["type"];

export type ConditionField = Exclude<
  NonNullable<FilterType["oneofKind"]>,
  "all" | "any" | "not"
>;

export type RefField = "detectionRuleRef" | "userRef" | "groupRef";

export type ConditionNode = TreeConditionNode<TriggerFilter, ConditionField>;

export const MAX_MATCH = 8192;

export const DETECTION_FIELDS: ConditionField[] = [
  "detectionRuleRef",
  "minSeverity",
];

export const FILTER_META: Record<ConditionField, FieldMeta> = {
  detectionRuleRef: {
    label: "Detection Rule",
    hint: "Raised by these Detection Rules",
  },
  minSeverity: {
    label: "Severity",
    hint: "The severity of the Detection",
    verbs: ["at least", "below"],
  },
  userRef: { label: "User", hint: "Specific Users" },
  groupRef: { label: "Group", hint: "The members of these Groups" },
  userType: { label: "User type", hint: "Humans or workloads" },
  match: {
    label: "Expression",
    hint: "Any other condition, in CEL",
    verbs: ["is true", "is false"],
  },
};

export const REF_KINDS: Record<
  RefField,
  { api: "core" | "risk"; kind: string }
> = {
  detectionRuleRef: { api: "risk", kind: "DetectionRule" },
  userRef: { api: "core", kind: "User" },
  groupRef: { api: "core", kind: "Group" },
};

export const isRefField = (field: ConditionField): field is RefField =>
  field in REF_KINDS;

export const newLeaf = (type: FilterType): TriggerFilter =>
  RiskP.ResponsePolicy_Spec_Trigger_Filter.create({ type });

export const newRefLeaf = (
  field: RefField,
  ref: ObjectReference,
): TriggerFilter =>
  newLeaf({ oneofKind: field, [field]: ref } as unknown as FilterType);

export const getFilterRef = (
  filter: TriggerFilter,
): ObjectReference | undefined => {
  const type = filter.type;
  switch (type.oneofKind) {
    case "detectionRuleRef":
      return type.detectionRuleRef;
    case "userRef":
      return type.userRef;
    case "groupRef":
      return type.groupRef;
    default:
      return undefined;
  }
};

export const {
  condition: conditionNode,
  parse: parseFilter,
  compile: compileFilter,
} = createFilterTree<TriggerFilter, ConditionField>({
  create: newLeaf,
  clone: (filter) => RiskP.ResponsePolicy_Spec_Trigger_Filter.clone(filter),
  singleFields: ["minSeverity", "match"],
});

export const valueText = (filter: TriggerFilter) => {
  const type = filter.type;
  switch (type.oneofKind) {
    case "minSeverity":
      return severityLabel(type.minSeverity);
    case "userType":
      return USER_TYPE_LABEL[type.userType] ?? "Unknown";
    case "match":
      return type.match;
    default: {
      const ref = getFilterRef(filter);
      return ref?.name || ref?.uid || "";
    }
  }
};

export const filterIssues = (
  filter: TriggerFilter | undefined,
  isDetection: boolean,
) => {
  if (!filter) {
    return isDetection ? ["Choose the Detections that trigger it"] : [];
  }
  const issues: string[] = [];
  if (hasEmptyGroup(filter)) {
    issues.push("The filter has a condition without a value");
  }
  if (getDepth(filter) > MAX_FILTER_DEPTH) {
    issues.push("The filter has too many nested groups");
  }
  if (countNodes(filter) > MAX_FILTER_NODES) {
    issues.push(`Use at most ${MAX_FILTER_NODES} conditions in the filter`);
  }
  for (const leaf of getLeaves(filter)) {
    const type = leaf.type;
    const field = type.oneofKind as ConditionField;
    const name = FILTER_META[field].label;
    const ref = getFilterRef(leaf);
    if (!isDetection && DETECTION_FIELDS.includes(field)) {
      issues.push(`Only Detections can be filtered by ${name}`);
    } else if (ref) {
      if (!ref.name && !ref.uid) issues.push(`The filter has an empty ${name}`);
    } else if (type.oneofKind === "minSeverity") {
      if (!type.minSeverity) issues.push("Choose the severity of the filter");
    } else if (type.oneofKind === "match") {
      if (!looksComplete(type.match)) {
        issues.push("Complete the expression of the filter or remove it");
      } else if (new TextEncoder().encode(type.match).length > MAX_MATCH) {
        issues.push(
          `An expression must not exceed ${MAX_MATCH.toLocaleString()} bytes`,
        );
      }
    }
  }
  return [...new Set(issues)];
};
