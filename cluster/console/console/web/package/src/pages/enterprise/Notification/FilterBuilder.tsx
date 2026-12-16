import * as CoreP from "@/apis/corev1/corev1";
import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { ObjectReference } from "@/apis/metav1/metav1";
import Cond from "@/components/Condition";
import { looksComplete } from "@/components/Condition/cel";
import { CELEditor } from "@/components/Condition/Editor";
import { TONE_CHIP, type Tone } from "@/components/Condition/meta";
import { listResourcesForSelect } from "@/components/ResourceLayout/listResourcesForSelect";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import { twMerge } from "@/lib/utils";
import { getResourceComponentInfo } from "@/pages/utils/resourceRegistry";
import { API, Resource, ResourceName } from "@/utils/pb";
import {
  ActionIcon,
  Autocomplete,
  Button,
  Chip,
  isOptionsGroup,
  Menu,
  SegmentedControl,
  Select,
  TagsInput,
  Tooltip,
  type ComboboxItem,
  type ComboboxParsedItem,
  type OptionsFilter,
} from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  Ban,
  Boxes,
  Braces,
  Check,
  ChevronDown,
  CopyPlus,
  Ellipsis,
  FileDiff,
  Hourglass,
  Inbox,
  Info,
  KeyRound,
  Layers,
  ListFilter,
  Plus,
  Server,
  Shield,
  Siren,
  Trash2,
  Ungroup,
  UserRound,
  UserRoundX,
  Users,
  type LucideIcon,
} from "lucide-react";
import * as React from "react";
import { KeyValueList } from "../CollectorExporter/fields";
import {
  appendNodes,
  changedNode,
  changedPathError,
  cloneNode,
  compileFilter,
  describeEventType,
  describeNode,
  eventTypeError,
  eventTypeNode,
  everyNode,
  filterKinds,
  getEventType,
  getResourceKinds,
  groupNode,
  HIGH_VOLUME_KINDS,
  isService,
  labelKeyError,
  leafNode,
  matchNode,
  nameError,
  nodeIssues,
  Operation,
  parentOf,
  parseFilter,
  replaceNode,
  RESOURCE_ACTIONS,
  resourceNode,
  type ActorNode,
  type ChangedNode,
  type ConditionNode,
  type EventTypeNode,
  type FilterNode,
  type GroupNode,
  type GroupOp,
  type LeafKind,
  type ResourceKind,
  type ResourceNode,
} from "./filter";

type Filter = EnterpriseP.Notification_Spec_Filter;

type Ctx = {
  root?: FilterNode;
  kinds: ResourceKind[];
  eventTypes: EnterpriseP.NotificationEventType[];
  scope?: ResourceKind;
  update: (key: string, next?: FilterNode) => void;
  setRoot: (next?: FilterNode) => void;
};

const BuilderContext = React.createContext<Ctx | undefined>(undefined);

const useBuilder = () => React.useContext(BuilderContext)!;

const OP_META: Record<
  GroupOp,
  { label: string; word: string; hint: string; tone: Tone }
> = {
  all: {
    label: "All",
    word: "and",
    hint: "every filter must match",
    tone: "indigo",
  },
  any: {
    label: "Any",
    word: "or",
    hint: "at least one filter must match",
    tone: "emerald",
  },
  none: {
    label: "None",
    word: "nor",
    hint: "no filter may match",
    tone: "red",
  },
};

export const LEAF_META: Record<
  LeafKind,
  { icon: LucideIcon; tone: Tone; title: string; description: string }
> = {
  resource: {
    icon: Boxes,
    tone: "violet",
    title: "Resource",
    description:
      "The changes of a kind of resource, optionally by name, labels and operation.",
  },
  eventType: {
    icon: ListFilter,
    tone: "indigo",
    title: "Event type",
    description:
      "Events by their types, where any segment can be a * wildcard.",
  },
  actor: {
    icon: UserRound,
    tone: "blue",
    title: "Actor",
    description:
      "Who made the change: a User, the members of a Group, a Session or the Cluster.",
  },
  changed: {
    icon: FileDiff,
    tone: "amber",
    title: "Changed fields",
    description: "Updates that changed at least one of the field paths.",
  },
  condition: {
    icon: Braces,
    tone: "slate",
    title: "CEL condition",
    description: "A CEL expression on the event (i.e. ctx.event).",
  },
};

const LEAF_ORDER: LeafKind[] = [
  "resource",
  "eventType",
  "actor",
  "changed",
  "condition",
];

const IconChip = (props: {
  icon: LucideIcon;
  tone: Tone;
  className?: string;
}) => (
  <span
    className={twMerge(
      "flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border",
      TONE_CHIP[props.tone],
      props.className,
    )}
  >
    <props.icon size={14} strokeWidth={2.2} />
  </span>
);

const NotBadge = () => (
  <span className="rounded-md border border-red-200 bg-red-50 px-1.5 py-px text-micro font-bold uppercase tracking-[0.06em] text-red-700">
    Not
  </span>
);

