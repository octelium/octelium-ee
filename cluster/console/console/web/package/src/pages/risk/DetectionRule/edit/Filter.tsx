import * as CoreP from "@/apis/corev1/corev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import SelectCountry from "@/components/SelectCountry";
import { twMerge } from "@/lib/utils";
import { printServiceMode } from "@/utils/pb";
import {
  ActionIcon,
  Button,
  Menu,
  MultiSelect,
  NumberInput,
  SegmentedControl,
  Select,
  TagsInput,
  Tooltip,
} from "@mantine/core";
import { Layers, Plus, Trash2 } from "lucide-react";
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
import {
  compileFilter,
  conditionNode,
  EventFilter,
  FIELD_SECTIONS,
  FILTER_META,
  getFilterRef,
  getMatchValue,
  groupNode,
  isMatchField,
  isRefField,
  MATCH_OPS,
  newLeaf,
  newMatch,
  newRefLeaf,
  parseFilter,
  REF_KINDS,
  replaceNode,
  USER_TYPE_LABEL,
  type ConditionField,
  type ConditionNode,
  type FilterNode,
  type GroupNode,
  type GroupOp,
  type MatchField,
  type MatchOp,
} from "../filter";

const MAX_GROUP_DEPTH = 2;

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

const OP_META: Record<GroupOp, { label: string; word: string; hint: string }> =
  {
    all: { label: "All", word: "and", hint: "every condition must match" },
    any: {
      label: "Any",
      word: "or",
      hint: "at least one condition must match",
    },
    none: { label: "None", word: "nor", hint: "no condition may match" },
    notAll: {
      label: "Not all",
      word: "and",
      hint: "at least one condition must not match",
    },
  };

const GROUP_OPS = Object.keys(OP_META) as GroupOp[];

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

const Word = (props: { children: React.ReactNode }) => (
  <span className="text-micro font-bold uppercase tracking-[0.06em] text-slate-400">
    {props.children}
  </span>
);

const RemoveButton = (props: { label: string; onClick: () => void }) => (
  <Tooltip label={props.label} withArrow>
    <ActionIcon
      variant="subtle"
      color="red"
      size="sm"
      aria-label={props.label}
      onClick={props.onClick}
    >
      <Trash2 size={13} />
    </ActionIcon>
  </Tooltip>
);

const ConditionRow = (props: {
  node: ConditionNode;
  word?: string;
  onChange: (node?: FilterNode) => void;
}) => {
  const { node, onChange } = props;
  const meta = FILTER_META[node.field];
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-2 px-3 py-2.5 @2xl:grid-cols-[132px_auto_minmax(0,1fr)_auto] @2xl:items-start">
      <span className="flex min-w-0 flex-col pt-0.5">
        <span className="text-xs font-semibold text-slate-800">
          {props.word && (
            <span className="mr-1">
              <Word>{props.word}</Word>
            </span>
          )}
          {meta.label}
        </span>
        <span className="text-micro leading-4 text-slate-500">{meta.hint}</span>
      </span>
      <span className="col-span-2 flex flex-wrap items-center gap-1.5 @2xl:order-none @2xl:col-span-1">
        <SegmentedControl
          size="xs"
          aria-label={`${meta.label} comparison`}
          value={node.negate ? "not" : "is"}
          data={[
            { value: "is", label: "is" },
            { value: "not", label: "is not" },
          ]}
          onChange={(value) => onChange({ ...node, negate: value === "not" })}
        />
        {isMatchField(node.field) && (
          <Select
            size="xs"
            className="w-28"
            aria-label={`${meta.label} match`}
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
        )}
      </span>
      <div className="col-span-2 min-w-0 @2xl:col-span-1">
        <ConditionInput
          node={node}
          onChange={(values) => onChange({ ...node, values })}
        />
      </div>
      <span className="col-start-2 row-start-1 justify-self-end @2xl:col-start-4">
        <RemoveButton
          label={`Remove ${meta.label.toLowerCase()}`}
          onClick={() => onChange(undefined)}
        />
      </span>
    </div>
  );
};

const AddConditionMenu = (props: {
  label: string;
  onPick: (field: ConditionField) => void;
}) => (
  <Menu position="bottom-start" shadow="md" withinPortal width={280}>
    <Menu.Target>
      <Button
        variant="default"
        size="compact-sm"
        leftSection={<Plus size={13} />}
      >
        {props.label}
      </Button>
    </Menu.Target>
    <Menu.Dropdown className="max-h-96 overflow-y-auto">
      {FIELD_SECTIONS.map((section) => (
        <React.Fragment key={section.title}>
          <Menu.Label>{section.title}</Menu.Label>
          {section.fields.map((field) => (
            <Menu.Item key={field} onClick={() => props.onPick(field)}>
              <span className="flex flex-col">
                <span className="text-xs font-semibold text-slate-800">
                  {FILTER_META[field].label}
                </span>
                <span className="text-micro text-slate-500">
                  {FILTER_META[field].hint}
                </span>
              </span>
            </Menu.Item>
          ))}
        </React.Fragment>
      ))}
    </Menu.Dropdown>
  </Menu>
);

