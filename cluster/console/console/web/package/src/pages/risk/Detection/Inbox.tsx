import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ListDetectionTopRequest_Dimension as Dimension,
  ListDetectionTopResponse_Item,
} from "@/apis/visibilityv1/risk/vriskv1";
import EmptyState from "@/components/EmptyState";
import Meta from "@/components/Meta";
import RpcError from "@/components/RpcError";
import { twMerge } from "@/lib/utils";
import {
  Button,
  Checkbox,
  MultiSelect,
  Pagination,
  Popover,
  SegmentedControl,
  Select,
} from "@mantine/core";
import {
  ArrowDownWideNarrow,
  ClipboardCheck,
  ListFilter,
  Plus,
  RefreshCw,
  X,
} from "lucide-react";
import * as React from "react";
import { Outlet, useLocation, useNavigate } from "react-router";
import {
  DETECTION_STATE_META,
  DETECTION_STATES,
  DetectionState,
  plural,
  SEVERITIES,
  SEVERITY_META,
  TRIAGE_STATUS_META,
  VERDICT_META,
  VERDICTS,
  Verdict,
} from "../common";
import { MitreTechniquesInput } from "../MitreTechniques";
import { useDetections, useDetectionTop } from "../queries";
import { SearchInput } from "../SearchInput";
import {
  DETECTION_RANGES,
  DETECTION_SORTS,
  DETECTIONS_PATH,
  FLAG_FILTERS,
  getListOptions,
  getListSearch,
  getMode,
  getPage,
  getRange,
  getSort,
  getTriageStatuses,
  INBOX_PAGE_SIZE,
  MODE_FILTERS,
  rangeLabel,
  REF_FILTERS,
} from "./filters";
import { CreateDetectionModal } from "./CreateModal";
import { MAX_TRIAGE, TriageModal } from "./TriageModal";
import { DetectionTable } from "./shared";

const FACET_MINUTES = 7 * 24 * 60;

const Facet = (props: {
  title: string;
  items: ListDetectionTopResponse_Item[];
  value: string | null;
  onPick: (name?: string) => void;
}) => {
  if (props.items.length === 0) return null;
  return (
    <div
      className="flex min-w-0 flex-wrap items-center gap-1.5"
      role="group"
      aria-label={props.title}
    >
      <span
        className="shrink-0 text-micro font-semibold text-slate-500"
        title="Matched in the last 7 days, whatever the other filters"
      >
        {props.title} <span className="font-normal">(7 days)</span>
      </span>
      {props.items.map((item) => {
        const name = item.ref?.name ?? "";
        const active = props.value === name;
        return (
          <button
            key={item.key}
            type="button"
            aria-pressed={active}
            onClick={() => props.onPick(active ? undefined : name)}
            className={twMerge(
              "inline-flex max-w-56 cursor-pointer items-center gap-1.5 rounded-full border px-2 py-0.5 text-micro font-semibold outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-slate-400",
              active
                ? "border-slate-900 bg-slate-900 text-white"
                : "border-slate-200 bg-white text-slate-700 hover:border-slate-300 hover:bg-slate-50",
            )}
          >
            <span className="truncate" title={name}>
              {item.displayName || name}
            </span>
            <span
              className={twMerge("tabular-nums", !active && "text-slate-500")}
            >
              {item.count.toLocaleString()}
            </span>
          </button>
        );
      })}
    </div>
  );
};

const FilterChip = (props: {
  name: string;
  children: React.ReactNode;
  onRemove: () => void;
}) => (
  <span className="inline-flex max-w-full items-center gap-1 rounded-md border border-slate-200 bg-slate-50 py-0.5 pl-2 pr-1 text-micro text-slate-700">
    {props.children}
    <button
      type="button"
      aria-label={`Remove the ${props.name} filter`}
      className="cursor-pointer rounded p-0.5 text-slate-500 outline-none hover:bg-slate-200 focus-visible:ring-2 focus-visible:ring-slate-400"
      onClick={props.onRemove}
    >
      <X size={11} />
    </button>
  </span>
);