const Issues = (props: { issues: string[] }) =>
  props.issues.length > 0 ? (
    <ul className="mt-3 flex flex-col gap-1" aria-label="Missing values">
      {props.issues.map((issue) => (
        <li
          key={issue}
          className="flex items-center gap-1.5 text-micro font-medium text-amber-700"
        >
          <AlertTriangle size={11} className="shrink-0" />
          {issue}
        </li>
      ))}
    </ul>
  ) : null;

const touch = <T extends FilterNode>(node: T, patch: Partial<T>): T => ({
  ...node,
  ...patch,
});

const NodeMenu = (props: { node: FilterNode }) => {
  const { node } = props;
  const builder = useBuilder();
  return (
    <Menu position="bottom-end" withinPortal shadow="md" width={210}>
      <Menu.Target>
        <ActionIcon
          variant="subtle"
          color="gray"
          size="sm"
          aria-label="Filter actions"
        >
          <Ellipsis size={15} />
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown>
        <Menu.Item
          leftSection={<Ban size={14} />}
          onClick={() =>
            builder.update(
              node.key,
              touch(node, { negate: node.negate ? undefined : true }),
            )
          }
        >
          {node.negate ? "Remove the negation" : "Negate (NOT)"}
        </Menu.Item>
        <Menu.Item
          leftSection={<CopyPlus size={14} />}
          onClick={() => {
            const parent = parentOf(builder.root, node.key);
            builder.setRoot(
              appendNodes(builder.root, [cloneNode(node)], parent?.key),
            );
          }}
        >
          Duplicate
        </Menu.Item>
        <Menu.Divider />
        <Menu.Item
          color="red"
          leftSection={<Trash2 size={14} />}
          onClick={() => builder.update(node.key, undefined)}
        >
          Remove
        </Menu.Item>
      </Menu.Dropdown>
    </Menu>
  );
};

const Card = (props: {
  node: FilterNode;
  icon: LucideIcon;
  tone: Tone;
  title: string;
  summary: string;
  issues: string[];
  children?: React.ReactNode;
}) => {
  const [open, setOpen] = React.useState(() => props.issues.length > 0);
  const bodyId = React.useId();
  const expandable = !!props.children;
  const showBody = expandable && open;

  return (
    <article
      className={twMerge(
        "min-w-0 overflow-hidden rounded-xl border bg-white shadow-card transition-[border-color,box-shadow] duration-150 hover:border-slate-300",
        props.issues.length > 0 && !open
          ? "border-amber-300"
          : "border-slate-200",
      )}
    >
      <header className="flex items-start gap-2 px-3 py-2.5">
        <button
          type="button"
          disabled={!expandable}
          aria-expanded={expandable ? open : undefined}
          aria-controls={expandable ? bodyId : undefined}
          onClick={() => setOpen((value) => !value)}
          className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-slate-400 disabled:cursor-default"
        >
          <IconChip icon={props.icon} tone={props.tone} />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
              {props.node.negate && <NotBadge />}
              <span className="text-xs font-semibold text-slate-800">
                {props.title}
              </span>
              {props.issues.length > 0 && !open && (
                <span className="inline-flex items-center gap-1 rounded-full bg-amber-50 px-1.5 py-px text-micro font-semibold text-amber-700">
                  <AlertTriangle size={10} strokeWidth={2.5} />
                  Needs input
                </span>
              )}
            </span>
            {!showBody && (
              <span className="line-clamp-2 break-words text-xs text-slate-600">
                {props.summary}
              </span>
            )}
          </span>
        </button>
        <div className="flex shrink-0 items-center">
          <NodeMenu node={props.node} />
          {expandable && (
            <ActionIcon
              variant="subtle"
              color="gray"
              size="sm"
              aria-label={open ? "Collapse" : "Expand"}
              onClick={() => setOpen((value) => !value)}
            >
              <ChevronDown
                size={14}
                className={twMerge(
                  "transition-transform duration-150",
                  !open && "-rotate-90",
                )}
              />
            </ActionIcon>
          )}
        </div>
      </header>
      {showBody && (
        <div
          id={bodyId}
          className="@container flex flex-col gap-3 border-t border-slate-100 px-3 pb-3 pt-3"
        >
          {props.children}
          <Issues issues={props.issues} />
        </div>
      )}
    </article>
  );
};

const searchFilter: OptionsFilter = ({ options, search, limit }) => {
  const query = search.trim().toLowerCase();
  const result: ComboboxParsedItem[] = [];
  for (const item of options) {
    if (result.length >= limit) break;
    if (isOptionsGroup(item)) {
      const items = item.items.filter(
        (option) =>
          option.label.toLowerCase().includes(query) ||
          option.value.toLowerCase().includes(query),
      );
      if (items.length > 0) {
        result.push({
          group: item.group,
          items: items.slice(0, limit - result.length),
        });
      }
    } else if (
      item.label.toLowerCase().includes(query) ||
      item.value.toLowerCase().includes(query)
    ) {
      result.push(item);
    }
  }
  return result;
};

