import * as CoreP from "@/apis/corev1/corev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { NumberInput } from "@mantine/core";
import { CELEditor } from "@/components/Condition/CELEditor";
import { looksComplete } from "@/components/Condition/cel";
import { USER_TYPE_LABEL } from "../DetectionRule/filter";
import { ChipToggles, RefsPicker, SeverityPicker } from "../edit";
import { FilterTreeEdit, type FilterFields } from "../FilterTreeEdit";
import {
  compileFilter,
  conditionNode,
  FILTER_META,
  getFilterRef,
  isRefField,
  MAX_CONFIDENCE,
  newLeaf,
  newRefLeaf,
  parseFilter,
  REF_KINDS,
  type ConditionField,
  type ConditionNode,
  type PolicyCondition,
} from "./filter";

const ConditionInput = (props: {
  node: ConditionNode;
  onChange: (values: PolicyCondition[]) => void;
}) => {
  const { field, values } = props.node;
  const { onChange } = props;

  if (isRefField(field)) {
    return (
      <RefsPicker
        {...REF_KINDS[field]}
        value={values.map((value) => getFilterRef(value)!)}
        onChange={(refs) => onChange(refs.map((ref) => newRefLeaf(field, ref)))}
      />
    );
  }

  const type = values[0]?.type;
  if (field === "userType") {
    return (
      <ChipToggles
        label="User types"
        hideLabel
        value={values.map((value) =>
          value.type.oneofKind === "userType" ? value.type.userType : 0,
        )}
        options={[
          CoreP.User_Spec_Type.HUMAN,
          CoreP.User_Spec_Type.WORKLOAD,
        ].map((userType) => ({
          value: userType,
          label: USER_TYPE_LABEL[userType],
        }))}
        onChange={(next) =>
          onChange(
            next.map((userType) => newLeaf({ oneofKind: "userType", userType })),
          )
        }
      />
    );
  }
  if (field === "minSeverity") {
    return (
      <SeverityPicker
        label="Severity"
        hideDescriptions
        value={
          type?.oneofKind === "minSeverity"
            ? type.minSeverity || undefined
            : undefined
        }
        onChange={(minSeverity) =>
          onChange([newLeaf({ oneofKind: "minSeverity", minSeverity })])
        }
      />
    );
  }

  if (field === "minConfidence") {
    return (
      <NumberInput
        className="max-w-40"
        aria-label="Minimum confidence"
        min={1}
        max={MAX_CONFIDENCE}
        allowDecimal={false}
        allowNegative={false}
        value={
          type?.oneofKind === "minConfidence" ? type.minConfidence || "" : ""
        }
        onChange={(value) =>
          onChange([
            newLeaf({ oneofKind: "minConfidence", minConfidence: Number(value) || 0 }),
          ])
        }
      />
    );
  }

  const match = type?.oneofKind === "match" ? type.match : "";
  return (
    <CELEditor
      context="responsePolicy"
      invalid={match.trim() !== "" && !looksComplete(match)}
      exp={match}
      onChange={(next) =>
        onChange([newLeaf({ oneofKind: "match", match: next })])
      }
    />
  );
};

const newValues = (field: ConditionField) => {
  switch (field) {
    case "minSeverity":
      return [newLeaf({ oneofKind: field, minSeverity: RiskP.Severity.HIGH })];
    case "minConfidence":
      return [newLeaf({ oneofKind: field, minConfidence: 80 })];
    case "match":
      return [newLeaf({ oneofKind: field, match: "" })];
    default:
      return [];
  }
};

const FIELDS: FilterFields<PolicyCondition, ConditionField> = {
  meta: FILTER_META,
  sections: [
    {
      title: "Detection",
      fields: ["detectionRuleRef", "minSeverity", "minConfidence"],
    },
    { title: "Who", fields: ["userRef", "groupRef", "userType"] },
    { title: "Advanced", fields: ["match"] },
  ],
  newCondition: (field) => conditionNode(field, newValues(field)),
  renderInput: (node, onChange) => (
    <ConditionInput node={node} onChange={onChange} />
  ),
};

const TREE = { parse: parseFilter, compile: compileFilter };

export const FilterEdit = (props: {
  value?: PolicyCondition;
  emptyLabel: string;
  onChange: (value?: PolicyCondition) => void;
}) => (
  <FilterTreeEdit
    value={props.value}
    type={RiskP.ResponsePolicy_Spec_Condition}
    tree={TREE}
    fields={FIELDS}
    emptyLabel={props.emptyLabel}
    onChange={props.onChange}
  />
);
