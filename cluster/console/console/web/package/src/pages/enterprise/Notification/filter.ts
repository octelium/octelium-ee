import * as CoreP from "@/apis/corev1/corev1";
import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { ObjectReference } from "@/apis/metav1/metav1";
import { looksComplete } from "@/components/Condition/cel";

type Filter = EnterpriseP.Notification_Spec_Filter;
type Resource = EnterpriseP.Notification_Spec_Filter_Resource;
type Actor = EnterpriseP.Notification_Spec_Filter_Actor;

export const Operation =
  EnterpriseP.Notification_Spec_Filter_Resource_Operation;

export const MAX_FILTER_DEPTH = 8;
export const MAX_FILTER_NODES = 64;
export const MAX_FILTER_CONDITIONS = 8;
export const MAX_EVENT_TYPES = 32;
export const MAX_CHANGED_PATHS = 32;
export const MAX_LABELS = 32;
export const MAX_CEL_BYTES = 4096;

export const RESOURCE_ACTIONS = ["created", "updated", "deleted"];

export const HIGH_VOLUME_KINDS = [
  "core/v1/Session",
  "core/v1/Device",
  "enterprise/v1/DirectoryProviderUser",
  "enterprise/v1/DirectoryProviderGroup",
  "cordium/v1/Workspace",
];

export type GroupOp = "all" | "any" | "none";

export type LeafKind =
  "eventType" | "resource" | "actor" | "changed" | "condition";

type NodeBase = { key: string; negate?: boolean };

export type EventTypeNode = NodeBase & { kind: "eventType"; types: string[] };
export type ResourceNode = NodeBase & { kind: "resource"; value: Resource };
export type ActorNode = NodeBase & { kind: "actor"; value: Actor };
export type ChangedNode = NodeBase & { kind: "changed"; paths: string[] };
export type ConditionNode = NodeBase & {
  kind: "condition";
  condition: CoreP.Condition;
};
export type EveryNode = NodeBase & { kind: "every" };
export type GroupNode = NodeBase & {
  kind: "group";
  op: GroupOp;
  children: FilterNode[];
};

export type LeafNode =
  EventTypeNode | ResourceNode | ActorNode | ChangedNode | ConditionNode;

export type FilterNode = LeafNode | EveryNode | GroupNode;

export type ResourceKind = { apiVersion: string; kind: string };

let keyCounter = 0;

export const newKey = () =>
  globalThis.crypto?.randomUUID?.() ?? `filter-${Date.now()}-${++keyCounter}`;

export const groupNode = (op: GroupOp, children: FilterNode[]): GroupNode => ({
  kind: "group",
  key: newKey(),
  op,
  children,
});

export const everyNode = (): EveryNode => ({ kind: "every", key: newKey() });

export const leafNode = (kind: LeafKind): LeafNode => {
  const key = newKey();
  switch (kind) {
    case "eventType":
      return { kind, key, types: [] };
    case "resource":
      return {
        kind,
        key,
        value: EnterpriseP.Notification_Spec_Filter_Resource.create(),
      };
    case "actor":
      return {
        kind,
        key,
        value: EnterpriseP.Notification_Spec_Filter_Actor.create({
          type: { oneofKind: "userRef", userRef: ObjectReference.create() },
        }),
      };
    case "changed":
      return { kind, key, paths: [] };
    case "condition":
      return {
        kind,
        key,
        condition: CoreP.Condition.create({
          type: { oneofKind: "match", match: "" },
        }),
      };
  }
};

export const resourceNode = (
  apiVersion: string,
  kind: string,
  patch: Partial<Resource> = {},
): ResourceNode => ({
  kind: "resource",
  key: newKey(),
  value: EnterpriseP.Notification_Spec_Filter_Resource.create({
    apiVersion,
    kind,
    ...patch,
  }),
});

export const eventTypeNode = (types: string[]): EventTypeNode => ({
  kind: "eventType",
  key: newKey(),
  types,
});

export const changedNode = (paths: string[]): ChangedNode => ({
  kind: "changed",
  key: newKey(),
  paths,
});