const eventTypeOptions = (kinds: ResourceKind[]) => {
  const apis = Array.from(new Set(kinds.map((item) => item.apiVersion)));
  const wildcard = (value: string) => ({
    value,
    label: describeEventType(value),
  });
  return [
    {
      group: "Wildcards",
      items: [
        ...RESOURCE_ACTIONS.map((action) =>
          wildcard(`com.octelium.*.*.*.${action}`),
        ),
        ...apis.map((apiVersion) =>
          wildcard(getEventType(apiVersion, "*", "*")),
        ),
      ],
    },
    ...apis.map((apiVersion) => ({
      group: apiVersion,
      items: kinds
        .filter((item) => item.apiVersion === apiVersion)
        .flatMap((item) =>
          ["*", ...RESOURCE_ACTIONS].map((action) => {
            const value = getEventType(apiVersion, item.kind, action);
            return {
              value,
              label: `${item.kind} ${action === "*" ? "changed" : action}`,
            };
          }),
        ),
    })),
  ];
};

const EventTypeFields = (props: { node: EventTypeNode }) => {
  const { node } = props;
  const builder = useBuilder();
  const data = React.useMemo(
    () => eventTypeOptions(builder.kinds),
    [builder.kinds],
  );
  const invalid = node.types
    .map((type) => eventTypeError(type, builder.kinds))
    .find(Boolean);

  return (
    <TagsInput
      label="Event types"
      description="Pick the types, or type a pattern such as com.octelium.core.v1.*.deleted. Press Enter after each one."
      placeholder={
        node.types.length ? "" : "com.octelium.core.v1.Service.updated"
      }
      data={data}
      filter={searchFilter}
      limit={60}
      maxDropdownHeight={280}
      splitChars={[","]}
      acceptValueOnBlur
      clearable
      value={node.types}
      error={invalid}
      renderOption={({ option }) => (
        <span className="flex min-w-0 flex-col">
          <span className="text-xs font-semibold">
            {(option as ComboboxItem).label}
          </span>
          <span className="truncate font-mono text-micro opacity-70">
            {option.value}
          </span>
        </span>
      )}
      onChange={(types) =>
        builder.update(
          node.key,
          touch(node, {
            types: Array.from(new Set(types.map((t) => t.trim()))),
          }),
        )
      }
    />
  );
};

const isConsoleKind = (value: ResourceKind) =>
  !!getResourceComponentInfo(
    value.apiVersion.split("/")[0] as API,
    value.kind as ResourceName,
  );

const NameField = (props: { node: ResourceNode }) => {
  const { node } = props;
  const value = node.value;
  const builder = useBuilder();
  const [search] = useDebouncedValue(value.name, 250);
  const api = value.apiVersion.split("/")[0];
  const enabled = !!value.kind && isConsoleKind(value);
  const names = useQuery({
    queryKey: ["enterprise.notification.filter.names", api, value.kind, search],
    queryFn: async ({ signal }) =>
      (await listResourcesForSelect(api, value.kind, search, signal))
        .map((item) => item.metadata?.name ?? "")
        .filter(Boolean),
    enabled,
    staleTime: 30_000,
    retry: false,
  });

  return (
    <Autocomplete
      label="Name"
      description={
        isService(value)
          ? "A Service name, optionally followed by its Namespace. Every Service matches when it is empty."
          : `Every ${value.kind || "resource"} matches when it is empty.`
      }
      placeholder={isService(value) ? "my-api.default" : "Any name"}
      data={names.data ?? []}
      limit={20}
      value={value.name}
      error={nameError(value.name, value)}
      onChange={(name) =>
        builder.update(node.key, {
          ...node,
          value: { ...value, name: name.trim() },
        })
      }
    />
  );
};

const OPERATIONS = [
  { value: Operation.CREATE, label: "Created" },
  { value: Operation.UPDATE, label: "Updated" },
  { value: Operation.DELETE, label: "Deleted" },
];

