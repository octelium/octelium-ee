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

export type PolicyCondition = RiskP.ResponsePolicy_Spec_Condition;
type FilterType = PolicyCondition["type"];

export type ConditionField = Exclude<
  NonNullable<FilterType["oneofKind"]>,
  "all" | "any" | "not"
>;

export type RefField = "detectionRuleRef" | "userRef" | "groupRef";

export type ConditionNode = TreeConditionNode<PolicyCondition, ConditionField>;

export const MAX_MATCH = 8192;
export const MAX_CONFIDENCE = 100;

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
  minConfidence: {
    label: "Confidence",
    hint: "The confidence of the Detection, from 1 to 100",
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

export const newLeaf = (type: FilterType): PolicyCondition =>
  RiskP.ResponsePolicy_Spec_Condition.create({ type });

export const newRefLeaf = (
  field: RefField,
  ref: ObjectReference,
): PolicyCondition =>
  newLeaf({ oneofKind: field, [field]: ref } as unknown as FilterType);

export const getFilterRef = (
  filter: PolicyCondition,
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
} = createFilterTree<PolicyCondition, ConditionField>({
  create: newLeaf,
  clone: (filter) => RiskP.ResponsePolicy_Spec_Condition.clone(filter),
  singleFields: ["minSeverity", "minConfidence", "match"],
});

export const valueText = (filter: PolicyCondition) => {
  const type = filter.type;
  switch (type.oneofKind) {
    case "minSeverity":
      return severityLabel(type.minSeverity);
    case "minConfidence":
      return `${type.minConfidence}`;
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

export const isConditionBound = (condition?: PolicyCondition): boolean => {
  const type = condition?.type;
  switch (type?.oneofKind) {
    case "detectionRuleRef":
      return true;
    case "all":
      return type.all.of.some(isConditionBound);
    case "any":
      return type.any.of.length > 0 && type.any.of.every(isConditionBound);
    default:
      return false;
  }
};

export const filterIssues = (filter?: PolicyCondition) => {
  if (!filter) return [];
  const issues: string[] = [];
  if (hasEmptyGroup(filter)) {
    issues.push("The condition has an empty group");
  }
  if (getDepth(filter) > MAX_FILTER_DEPTH) {
    issues.push("The condition has too many nested groups");
  }
  if (countNodes(filter) > MAX_FILTER_NODES) {
    issues.push(`Use at most ${MAX_FILTER_NODES} conditions`);
  }
  for (const leaf of getLeaves(filter)) {
    const type = leaf.type;
    const field = type.oneofKind as ConditionField;
    const name = FILTER_META[field].label;
    const ref = getFilterRef(leaf);
    if (ref) {
      if (!ref.name && !ref.uid) issues.push(`The condition has an empty ${name}`);
    } else if (type.oneofKind === "minSeverity") {
      if (!type.minSeverity) issues.push("Choose the severity of the condition");
    } else if (type.oneofKind === "minConfidence") {
      if (type.minConfidence < 1 || type.minConfidence > MAX_CONFIDENCE) {
        issues.push(`The confidence must be between 1 and ${MAX_CONFIDENCE}`);
      }
    } else if (type.oneofKind === "match") {
      if (!looksComplete(type.match)) {
        issues.push("Complete the expression of the condition or remove it");
      } else if (new TextEncoder().encode(type.match).length > MAX_MATCH) {
        issues.push(
          `An expression must not exceed ${MAX_MATCH.toLocaleString()} bytes`,
        );
      }
    }
  }
  return [...new Set(issues)];
};