export const matchNode = (match: string): ConditionNode => ({
  kind: "condition",
  key: newKey(),
  condition: CoreP.Condition.create({ type: { oneofKind: "match", match } }),
});

export const parseFilter = (filter?: Filter): FilterNode | undefined => {
  if (!filter) return undefined;
  const type = filter.type;
  switch (type.oneofKind) {
    case "matchAny":
      return everyNode();
    case "all":
      return groupNode("all", parseChildren(type.all.of));
    case "any":
      return groupNode("any", parseChildren(type.any.of));
    case "not": {
      const inner = parseFilter(type.not);
      if (!inner) return undefined;
      if (inner.kind === "group" && inner.op === "any" && !inner.negate) {
        return { ...inner, op: "none" };
      }
      return { ...inner, negate: !inner.negate || undefined };
    }
    case "eventType":
      return eventTypeNode([...type.eventType.types]);
    case "resource":
      return {
        kind: "resource",
        key: newKey(),
        value: EnterpriseP.Notification_Spec_Filter_Resource.clone(
          type.resource,
        ),
      };
    case "actor":
      return {
        kind: "actor",
        key: newKey(),
        value: EnterpriseP.Notification_Spec_Filter_Actor.clone(type.actor),
      };
    case "changed":
      return { kind: "changed", key: newKey(), paths: [...type.changed.paths] };
    case "condition":
      return {
        kind: "condition",
        key: newKey(),
        condition: CoreP.Condition.clone(type.condition),
      };
    default:
      return undefined;
  }
};

const parseChildren = (items: Filter[]) =>
  items
    .map((item) => parseFilter(item))
    .filter((item): item is FilterNode => !!item);

const create = (type: Filter["type"]) =>
  EnterpriseP.Notification_Spec_Filter.create({ type });

const compileBase = (node: FilterNode): Filter => {
  switch (node.kind) {
    case "every":
      return create({ oneofKind: "matchAny", matchAny: true });
    case "group": {
      const of = node.children.map(compileFilter);
      if (node.op === "all") return create({ oneofKind: "all", all: { of } });
      const any = create({ oneofKind: "any", any: { of } });
      return node.op === "any" ? any : create({ oneofKind: "not", not: any });
    }
    case "eventType":
      return create({
        oneofKind: "eventType",
        eventType: { types: [...node.types] },
      });
    case "resource":
      return create({
        oneofKind: "resource",
        resource: EnterpriseP.Notification_Spec_Filter_Resource.clone(
          node.value,
        ),
      });
    case "actor":
      return create({
        oneofKind: "actor",
        actor: EnterpriseP.Notification_Spec_Filter_Actor.clone(node.value),
      });
    case "changed":
      return create({
        oneofKind: "changed",
        changed: { paths: [...node.paths] },
      });
    case "condition":
      return create({
        oneofKind: "condition",
        condition: CoreP.Condition.clone(node.condition),
      });
  }
};

export const compileFilter = (node: FilterNode): Filter => {
  const base = compileBase(node);
  return node.negate ? create({ oneofKind: "not", not: base }) : base;
};

export const getResourceKinds = (
  types: EnterpriseP.NotificationEventType[],
): ResourceKind[] => {
  const ret = new Map<string, ResourceKind>();
  for (const item of types) {
    if (!RESOURCE_ACTIONS.includes(item.action)) continue;
    ret.set(`${item.apiVersion}/${item.kind}`, {
      apiVersion: item.apiVersion,
      kind: item.kind,
    });
  }
  return [...ret.values()];
};

export const getEventType = (
  apiVersion: string,
  kind: string,
  action: string,
) => `com.octelium.${apiVersion.replace("/", ".")}.${kind}.${action}`;

export const matchEventType = (pattern: string, type: string) => {
  if (pattern === type) return true;
  const patternSegments = pattern.split(".");
  const typeSegments = type.split(".");
  return (
    patternSegments.length === typeSegments.length &&
    patternSegments.every(
      (segment, index) => segment === "*" || segment === typeSegments[index],
    )
  );
};

const EVENT_TYPE_SEGMENT = /^[A-Za-z0-9_]+$/;

