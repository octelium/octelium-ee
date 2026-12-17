export type MatchOp = "exact" | "prefix" | "suffix" | "contains";
export type GroupOp = "all" | "any" | "none" | "notAll";

type FilterMessage = { type: { oneofKind: string | undefined } };

type GroupType<F> =
  | { oneofKind: "all"; all: { of: F[] } }
  | { oneofKind: "any"; any: { of: F[] } }
  | { oneofKind: "not"; not: F };

export type ConditionNode<F, Field extends string> = {
  key: string;
  kind: "condition";
  field: Field;
  op: MatchOp;
  negate: boolean;
  values: F[];
};

export type GroupNode<F, Field extends string> = {
  key: string;
  kind: "group";
  op: GroupOp;
  children: FilterNode<F, Field>[];
};

export type FilterNode<F, Field extends string> =
  | ConditionNode<F, Field>
  | GroupNode<F, Field>;

export const MAX_FILTER_DEPTH = 8;
export const MAX_FILTER_NODES = 256;

let keyCounter = 0;

const newKey = () => `filter-${++keyCounter}`;

export const groupNode = <F, Field extends string>(
  op: GroupOp,
  children: FilterNode<F, Field>[] = [],
): GroupNode<F, Field> => ({
  key: newKey(),
  kind: "group",
  op,
  children,
});

export const replaceNode = <F, Field extends string>(
  root: GroupNode<F, Field>,
  key: string,
  next?: FilterNode<F, Field>,
): GroupNode<F, Field> => ({
  ...root,
  children: root.children.flatMap((child): FilterNode<F, Field>[] => {
    if (child.key === key) return next ? [next] : [];
    return [child.kind === "group" ? replaceNode(child, key, next) : child];
  }),
});

export const isLeaf = (filter: FilterMessage) =>
  !!filter.type.oneofKind &&
  !["all", "any", "not"].includes(filter.type.oneofKind);

const getChildren = <F extends FilterMessage>(filter: F): F[] => {
  const type = filter.type as unknown as GroupType<F>;
  switch (type.oneofKind) {
    case "all":
      return type.all.of;
    case "any":
      return type.any.of;
    case "not":
      return [type.not];
    default:
      return [];
  }
};

export const countNodes = <F extends FilterMessage>(filter?: F): number =>
  filter
    ? getChildren(filter).reduce((total, child) => total + countNodes(child), 1)
    : 0;

export const getDepth = <F extends FilterMessage>(filter: F): number =>
  1 + Math.max(0, ...getChildren(filter).map(getDepth));

export const getLeaves = <F extends FilterMessage>(filter: F): F[] =>
  isLeaf(filter) ? [filter] : getChildren(filter).flatMap(getLeaves);

export const hasEmptyGroup = <F extends FilterMessage>(filter: F): boolean =>
  !isLeaf(filter) &&
  (getChildren(filter).length === 0 || getChildren(filter).some(hasEmptyGroup));

const NEGATED: Record<GroupOp, GroupOp> = {
  all: "notAll",
  notAll: "all",
  any: "none",
  none: "any",
};

export const createFilterTree = <
  F extends FilterMessage,
  Field extends string,
>(arg: {
  create: (type: F["type"]) => F;
  clone: (filter: F) => F;
  getOp?: (filter: F) => MatchOp;
  singleFields: Field[];
}) => {
  const getOp = arg.getOp ?? (() => "exact" as const);
  const newGroup = (type: GroupType<F>) =>
    arg.create(type as unknown as F["type"]);

  const condition = (
    field: Field,
    values: F[] = [],
  ): ConditionNode<F, Field> => ({
    key: newKey(),
    kind: "condition",
    field,
    op: values[0] ? getOp(values[0]) : "exact",
    negate: false,
    values,
  });

  const mergeLeaves = (filters: F[]): ConditionNode<F, Field> | undefined => {
    const [first] = filters;
    if (!first || !isLeaf(first)) return undefined;
    const field = first.type.oneofKind as Field;
    if (arg.singleFields.includes(field)) return undefined;
    const op = getOp(first);
    return filters.every(
      (item) => item.type.oneofKind === field && getOp(item) === op,
    )
      ? condition(field, filters.map(arg.clone))
      : undefined;
  };

  const parseNode = (filter: F): FilterNode<F, Field> => {
    if (isLeaf(filter)) {
      return condition(filter.type.oneofKind as Field, [arg.clone(filter)]);
    }
    const type = filter.type as unknown as GroupType<F>;
    switch (type.oneofKind) {
      case "any":
        return (
          mergeLeaves(type.any.of) ??
          groupNode("any", type.any.of.map(parseNode))
        );
      case "not": {
        const inner = parseNode(type.not);
        return inner.kind === "condition"
          ? { ...inner, negate: !inner.negate }
          : { ...inner, op: NEGATED[inner.op] };
      }
      default:
        return groupNode("all", getChildren(filter).map(parseNode));
    }
  };

  const compileNode = (node: FilterNode<F, Field>): F => {
    if (node.kind === "condition") {
      const of = node.values.map(arg.clone);
      const ret =
        of.length === 1 ? of[0] : newGroup({ oneofKind: "any", any: { of } });
      return node.negate ? newGroup({ oneofKind: "not", not: ret }) : ret;
    }
    const of = node.children.map(compileNode);
    const ret =
      node.op === "any" || node.op === "none"
        ? newGroup({ oneofKind: "any", any: { of } })
        : newGroup({ oneofKind: "all", all: { of } });
    return node.op === "none" || node.op === "notAll"
      ? newGroup({ oneofKind: "not", not: ret })
      : ret;
  };

  return {
    condition,
    parse: (filter?: F): GroupNode<F, Field> => {
      if (!filter) return groupNode("all");
      const node = parseNode(filter);
      return node.kind === "group" ? node : groupNode("all", [node]);
    },
    compile: (root: GroupNode<F, Field>): F | undefined => {
      if (root.children.length === 0) return undefined;
      if (
        root.children.length === 1 &&
        (root.op === "all" || root.op === "any")
      ) {
        return compileNode(root.children[0]);
      }
      return compileNode(root);
    },
  };
};
