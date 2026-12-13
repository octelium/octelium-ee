import * as CoreP from "@/apis/corev1/corev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import SelectResourceMultiple from "@/components/ResourceLayout/SelectResourceMultiple";
import SelectCountry from "@/components/SelectCountry";
import { printServiceMode } from "@/utils/pb";
import { ActionIcon, Button, Menu, MultiSelect, TagsInput, Tooltip } from "@mantine/core";
import { Plus, Trash2 } from "lucide-react";
import * as React from "react";
import {
  EVENT_KINDS,
  EVENT_KIND_META,
  FLAGS,
  FLAG_META,
  OUTCOMES,
  OUTCOME_META,
} from "../../common";
import { ChipToggles } from "../../edit";
import {
  FILTER_KEYS,
  FILTER_META,
  FilterKey,
  MAX_FILTER_ITEMS,
  USER_TYPE_LABEL,
} from "../rules";

const MODES = Object.values(CoreP.Service_Spec_Mode).filter(
  (value): value is CoreP.Service_Spec_Mode =>
    typeof value === "number" && value !== CoreP.Service_Spec_Mode.MODE_UNSET,
);

const PLACEHOLDERS: Partial<Record<FilterKey, string>> = {
  actions: "DELETE, Delete*, tools/call",
  targets: "/admin/*, secrets, core/v1/User/*",
  reasons: "POLICY_DENIED",
  sourceNetworks: "10.0.0.0/8, 192.0.2.10",
};

const DESCRIPTIONS: Partial<Record<FilterKey, string>> = {
  actions:
    "Glob patterns: * matches anything and ? one character. For instance HTTP methods, MCP methods, authentication types or API methods such as DeleteUser.",
  targets:
    "Glob patterns. For instance HTTP paths, MCP tools, LLM models, Kubernetes resources or resources such as core/v1/User/alice.",
  reasons:
    "Exact reasons: the access log reason of access Events, the failure reason of authentication Events.",
  sourceNetworks: "IP addresses or CIDRs. Press Enter or comma after each.",
  groups: "The current Groups of the Users are used, even for past Events.",
};

const StringList = (props: {
  filterKey: FilterKey;
  value: string[];
  onChange: (value: string[]) => void;
}) => (
  <TagsInput
    aria-label={FILTER_META[props.filterKey].label}
    description={DESCRIPTIONS[props.filterKey]}
    placeholder={props.value.length ? "" : PLACEHOLDERS[props.filterKey]}
    splitChars={[","]}
    acceptValueOnBlur
    maxTags={MAX_FILTER_ITEMS}
    value={props.value}
    onChange={(value) => props.onChange(value.map((item) => item.trim()).filter(Boolean))}
  />
);

const ResourceNames = (props: {
  kind: string;
  description?: string;
  value: string[];
  onChange: (value: string[]) => void;
}) => (
  <SelectResourceMultiple
    api="core"
    kind={props.kind}
    description={props.description}
    clearable
    defaultValue={props.value}
    onChange={(resources) =>
      props.onChange(resources?.map((resource) => resource.metadata!.name) ?? [])
    }
  />
);

const FacetInput = (props: {
  filterKey: FilterKey;
  filter: RiskP.EventFilter;
  kinds?: RiskP.Event_Kind[];
  onUpdate: () => void;
}) => {
  const { filter, filterKey, onUpdate } = props;
  const set = <K extends FilterKey>(key: K, value: RiskP.EventFilter[K]) => {
    filter[key] = value;
    onUpdate();
  };

  switch (filterKey) {
    case "kinds":
      return (
        <ChipToggles
          label="Log kinds"
          hideLabel
          value={filter.kinds}
          options={EVENT_KINDS.map((kind) => ({
            value: kind,
            label: EVENT_KIND_META[kind].label,
            disabled: props.kinds !== undefined && !props.kinds.includes(kind),
          }))}
          onChange={(value) => set("kinds", value)}
        />
      );
    case "outcomes":
      return (
        <ChipToggles
          label="Outcomes"
          hideLabel
          description="Access Events are allowed or denied. Authentication Events succeed or fail. Audit Events always succeed."
          value={filter.outcomes}
          options={OUTCOMES.map((outcome) => ({
            value: outcome,
            label: OUTCOME_META[outcome].label,
          }))}
          onChange={(value) => set("outcomes", value)}
        />
      );
    case "userTypes":
      return (
        <ChipToggles
          label="User types"
          hideLabel
          value={filter.userTypes}
          options={[CoreP.User_Spec_Type.HUMAN, CoreP.User_Spec_Type.WORKLOAD].map(
            (type) => ({ value: type, label: USER_TYPE_LABEL[type] }),
          )}
          onChange={(value) => set("userTypes", value)}
        />
      );
    case "modes":
      return (
        <MultiSelect
          aria-label="Service modes"
          description="Only access Events have a Service mode."
          placeholder={filter.modes.length ? "" : "HTTP, MCP, LLM / AI…"}
          searchable
          clearable
          data={MODES.map((mode) => ({ value: `${mode}`, label: printServiceMode(mode) }))}
          value={filter.modes.map((mode) => `${mode}`)}
          onChange={(value) => set("modes", value.map((mode) => Number(mode)))}
        />
      );
    case "flags":
      return (
        <MultiSelect
          aria-label="Flags"
          description="Matches Events with at least one of the flags."
          placeholder={filter.flags.length ? "" : "Guardrail denied, MCP tool error…"}
          searchable
          clearable
          data={FLAGS.map((flag) => ({ value: `${flag}`, label: FLAG_META[flag] }))}
          value={filter.flags.map((flag) => `${flag}`)}
          onChange={(value) => set("flags", value.map((flag) => Number(flag)))}
        />
      );
    case "users":
      return (
        <ResourceNames kind="User" value={filter.users} onChange={(value) => set("users", value)} />
      );
    case "groups":
      return (
        <ResourceNames
          kind="Group"
          description={DESCRIPTIONS.groups}
          value={filter.groups}
          onChange={(value) => set("groups", value)}
        />
      );
    case "services":
      return (
        <ResourceNames
          kind="Service"
          value={filter.services}
          onChange={(value) => set("services", value)}
        />
      );
    case "namespaces":
      return (
        <ResourceNames
          kind="Namespace"
          value={filter.namespaces}
          onChange={(value) => set("namespaces", value)}
        />
      );
    case "countries":
      return (
        <SelectCountry
          multiple
          label=""
          description="The country of the source IP address, when known."
          values={filter.countries}
          onUpdate={(value) => set("countries", (value as string[] | undefined) ?? [])}
        />
      );
    default:
      return (
        <StringList
          filterKey={filterKey}
          value={filter[filterKey] as string[]}
          onChange={(value) => set(filterKey, value as never)}
        />
      );
  }
};