export const eventTypeError = (pattern: string, kinds: ResourceKind[]) => {
  const segments = pattern.split(".");
  if (
    segments.length !== 6 ||
    segments[0] !== "com" ||
    segments[1] !== "octelium" ||
    segments
      .slice(2)
      .some((segment) => segment !== "*" && !EVENT_TYPE_SEGMENT.test(segment))
  ) {
    return `Invalid event type: ${pattern}`;
  }
  if (kinds.length === 0) return undefined;
  const matches = kinds.some((item) =>
    RESOURCE_ACTIONS.some((action) =>
      matchEventType(pattern, getEventType(item.apiVersion, item.kind, action)),
    ),
  );
  return matches
    ? undefined
    : `${pattern} does not match any resource event type`;
};

const NAME_MAIN = /^[a-z][a-z0-9-]{0,38}[a-z0-9]$/;
const LABEL_VALUE = /^[a-z0-9][a-z0-9-]{0,31}$/;
const CHANGED_PATH = /^[a-z][a-zA-Z0-9]*(\.[a-z][a-zA-Z0-9]*)*$/;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export const isService = (value: ResourceKind) =>
  value.apiVersion === "core/v1" && value.kind === "Service";

export const nameError = (name: string, value: ResourceKind) => {
  if (!name) return undefined;
  if (name.length > 256 || /[^\x21-\x7e]/.test(name)) {
    return "Remove the spaces and the non-ASCII characters";
  }
  if (!isService(value)) return undefined;
  const parts = name.split(".");
  if (
    parts.length > 2 ||
    name.includes("--") ||
    parts.some((part) => !NAME_MAIN.test(part))
  ) {
    return "Enter a Service name, optionally followed by its Namespace (e.g. my-api.default)";
  }
  return undefined;
};

export const labelKeyError = (key: string) =>
  NAME_MAIN.test(key) ? undefined : "Use lowercase letters, digits and dashes";

export const labelValueError = (value: string) =>
  LABEL_VALUE.test(value)
    ? undefined
    : "Use lowercase letters, digits and dashes";

export const changedPathError = (path: string) =>
  path.length <= 256 && CHANGED_PATH.test(path)
    ? undefined
    : `Invalid field path: ${path}`;

const conditionCEL = (condition: CoreP.Condition): string[] => {
  const type = condition.type;
  switch (type.oneofKind) {
    case "match":
      return [type.match];
    case "not":
      return [type.not];
    case "all":
      return type.all.of.flatMap(conditionCEL);
    case "any":
      return type.any.of.flatMap(conditionCEL);
    case "none":
      return type.none.of.flatMap(conditionCEL);
    default:
      return [];
  }
};

const hasOPA = (condition: CoreP.Condition): boolean => {
  const type = condition.type;
  switch (type.oneofKind) {
    case "opa":
      return true;
    case "all":
      return type.all.of.some(hasOPA);
    case "any":
      return type.any.of.some(hasOPA);
    case "none":
      return type.none.of.some(hasOPA);
    default:
      return false;
  }
};

export const actorRef = (value: Actor) => {
  const type = value.type;
  switch (type.oneofKind) {
    case "userRef":
      return type.userRef;
    case "groupRef":
      return type.groupRef;
    case "sessionRef":
      return type.sessionRef;
    default:
      return undefined;
  }
};