const newCondition = (field: ConditionField) =>
  conditionNode(
    field,
    field === "code"
      ? [newLeaf({ oneofKind: "code", code: { min: 500, max: 599 } })]
      : [],
  );

const GroupEdit = (props: {
  node: GroupNode;
  depth: number;
  word?: string;
  emptyLabel: string;
  addLabel: string;
  onChange: (node?: GroupNode) => void;
}) => {
  const { node, depth, onChange } = props;
  const root = depth === 0;
  const meta = OP_META[node.op];
  const add = (child: FilterNode) =>
    onChange({ ...node, children: [...node.children, child] });

  return (
    <section
      aria-label={root ? undefined : "Group of conditions"}
      className={twMerge(
        "flex min-w-0 flex-col gap-2",
        !root && "bg-slate-50/60 px-3 py-2.5",
      )}
    >
      {(!root || node.children.length > 1 || node.op !== "all") && (
        <header className="flex flex-wrap items-center gap-x-2 gap-y-1.5 text-xs text-slate-500">
          {props.word && <Word>{props.word}</Word>}
          <span className="font-semibold text-slate-700">Match</span>
          <SegmentedControl
            size="xs"
            aria-label="How the conditions combine"
            value={node.op}
            data={GROUP_OPS.map((op) => ({
              value: op,
              label: OP_META[op].label,
            }))}
            onChange={(op) => onChange({ ...node, op: op as GroupOp })}
          />
          <span>{meta.hint}</span>
          {!root && (
            <span className="ml-auto">
              <RemoveButton
                label="Remove group"
                onClick={() => onChange(undefined)}
              />
            </span>
          )}
        </header>
      )}

      {node.children.length === 0 ? (
        <p className="rounded-lg border border-dashed border-slate-300 bg-slate-50/60 px-3 py-2 text-xs text-slate-600">
          {root
            ? props.emptyLabel
            : "Add at least one condition to this group."}
        </p>
      ) : (
        <ul className="flex min-w-0 flex-col divide-y divide-slate-100 overflow-hidden rounded-lg border border-slate-200 bg-white">
          {node.children.map((child, index) => {
            const word = index > 0 ? meta.word : undefined;
            const update = (next?: FilterNode) =>
              onChange(replaceNode(node, child.key, next));
            return (
              <li key={child.key} className="min-w-0">
                {child.kind === "group" ? (
                  <GroupEdit
                    node={child}
                    depth={depth + 1}
                    word={word}
                    emptyLabel={props.emptyLabel}
                    addLabel="Add condition"
                    onChange={update}
                  />
                ) : (
                  <ConditionRow node={child} word={word} onChange={update} />
                )}
              </li>
            );
          })}
        </ul>
      )}

      <div className="flex flex-wrap items-center gap-1.5">
        <AddConditionMenu
          label={props.addLabel}
          onPick={(field) => add(newCondition(field))}
        />
        {depth < MAX_GROUP_DEPTH && (
          <Button
            variant="subtle"
            color="gray"
            size="compact-sm"
            leftSection={<Layers size={13} />}
            onClick={() => add(groupNode("any"))}
          >
            Add group
          </Button>
        )}
      </div>
    </section>
  );
};

export const FilterEdit = (props: {
  value?: EventFilter;
  emptyLabel: string;
  addLabel?: string;
  onChange: (value?: EventFilter) => void;
}) => {
  const [node, setNode] = React.useState(() => parseFilter(props.value));
  const sent = React.useRef(props.value);

  React.useEffect(() => {
    const value = props.value;
    if (value === sent.current) return;
    if (value && sent.current && RiskP.EventFilter.equals(value, sent.current))
      return;
    sent.current = value;
    setNode(parseFilter(value));
  }, [props.value]);

  return (
    <GroupEdit
      node={node}
      depth={0}
      emptyLabel={props.emptyLabel}
      addLabel={props.addLabel ?? "Add condition"}
      onChange={(next) => {
        const root = next ?? groupNode("all");
        setNode(root);
        sent.current = compileFilter(root);
        props.onChange(sent.current && RiskP.EventFilter.clone(sent.current));
      }}
    />
  );
};