const Inbox = () => {
  const location = useLocation();
  const navigate = useNavigate();
  const search = getListSearch({
    pathname: location.pathname,
    search: location.search,
    returnTo: (location.state as { returnTo?: unknown } | null)?.returnTo,
  });
  const params = React.useMemo(() => new URLSearchParams(search), [search]);
  const options = React.useMemo(() => getListOptions(params), [params]);
  const status = params.get("triage");
  const triage = status === "CLOSED" ? "closed" : status ?? "";
  const triageStatuses = getTriageStatuses(triage);
  const range = getRange(params);
  const query = useDetections(options, { live: true, minutes: range });
  const topUsers = useDetectionTop(
    Dimension.USER,
    FACET_MINUTES,
    triageStatuses,
    options.modes,
  );
  const topRules = useDetectionTop(
    Dimension.DETECTION_RULE,
    FACET_MINUTES,
    triageStatuses,
    options.modes,
  );
  const [selected, setSelected] = React.useState<Set<string>>(new Set());
  const [creating, setCreating] = React.useState(false);
  const [triaging, setTriaging] = React.useState(false);
  const latestParams = React.useRef(params);

  React.useEffect(() => {
    latestParams.current = params;
  }, [params]);
  React.useEffect(() => setSelected(new Set()), [search]);

  const update = (
    change: (next: URLSearchParams) => void,
    keepPage = false,
  ) => {
    const next = new URLSearchParams(latestParams.current);
    change(next);
    if (!keepPage) next.delete("page");
    latestParams.current = next;
    const value = next.toString();
    navigate(`${DETECTIONS_PATH}${value ? `?${value}` : ""}`, {
      replace: true,
    });
  };
  const setParam = (key: string, value?: string, keepPage?: boolean) =>
    update(
      (next) => (value ? next.set(key, value) : next.delete(key)),
      keepPage,
    );
  const setList = (key: string, values: string[]) =>
    update((next) => {
      next.delete(key);
      values.forEach((value) => next.append(key, value));
    });

  const items = query.data?.items ?? [];
  const selectedItems = items.filter((item) =>
    selected.has(item.metadata!.uid),
  );
  const totalCount = query.data?.listResponseMeta?.totalCount ?? 0;
  const totalPages = Math.max(1, Math.ceil(totalCount / INBOX_PAGE_SIZE));
  const refs = REF_FILTERS.filter((filter) => !!params.get(filter.key));
  const flags = FLAG_FILTERS.filter((filter) => params.get(filter.key) === "true");
  const isFiltered =
    !!range ||
    !!getMode(params) ||
    refs.length > 0 ||
    flags.length > 0 ||
    !!params.get("query") ||
    params.has("severities[]") ||
    params.has("states[]") ||
    params.has("verdicts[]") ||
    params.has("mitreTechniqueIDs[]");
  const tabs = [
    { value: "", label: "To triage" },
    { value: "closed", label: "Closed" },
    { value: "all", label: "All" },
    ...(triage &&
    triage !== "closed" &&
    triage !== "all" &&
    triageStatuses.length === 1
      ? [{ value: triage, label: TRIAGE_STATUS_META[triageStatuses[0]].label }]
      : []),
  ];

  return (
    <>
      <div className="flex w-full flex-col gap-3 pb-8">
        <Meta title="Detections" />
        <section className="flex flex-col gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <SearchInput
              label="Search the Detections"
              placeholder="User, Session, Service, IP or rule"
              value={params.get("query") ?? ""}
              onChange={(value) => setParam("query", value || undefined)}
            />
            <SegmentedControl
              size="xs"
              aria-label="Triage"
              value={tabs.some((tab) => tab.value === triage) ? triage : ""}
              data={tabs}
              onChange={(value) => setParam("triage", value || undefined)}
            />
            <Select
              size="xs"
              className="w-32"
              aria-label="Mode"
              allowDeselect={false}
              data={MODE_FILTERS}
              value={getMode(params)}
              onChange={(value) => setParam("mode", value || undefined)}
            />
            <MultiSelect
              size="xs"
              className="w-44"
              aria-label="States"
              placeholder={options.states.length ? "" : "Any state but Retracted"}
              clearable
              data={DETECTION_STATES.map((item) => ({
                value: DetectionState[item],
                label: DETECTION_STATE_META[item].label,
              }))}
              value={options.states.map((item) => DetectionState[item])}
              onChange={(value) => setList("states[]", value)}
            />
            <MultiSelect
              size="xs"
              className="w-52"
              aria-label="Severities"
              placeholder={options.severities.length ? "" : "Any severity"}
              clearable
              data={SEVERITIES.map((item) => ({
                value: RiskP.Severity[item],
                label: SEVERITY_META[item].label,
              }))}
              value={options.severities.map((item) => RiskP.Severity[item])}
              onChange={(value) => setList("severities[]", value)}
            />
            <MultiSelect
              size="xs"
              className="w-48"
              aria-label="Verdicts"
              placeholder={options.verdicts.length ? "" : "Any verdict"}
              clearable
              data={VERDICTS.map((item) => ({
                value: Verdict[item],
                label: VERDICT_META[item].label,
              }))}
              value={options.verdicts.map((item) => Verdict[item])}
              onChange={(value) => setList("verdicts[]", value)}
            />
            <Select
              size="xs"
              className="w-36"
              aria-label="First match"
              placeholder="Any time"
              clearable
              data={[
                ...DETECTION_RANGES,
                ...(range && !DETECTION_RANGES.includes(range) ? [range] : []),
              ].map((minutes) => ({
                value: `${minutes}`,
                label: `Last ${rangeLabel(minutes)}`,
              }))}
              value={range ? `${range}` : null}
              onChange={(value) => setParam("range", value ?? undefined)}
            />
            <MitreTechniquesInput
              size="xs"
              className="w-56"
              ariaLabel="ATT&CK techniques"
              placeholder="Any ATT&CK technique"
              value={options.mitreTechniqueIDs}
              onChange={(value) => setList("mitreTechniqueIDs[]", value)}
            />
            <Popover position="bottom-end" width={260} withinPortal>
              <Popover.Target>
                <Button
                  variant="default"
                  size="xs"
                  leftSection={<ListFilter size={13} />}
                >
                  More filters{flags.length > 0 && ` (${flags.length})`}
                </Button>
              </Popover.Target>
              <Popover.Dropdown>
                <div className="flex flex-col gap-3">
                  {FLAG_FILTERS.map((filter) => (
                    <Checkbox
                      key={filter.key}
                      size="xs"
                      label={filter.label}
                      checked={params.get(filter.key) === "true"}
                      onChange={(event) =>
                        setParam(
                          filter.key,
                          event.currentTarget.checked ? "true" : undefined,
                        )
                      }
                    />
                  ))}
                </div>
              </Popover.Dropdown>
            </Popover>
            <Select
              size="xs"
              className="w-40"
              aria-label="Sort by"
              leftSection={<ArrowDownWideNarrow size={13} />}
              allowDeselect={false}
              data={DETECTION_SORTS}
              value={getSort(params)}
              onChange={(value) => setParam("sort", value || undefined)}
            />
            <span className="ml-auto flex items-center gap-2 text-xs text-slate-500">
              {query.data && plural(totalCount, "Detection")}
              <Button
                size="compact-xs"
                color="ink"
                leftSection={<Plus size={12} />}
                onClick={() => setCreating(true)}
              >
                Create Detection
              </Button>
              <Button
                variant="subtle"
                color="gray"
                size="compact-xs"
                aria-label="Refresh"
                loading={query.isFetching && !query.isLoading}
                onClick={() => {
                  query.refetch();
                  topUsers.refetch();
                  topRules.refetch();
                }}
              >
                <RefreshCw size={13} />
              </Button>
            </span>
          </div>
          {(refs.length > 0 || flags.length > 0) && (
            <div className="flex flex-wrap items-center gap-1.5">
              {flags.map((filter) => (
                <FilterChip
                  key={filter.key}
                  name={filter.label}
                  onRemove={() => setParam(filter.key)}
                >
                  <span className="font-semibold">{filter.label}</span>
                </FilterChip>
              ))}
              {refs.map((filter) => (
                <FilterChip
                  key={filter.key}
                  name={filter.label}
                  onRemove={() =>
                    update((next) => {
                      next.delete(filter.key);
                      if (filter.key === "entityRef.name") next.delete("entityRef.kind");
                    })
                  }
                >
                  <span className="text-slate-500">{filter.label}:</span>
                  <span className="truncate font-semibold">
                    {params.get(filter.key)}
                  </span>
                </FilterChip>
              ))}
            </div>
          )}
          <Facet
            title="Top Users"
            items={topUsers.data?.items ?? []}
            value={params.get("userRef.name")}
            onPick={(name) => setParam("userRef.name", name)}
          />
          <Facet
            title="Top rules"
            items={topRules.data?.items ?? []}
            value={params.get("detectionRuleRef.name")}
            onPick={(name) => setParam("detectionRuleRef.name", name)}
          />
        </section>

        {selectedItems.length > 0 && (
          <div
            role="status"
            className="sticky top-2 z-10 flex flex-wrap items-center gap-2 rounded-xl border border-slate-900 bg-slate-900 px-4 py-2 text-xs text-white shadow-card"
          >
            <span className="font-semibold">
              {plural(selectedItems.length, "Detection")} selected
            </span>
            <span className="ml-auto flex items-center gap-2">
              <Button
                size="compact-xs"
                variant="default"
                onClick={() => setSelected(new Set())}
              >
                Clear
              </Button>
              <Button
                size="compact-xs"
                variant="default"
                leftSection={<ClipboardCheck size={12} />}
                disabled={selectedItems.length > MAX_TRIAGE}
                onClick={() => setTriaging(true)}
              >
                Triage
              </Button>
            </span>
          </div>
        )}

        {query.isError && <RpcError error={query.error} />}
        {query.isLoading && (
          <div className="h-64 animate-pulse rounded-xl bg-slate-100" />
        )}
        {query.data && items.length === 0 && (
          <EmptyState
            title={
              triage === "" && !isFiltered
                ? "Nothing to triage"
                : "No Detection matches the filters"
            }
          />
        )}
        {items.length > 0 && (
          <DetectionTable
            items={items}
            emptyLabel=""
            returnTo={`${DETECTIONS_PATH}${search}`}
            selection={{
              isSelected: (item) => selected.has(item.metadata!.uid),
              onToggle: (item) =>
                setSelected((prev) => {
                  const next = new Set(prev);
                  if (!next.delete(item.metadata!.uid))
                    next.add(item.metadata!.uid);
                  return next;
                }),
              onToggleAll: () =>
                setSelected(
                  selectedItems.length === items.length
                    ? new Set()
                    : new Set(items.map((item) => item.metadata!.uid)),
                ),
            }}
          />
        )}
        {totalPages > 1 && (
          <Pagination
            className="self-center"
            size="sm"
            total={totalPages}
            value={getPage(params) + 1}
            onChange={(value) =>
              setParam("page", value > 1 ? `${value - 1}` : undefined, true)
            }
          />
        )}
        {creating && <CreateDetectionModal onClose={() => setCreating(false)} />}
        {triaging && (
          <TriageModal
            items={selectedItems}
            onClose={() => setTriaging(false)}
            onDone={() => setSelected(new Set())}
          />
        )}
      </div>
      <Outlet />
    </>
  );
};

export default Inbox;
