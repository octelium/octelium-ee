import * as RiskP from "@/apis/riskv1/riskv1";
import EmptyState from "@/components/EmptyState";
import Meta from "@/components/Meta";
import RpcError from "@/components/RpcError";
import { twMerge } from "@/lib/utils";
import {
  Button,
  MultiSelect,
  Pagination,
  SegmentedControl,
} from "@mantine/core";
import { CheckCheck, RefreshCw, X } from "lucide-react";
import * as React from "react";
import { Outlet, useLocation, useNavigate } from "react-router";
import {
  CATEGORIES,
  CATEGORY_META,
  plural,
  REVIEW_META,
  SEVERITIES,
  SEVERITY_META,
} from "../common";
import { useDetections, useDetectionSummary } from "../queries";
import {
  DETECTIONS_PATH,
  getListOptions,
  getListSearch,
  getPage,
  getReviewStates,
  INBOX_PAGE_SIZE,
  REF_FILTERS,
} from "./filters";
import { ReviewModal } from "./ReviewModal";
import { DetectionTable } from "./shared";

const FACET_SECONDS = 7 * 24 * 3600;

const Facet = (props: {
  title: string;
  items: RiskP.GetDetectionSummaryResponse_RefCount[];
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
        title="Raised in the last 7 days, whatever the other filters"
      >
        {props.title} <span className="font-normal">(7 days)</span>
      </span>
      {props.items.slice(0, 5).map((item) => {
        const name = item.ref?.name ?? "";
        const active = props.value === name;
        return (
          <button
            key={item.ref?.uid || name}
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
            <span className="truncate">{name}</span>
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
  const review = params.get("review") ?? "";
  const reviewStates = getReviewStates(review);
  const query = useDetections(options, { live: true });
  const summary = useDetectionSummary(FACET_SECONDS, reviewStates);
  const [selected, setSelected] = React.useState<Set<string>>(new Set());
  const [reviewing, setReviewing] = React.useState(false);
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
  const isFiltered =
    refs.length > 0 || params.has("severities[]") || params.has("categories[]");
  const tabs = [
    { value: "", label: "To review" },
    { value: "reviewed", label: "Reviewed" },
    { value: "all", label: "All" },
    ...(review &&
    review !== "reviewed" &&
    review !== "all" &&
    reviewStates.length === 1
      ? [{ value: review, label: REVIEW_META[reviewStates[0]].label }]
      : []),
  ];

  return (
    <>
      <div className="flex w-full flex-col gap-3 pb-8">
        <Meta title="Detections" />
        <section className="flex flex-col gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <SegmentedControl
              size="xs"
              aria-label="Review"
              value={tabs.some((tab) => tab.value === review) ? review : ""}
              data={tabs}
              onChange={(value) => setParam("review", value || undefined)}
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
              className="w-56"
              aria-label="Categories"
              placeholder={options.categories.length ? "" : "Any category"}
              clearable
              data={CATEGORIES.map((item) => ({
                value: RiskP.DetectionRule_Spec_Category[item],
                label: CATEGORY_META[item].label,
              }))}
              value={options.categories.map(
                (item) => RiskP.DetectionRule_Spec_Category[item],
              )}
              onChange={(value) => setList("categories[]", value)}
            />
            <span className="ml-auto flex items-center gap-2 text-xs text-slate-500">
              {query.data && plural(totalCount, "Detection")}
              <Button
                variant="subtle"
                color="gray"
                size="compact-xs"
                aria-label="Refresh"
                loading={query.isFetching && !query.isLoading}
                onClick={() => {
                  query.refetch();
                  summary.refetch();
                }}
              >
                <RefreshCw size={13} />
              </Button>
            </span>
          </div>
          {refs.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {refs.map((filter) => (
                <span
                  key={filter.key}
                  className="inline-flex max-w-full items-center gap-1 rounded-md border border-slate-200 bg-slate-50 py-0.5 pl-2 pr-1 text-micro text-slate-700"
                >
                  <span className="text-slate-500">{filter.label}:</span>
                  <span className="truncate font-semibold">
                    {params.get(filter.key)}
                  </span>
                  <button
                    type="button"
                    aria-label={`Remove the ${filter.label} filter`}
                    className="cursor-pointer rounded p-0.5 text-slate-500 outline-none hover:bg-slate-200 focus-visible:ring-2 focus-visible:ring-slate-400"
                    onClick={() => setParam(filter.key)}
                  >
                    <X size={11} />
                  </button>
                </span>
              ))}
            </div>
          )}
          <Facet
            title="Top Users"
            items={summary.data?.topUsers ?? []}
            value={params.get("userRef.name")}
            onPick={(name) => setParam("userRef.name", name)}
          />
          <Facet
            title="Top rules"
            items={summary.data?.topDetectionRules ?? []}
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
                leftSection={<CheckCheck size={12} />}
                onClick={() => setReviewing(true)}
              >
                Review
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
              review === "" && !isFiltered
                ? "Nothing to review"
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
        {reviewing && (
          <ReviewModal
            items={selectedItems}
            onClose={() => setReviewing(false)}
            onDone={() => setSelected(new Set())}
          />
        )}
      </div>
      <Outlet />
    </>
  );
};

export default Inbox;
