import { MutedValue } from "@/components/ResourceLayout/overview";
import { Chip, Chips } from "../common";
import {
  conditionVerb,
  EventFilter,
  FILTER_META,
  isMatchField,
  isRefField,
  parseFilter,
  valueText,
  type FilterNode,
  type GroupOp,
} from "./filter";

const GROUP_TEXT: Record<GroupOp, string> = {
  all: "All of",
  any: "Any of",
  none: "None of",
  notAll: "Not all of",
};

const NodeView = (props: { node: FilterNode }) => {
  const { node } = props;
  if (node.kind === "group") {
    return (
      <span className="flex min-w-0 flex-col gap-1">
        <span className="text-micro font-semibold text-slate-500">
          {GROUP_TEXT[node.op]}
        </span>
        <span className="flex min-w-0 flex-col gap-1 border-l-2 border-slate-200 pl-2.5">
          {node.children.map((child) => (
            <NodeView key={child.key} node={child} />
          ))}
        </span>
      </span>
    );
  }
  const mono =
    isMatchField(node.field) ||
    isRefField(node.field) ||
    node.field === "sourceNetwork";
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-1.5">
      <span className="text-xs text-slate-500">
        {FILTER_META[node.field].label} {conditionVerb(node)}
      </span>
      <Chips>
        {node.values.map((value, index) => (
          <Chip key={index} mono={mono}>
            {valueText(value)}
          </Chip>
        ))}
      </Chips>
    </span>
  );
};

export const FilterView = (props: { filter?: EventFilter; empty: string }) => {
  if (!props.filter) return <MutedValue>{props.empty}</MutedValue>;
  const root = parseFilter(props.filter);
  return root.op === "all" ? (
    <span className="flex min-w-0 flex-col gap-1">
      {root.children.map((child) => (
        <NodeView key={child.key} node={child} />
      ))}
    </span>
  ) : (
    <NodeView node={root} />
  );
};