export const FilterEdit = (props: {
  filter: RiskP.EventFilter;
  onUpdate: () => void;
  emptyLabel: string;
  kinds?: RiskP.Event_Kind[];
  addLabel?: string;
}) => {
  const { filter, onUpdate } = props;
  const [shown, setShown] = React.useState<FilterKey[]>(() =>
    FILTER_KEYS.filter((key) => (filter[key] as unknown[]).length > 0),
  );
  const active = FILTER_KEYS.filter(
    (key) => shown.includes(key) || (filter[key] as unknown[]).length > 0,
  );
  const available = FILTER_KEYS.filter((key) => !active.includes(key));

  return (
    <div className="flex min-w-0 flex-col gap-2">
      {active.length === 0 && (
        <p className="rounded-lg border border-dashed border-slate-300 bg-slate-50/60 px-3 py-2 text-xs text-slate-600">
          {props.emptyLabel}
        </p>
      )}

      {active.length > 0 && (
        <ul className="flex min-w-0 flex-col divide-y divide-slate-100 rounded-lg border border-slate-200 bg-white">
          {active.map((key, index) => (
            <li
              key={key}
              className="grid min-w-0 grid-cols-1 gap-2 px-3 py-2.5 @2xl:grid-cols-[150px_minmax(0,1fr)_auto] @2xl:items-start"
            >
              <span className="flex min-w-0 flex-col pt-0.5">
                <span className="text-xs font-semibold text-slate-800">
                  {index > 0 && (
                    <span className="mr-1 text-micro font-bold uppercase tracking-[0.06em] text-slate-400">
                      and
                    </span>
                  )}
                  {FILTER_META[key].label}
                </span>
                <span className="text-micro leading-4 text-slate-500">
                  {FILTER_META[key].hint}
                </span>
              </span>
              <div className="min-w-0">
                <FacetInput filterKey={key} filter={filter} kinds={props.kinds} onUpdate={onUpdate} />
              </div>
              <Tooltip label="Remove condition" withArrow>
                <ActionIcon
                  variant="subtle"
                  color="red"
                  size="sm"
                  className="justify-self-end"
                  aria-label={`Remove ${FILTER_META[key].label.toLowerCase()}`}
                  onClick={() => {
                    setShown((value) => value.filter((item) => item !== key));
                    filter[key] = [] as never;
                    onUpdate();
                  }}
                >
                  <Trash2 size={13} />
                </ActionIcon>
              </Tooltip>
            </li>
          ))}
        </ul>
      )}

      {available.length > 0 && (
        <Menu position="bottom-start" shadow="md" withinPortal>
          <Menu.Target>
            <Button
              variant="default"
              size="compact-sm"
              className="w-fit"
              leftSection={<Plus size={13} />}
            >
              {props.addLabel ?? "Add condition"}
            </Button>
          </Menu.Target>
          <Menu.Dropdown>
            {available.map((key) => (
              <Menu.Item
                key={key}
                onClick={() => setShown((value) => [...value, key])}
              >
                <span className="flex flex-col">
                  <span className="text-xs font-semibold text-slate-800">
                    {FILTER_META[key].label}
                  </span>
                  <span className="text-micro text-slate-500">{FILTER_META[key].hint}</span>
                </span>
              </Menu.Item>
            ))}
          </Menu.Dropdown>
        </Menu>
      )}
    </div>
  );
};