const ResourceFields = (props: { node: ResourceNode }) => {
  const { node } = props;
  const value = node.value;
  const builder = useBuilder();
  const [labels] = React.useState(() =>
    Object.entries(value.labels).map(([key, item]) => ({ key, value: item })),
  );
  const set = (patch: Partial<EnterpriseP.Notification_Spec_Filter_Resource>) =>
    builder.update(node.key, { ...node, value: { ...value, ...patch } });

  const data = Array.from(
    new Set(builder.kinds.map((item) => item.apiVersion)),
  ).map((apiVersion) => ({
    group: apiVersion,
    items: builder.kinds
      .filter((item) => item.apiVersion === apiVersion)
      .map((item) => ({
        value: `${item.apiVersion}/${item.kind}`,
        label: item.kind,
      })),
  }));
  const selected = value.kind ? `${value.apiVersion}/${value.kind}` : null;

  return (
    <>
      <div className="grid grid-cols-1 gap-3 @lg:grid-cols-2">
        <Select
          required
          searchable
          label="Kind"
          description="Grouped by API."
          placeholder="Pick a kind"
          data={
            selected &&
            !builder.kinds.some(
              (item) => `${item.apiVersion}/${item.kind}` === selected,
            )
              ? [
                  ...data,
                  {
                    group: value.apiVersion,
                    items: [{ value: selected, label: value.kind }],
                  },
                ]
              : data
          }
          value={selected}
          maxDropdownHeight={280}
          onChange={(next) => {
            if (!next) return;
            const index = next.lastIndexOf("/");
            const apiVersion = next.slice(0, index);
            const kind = next.slice(index + 1);
            set({
              apiVersion,
              kind,
              name: "",
              uid: "",
              namespace:
                apiVersion === "core/v1" && kind === "Service"
                  ? value.namespace
                  : "",
            });
          }}
        />
        {value.kind && <NameField node={node} />}
      </div>
      {value.kind && isService(value) && (
        <SelectResource
          api="core"
          kind="Namespace"
          clearable
          label="Namespace"
          description="Only the Services of this Namespace match."
          defaultValue={value.namespace || undefined}
          onChange={(item?: Resource) =>
            set({ namespace: item?.metadata?.name ?? "" })
          }
        />
      )}
      {value.kind && (
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-slate-700">
            Operations
          </span>
          <Chip.Group
            multiple
            value={value.operations.map(String)}
            onChange={(next) =>
              set({
                operations: OPERATIONS.map((op) => op.value).filter((op) =>
                  next.includes(String(op)),
                ),
              })
            }
          >
            <div
              role="group"
              aria-label="Operations"
              className="flex flex-wrap gap-1.5"
            >
              {OPERATIONS.map((op) => (
                <Chip key={op.value} value={String(op.value)} size="xs">
                  {op.label}
                </Chip>
              ))}
            </div>
          </Chip.Group>
          <span className="text-micro leading-4 text-slate-500">
            Every operation matches when none is selected.
          </span>
        </div>
      )}
      {value.kind && (
        <KeyValueList
          label="Labels"
          description="The resource must have all of these labels. An update matches if its new or previous object has them."
          items={labels}
          make={() => ({ key: "", value: "" })}
          addLabel="Add label"
          keyPlaceholder="env"
          valuePlaceholder="production"
          keyError={(key, index) =>
            !key.trim()
              ? "Required"
              : (labelKeyError(key.trim()) ??
                (labels.findIndex((item) => item.key.trim() === key.trim()) !==
                index
                  ? "Duplicate"
                  : undefined))
          }
          onUpdate={() =>
            set({
              labels: Object.fromEntries(
                labels
                  .filter((item) => item.key.trim())
                  .map((item) => [item.key.trim(), item.value.trim()]),
              ),
            })
          }
        />
      )}
    </>
  );
};

type ActorKind = "userRef" | "groupRef" | "sessionRef" | "cluster";

const ACTOR_KINDS: { value: ActorKind; label: string; kind?: string }[] = [
  { value: "userRef", label: "User", kind: "User" },
  { value: "groupRef", label: "Group members", kind: "Group" },
  { value: "sessionRef", label: "Session", kind: "Session" },
  { value: "cluster", label: "The Cluster" },
];

const ActorFields = (props: { node: ActorNode }) => {
  const { node } = props;
  const builder = useBuilder();
  const type = node.value.type;
  const current = (type.oneofKind ?? "userRef") as ActorKind;
  const meta = ACTOR_KINDS.find((item) => item.value === current)!;
  const ref =
    type.oneofKind === "userRef"
      ? type.userRef
      : type.oneofKind === "groupRef"
        ? type.groupRef
        : type.oneofKind === "sessionRef"
          ? type.sessionRef
          : undefined;

  const setType = (next: EnterpriseP.Notification_Spec_Filter_Actor["type"]) =>
    builder.update(node.key, { ...node, value: { type: next } });

  const make = (kind: ActorKind, item?: ObjectReference) => {
    const value = item ?? ObjectReference.create();
    switch (kind) {
      case "groupRef":
        return { oneofKind: "groupRef" as const, groupRef: value };
      case "sessionRef":
        return { oneofKind: "sessionRef" as const, sessionRef: value };
      case "cluster":
        return { oneofKind: "cluster" as const, cluster: {} };
      default:
        return { oneofKind: "userRef" as const, userRef: value };
    }
  };

  return (
    <>
      <SegmentedControl
        size="xs"
        aria-label="Actor type"
        className="w-fit"
        value={current}
        data={ACTOR_KINDS.map((item) => ({
          value: item.value,
          label: item.label,
        }))}
        onChange={(next) => setType(make(next as ActorKind))}
      />
      {meta.kind ? (
        <SelectResource
          key={current}
          api="core"
          kind={meta.kind}
          required
          label={meta.kind}
          description={
            current === "groupRef"
              ? "Matches the changes made by the Group's members."
              : current === "sessionRef"
                ? "Matches the changes made through this Session."
                : "Matches the changes made by this User from any of their Sessions."
          }
          defaultValue={ref?.name || undefined}
          onChange={(item?: Resource) =>
            setType(
              make(
                current,
                ObjectReference.create({
                  name: item?.metadata?.name ?? "",
                  uid: item?.metadata?.uid ?? "",
                }),
              ),
            )
          }
        />
      ) : (
        <p className="text-xs leading-5 text-slate-500">
          Matches the changes that Cluster components made on their own, such as
          expired Sessions being deleted.
        </p>
      )}
    </>
  );
};

