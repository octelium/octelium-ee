import { Chip, Chips, refValue, withKind } from "../common";
import { FilterTreeView } from "../FilterTreeView";
import {
  FILTER_META,
  getFilterRef,
  isRefField,
  parseFilter,
  REF_KINDS,
  valueText,
  type ConditionNode,
  type PolicyCondition,
} from "./filter";

const getVerb = (node: ConditionNode) =>
  (FILTER_META[node.field].verbs ?? ["is", "is not"])[node.negate ? 1 : 0];

const ConditionValue = (props: {
  node: ConditionNode;
  value: PolicyCondition;
}) => {
  const { field } = props.node;
  if (field === "match") {
    return (
      <code className="text-xs leading-5 text-slate-700 [overflow-wrap:anywhere]">
        {valueText(props.value)}
      </code>
    );
  }
  if (isRefField(field)) {
    const { api, kind } = REF_KINDS[field];
    return refValue(withKind(getFilterRef(props.value), `${api}/v1`, kind));
  }
  return <Chip>{valueText(props.value)}</Chip>;
};

export const FilterView = (props: {
  filter?: PolicyCondition;
  empty: string;
}) => (
  <FilterTreeView
    root={props.filter && parseFilter(props.filter)}
    empty={props.empty}
    renderCondition={(node) => (
      <span className="flex min-w-0 flex-wrap items-center gap-1.5">
        <span className="text-xs text-slate-500">
          {FILTER_META[node.field].label} {getVerb(node)}
        </span>
        <Chips>
          {node.values.map((value, index) => (
            <ConditionValue key={index} node={node} value={value} />
          ))}
        </Chips>
      </span>
    )}
  />
);