export const nodeIssues = (
  node: FilterNode,
  kinds: ResourceKind[] = [],
): string[] => {
  switch (node.kind) {
    case "every":
      return [];
    case "group":
      return [
        ...(node.children.length === 0
          ? ["Add a filter to the empty group"]
          : []),
        ...node.children.flatMap((child) => nodeIssues(child, kinds)),
      ];
    case "eventType":
      if (node.types.length === 0) return ["Pick at least one event type"];
      return [
        ...(node.types.length > MAX_EVENT_TYPES
          ? [`Use ${MAX_EVENT_TYPES} event types at most`]
          : []),
        ...node.types
          .map((type) => eventTypeError(type, kinds))
          .filter((issue): issue is string => !!issue),
      ];
    case "resource": {
      const value = node.value;
      if (!value.apiVersion || !value.kind) return ["Pick the resource kind"];
      const issues: string[] = [];
      if (
        kinds.length > 0 &&
        !kinds.some(
          (item) =>
            item.apiVersion === value.apiVersion && item.kind === value.kind,
        )
      ) {
        issues.push(`Unknown resource kind: ${value.apiVersion} ${value.kind}`);
      }
      const name = nameError(value.name, value);
      if (name) issues.push(name);
      if (value.uid && !UUID.test(value.uid))
        issues.push("Invalid resource UID");
      if (value.namespace) {
        if (!isService(value)) {
          issues.push("A Namespace can only be set for Services");
        } else if (!NAME_MAIN.test(value.namespace)) {
          issues.push("Invalid Namespace name");
        } else if (
          value.name.includes(".") &&
          value.name.split(".")[1] !== value.namespace
        ) {
          issues.push(
            `The Service ${value.name} is not in the Namespace ${value.namespace}`,
          );
        }
      }
      const labels = Object.entries(value.labels);
      if (labels.length > MAX_LABELS) {
        issues.push(`Use ${MAX_LABELS} labels at most`);
      }
      for (const [key, item] of labels) {
        if (labelKeyError(key)) issues.push(`Invalid label key: ${key}`);
        else if (labelValueError(item)) {
          issues.push(`Invalid value of the label ${key}`);
        }
      }
      return issues;
    }
    case "actor": {
      if (node.value.type.oneofKind === "cluster") return [];
      const ref = actorRef(node.value);
      return ref?.name || ref?.uid
        ? []
        : [
            node.value.type.oneofKind === "groupRef"
              ? "Pick the Group"
              : node.value.type.oneofKind === "sessionRef"
                ? "Pick the Session"
                : "Pick the User",
          ];
    }
    case "changed":
      if (node.paths.length === 0) return ["Add at least one field path"];
      return [
        ...(node.paths.length > MAX_CHANGED_PATHS
          ? [`Use ${MAX_CHANGED_PATHS} field paths at most`]
          : []),
        ...node.paths
          .map(changedPathError)
          .filter((issue): issue is string => !!issue),
      ];
    case "condition": {
      if (hasOPA(node.condition)) {
        return ["OPA policies are not supported in Notification filters"];
      }
      const expressions = conditionCEL(node.condition);
      if (
        expressions.length === 0 ||
        expressions.some((expr) => !expr.trim())
      ) {
        return ["Write the CEL expression"];
      }
      if (
        expressions.some(
          (expr) => new TextEncoder().encode(expr).length > MAX_CEL_BYTES,
        )
      ) {
        return ["The CEL expression is longer than 4 KiB"];
      }
      return expressions.every(looksComplete)
        ? []
        : ["Finish the CEL expression"];
    }
  }
};

const countNodes = (node: FilterNode): number =>
  (node.negate ? 2 : 1) +
  (node.kind === "group"
    ? (node.op === "none" ? 1 : 0) +
      node.children.reduce((total, child) => total + countNodes(child), 0)
    : 0);

const depthOf = (node: FilterNode): number =>
  (node.negate ? 2 : 1) +
  (node.kind === "group"
    ? (node.op === "none" ? 1 : 0) + Math.max(0, ...node.children.map(depthOf))
    : 0);

const countConditions = (node: FilterNode): number =>
  node.kind === "condition"
    ? 1
    : node.kind === "group"
      ? node.children.reduce(
          (total, child) => total + countConditions(child),
          0,
        )
      : 0;

export const filterIssues = (
  node: FilterNode | undefined,
  kinds: ResourceKind[] = [],
): string[] => {
  if (!node) return ["Add a filter"];
  const issues = nodeIssues(node, kinds);
  if (depthOf(node) > MAX_FILTER_DEPTH) {
    issues.push(`Nest the filters ${MAX_FILTER_DEPTH} levels deep at most`);
  }
  if (countNodes(node) > MAX_FILTER_NODES) {
    issues.push(`Use ${MAX_FILTER_NODES} filters at most`);
  }
  if (countConditions(node) > MAX_FILTER_CONDITIONS) {
    issues.push(`Use ${MAX_FILTER_CONDITIONS} CEL conditions at most`);
  }
  return Array.from(new Set(issues));
};

