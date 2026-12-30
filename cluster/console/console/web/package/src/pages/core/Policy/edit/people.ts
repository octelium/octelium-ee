import {
  blockNode,
  groupNode,
  type ConditionNode,
} from "@/components/Condition/model";

const USER_TYPE = "identity.userType";

const isPeople = (node: ConditionNode) =>
  node.kind === "block" &&
  node.block === USER_TYPE &&
  !node.negate &&
  Array.isArray(node.values.values) &&
  node.values.values.length === 1 &&
  node.values.values[0] === "HUMAN";

export const hasUserType = (node?: ConditionNode): boolean =>
  !!node &&
  ((node.kind === "block" && node.block === USER_TYPE) ||
    (node.kind === "group" && node.children.some(hasUserType)));

const peopleNode = () => blockNode(USER_TYPE, { values: ["HUMAN"] });

export const onlyPeople = (node?: ConditionNode) =>
  !!node &&
  (isPeople(node) ||
    (node.kind === "group" &&
      node.op === "all" &&
      node.children.some(isPeople)));

export const withPeople = (node?: ConditionNode): ConditionNode => {
  if (!node || node.kind === "every") return peopleNode();
  if (onlyPeople(node)) return node;
  return node.kind === "group" && node.op === "all"
    ? { ...node, children: [peopleNode(), ...node.children] }
    : groupNode("all", [peopleNode(), node]);
};

export const withoutPeople = (
  node?: ConditionNode,
): ConditionNode | undefined => {
  if (!node || isPeople(node)) return undefined;
  if (node.kind !== "group" || !onlyPeople(node)) return node;
  const children = node.children.filter((child) => !isPeople(child));
  return children.length > 1 ? { ...node, children } : children[0];
};
