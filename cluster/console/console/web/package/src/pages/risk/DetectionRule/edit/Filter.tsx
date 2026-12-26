import * as CoreP from "@/apis/corev1/corev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { CELEditor } from "@/components/Condition/CELEditor";
import { looksComplete } from "@/components/Condition/cel";
import SelectCountry from "@/components/SelectCountry";
import TimestampPicker from "@/components/TimestampPicker";
import { printServiceMode, SERVICE_CRITICALITIES } from "@/utils/pb";
import { MultiSelect, NumberInput, Select, TagsInput } from "@mantine/core";
import * as React from "react";
import {
  EVENT_KINDS,
  EVENT_KIND_META,
  FLAGS,
  FLAG_META,
  OUTCOMES,
  OUTCOME_META,
} from "../../common";
import { ChipToggles, RefsPicker } from "../../edit";
import type { MatchOp } from "../../filterTree";
import { FilterTreeEdit, type FilterFields } from "../../FilterTreeEdit";
import {
  compileFilter,
  conditionNode,
  EventFilter,
  EXCEPTION_FIELD_SECTIONS,
  FIELD_SECTIONS,
  FILTER_META,
  getFilterRef,
  getMatchValue,
  isMatchField,
  isRefField,
  MATCH_OPS,
  newLeaf,
  newMatch,
  newRefLeaf,
  parseFilter,
  REF_KINDS,
  USER_TYPE_LABEL,
  type ConditionField,
  type ConditionNode,
  type MatchField,
} from "../filter";

const MODES = Object.values(CoreP.Service_Spec_Mode).filter(
  (value): value is CoreP.Service_Spec_Mode =>
    typeof value === "number" && value !== CoreP.Service_Spec_Mode.MODE_UNSET,
);

const PLACEHOLDERS: Partial<Record<ConditionField, string>> = {
  reason: "POLICY_DENIED",
  sourceNetwork: "10.0.0.0/8, 192.0.2.10",
  asn: "64500",
};

const getValue = <T,>(filter: EventFilter, field: ConditionField) =>
  (filter.type as unknown as Record<string, T>)[field];

const TextValues = (props: {
  node: ConditionNode;
  value: string[];
  onChange: (value: string[]) => void;
}) => (
  <TagsInput
    aria-label={FILTER_META[props.node.field].label}
    placeholder={props.value.length ? "" : PLACEHOLDERS[props.node.field]}
    splitChars={[","]}
    acceptValueOnBlur
    value={props.value}
    onChange={(value) =>
      props.onChange(value.map((item) => item.trim()).filter(Boolean))
    }
  />
);

const CodeInput = (props: {
  value?: EventFilter;
  onChange: (value: EventFilter) => void;
}) => {
  const code =
    props.value?.type.oneofKind === "code"
      ? props.value.type.code
      : RiskP.DetectionRule_Spec_Condition_CodeRange.create();
  const set = (patch: Partial<RiskP.DetectionRule_Spec_Condition_CodeRange>) =>
    props.onChange(newLeaf({ oneofKind: "code", code: { ...code, ...patch } }));
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-slate-500">
      {(["min", "max"] as const).map((key) => (
        <React.Fragment key={key}>
          {key === "max" && <span>to</span>}
          <NumberInput
            className="w-28"
            aria-label={
              key === "min" ? "Lowest status code" : "Highest status code"
            }
            min={0}
            allowDecimal={false}
            allowNegative={false}
            value={code[key]}
            onChange={(value) => set({ [key]: Number(value) || 0 })}
          />
        </React.Fragment>
      ))}
    </div>
  );
};

const TimeRangeInput = (props: {
  value?: EventFilter;
  onChange: (value: EventFilter) => void;
}) => {
  const range =
    props.value?.type.oneofKind === "createdAt"
      ? props.value.type.createdAt
      : RiskP.DetectionRule_Spec_Condition_TimeRange.create();
  const set = (patch: Partial<RiskP.DetectionRule_Spec_Condition_TimeRange>) =>
    props.onChange(
      newLeaf({
        oneofKind: "createdAt",
        createdAt: RiskP.DetectionRule_Spec_Condition_TimeRange.create({ ...range, ...patch }),
      }),
    );
  return (
    <div className="grid min-w-0 grid-cols-1 gap-2 @2xl:grid-cols-2">
      <TimestampPicker
        label="From"
        placeholder="No start"
        value={range.from}
        onChange={(from) => set({ from })}
      />
      <TimestampPicker
        isFuture
        disableExcludePast
        label="To"
        description="Not included."
        placeholder="No end"
        value={range.to}
        onChange={(to) => set({ to })}
      />
    </div>
  );
};

