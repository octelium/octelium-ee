import * as CoreP from "@/apis/corev1/corev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import SelectCountry from "@/components/SelectCountry";
import { printServiceMode } from "@/utils/pb";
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
  action: "DELETE, tools/call, DeleteUser",
  target: "/admin, secrets, core/v1/User/alice",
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
      : RiskP.EventFilter_CodeRange.create();
  const set = (patch: Partial<RiskP.EventFilter_CodeRange>) =>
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

const FIELDS: FilterFields<EventFilter, ConditionField> = {
  meta: FILTER_META,
  sections: FIELD_SECTIONS,
  newCondition: (field) =>
    conditionNode(
      field,
      field === "code"
        ? [newLeaf({ oneofKind: "code", code: { min: 500, max: 599 } })]
        : [],
    ),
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

const TREE = { parse: parseFilter, compile: compileFilter };

export const FilterEdit = (props: {
  value?: EventFilter;
  emptyLabel: string;
  addLabel?: string;
  onChange: (value?: EventFilter) => void;
}) => (
  <FilterTreeEdit
    value={props.value}
    type={RiskP.EventFilter}
    tree={TREE}
    fields={FIELDS}
    emptyLabel={props.emptyLabel}
    addLabel={props.addLabel}
    onChange={props.onChange}
  />
);
