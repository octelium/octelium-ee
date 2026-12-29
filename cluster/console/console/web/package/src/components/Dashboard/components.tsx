import { Timestamp } from "@/apis/google/protobuf/timestamp";
import {
  registerAgentSection,
  useAgentAsk,
  type PinnedContext,
} from "@/components/AgentDock/context";
import Sparkline from "@/components/Charts/Sparkline";
import PeriodSelector from "@/components/LogWidget/PeriodSelector";
import RefreshButton from "@/components/RefreshButton";
import {
  PageActions,
  usePageDetails,
  usePageDetailsValue,
} from "@/components/PageHeader/context";
import { useInView } from "@/hooks/use-in-view";
import { deltaPct, periodLabel } from "@/utils/visibility";
import { ActionIcon, Menu, Switch, Tooltip } from "@mantine/core";
import { useIsFetching, useQueryClient } from "@tanstack/react-query";
import {
  ArrowUpRight,
  ChevronsDownUp,
  Ellipsis,
  EyeOff,
  Link2,
  LucideIcon,
  Minus,
  SlidersHorizontal,
  Sparkles,
  TrendingDown,
  TrendingUp,
} from "lucide-react";
import * as React from "react";
import { Link, useLocation } from "react-router";
import { notifications } from "@mantine/notifications";
import { twMerge } from "@/lib/utils";
import { snapshotSection } from "./snapshot";
import {
  compact,
  dashboardQueryFilters,
  DashboardVisibilityContext,
  exact,
} from "./utils";
import { useWidget } from "./widget";

export const PILL =
  "inline-flex shrink-0 items-center gap-1 rounded-full border px-1.5 py-px text-micro font-semibold leading-[1.45]";

export type Point = { ts: Timestamp; value: number };

export const toPoints = (
  datapoints?: { timestamp?: Timestamp; count: number | bigint }[],
): Point[] =>
  (datapoints ?? [])
    .filter((item) => !!item.timestamp)
    .map((item) => ({ ts: item.timestamp!, value: Number(item.count) }));

export const seriesPoints = (
  series:
    | {
        key: string;
        datapoints: { timestamp?: Timestamp; count: number | bigint }[];
      }[]
    | undefined,
  key: string,
): Point[] => toPoints(series?.find((item) => item.key === key)?.datapoints);

export const PanelMenu = (props: { title: string; onAsk?: () => void }) => {
  const widget = useWidget();
  if (!props.onAsk && !widget) return null;

  const copyLink = async () => {
    const url = `${window.location.href.split("#")[0]}#section-${widget!.id}`;
    try {
      await navigator.clipboard.writeText(url);
      notifications.show({ message: "Link copied" });
    } catch {
      notifications.show({
        color: "red",
        message: "The link could not be copied",
      });
    }
  };

  return (
    <Menu position="bottom-end" width={220} withinPortal>
      <Menu.Target>
        <ActionIcon
          variant="subtle"
          color="gray"
          aria-label={`${props.title} actions`}
          className="opacity-0 transition-opacity duration-150 focus-visible:opacity-100 group-hover/panel:opacity-100 group-focus-within/panel:opacity-100 data-[expanded]:opacity-100 [@media(hover:none)]:opacity-100"
        >
          <Ellipsis size={15} />
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown>
        {props.onAsk && (
          <Menu.Item leftSection={<Sparkles size={14} />} onClick={props.onAsk}>
            Ask the agent about this
          </Menu.Item>
        )}
        {widget && (
          <>
            <Menu.Item
              leftSection={<Link2 size={14} />}
              onClick={() => void copyLink()}
            >
              Copy link
            </Menu.Item>
            <Menu.Divider />
            {!widget.locked && (
              <>
                <Menu.Item
                  leftSection={<ChevronsDownUp size={14} />}
                  onClick={widget.collapse}
                >
                  Collapse section
                </Menu.Item>
                <Menu.Item
                  leftSection={<EyeOff size={14} />}
                  onClick={widget.hide}
                >
                  Hide section
                </Menu.Item>
              </>
            )}
            <Menu.Item
              leftSection={<SlidersHorizontal size={14} />}
              onClick={widget.customize}
            >
              Customize page…
            </Menu.Item>
          </>
        )}
      </Menu.Dropdown>
    </Menu>
  );
};