const ConditionInput = (props: {
  node: ConditionNode;
  onChange: (values: EventFilter[]) => void;
}) => {
  const { node, onChange } = props;
  const { field, values } = node;

  if (isMatchField(field)) {
    return (
      <TextValues
        node={node}
        value={values.map(getMatchValue)}
        onChange={(next) =>
          onChange(next.map((value) => newMatch(field, node.op, value)))
        }
      />
    );
  }
  if (isRefField(field)) {
    return (
      <RefsPicker
        kind={REF_KINDS[field]}
        value={values.map((value) => getFilterRef(value)!)}
        onChange={(refs) => onChange(refs.map((ref) => newRefLeaf(field, ref)))}
      />
    );
  }

  const numbers = values.map((value) => getValue<number>(value, field));
  const setNumbers = (next: number[]) =>
    onChange(
      next.map((value) =>
        newLeaf({
          oneofKind: field,
          [field]: value,
        } as unknown as EventFilter["type"]),
      ),
    );

  switch (field) {
    case "kind":
      return (
        <ChipToggles
          label="Log kinds"
          hideLabel
          value={numbers}
          options={EVENT_KINDS.map((kind) => ({
            value: kind as number,
            label: EVENT_KIND_META[kind].label,
          }))}
          onChange={setNumbers}
        />
      );
    case "outcome":
      return (
        <ChipToggles
          label="Outcomes"
          hideLabel
          description="Access logs are allowed or denied. Authentication logs succeed or fail. Audit logs always succeed."
          value={numbers}
          options={OUTCOMES.map((outcome) => ({
            value: outcome as number,
            label: OUTCOME_META[outcome].label,
          }))}
          onChange={setNumbers}
        />
      );
    case "userType":
      return (
        <ChipToggles
          label="User types"
          hideLabel
          value={numbers}
          options={[
            CoreP.User_Spec_Type.HUMAN,
            CoreP.User_Spec_Type.WORKLOAD,
          ].map((type) => ({
            value: type as number,
            label: USER_TYPE_LABEL[type],
          }))}
          onChange={setNumbers}
        />
      );
    case "serviceCriticality":
      return (
        <ChipToggles
          label="Service criticality"
          hideLabel
          value={numbers}
          options={SERVICE_CRITICALITIES}
          onChange={setNumbers}
        />
      );
    case "mode":
      return (
        <MultiSelect
          aria-label="Service modes"
          placeholder={values.length ? "" : "HTTP, MCP, LLM / AI…"}
          searchable
          clearable
          data={MODES.map((mode) => ({
            value: `${mode}`,
            label: printServiceMode(mode),
          }))}
          value={numbers.map(String)}
          onChange={(next) => setNumbers(next.map(Number))}
        />
      );
    case "flag":
      return (
        <MultiSelect
          aria-label="Flags"
          placeholder={values.length ? "" : "Guardrail denied, MCP tool error…"}
          searchable
          clearable
          data={FLAGS.map((flag) => ({
            value: `${flag}`,
            label: FLAG_META[flag],
          }))}
          value={numbers.map(String)}
          onChange={(next) => setNumbers(next.map(Number))}
        />
      );
    case "country":
      return (
        <SelectCountry
          multiple
          label=""
          values={values.map((value) => getValue<string>(value, field))}
          onUpdate={(next) =>
            onChange(
              ((next as string[] | undefined) ?? []).map((country) =>
                newLeaf({ oneofKind: "country", country }),
              ),
            )
          }
        />
      );
    case "code":
      return (
        <CodeInput value={values[0]} onChange={(value) => onChange([value])} />
      );
    case "createdAt":
      return (
        <TimeRangeInput
          value={values[0]}
          onChange={(value) => onChange([value])}
        />
      );
    case "match": {
      const type = values[0]?.type;
      const match = type?.oneofKind === "match" ? type.match : "";
      return (
        <CELEditor
          context="detectionRule"
          invalid={match.trim() !== "" && !looksComplete(match)}
          exp={match}
          onChange={(next) =>
            onChange([newLeaf({ oneofKind: "match", match: next })])
          }
        />
      );
    }
    case "asn":
      return (
        <TextValues
          node={node}
          value={numbers.map(String)}
          onChange={(next) =>
            setNumbers(
              next
                .map((value) => Number(value.replace(/^AS/i, "")))
                .filter((value) => Number.isSafeInteger(value) && value > 0),
            )
          }
        />
      );
    default:
      return (
        <TextValues
          node={node}
          value={values.map((value) =>
            getValue<string>(value, "sourceNetwork"),
          )}
          onChange={(next) =>
            onChange(
              next.map((sourceNetwork) =>
                newLeaf({ oneofKind: "sourceNetwork", sourceNetwork }),
              ),
            )
          }
        />
      );
  }
};

const newValues = (field: ConditionField): EventFilter[] => {
  switch (field) {
    case "code":
      return [newLeaf({ oneofKind: "code", code: { min: 500, max: 599 } })];
    case "createdAt":
      return [
        newLeaf({
          oneofKind: "createdAt",
          createdAt: RiskP.DetectionRule_Spec_Condition_TimeRange.create(),
        }),
      ];
    case "match":
      return [newLeaf({ oneofKind: "match", match: "" })];
    default:
      return [];
  }
};

const FIELDS: FilterFields<EventFilter, ConditionField> = {
  meta: FILTER_META,
  sections: FIELD_SECTIONS,
  newCondition: (field) => conditionNode(field, newValues(field)),
  renderInput: (node, onChange) => (
    <ConditionInput node={node} onChange={onChange} />
  ),
  renderOp: (node, onChange) =>
    isMatchField(node.field) && (
      <Select
        size="xs"
        className="w-28"
        aria-label={`${FILTER_META[node.field].label} match`}
        allowDeselect={false}
        data={MATCH_OPS}
        value={node.op}
        onChange={(value) => {
          const op = (value ?? "exact") as MatchOp;
          onChange({
            ...node,
            op,
            values: node.values.map((item) =>
              newMatch(node.field as MatchField, op, getMatchValue(item)),
            ),
          });
        }}
      />
    ),
};

const EXCEPTION_FIELDS: FilterFields<EventFilter, ConditionField> = {
  ...FIELDS,
  sections: EXCEPTION_FIELD_SECTIONS,
};

const TREE = { parse: parseFilter, compile: compileFilter };

export const FilterEdit = (props: {
  value?: EventFilter;
  emptyLabel: string;
  addLabel?: string;
  isException?: boolean;
  onChange: (value?: EventFilter) => void;
}) => (
  <FilterTreeEdit
    value={props.value}
    type={RiskP.DetectionRule_Spec_Condition}
    tree={TREE}
    fields={props.isException ? EXCEPTION_FIELDS : FIELDS}
    emptyLabel={props.emptyLabel}
    addLabel={props.addLabel}
    onChange={props.onChange}
  />
);