type SchemaNode = {
  $ref?: string;
  type?: string | string[];
  properties?: Record<string, SchemaNode>;
  definitions?: Record<string, SchemaNode>;
};

const schemaPaths = (schema: SchemaNode) => {
  const definitions = schema.definitions ?? {};
  const resolve = (node?: SchemaNode) => {
    let current = node;
    for (let i = 0; current?.$ref && i < 16; i++) {
      current = definitions[current.$ref.split("/").at(-1) ?? ""];
    }
    return current;
  };
  const paths: string[] = [];
  const walk = (
    node: SchemaNode | undefined,
    prefix: string,
    depth: number,
  ) => {
    const properties = resolve(node)?.properties;
    if (!properties) return;
    for (const [key, child] of Object.entries(properties)) {
      const path = prefix ? `${prefix}.${key}` : key;
      paths.push(path);
      if (depth < 3 && paths.length < 400) walk(child, path, depth + 1);
    }
  };
  const root = resolve(schema);
  for (const key of ["spec", "status"]) walk(root?.properties?.[key], key, 1);
  return [
    "spec",
    "status",
    "metadata.labels",
    "metadata.annotations",
    "metadata.displayName",
    "metadata.description",
    ...paths,
  ];
};

const usePathSuggestions = (scope?: ResourceKind) =>
  useQuery({
    queryKey: [
      "enterprise.notification.filter.paths",
      scope?.apiVersion,
      scope?.kind,
    ],
    queryFn: async () => {
      const mod = await import("@/jsonschema");
      const schema = mod.default({
        apiVersion: scope!.apiVersion,
        kind: scope!.kind,
      } as Resource) as SchemaNode | undefined;
      return schema ? schemaPaths(schema) : [];
    },
    enabled: !!scope,
    staleTime: Infinity,
  });

const ChangedFields = (props: { node: ChangedNode }) => {
  const { node } = props;
  const builder = useBuilder();
  const suggestions = usePathSuggestions(builder.scope);
  const invalid = node.paths.map(changedPathError).find(Boolean);
  return (
    <>
      <TagsInput
        label="Field paths"
        description={
          builder.scope
            ? `Suggested from the ${builder.scope.kind} fields. A path also matches the changes under it (e.g. spec.config matches spec.config.upstream.url).`
            : "Dotted protojson paths (e.g. spec.config.upstream). A path also matches the changes under it."
        }
        placeholder={node.paths.length ? "" : "spec.config.upstream"}
        data={suggestions.data ?? []}
        limit={40}
        maxDropdownHeight={260}
        splitChars={[",", " "]}
        acceptValueOnBlur
        clearable
        value={node.paths}
        error={invalid}
        onChange={(paths) =>
          builder.update(
            node.key,
            touch(node, {
              paths: Array.from(new Set(paths.map((path) => path.trim()))),
            }),
          )
        }
      />
      <p className="text-micro leading-4 text-slate-500">
        Only updates match: creations and deletions have no changed fields.
        Secret values are never compared, so a Secret update only reports spec
        or data.
      </p>
    </>
  );
};

const ConditionFields = (props: { node: ConditionNode }) => {
  const { node } = props;
  const builder = useBuilder();
  const type = node.condition.type;
  const set = (condition: CoreP.Condition) =>
    builder.update(node.key, touch(node, { condition }));

  if (type.oneofKind === "match") {
    return (
      <CELEditor
        label="CEL condition"
        context="notification"
        invalid={type.match.trim() !== "" && !looksComplete(type.match)}
        exp={type.match}
        placeholder="Write an expression, or type ctx.event. to browse fields"
        onChange={(match) =>
          set(CoreP.Condition.create({ type: { oneofKind: "match", match } }))
        }
      />
    );
  }

  return <Cond item={node.condition} context="notification" onChange={set} />;
};

const LeafCard = (props: {
  node: EventTypeNode | ResourceNode | ActorNode | ChangedNode | ConditionNode;
}) => {
  const { node } = props;
  const builder = useBuilder();
  const meta = LEAF_META[node.kind];
  const issues = nodeIssues(node, builder.kinds);

  return (
    <Card
      node={node}
      icon={meta.icon}
      tone={meta.tone}
      title={meta.title}
      summary={
        issues.length > 0
          ? meta.description
          : describeNode({ ...node, negate: undefined })
      }
      issues={issues}
    >
      {node.kind === "eventType" && <EventTypeFields node={node} />}
      {node.kind === "resource" && <ResourceFields node={node} />}
      {node.kind === "actor" && <ActorFields node={node} />}
      {node.kind === "changed" && <ChangedFields node={node} />}
      {node.kind === "condition" && <ConditionFields node={node} />}
    </Card>
  );
};

const NodeView = (props: { node: FilterNode; depth: number }) => {
  const { node } = props;
  switch (node.kind) {
    case "group":
      return <GroupView node={node} depth={props.depth} />;
    case "every":
      return (
        <Card
          node={node}
          icon={Check}
          tone="slate"
          title="Every event"
          summary="Matches every resource change of the Cluster."
          issues={[]}
        />
      );
    default:
      return <LeafCard node={node} />;
  }
};

