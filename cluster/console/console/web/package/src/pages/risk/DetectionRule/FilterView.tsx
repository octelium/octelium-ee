import { Chip, Chips } from "../common";
import { FilterTreeView } from "../FilterTreeView";
import {
  conditionVerb,
  EventFilter,
  FILTER_META,
  isMatchField,
  isRefField,
  parseFilter,
  valueText,
  type ConditionNode,
} from "./filter";

const ConditionView = (props: { node: ConditionNode }) => {
  const { node } = props;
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

export const FilterView = (props: { filter?: EventFilter; empty: string }) => (
  <FilterTreeView
    root={props.filter && parseFilter(props.filter)}
    empty={props.empty}
    renderCondition={(node) => <ConditionView node={node} />}
  />
);
