import { twMerge } from "@/lib/utils";
import {
  ActionIcon,
  Button,
  Menu,
  SegmentedControl,
  Tooltip,
} from "@mantine/core";
import { Layers, Plus, Trash2 } from "lucide-react";
import * as React from "react";
import {
  groupNode,
  replaceNode,
  type ConditionNode,
  type FilterNode,
  type GroupNode,
  type GroupOp,
} from "./filterTree";

const MAX_GROUP_DEPTH = 2;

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

export type FieldMeta = {
  label: string;
  hint: string;
  verbs?: [string, string];
};

export type FilterFields<F, Field extends string> = {
  meta: Record<Field, FieldMeta>;
  sections: { title: string; fields: Field[] }[];
  newCondition: (field: Field) => ConditionNode<F, Field>;
  renderInput: (
    node: ConditionNode<F, Field>,
    onChange: (values: F[]) => void,
  ) => React.ReactNode;
  renderOp?: (
    node: ConditionNode<F, Field>,
    onChange: (node: ConditionNode<F, Field>) => void,
  ) => React.ReactNode;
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

const ConditionRow = <F, Field extends string>(props: {
  node: ConditionNode<F, Field>;
  fields: FilterFields<F, Field>;
  word?: string;
  onChange: (node?: FilterNode<F, Field>) => void;
}) => {
  const { node, fields, onChange } = props;
  const meta = fields.meta[node.field];
  const [is, isNot] = meta.verbs ?? ["is", "is not"];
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
            { value: "is", label: is },
            { value: "not", label: isNot },
          ]}
          onChange={(value) => onChange({ ...node, negate: value === "not" })}
        />
        {fields.renderOp?.(node, onChange)}
      </span>
      <div className="col-span-2 min-w-0 @2xl:col-span-1">
        {fields.renderInput(node, (values) => onChange({ ...node, values }))}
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

const AddConditionMenu = <F, Field extends string>(props: {
  label: string;
  fields: FilterFields<F, Field>;
  onPick: (field: Field) => void;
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
      {props.fields.sections.map((section) => (
        <React.Fragment key={section.title}>
          <Menu.Label>{section.title}</Menu.Label>
          {section.fields.map((field) => (
            <Menu.Item key={field} onClick={() => props.onPick(field)}>
              <span className="flex flex-col">
                <span className="text-xs font-semibold text-slate-800">
                  {props.fields.meta[field].label}
                </span>
                <span className="text-micro text-slate-500">
                  {props.fields.meta[field].hint}
                </span>
              </span>
            </Menu.Item>
          ))}
        </React.Fragment>
      ))}
    </Menu.Dropdown>
  </Menu>
);

const GroupEdit = <F, Field extends string>(props: {
  node: GroupNode<F, Field>;
  fields: FilterFields<F, Field>;
  depth: number;
  word?: string;
  emptyLabel: string;
  addLabel: string;
  onChange: (node?: GroupNode<F, Field>) => void;
}) => {
  const { node, fields, depth, onChange } = props;
  const root = depth === 0;
  const meta = OP_META[node.op];
  const add = (child: FilterNode<F, Field>) =>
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
            const update = (next?: FilterNode<F, Field>) =>
              onChange(replaceNode(node, child.key, next));
            return (
              <li key={child.key} className="min-w-0">
                {child.kind === "group" ? (
                  <GroupEdit
                    node={child}
                    fields={fields}
                    depth={depth + 1}
                    word={word}
                    emptyLabel={props.emptyLabel}
                    addLabel="Add condition"
                    onChange={update}
                  />
                ) : (
                  <ConditionRow
                    node={child}
                    fields={fields}
                    word={word}
                    onChange={update}
                  />
                )}
              </li>
            );
          })}
        </ul>
      )}

      <div className="flex flex-wrap items-center gap-1.5">
        <AddConditionMenu
          label={props.addLabel}
          fields={fields}
          onPick={(field) => add(fields.newCondition(field))}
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

export const FilterTreeEdit = <F, Field extends string>(props: {
  value?: F;
  type: { clone: (value: F) => F; equals: (a: F, b: F) => boolean };
  tree: {
    parse: (value?: F) => GroupNode<F, Field>;
    compile: (root: GroupNode<F, Field>) => F | undefined;
  };
  fields: FilterFields<F, Field>;
  emptyLabel: string;
  addLabel?: string;
  onChange: (value?: F) => void;
}) => {
  const { type, tree } = props;
  const [node, setNode] = React.useState(() => tree.parse(props.value));
  const sent = React.useRef(props.value);

  React.useEffect(() => {
    const value = props.value;
    if (value === sent.current) return;
    if (value && sent.current && type.equals(value, sent.current)) return;
    sent.current = value;
    setNode(tree.parse(value));
  }, [props.value]);

  return (
    <GroupEdit
      node={node}
      fields={props.fields}
      depth={0}
      emptyLabel={props.emptyLabel}
      addLabel={props.addLabel ?? "Add condition"}
      onChange={(next) => {
        const root = next ?? groupNode<F, Field>("all");
        setNode(root);
        sent.current = tree.compile(root);
        props.onChange(sent.current && type.clone(sent.current));
      }}
    />
  );
};