const Connector = (props: { op: GroupOp }) => (
  <div className="relative h-7" aria-hidden>
    <span className="absolute bottom-0 left-[26px] top-0 w-px bg-slate-300" />
    <span
      className={twMerge(
        "absolute left-[26px] top-1/2 -translate-x-1/2 -translate-y-1/2 rounded-full border px-1.5 text-[10px] font-bold uppercase leading-4 tracking-[0.08em]",
        TONE_CHIP[OP_META[props.op].tone],
      )}
    >
      {OP_META[props.op].word}
    </span>
  </div>
);

const AddMenu = (props: {
  label: string;
  variant?: "default" | "subtle";
  onPick: (node: FilterNode) => void;
}) => (
  <Menu position="bottom-start" withinPortal shadow="md" width={320}>
    <Menu.Target>
      <Button
        type="button"
        variant={props.variant ?? "default"}
        color={props.variant === "subtle" ? "gray" : undefined}
        size="compact-sm"
        leftSection={<Plus size={13} strokeWidth={2.5} />}
      >
        {props.label}
      </Button>
    </Menu.Target>
    <Menu.Dropdown>
      {LEAF_ORDER.map((kind) => {
        const meta = LEAF_META[kind];
        return (
          <Menu.Item
            key={kind}
            leftSection={
              <IconChip
                icon={meta.icon}
                tone={meta.tone}
                className="h-6 w-6 rounded-md"
              />
            }
            onClick={() => props.onPick(leafNode(kind))}
          >
            <span className="flex min-w-0 flex-col">
              <span className="text-xs font-semibold text-slate-800">
                {meta.title}
              </span>
              <span className="text-micro leading-4 text-slate-500">
                {meta.description}
              </span>
            </span>
          </Menu.Item>
        );
      })}
    </Menu.Dropdown>
  </Menu>
);

const AddBar = (props: { groupKey?: string }) => {
  const builder = useBuilder();
  return (
    <div className="flex flex-wrap items-center gap-1.5 pt-2">
      <AddMenu
        label="Add filter"
        onPick={(node) =>
          builder.setRoot(appendNodes(builder.root, [node], props.groupKey))
        }
      />
      <Button
        type="button"
        variant="subtle"
        color="gray"
        size="compact-sm"
        leftSection={<Layers size={13} />}
        onClick={() =>
          builder.setRoot(
            appendNodes(builder.root, [groupNode("any", [])], props.groupKey),
          )
        }
      >
        Add group
      </Button>
    </div>
  );
};

const GroupView = (props: { node: GroupNode; depth: number }) => {
  const { node } = props;
  const builder = useBuilder();
  const root = props.depth === 0;
  const meta = OP_META[node.op];

  return (
    <section
      aria-label={`${meta.label} of these filters`}
      className={twMerge(
        "flex min-w-0 flex-col",
        !root &&
          "rounded-xl border border-dashed border-slate-300 bg-slate-50/50 p-2.5 sm:p-3",
      )}
    >
      <header className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1.5">
        {!root && <Layers size={13} className="text-slate-400" />}
        {node.negate && <NotBadge />}
        <span className="text-xs font-semibold text-slate-700">Match</span>
        <SegmentedControl
          size="xs"
          aria-label="How the filters combine"
          value={node.op}
          data={(["all", "any", "none"] as GroupOp[]).map((op) => ({
            value: op,
            label: OP_META[op].label,
          }))}
          onChange={(op) =>
            builder.update(
              node.key,
              touch(node, { op: op as GroupOp, negate: undefined }),
            )
          }
        />
        <span className="text-xs text-slate-500">
          of these · <span className="text-slate-600">{meta.hint}</span>
        </span>
        <span className="ml-auto flex items-center">
          {node.children.length === 1 && node.op !== "none" && !node.negate && (
            <Tooltip label="Ungroup" withArrow>
              <ActionIcon
                variant="subtle"
                color="gray"
                size="sm"
                aria-label="Ungroup"
                onClick={() => builder.update(node.key, node.children[0])}
              >
                <Ungroup size={14} />
              </ActionIcon>
            </Tooltip>
          )}
          {!root && (
            <Tooltip label="Remove group" withArrow>
              <ActionIcon
                variant="subtle"
                color="red"
                size="sm"
                aria-label="Remove group"
                onClick={() => builder.update(node.key, undefined)}
              >
                <Trash2 size={13} />
              </ActionIcon>
            </Tooltip>
          )}
        </span>
      </header>
      {node.children.length === 0 ? (
        <p className="rounded-lg border border-dashed border-slate-300 px-3 py-3 text-xs text-slate-500">
          This group is empty. Add the filters to combine.
        </p>
      ) : (
        <ol className="flex min-w-0 flex-col">
          {node.children.map((child, index) => (
            <li key={child.key} className="min-w-0">
              {index > 0 && <Connector op={node.op} />}
              <NodeView node={child} depth={props.depth + 1} />
            </li>
          ))}
        </ol>
      )}
      <AddBar groupKey={node.key} />
    </section>
  );
};

