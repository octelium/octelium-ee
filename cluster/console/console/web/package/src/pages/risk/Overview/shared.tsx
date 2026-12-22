import { Timestamp } from "@/apis/google/protobuf/timestamp";
import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { compact, exact } from "@/components/Dashboard/utils";
import { formatSeconds } from "@/components/ResourceLayout/overview";
import { twMerge } from "@/lib/utils";
import { LucideIcon } from "lucide-react";
import { Link } from "react-router";
import { SeverityBadge } from "../common";

export type TopItem = {
  key?: string;
  ref?: ObjectReference;
  displayName?: string;
  count: number;
  maxSeverity?: RiskP.Severity;
};

export const topItemName = (item: TopItem) =>
  item.ref?.name || item.key || item.ref?.uid || "Unknown";

export const waitedFor = (since?: Timestamp) =>
  since
    ? formatSeconds((Date.now() - Timestamp.toDate(since).getTime()) / 1000)
    : undefined;

export const detectionsPath = (
  params: Record<string, string | string[]>,
  periodMinutes?: number,
) => {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    for (const item of [value].flat()) search.append(key, item);
  }
  if (periodMinutes) search.set("range", `${periodMinutes}`);
  return `/risk/detections?${search}`;
};

export const TopList = (props: {
  title: string;
  icon: LucideIcon;
  items?: TopItem[];
  totalCount?: number;
  totalOther?: number;
  unit: string;
  isLoading?: boolean;
  isError?: boolean;
  emptyLabel: string;
  mono?: boolean;
  to?: (item: TopItem) => string | undefined;
}) => {
  const items = props.items ?? [];
  const max = Math.max(1, ...items.map((item) => item.count));
  const Icon = props.icon;

  return (
    <div className="flex min-w-0 flex-col gap-2 rounded-lg border border-slate-200 bg-slate-50/60 px-3.5 py-3">
      <div className="flex items-center gap-1.5">
        <Icon size={12} strokeWidth={2.3} className="shrink-0 text-slate-500" />
        <span className="truncate text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
          {props.title}
        </span>
      </div>

      {props.isLoading ? (
        <div className="flex flex-col gap-1.5">
          {[0, 1, 2].map((index) => (
            <span
              key={index}
              className="block h-8 motion-safe:animate-pulse rounded-md bg-white"
            />
          ))}
        </div>
      ) : items.length === 0 ? (
        <span className="py-3 text-center text-xs font-normal text-slate-500">
          {props.isError ? "Could not be loaded" : props.emptyLabel}
        </span>
      ) : (
        <ol className="flex flex-col gap-1">
          {items.map((item) => {
            const name = topItemName(item);
            const path = props.to?.(item);
            const content = (
              <>
                <span
                  aria-hidden="true"
                  className="absolute inset-y-0 left-0 rounded-md bg-blue-100/60 transition-[width] duration-300"
                  style={{ width: `${(item.count / max) * 100}%` }}
                />
                <span className="relative flex min-w-0 flex-1 items-center gap-2">
                  <span
                    className={twMerge(
                      "min-w-0 truncate text-xs font-semibold text-slate-700",
                      props.mono && "font-mono font-medium",
                    )}
                    title={name}
                  >
                    {item.displayName || name}
                  </span>
                  {item.displayName && item.displayName !== name && (
                    <span className="hidden min-w-0 truncate text-micro font-normal text-slate-500 sm:inline">
                      {name}
                    </span>
                  )}
                </span>
                {!!item.maxSeverity && (
                  <SeverityBadge
                    severity={item.maxSeverity}
                    className="relative shrink-0"
                  />
                )}
                <span
                  className="relative shrink-0 text-xs font-semibold tabular-nums text-slate-800"
                  title={exact(item.count)}
                >
                  {compact(item.count)}
                </span>
              </>
            );
            const className =
              "relative flex min-h-8 min-w-0 items-center gap-2 overflow-hidden rounded-md border border-slate-200 bg-white px-2.5 py-1.5";

            return (
              <li key={item.key || item.ref?.uid || name}>
                {path ? (
                  <Link
                    to={path}
                    className={twMerge(
                      className,
                      "outline-none transition-[border-color,box-shadow] duration-150 hover:border-slate-300 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400",
                    )}
                  >
                    {content}
                  </Link>
                ) : (
                  <div className={className}>{content}</div>
                )}
              </li>
            );
          })}
          {(props.totalOther ?? 0) > 0 && (
            <li className="px-1 text-micro font-normal text-slate-500">
              + {compact(props.totalOther ?? 0)} {props.unit}
              {(props.totalCount ?? 0) > items.length &&
                ` from ${compact((props.totalCount ?? 0) - items.length)} more`}
            </li>
          )}
        </ol>
      )}
    </div>
  );
};

export const DurationStats = (props: {
  value?: { p50Seconds: number; p90Seconds: number; maxSeconds: number };
}) => (
  <div className="grid grid-cols-3 gap-2">
    {[
      { label: "Median", value: props.value?.p50Seconds },
      { label: "p90", value: props.value?.p90Seconds },
      { label: "Slowest", value: props.value?.maxSeconds },
    ].map((stat) => (
      <div
        key={stat.label}
        className="flex min-w-0 flex-col gap-1 rounded-lg border border-slate-200 bg-white px-3 py-2"
      >
        <span className="text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
          {stat.label}
        </span>
        <span className="text-lg font-bold leading-6 tabular-nums text-slate-800">
          {stat.value !== undefined ? formatSeconds(stat.value) : "—"}
        </span>
      </div>
    ))}
  </div>
);
