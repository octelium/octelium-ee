import { MutedValue } from "@/components/ResourceLayout/overview";
import * as React from "react";
import type {
  ConditionNode,
  FilterNode,
  GroupNode,
  GroupOp,
} from "./filterTree";

const GROUP_TEXT: Record<GroupOp, string> = {
  all: "All of",
  any: "Any of",
  none: "None of",
  notAll: "Not all of",
};

const NodeView = <F, Field extends string>(props: {
  node: FilterNode<F, Field>;
  renderCondition: (node: ConditionNode<F, Field>) => React.ReactNode;
}): React.ReactNode => {
  const { node, renderCondition } = props;
  if (node.kind === "condition") return renderCondition(node);
  return (
    <span className="flex min-w-0 flex-col gap-1">
      <span className="text-micro font-semibold text-slate-500">
        {GROUP_TEXT[node.op]}
      </span>
      <span className="flex min-w-0 flex-col gap-1 border-l-2 border-slate-200 pl-2.5">
        {node.children.map((child) => (
          <NodeView
            key={child.key}
            node={child}
            renderCondition={renderCondition}
          />
        ))}
      </span>
    </span>
  );
};

export const FilterTreeView = <F, Field extends string>(props: {
  root?: GroupNode<F, Field>;
  empty: string;
  renderCondition: (node: ConditionNode<F, Field>) => React.ReactNode;
}) => {
  const { root, renderCondition } = props;
  if (!root) return <MutedValue>{props.empty}</MutedValue>;
  return root.op === "all" ? (
    <span className="flex min-w-0 flex-col gap-1">
      {root.children.map((child) => (
        <NodeView
          key={child.key}
          node={child}
          renderCondition={renderCondition}
        />
      ))}
    </span>
  ) : (
    <NodeView node={root} renderCondition={renderCondition} />
  );
};