type Preset = {
  id: string;
  title: string;
  description: string;
  icon: LucideIcon;
  tone: Tone;
  kinds: string[];
  build: () => FilterNode;
};

const PRESETS: Preset[] = [
  {
    id: "services",
    title: "Service changes",
    description: "Every creation, update and deletion of the Services.",
    icon: Server,
    tone: "violet",
    kinds: ["core/v1/Service"],
    build: () => resourceNode("core/v1", "Service"),
  },
  {
    id: "identities",
    title: "Users and Groups",
    description: "The changes of the Users and the Groups.",
    icon: Users,
    tone: "blue",
    kinds: ["core/v1/User", "core/v1/Group"],
    build: () =>
      groupNode("any", [
        resourceNode("core/v1", "User"),
        resourceNode("core/v1", "Group"),
      ]),
  },
  {
    id: "policies",
    title: "Policy changes",
    description: "The changes of the core and access Policies.",
    icon: Shield,
    tone: "emerald",
    kinds: ["core/v1/Policy", "access/v1/Policy"],
    build: () =>
      groupNode("any", [
        resourceNode("core/v1", "Policy"),
        resourceNode("access/v1", "Policy"),
      ]),
  },
  {
    id: "secrets",
    title: "Secret changes",
    description:
      "The changes of the Secrets of every API, without their values.",
    icon: KeyRound,
    tone: "amber",
    kinds: ["core/v1/Secret"],
    build: () => eventTypeNode(["com.octelium.*.*.Secret.*"]),
  },
  {
    id: "requests",
    title: "Access requests",
    description: "New, approved and closed access Requests.",
    icon: Inbox,
    tone: "teal",
    kinds: ["access/v1/Request"],
    build: () => resourceNode("access/v1", "Request"),
  },
  {
    id: "detections",
    title: "Severe Detections",
    description: "New risk Detections of a high or critical severity.",
    icon: Siren,
    tone: "red",
    kinds: ["risk/v1/Detection"],
    build: () =>
      groupNode("all", [
        resourceNode("risk/v1", "Detection", { operations: [Operation.CREATE] }),
        matchNode('ctx.event.data.object.status.severity in ["HIGH", "CRITICAL"]'),
      ]),
  },
  {
    id: "userRisk",
    title: "User risk changes",
    description: "The risk level of a User rises or falls.",
    icon: UserRoundX,
    tone: "amber",
    kinds: ["core/v1/User"],
    build: () =>
      groupNode("all", [
        resourceNode("core/v1", "User", { operations: [Operation.UPDATE] }),
        changedNode(["status.risk.level"]),
      ]),
  },
  {
    id: "responseApprovals",
    title: "Responses to approve",
    description: "Risk Response Actions that wait for an approval.",
    icon: Hourglass,
    tone: "amber",
    kinds: ["risk/v1/ResponseAction"],
    build: () =>
      groupNode("all", [
        resourceNode("risk/v1", "ResponseAction", { operations: [Operation.CREATE] }),
        matchNode('ctx.event.data.object.status.state == "PENDING_APPROVAL"'),
      ]),
  },
  {
    id: "deletions",
    title: "Deletions",
    description: "Every deleted resource, of any kind.",
    icon: Trash2,
    tone: "red",
    kinds: [],
    build: () => eventTypeNode(["com.octelium.*.*.*.deleted"]),
  },
];

