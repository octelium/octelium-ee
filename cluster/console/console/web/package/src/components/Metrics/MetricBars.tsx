import { EmptyHint } from "@/components/Dashboard/components";
import { seriesColor, useChartColorScheme } from "@/utils/charts/palette";
import * as React from "react";
import { Link } from "react-router";
import {
  formatMetric,
  formatShare,
  humanizeValue,
  type MetricFormat,
} from "./format";

export type MetricBar = {
  key: string;
  value: number;
  name?: string;
  color?: string;
  to?: string;
};

const MetricBars = (props: {
  title: string;
  items: MetricBar[];
  total?: number;
  format?: MetricFormat;
  color?: string;
  colorOf?: (key: string) => string | undefined;
  limit?: number;
  emptyLabel?: string;
  isLoading?: boolean;
  isError?: boolean;
  hasShare?: boolean;
}) => {
  useChartColorScheme();
  const [expanded, setExpanded] = React.useState(false);
  const limit = props.limit ?? 6;
  const total =
    props.total ?? props.items.reduce((sum, item) => sum + item.value, 0);
  const largest = Math.max(...props.items.map((item) => item.value), 0);
  const visible = expanded ? props.items : props.items.slice(0, limit);

  return (
    <div className="flex min-w-0 flex-col gap-2.5">
      <h3 className="text-xs font-semibold text-slate-800">{props.title}</h3>
      {props.isLoading ? (
        <div
          role="status"
          aria-label={`Loading ${props.title}`}
          className="h-24 w-full motion-safe:animate-pulse rounded-lg bg-slate-100"
        />
      ) : props.isError ? (
        <EmptyHint>This information could not be loaded</EmptyHint>
      ) : props.items.length === 0 ? (
        <EmptyHint>
          {props.emptyLabel ?? "Nothing recorded in this time range"}
        </EmptyHint>
      ) : (
        <>
          <ul className="flex flex-col gap-2.5">
            {visible.map((item) => {
              const name = item.name ?? humanizeValue(item.key);
              const value = formatMetric(item.value, props.format ?? "count");
              return (
                <li
                  key={item.key}
                  data-agent-label={name}
                  data-agent-value={value}
                  className="flex min-w-0 flex-col gap-1"
                >
                  <div className="flex items-baseline justify-between gap-3 text-xs">
                    {item.to ? (
                      <Link
                        to={item.to}
                        className="min-w-0 truncate rounded font-normal text-slate-700 underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-slate-400"
                      >
                        {name}
                      </Link>
                    ) : (
                      <span
                        className="min-w-0 truncate text-slate-700"
                        title={name}
                      >
                        {name}
                      </span>
                    )}
                    <span className="flex shrink-0 items-baseline gap-2 tabular-nums">
                      <span className="font-semibold text-slate-800">
                        {value}
                      </span>
                      {props.hasShare !== false && (
                        <span className="min-w-11 text-right text-micro text-slate-500">
                          {formatShare(item.value, total)}
                        </span>
                      )}
                    </span>
                  </div>
                  <span className="h-1.5 w-full overflow-hidden rounded-full bg-slate-100">
                    <span
                      className="block h-full rounded-full"
                      style={{
                        width: `${Math.max((item.value / largest) * 100, 1)}%`,
                        backgroundColor:
                          item.color ??
                          props.colorOf?.(item.key) ??
                          props.color ??
                          seriesColor(0),
                      }}
                    />
                  </span>
                </li>
              );
            })}
          </ul>
          {props.items.length > limit && (
            <button
              type="button"
              aria-expanded={expanded}
              onClick={() => setExpanded((value) => !value)}
              className="self-start cursor-pointer rounded text-micro font-semibold text-slate-600 underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-slate-400"
            >
              {expanded
                ? "Show less"
                : `Show ${props.items.length - limit} more`}
            </button>
          )}
        </>
      )}
    </div>
  );
};

export default MetricBars;