const kindKey = (value: ResourceKind) => `${value.apiVersion}/${value.kind}`;

export const filterKinds = (
  node: FilterNode,
  kinds: ResourceKind[],
): Set<string> | undefined => {
  if (node.negate) return undefined;
  switch (node.kind) {
    case "resource":
      return new Set(
        node.value.apiVersion && node.value.kind ? [kindKey(node.value)] : [],
      );
    case "eventType":
      return new Set(
        kinds
          .filter((item) =>
            node.types.some((pattern) =>
              RESOURCE_ACTIONS.some((action) =>
                matchEventType(
                  pattern,
                  getEventType(item.apiVersion, item.kind, action),
                ),
              ),
            ),
          )
          .map(kindKey),
      );
    case "group": {
      if (node.op === "none") return undefined;
      if (node.op === "any") {
        const ret = new Set<string>();
        for (const child of node.children) {
          const childKinds = filterKinds(child, kinds);
          if (!childKinds) return undefined;
          childKinds.forEach((item) => ret.add(item));
        }
        return ret;
      }
      let ret: Set<string> | undefined;
      for (const child of node.children) {
        const childKinds = filterKinds(child, kinds);
        if (!childKinds) continue;
        ret = ret
          ? new Set([...ret].filter((item) => childKinds.has(item)))
          : childKinds;
      }
      return ret;
    }
    default:
      return undefined;
  }
};

const OPERATION_LABEL: Record<number, string> = {
  [Operation.CREATE]: "Creations",
  [Operation.UPDATE]: "Updates",
  [Operation.DELETE]: "Deletions",
};

export const describeEventType = (type: string) => {
  const segments = type.split(".");
  if (segments.length !== 6) return type;
  const [, , api, version, kind, action] = segments;
  const scope =
    api === "*" ? "" : version === "*" ? `${api}` : `${api}/${version}`;
  const subject =
    kind === "*"
      ? scope
        ? `Any ${scope} resource`
        : "Any resource"
      : scope
        ? `${kind} (${scope})`
        : kind;
  return `${subject} ${action === "*" ? "changed" : action}`;
};

const joinWords = (items: string[]) =>
  items.length <= 1
    ? (items[0] ?? "")
    : `${items.slice(0, -1).join(", ")} and ${items.at(-1)}`;

export const describeResource = (value: Resource) => {
  if (!value.kind) return "Resource changes";
  const ops = value.operations.length
    ? joinWords(
        value.operations.map((op, index) =>
          index === 0
            ? (OPERATION_LABEL[op] ?? "Changes")
            : (OPERATION_LABEL[op] ?? "changes").toLowerCase(),
        ),
      )
    : "Changes";
  const labels = Object.entries(value.labels).map(
    ([key, item]) => `${key}=${item}`,
  );
  const api = value.apiVersion.split("/")[0];
  const kind = api && api !== "core" ? `${api} ${value.kind}` : value.kind;
  const target = value.name
    ? `${kind} ${value.name}`
    : value.uid
      ? `${kind} ${value.uid}`
      : value.namespace
        ? `${kind}s in ${value.namespace}`
        : labels.length
          ? `${kind}s`
          : `every ${kind}`;
  return `${ops} of ${target}${labels.length ? ` labeled ${labels.join(", ")}` : ""}`;
};

export const describeActor = (value: Actor) => {
  const type = value.type;
  switch (type.oneofKind) {
    case "cluster":
      return "Made by the Cluster";
    case "userRef":
      return `Made by User ${type.userRef.name || type.userRef.uid || "…"}`;
    case "groupRef":
      return `Made by members of Group ${type.groupRef.name || type.groupRef.uid || "…"}`;
    case "sessionRef":
      return `Made by Session ${type.sessionRef.name || type.sessionRef.uid || "…"}`;
    default:
      return "Made by an actor";
  }
};