const EmptyState = () => {
  const builder = useBuilder();
  const known = new Set(
    builder.kinds.map((item) => `${item.apiVersion}/${item.kind}`),
  );
  const presets = PRESETS.filter(
    (preset) =>
      builder.kinds.length === 0 ||
      preset.kinds.every((kind) => known.has(kind)),
  );
  return (
    <div className="flex flex-col gap-3 rounded-xl border border-dashed border-slate-300 bg-slate-50/50 p-3 sm:p-4">
      <div className="flex flex-col">
        <span className="text-body font-semibold text-slate-800">
          No filter yet
        </span>
        <span className="text-xs leading-5 text-slate-500">
          Start from a common case, or combine your own filters.
        </span>
      </div>
      <div className="grid grid-cols-1 gap-1.5 @lg:grid-cols-2 @4xl:grid-cols-3">
        {presets.map((preset) => (
          <button
            key={preset.id}
            type="button"
            onClick={() => builder.setRoot(preset.build())}
            className="group flex min-w-0 cursor-pointer items-start gap-2.5 rounded-lg border border-slate-200 bg-white px-2.5 py-2 text-left outline-none transition-[border-color,box-shadow] duration-150 hover:border-slate-300 hover:shadow-card focus-visible:ring-2 focus-visible:ring-slate-400"
          >
            <IconChip
              icon={preset.icon}
              tone={preset.tone}
              className="h-6 w-6 rounded-md"
            />
            <span className="flex min-w-0 flex-col">
              <span className="text-xs font-semibold text-slate-800">
                {preset.title}
              </span>
              <span className="text-micro leading-4 text-slate-500">
                {preset.description}
              </span>
            </span>
          </button>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <AddMenu label="Add filter" onPick={(node) => builder.setRoot(node)} />
        <Button
          type="button"
          variant="subtle"
          color="gray"
          size="compact-sm"
          leftSection={<Check size={13} />}
          onClick={() => builder.setRoot(everyNode())}
        >
          Match every event
        </Button>
      </div>
    </div>
  );
};

const KIND_LABEL: Record<string, string> = {
  "core/v1/Session": "Sessions",
  "core/v1/Device": "Devices",
  "enterprise/v1/DirectoryProviderUser": "DirectoryProvider Users",
  "enterprise/v1/DirectoryProviderGroup": "DirectoryProvider Groups",
  "cordium/v1/Workspace": "Workspaces",
};

const Warnings = (props: { node?: FilterNode }) => {
  const builder = useBuilder();
  if (!props.node) return null;
  const kinds = filterKinds(props.node, builder.kinds);
  const busy = HIGH_VOLUME_KINDS.filter((kind) => !kinds || kinds.has(kind));
  const notes: { key: string; title: string; text: React.ReactNode }[] = [];
  if (!kinds) {
    notes.push({
      key: "all",
      title: "Every kind of resource is watched",
      text:
        props.node.kind === "every"
          ? "Every change of the Cluster is sent, including the frequent changes of Sessions and Devices."
          : "Nothing in this filter narrows the kinds, so the Cluster reads the changes of every kind to evaluate it. Combine it with a Resource or an Event type filter under All to read less.",
    });
  } else if (busy.length > 0) {
    notes.push({
      key: "busy",
      title: "Frequent changes",
      text: (
        <>
          {busy.map((kind) => KIND_LABEL[kind] ?? kind).join(", ")} change
          often. Narrow them by name, labels or operation, or expect many
          deliveries.
        </>
      ),
    });
  }
  if (notes.length === 0) return null;
  return (
    <div className="flex flex-col gap-1.5">
      {notes.map((note) => (
        <p
          key={note.key}
          role="note"
          className="flex items-start gap-2 rounded-lg border border-blue-100 bg-blue-50/50 px-3 py-2 text-micro leading-4 text-slate-700"
        >
          <Info size={12} className="mt-0.5 shrink-0 text-blue-700" />
          <span>
            <span className="font-semibold text-slate-800">{note.title}.</span>{" "}
            {note.text}
          </span>
        </p>
      ))}
    </div>
  );
};

const singleScope = (
  node: FilterNode | undefined,
  kinds: ResourceKind[],
): ResourceKind | undefined => {
  if (!node) return undefined;
  const scoped = filterKinds(node, kinds);
  if (!scoped || scoped.size !== 1) return undefined;
  const [key] = [...scoped];
  const index = key.lastIndexOf("/");
  return { apiVersion: key.slice(0, index), kind: key.slice(index + 1) };
};

const FilterBuilder = (props: {
  value?: Filter;
  eventTypes: EnterpriseP.NotificationEventType[];
  onChange: (filter?: Filter) => void;
}) => {
  const [node, setNode] = React.useState<FilterNode | undefined>(() =>
    parseFilter(props.value),
  );
  const received = React.useRef(props.value);

  React.useEffect(() => {
    const value = props.value;
    if (
      received.current &&
      value &&
      EnterpriseP.Notification_Spec_Filter.equals(received.current, value)
    ) {
      return;
    }
    if (!received.current && !value) return;
    received.current = value;
    setNode(parseFilter(value));
  }, [props.value]);

  const kinds = React.useMemo(
    () => getResourceKinds(props.eventTypes),
    [props.eventTypes],
  );

  const setRoot = (next?: FilterNode) => {
    setNode(next);
    const compiled = next ? compileFilter(next) : undefined;
    received.current = compiled;
    props.onChange(
      compiled
        ? EnterpriseP.Notification_Spec_Filter.clone(compiled)
        : undefined,
    );
  };

  const ctx: Ctx = {
    root: node,
    kinds,
    eventTypes: props.eventTypes,
    scope: singleScope(node, kinds),
    setRoot,
    update: (key, next) => {
      if (node?.key === key) {
        setRoot(next);
        return;
      }
      let updated = replaceNode(node, key, next);
      if (
        updated?.kind === "group" &&
        updated.children.length === 0 &&
        node?.kind === "group" &&
        node.children.length > 0 &&
        !next
      ) {
        updated = undefined;
      }
      setRoot(updated);
    },
  };

  return (
    <BuilderContext.Provider value={ctx}>
      <div
        className="@container flex min-w-0 flex-col gap-3"
        data-filter-builder
      >
        {!node ? (
          <EmptyState />
        ) : node.kind === "group" ? (
          <GroupView node={node} depth={0} />
        ) : (
          <div className="flex min-w-0 flex-col">
            <NodeView node={node} depth={0} />
            <AddBar />
          </div>
        )}
        <Warnings node={node} />
      </div>
    </BuilderContext.Provider>
  );
};

export default FilterBuilder;