export const useAgentSection = (title: string, description?: string) => {
  const ref = React.useRef<HTMLElement>(null);
  const widget = useWidget();
  const details = usePageDetailsValue();
  const { pathname, search } = useLocation();
  const { available, ask } = useAgentAsk();
  const widgetID = widget?.id;

  const pinned = React.useCallback(
    (): PinnedContext => ({
      label: title,
      items: ref.current
        ? [
            snapshotSection(ref.current, {
              id: widgetID,
              title,
              description,
              path: `${pathname}${search}`,
              details,
            }),
          ]
        : [],
    }),
    [title, description, widgetID, pathname, search, details],
  );

  React.useEffect(() => {
    if (!available || !ref.current) return;
    return registerAgentSection(ref.current, pinned);
  }, [available, pinned]);

  return {
    ref,
    onAsk: available ? () => ask({ pinned: pinned(), fresh: true }) : undefined,
  };
};

export const Panel = (props: {
  icon: LucideIcon;
  title: string;
  description?: string;
  to?: string;
  toLabel?: string;
  actions?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) => {
  const Icon = props.icon;
  const { ref, onAsk } = useAgentSection(props.title, props.description);

  return (
    <section
      ref={ref}
      data-agent-section=""
      className={twMerge(
        "group/panel overflow-hidden rounded-xl border border-slate-200 bg-white",
        props.className,
      )}
    >
      <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2.5 border-b border-slate-100 px-4 py-3.5 sm:px-5">
        <div className="flex min-w-0 items-center gap-3">
          <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-slate-200 bg-slate-50 text-slate-500">
            <Icon size={15} strokeWidth={2.2} />
          </span>
          <div className="min-w-0">
            <h2 className="truncate text-body font-semibold text-slate-800">
              {props.title}
            </h2>
            {props.description && (
              <p className="truncate text-micro font-normal text-slate-500">
                {props.description}
              </p>
            )}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          {props.actions}
          {props.to && (
            <Link
              to={props.to}
              className="group inline-flex items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 py-1.5 text-micro font-semibold text-slate-600 outline-none transition-colors duration-150 hover:border-slate-300 hover:text-slate-900 focus-visible:ring-2 focus-visible:ring-slate-400"
            >
              {props.toLabel ?? "Open"}
              <ArrowUpRight
                size={12}
                strokeWidth={2.5}
                className="transition-transform duration-150 group-hover:-translate-y-0.5 group-hover:translate-x-0.5"
              />
            </Link>
          )}
          <PanelMenu title={props.title} onAsk={onAsk} />
        </div>
      </header>

      <div className="px-4 py-4 sm:px-5 sm:py-5">{props.children}</div>
    </section>
  );
};

export const PanelSkeleton = (props: { height: number }) => (
  <div
    aria-hidden="true"
    className="w-full motion-safe:animate-pulse rounded-xl border border-slate-200 bg-slate-50/70"
    style={{ height: props.height }}
  />
);

export const Deferred = (props: {
  height?: number;
  eager?: boolean;
  children: React.ReactNode;
}) => {
  const { ref, inView } = useInView<HTMLDivElement>(false, props.eager);
  const [mounted, setMounted] = React.useState(props.eager ?? false);
  const height = props.height ?? 280;

  React.useEffect(() => {
    if (inView) setMounted(true);
  }, [inView]);

  return (
    <div ref={ref}>
      {inView || mounted ? (
        <DashboardVisibilityContext.Provider value={inView}>
          {props.children}
        </DashboardVisibilityContext.Provider>
      ) : (
        <PanelSkeleton height={height} />
      )}
    </div>
  );
};

export const Trend = (props: {
  cur: number;
  prev: number;
  upIsGood: boolean;
  rangeLabel: string;
}) => {
  const change = deltaPct(props.cur, props.prev);

  if (props.prev === 0 && props.cur === 0) {
    return (
      <span className="inline-flex items-center gap-1 text-micro font-normal text-slate-500">
        <Minus size={10} strokeWidth={2.5} />
        No activity
      </span>
    );
  }

  if (change === 0) {
    return (
      <span className="inline-flex items-center gap-1 text-micro font-normal text-slate-500">
        <Minus size={10} strokeWidth={2.5} />
        Flat
      </span>
    );
  }

  const up = change === null ? props.cur > props.prev : change > 0;
  const favorable = up === props.upIsGood;
  const Icon = up ? TrendingUp : TrendingDown;

  return (
    <span
      className={twMerge(
        "inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-micro font-semibold tabular-nums",
        favorable ? "bg-emerald-50 text-emerald-700" : "bg-red-50 text-red-700",
      )}
      title={`${exact(props.cur)} now vs ${exact(props.prev)} in the previous ${props.rangeLabel}`}
    >
      <Icon size={10} strokeWidth={2.5} />
      {change === null ? (
        <>
          New · {up ? "+" : ""}{exact(props.cur - props.prev)}
        </>
      ) : (
        <>
          {up ? "+" : ""}{change}%
        </>
      )}
    </span>
  );
};

const ProportionBar = (props: {
  value: number;
  total: number;
  label: string;
  color: string;
}) => {
  const share = props.total === 0 ? 0 : (props.value / props.total) * 100;

  return (
    <div className="flex h-10 flex-col justify-center gap-1.5">
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-slate-100">
        <span
          className="block h-full rounded-full transition-[width] duration-300"
          style={{
            width: `${Math.max(share, props.value > 0 ? 3 : 0)}%`,
            backgroundColor: props.color,
          }}
        />
      </div>
      <span className="text-micro font-normal tabular-nums text-slate-500">
        {Math.round(share)}% {props.label}
      </span>
    </div>
  );
};

export const StatTile = (props: {
  label: string;
  value: number;
  valueLabel?: string;
  badge?: string;
  footer: React.ReactNode;
  trend?: { cur: number; prev: number; upIsGood: boolean; rangeLabel: string };
  isTrendBelow?: boolean;
  points?: Point[];
  bar?: { value: number; total: number; label: string };
  color: string;
  to?: string;
  isLoading?: boolean;
  isError?: boolean;
  hasData?: boolean;
}) => {
  const unavailable = props.isError && !props.hasData;
  const Wrap = props.to ? Link : "div";
  const trend = !unavailable && props.trend && (
    <Trend
      cur={props.trend.cur}
      prev={props.trend.prev}
      upIsGood={props.trend.upIsGood}
      rangeLabel={props.trend.rangeLabel}
    />
  );

  return (
    <Wrap
      to={props.to!}
      data-agent-label={props.label}
      data-agent-value={
        unavailable
          ? "unavailable"
          : props.isLoading
            ? "loading"
            : (props.valueLabel ?? String(props.value))
      }
      data-agent-previous={
        props.trend && !unavailable ? String(props.trend.prev) : undefined
      }
      className={twMerge(
        "relative flex flex-col gap-2.5 rounded-xl border border-slate-200 bg-white px-4 py-4",
        props.to &&
          "group outline-none transition-[border-color,box-shadow] duration-150 hover:border-slate-300 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400",
      )}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <span className="min-w-0 break-words text-micro font-semibold uppercase tracking-[0.08em] text-slate-500">
          {props.label}
        </span>
        {!props.isTrendBelow && trend}
      </div>

      <div className="flex items-baseline gap-2">
        {props.isLoading ? (
          <span className="block h-8 w-24 motion-safe:animate-pulse rounded bg-slate-100" />
        ) : unavailable ? (
          <span className="text-3xl font-bold leading-none text-slate-400">
            —
          </span>
        ) : (
          <span
            className="text-3xl font-bold leading-none tracking-[-0.03em] tabular-nums text-slate-900"
            title={props.valueLabel ?? exact(props.value)}
          >
            {props.valueLabel ?? compact(props.value)}
          </span>
        )}
        {!unavailable && props.badge && (
          <span className="shrink-0 rounded-full border border-slate-200 bg-slate-50 px-1.5 py-0.5 text-micro font-semibold tabular-nums text-slate-600">
            {props.badge}
          </span>
        )}
      </div>

      {!unavailable &&
        (props.bar ? (
          <ProportionBar
            value={props.bar.value}
            total={props.bar.total}
            label={props.bar.label}
            color={props.color}
          />
        ) : (
          <div className="-mx-1">
            <Sparkline
              points={props.points}
              color={props.color}
              height={40}
            />
          </div>
        ))}

      <span className="break-words text-micro font-normal text-slate-500">
        {unavailable ? "Currently unavailable" : props.footer}
      </span>
      {props.isTrendBelow && trend && <span className="mt-auto">{trend}</span>}

      {props.to && (
        <ArrowUpRight
          size={13}
          strokeWidth={2.5}
          aria-hidden="true"
          className="absolute right-3.5 bottom-3.5 text-slate-300 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
        />
      )}
    </Wrap>
  );
};

export const MiniStat = (props: {
  label: string;
  value: number;
  to?: string;
  icon?: LucideIcon;
  tone?: "default" | "positive" | "critical" | "warning";
}) => {
  const Icon = props.icon;
  const tone = props.tone ?? "default";

  const content = (
    <>
      <div className="flex items-center gap-1.5">
        {Icon && (
          <Icon
            size={12}
            strokeWidth={2.3}
            className="shrink-0 text-slate-500"
          />
        )}
        <span className="truncate text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
          {props.label}
        </span>
      </div>
      <span
        className={twMerge(
          "text-lg font-bold leading-6 tabular-nums",
          tone === "positive" && "text-emerald-700",
          tone === "critical" && "text-red-700",
          tone === "warning" && "text-amber-700",
          tone === "default" && "text-slate-800",
        )}
        title={exact(props.value)}
      >
        {compact(props.value)}
      </span>
    </>
  );

  const className =
    "flex min-w-0 flex-col gap-1 rounded-lg border border-slate-200 bg-slate-50/60 px-3 py-2.5";
  const agent = {
    "data-agent-label": props.label,
    "data-agent-value": String(props.value),
  };

  if (!props.to) {
    return (
      <div className={className} {...agent}>
        {content}
      </div>
    );
  }

  return (
    <Link
      to={props.to}
      {...agent}
      className={twMerge(
        className,
        "outline-none transition-colors duration-150 hover:border-slate-300 hover:bg-white focus-visible:ring-2 focus-visible:ring-slate-400",
      )}
    >
      {content}
    </Link>
  );
};

export const MiniStatGrid = (props: { children: React.ReactNode }) => (
  <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-6">
    {props.children}
  </div>
);

export const EmptyHint = (props: { children: React.ReactNode }) => (
  <div className="flex min-h-24 w-full items-center justify-center rounded-xl border border-dashed border-slate-200 bg-slate-50/60 px-4 text-center">
    <p className="text-xs font-normal text-slate-500">{props.children}</p>
  </div>
);

export const DeltaStat = (props: {
  label: string;
  value: number;
  prev?: number;
  rangeLabel: string;
  upIsGood?: boolean;
  to?: string;
  icon?: LucideIcon;
}) => {
  const Icon = props.icon;

  const content = (
    <>
      <div className="flex items-center justify-between gap-2">
        <span className="inline-flex min-w-0 items-center gap-1.5">
          {Icon && (
            <Icon
              size={12}
              strokeWidth={2.3}
              className="shrink-0 text-slate-500"
            />
          )}
          <span className="truncate text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
            {props.label}
          </span>
        </span>
        {props.prev !== undefined && (
          <Trend
            cur={props.value}
            prev={props.prev}
            upIsGood={props.upIsGood ?? true}
            rangeLabel={props.rangeLabel}
          />
        )}
      </div>

      <span
        className="text-xl font-bold leading-6 tabular-nums text-slate-900"
        title={exact(props.value)}
      >
        {compact(props.value)}
      </span>
    </>
  );

  const className =
    "flex min-w-0 flex-col gap-1.5 rounded-lg border border-slate-200 bg-white px-3 py-2.5";
  const agent = {
    "data-agent-label": props.label,
    "data-agent-value": String(props.value),
    "data-agent-previous":
      props.prev === undefined ? undefined : String(props.prev),
  };

  if (!props.to) {
    return (
      <div className={className} {...agent}>
        {content}
      </div>
    );
  }

  return (
    <Link
      to={props.to}
      {...agent}
      className={twMerge(
        className,
        "outline-none transition-[border-color,box-shadow] duration-150 hover:border-slate-300 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400",
      )}
    >
      {content}
    </Link>
  );
};

export const DeltaStatGrid = (props: { children: React.ReactNode }) => (
  <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
    {props.children}
  </div>
);

export const Breakdown = (props: {
  title: string;
  note?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) => (
  <div
    className={twMerge(
      "flex flex-col gap-2.5 rounded-lg border border-slate-200 bg-slate-50/60 px-3.5 py-3",
      props.className,
    )}
  >
    <div className="flex items-baseline justify-between gap-2">
      <span className="truncate text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
        {props.title}
      </span>
      {props.note && (
        <span className="shrink-0 text-micro font-normal tabular-nums text-slate-500">
          {props.note}
        </span>
      )}
    </div>
    {props.children}
  </div>
);

export const Meter = (props: {
  value: number;
  total: number;
  label: string;
  color: string;
}) => {
  const share = props.total === 0 ? 0 : (props.value / props.total) * 100;

  return (
    <div className="flex items-center gap-3">
      <span className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-slate-200">
        <span
          className="block h-full rounded-full transition-[width] duration-300"
          style={{
            width: `${Math.max(share, props.value > 0 ? 2 : 0)}%`,
            backgroundColor: props.color,
          }}
        />
      </span>
      <span className="shrink-0 text-micro font-semibold tabular-nums text-slate-600">
        {Math.round(share)}% {props.label}
      </span>
    </div>
  );
};

export type InventoryAttention = {
  label: string;
  value: number;
  tone?: "critical" | "warning";
};

export type InventoryEntry = {
  kind: string;
  label: string;
  to?: string;
  icon: LucideIcon;
  total: number;
  created?: number;
  attention?: InventoryAttention[];
  unavailable?: boolean;
};

const InventoryCard = (props: {
  entry: InventoryEntry;
  isLoading: boolean;
  rangeLabel: string;
}) => {
  const { entry } = props;
  const Icon = entry.icon;
  const attention = (entry.attention ?? []).filter((item) => item.value > 0);
  const Wrap = entry.to ? Link : "div";

  return (
    <Wrap
      to={entry.to!}
      data-agent-label={entry.label}
      data-agent-value={
        entry.unavailable
          ? "unavailable"
          : props.isLoading
            ? "loading"
            : String(entry.total)
      }
      className={twMerge(
        "flex min-w-0 flex-col gap-2 rounded-xl border border-slate-200 bg-white px-3.5 py-3",
        entry.to &&
          "outline-none transition-[border-color,box-shadow] duration-150 hover:border-slate-300 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400",
      )}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="inline-flex min-w-0 items-center gap-2">
          <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-slate-200 bg-slate-50 text-slate-500">
            <Icon size={12} strokeWidth={2.2} />
          </span>
          <span className="truncate text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
            {entry.label}
          </span>
        </span>

        {!entry.unavailable &&
          entry.created !== undefined &&
          entry.created > 0 && (
            <span
              className="shrink-0 rounded-full border border-emerald-200 bg-emerald-50 px-1.5 py-px text-micro font-semibold tabular-nums text-emerald-700"
              title={`${exact(entry.created)} created in the last ${props.rangeLabel}`}
            >
              +{compact(entry.created)}
            </span>
          )}
      </div>

      {props.isLoading ? (
        <span className="block h-6 w-14 motion-safe:animate-pulse rounded bg-slate-100" />
      ) : entry.unavailable ? (
        <span className="text-2xl font-bold leading-none text-slate-400">
          —
        </span>
      ) : (
        <span
          className="text-2xl font-bold leading-none tracking-[-0.03em] tabular-nums text-slate-900"
          title={exact(entry.total)}
        >
          {compact(entry.total)}
        </span>
      )}

      {entry.unavailable ? (
        <span className="text-micro font-normal text-slate-500">
          Currently unavailable
        </span>
      ) : attention.length > 0 ? (
        <span className="flex flex-wrap gap-1">
          {attention.map((item) => (
            <span
              key={item.label}
              className={twMerge(
                "inline-flex items-center gap-1 rounded-full border px-1.5 py-px text-micro font-semibold tabular-nums",
                item.tone === "critical"
                  ? "border-red-200 bg-red-50 text-red-700"
                  : "border-amber-200 bg-amber-50 text-amber-700",
              )}
            >
              {item.label}
              {compact(item.value)}
            </span>
          ))}
        </span>
      ) : (
        <span className="text-micro font-normal text-slate-500">
          Nothing pending
        </span>
      )}
    </Wrap>
  );
};

export const InventoryRail = (props: {
  entries: InventoryEntry[];
  isLoading: boolean;
  rangeLabel: string;
}) => (
  <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
    {props.entries.map((entry) => (
      <InventoryCard
        key={entry.kind}
        entry={entry}
        isLoading={props.isLoading}
        rangeLabel={props.rangeLabel}
      />
    ))}
  </div>
);

export const DashboardControls = (props: {
  periodMinutes: number;
  onPeriodChange: (value: number) => void;
  maxMinutes?: number;
  isInline?: boolean;
  autoRefresh: boolean;
  onAutoRefreshChange: (value: boolean) => void;
  onCustomize?: () => void;
}) => {
  const queryClient = useQueryClient();
  const fetching = useIsFetching(dashboardQueryFilters);
  usePageDetails({ "Time range": `last ${periodLabel(props.periodMinutes)}` });

  const controls = (
    <>
      <PeriodSelector
        value={props.periodMinutes}
        onChange={props.onPeriodChange}
        maxMinutes={props.maxMinutes}
      />

      <Switch
        size="xs"
        label="Auto"
        checked={props.autoRefresh}
        onChange={(event) =>
          props.onAutoRefreshChange(event.currentTarget.checked)
        }
      />

      <RefreshButton
        label="Refresh the page"
        loading={fetching > 0}
        onClick={() => queryClient.invalidateQueries(dashboardQueryFilters)}
      />

      {props.onCustomize && (
        <Tooltip label="Customize this page" withArrow>
          <ActionIcon
            type="button"
            variant="default"
            size="sm"
            aria-label="Customize this page"
            onClick={props.onCustomize}
          >
            <SlidersHorizontal size={12} strokeWidth={2.5} />
          </ActionIcon>
        </Tooltip>
      )}
    </>
  );

  return props.isInline ? (
    <div className="flex flex-wrap items-center gap-2">{controls}</div>
  ) : (
    <PageActions>{controls}</PageActions>
  );
};