const conditionSummary = (condition: CoreP.Condition) => {
  const expressions = conditionCEL(condition);
  if (condition.type.oneofKind === "match" && expressions[0]?.trim()) {
    return expressions[0].trim().replace(/\s+/g, " ");
  }
  if (condition.type.oneofKind === "not" && expressions[0]?.trim()) {
    return `!(${expressions[0].trim().replace(/\s+/g, " ")})`;
  }
  return expressions.length > 1
    ? `${expressions.length} CEL expressions`
    : "CEL condition";
};

export const describeNode = (node: FilterNode, nested = false): string => {
  const text = describeBase(node, nested);
  return node.negate ? `not (${text})` : text;
};

const describeBase = (node: FilterNode, nested: boolean): string => {
  switch (node.kind) {
    case "every":
      return "Every event";
    case "eventType":
      if (node.types.length === 0) return "Event types";
      return node.types.length === 1
        ? describeEventType(node.types[0])
        : `${describeEventType(node.types[0])} or ${node.types.length - 1} more event ${node.types.length === 2 ? "type" : "types"}`;
    case "resource":
      return describeResource(node.value);
    case "actor":
      return describeActor(node.value);
    case "changed":
      if (node.paths.length === 0) return "Changed fields";
      return node.paths.length === 1
        ? `Changed ${node.paths[0]}`
        : `Changed ${node.paths[0]} or ${node.paths.length - 1} more`;
    case "condition":
      return conditionSummary(node.condition);
    case "group": {
      if (node.children.length === 0) return "Empty group";
      const parts = node.children.map((child) => describeNode(child, true));
      if (node.op === "none") return `none of (${parts.join(", ")})`;
      const joined = parts.join(node.op === "all" ? " and " : " or ");
      return nested && parts.length > 1 ? `(${joined})` : joined;
    }
  }
};

export const describeFilter = (filter?: Filter) => {
  const node = parseFilter(filter);
  return node ? describeNode(node) : "No filter";
};

export const findNode = (
  root: FilterNode | undefined,
  key: string,
): FilterNode | undefined => {
  if (!root) return undefined;
  if (root.key === key) return root;
  if (root.kind !== "group") return undefined;
  for (const child of root.children) {
    const found = findNode(child, key);
    if (found) return found;
  }
  return undefined;
};

export const parentOf = (
  root: FilterNode | undefined,
  key: string,
): GroupNode | undefined => {
  if (!root || root.kind !== "group") return undefined;
  if (root.children.some((child) => child.key === key)) return root;
  for (const child of root.children) {
    const found = parentOf(child, key);
    if (found) return found;
  }
  return undefined;
};

export const replaceNode = (
  root: FilterNode | undefined,
  key: string,
  next: FilterNode | undefined,
): FilterNode | undefined => {
  if (!root) return undefined;
  if (root.key === key) return next;
  if (root.kind !== "group") return root;
  let changed = false;
  const children: FilterNode[] = [];
  for (const child of root.children) {
    const replaced = replaceNode(child, key, next);
    if (replaced !== child) changed = true;
    if (replaced) children.push(replaced);
  }
  return changed ? { ...root, children } : root;
};

export const appendNodes = (
  root: FilterNode | undefined,
  nodes: FilterNode[],
  groupKey?: string,
): FilterNode | undefined => {
  if (nodes.length === 0) return root;
  if (groupKey) {
    const target = findNode(root, groupKey);
    if (target?.kind === "group") {
      return replaceNode(root, groupKey, {
        ...target,
        children: [...target.children, ...nodes],
      });
    }
  }
  if (!root || root.kind === "every") {
    return nodes.length === 1 ? nodes[0] : groupNode("all", nodes);
  }
  if (root.kind === "group" && root.op === "all" && !root.negate) {
    return { ...root, children: [...root.children, ...nodes] };
  }
  return groupNode("all", [root, ...nodes]);
};

export const cloneNode = (node: FilterNode): FilterNode => {
  const copy = structuredClone(node);
  const rekey = (item: FilterNode): FilterNode =>
    ({
      ...item,
      key: newKey(),
      ...(item.kind === "group" ? { children: item.children.map(rekey) } : {}),
    }) as FilterNode;
  return rekey(copy);
};
