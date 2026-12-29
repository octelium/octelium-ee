import RpcError from "@/components/RpcError";
import { twMerge } from "@/lib/utils";
import {
  axisLabelStyle,
  CHART_FONT,
  CHART_INK,
  CHART_TOOLTIP,
  seriesColor,
  splitLineStyle,
  STATUS_COLORS,
  useChartColorScheme,
  withAlpha,
} from "@/utils/charts/palette";
import { ActionIcon, Tooltip } from "@mantine/core";
import ReactEChartsCore from "echarts-for-react/lib/core";
import { BarChart, LineChart } from "echarts/charts";
import {
  AriaComponent,
  GridComponent,
  TooltipComponent,
} from "echarts/components";
import * as echarts from "echarts/core";
import { CanvasRenderer } from "echarts/renderers";
import { ChartNoAxesColumn, Table2 } from "lucide-react";
import * as React from "react";
import {
  axisInterval,
  formatMetric,
  formatQuantile,
  humanizeValue,
  type MetricFormat,
} from "./format";
import type { MetricData, MetricResult, MetricSeries } from "./query";

echarts.use([
  AriaComponent,
  BarChart,
  CanvasRenderer,
  GridComponent,
  LineChart,
  TooltipComponent,
]);

const MAXIMUM_CHART_SERIES = 8;
const SERIES_SLOTS = [0, 1, 2, 3, 4, 5, 6, 7];
const PROBLEM_SLOTS = [0, 4, 2, 3, 5, 7, 6, 1];
const OTHER = "\u0000other";

export type ChartSeries = {
  key: string;
  name: string;
  color: string;
  points: [number, number | null][];
  isLowerBound: boolean;
};

const statusColor = (key: string): string | undefined => {
  switch (key) {
    case "ALLOWED":
    case "SUCCESS":
      return STATUS_COLORS.good;
    case "REJECTED":
      return STATUS_COLORS.warning;
    case "DENIED":
    case "FAILURE":
      return STATUS_COLORS.critical;
    case "CANCELLED":
      return CHART_INK.muted;
    case "p50":
      return seriesColor(1);
    case "p95":
      return seriesColor(0);
    case "p99":
      return seriesColor(4);
    default:
      return undefined;
  }
};

const addGaps = (
  points: [number, number][],
  stepMillis: number,
): [number, number | null][] =>
  points.flatMap((point, index): [number, number | null][] => {
    const previous = points[index - 1];
    return previous &&
      stepMillis > 0 &&
      point[0] - previous[0] > stepMillis * 1.5
      ? [[previous[0] + stepMillis, null], point]
      : [point];
  });

export const toChartSeries = (
  data: MetricData | undefined,
  args: {
    groupBy?: string;
    title: string;
    isAdditive: boolean;
    keyOf?: (series: MetricSeries) => string | undefined;
    nameOf?: (key: string) => string;
    colorOf?: (key: string) => string | undefined;
    isProblem?: boolean;
  },
): { series: ChartSeries[]; hidden: number } => {
  if (!data) return { series: [], hidden: 0 };

  const groups = new Map<
    string,
    { values: Map<number, number>; total: number; isLowerBound: boolean }
  >();
  const add = (key: string, series: MetricSeries) => {
    const group = groups.get(key) ?? {
      values: new Map<number, number>(),
      total: 0,
      isLowerBound: false,
    };
    for (const point of series.points) {
      group.values.set(
        point.at,
        (group.values.get(point.at) ?? 0) + point.value,
      );
      group.total += point.value;
      group.isLowerBound ||= point.isLowerBound;
    }
    groups.set(key, group);
  };

  for (const series of data.series) {
    const key = args.keyOf
      ? args.keyOf(series)
      : args.groupBy
        ? (series.labels[args.groupBy] ?? "")
        : series.quantile !== undefined
          ? formatQuantile(series.quantile)
          : args.title;
    if (key !== undefined) add(key, series);
  }

  const ranked = [...groups]
    .filter(([, group]) => !args.isAdditive || group.total > 0)
    .sort(([, a], [, b]) => b.total - a.total);
  const visible = ranked.slice(
    0,
    ranked.length > MAXIMUM_CHART_SERIES && args.isAdditive
      ? MAXIMUM_CHART_SERIES - 1
      : MAXIMUM_CHART_SERIES,
  );
  const rest = ranked.slice(visible.length);
  if (rest.length > 0 && args.isAdditive) {
    const values = new Map<number, number>();
    for (const [, group] of rest) {
      for (const [at, value] of group.values) {
        values.set(at, (values.get(at) ?? 0) + value);
      }
    }
    visible.push([
      OTHER,
      {
        values,
        total: rest.reduce((total, [, group]) => total + group.total, 0),
        isLowerBound: false,
      },
    ]);
  }

  const keys = visible.map(([key]) => key).filter((key) => key !== OTHER);
  const colors = new Map(
    keys.flatMap((key): [string, string][] => {
      const color = args.colorOf?.(key) ?? statusColor(key);
      return color ? [[key, color]] : [];
    }),
  );
  const used = new Set(colors.values());
  const free = (args.isProblem ? PROBLEM_SLOTS : SERIES_SLOTS)
    .map(seriesColor)
    .filter((color) => !used.has(color));
  keys
    .filter((key) => !colors.has(key))
    .sort()
    .forEach((key, index) => colors.set(key, free[index % free.length]));

  return {
    series: visible.map(([key, group]) => ({
      key,
      name:
        key === OTHER
          ? "Other"
          : (args.nameOf?.(key) ??
            (key === args.title ? key : humanizeValue(key))),
      color: key === OTHER ? CHART_INK.muted : colors.get(key)!,
      points: addGaps(
        [...group.values].sort(([a], [b]) => a - b),
        data.stepMillis,
      ),
      isLowerBound: group.isLowerBound,
    })),
    hidden: args.isAdditive ? 0 : rest.length,
  };
};

const largestValue = (series: ChartSeries[], isStacked: boolean) => {
  const totals = new Map<number, number>();
  for (const item of series) {
    for (const [at, value] of item.points) {
      const previous = totals.get(at) ?? 0;
      totals.set(
        at,
        isStacked ? previous + (value ?? 0) : Math.max(previous, value ?? 0),
      );
    }
  }
  return Math.max(...totals.values(), 0);
};

const escapeHTML = (value: string) => echarts.format.encodeHTML(value);

const formatTime = (value: number) =>
  new Date(value).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
  });

const formatDate = (value: number) =>
  new Date(value).toLocaleDateString([], { month: "short", day: "numeric" });

const bucketLabel = (to: number, stepMillis: number) =>
  stepMillis > 60_000
    ? `${formatDate(to)}, ${formatTime(to - stepMillis)} – ${formatTime(to)}`
    : `${formatDate(to)}, ${formatTime(to)}`;

const summarize = (series: ChartSeries, isTotal: boolean) => {
  const values = series.points
    .map(([, value]) => value)
    .filter((value): value is number => value !== null);
  return isTotal
    ? values.reduce((total, value) => total + value, 0)
    : values.at(-1);
};

const Message = (props: {
  height: number;
  title: string;
  children?: React.ReactNode;
}) => (
  <div
    className="flex w-full flex-col items-center justify-center gap-1 rounded-xl border border-dashed border-slate-200 bg-slate-50/60 px-4 text-center"
    style={{ height: props.height }}
  >
    <p className="text-xs font-semibold text-slate-600">{props.title}</p>
    {props.children}
  </div>
);

const DataTable = (props: {
  series: ChartSeries[];
  stepMillis: number;
  height: number;
  title: string;
  format: (value: number) => string;
}) => {
  const times = [
    ...new Set(props.series.flatMap((item) => item.points.map(([at]) => at))),
  ].sort((a, b) => b - a);
  const values = props.series.map((item) => new Map(item.points));

  return (
    <div
      className="overflow-auto rounded-xl border border-slate-200"
      style={{ height: props.height }}
      tabIndex={0}
      role="region"
      aria-label={`${props.title} table`}
    >
      <table className="w-full border-collapse text-left text-xs">
        <thead className="sticky top-0 bg-slate-50 text-slate-500">
          <tr>
            <th className="px-3 py-2 font-semibold">Time</th>
            {props.series.map((item) => (
              <th key={item.key} className="px-3 py-2 text-right font-semibold">
                {item.name}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="tabular-nums text-slate-700">
          {times.map((at) => (
            <tr key={at} className="border-t border-slate-100">
              <td className="whitespace-nowrap px-3 py-1.5 text-slate-500">
                {bucketLabel(at, props.stepMillis)}
              </td>
              {values.map((points, index) => {
                const value = points.get(at);
                return (
                  <td
                    key={props.series[index].key}
                    className="px-3 py-1.5 text-right"
                  >
                    {value === undefined || value === null
                      ? "—"
                      : props.format(value)}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
};

const MetricChart = (props: {
  title: string;
  description?: string;
  result: MetricResult;
  groupBy?: string;
  keyOf?: (series: MetricSeries) => string | undefined;
  nameOf?: (key: string) => string;
  colorOf?: (key: string) => string | undefined;
  format?: MetricFormat;
  variant?: "line" | "bar";
  height?: number;
  emptyLabel?: string;
  isRare?: boolean;
  isProblem?: boolean;
  className?: string;
}) => {
  const {
    title,
    result,
    groupBy,
    keyOf,
    nameOf,
    colorOf,
    isProblem,
    format = "count",
    variant = "line",
    height = 220,
  } = props;
  const { data } = result;
  const colorScheme = useChartColorScheme();
  const [isTable, setTable] = React.useState(false);
  const isBar = variant === "bar";
  const stepMillis = data?.stepMillis ?? 0;

  const { series, hidden } = React.useMemo(
    () =>
      toChartSeries(data, {
        title,
        groupBy,
        keyOf,
        nameOf,
        colorOf,
        isProblem,
        isAdditive: isBar,
      }),
    [
      data,
      title,
      groupBy,
      keyOf,
      nameOf,
      colorOf,
      isProblem,
      isBar,
      colorScheme,
    ],
  );
  const isBlank = series.length === 0;
  const formatValue = React.useCallback(
    (value: number) => formatMetric(value, format),
    [format],
  );

  const option = React.useMemo(() => {
    const offset = isBar ? stepMillis / 2 : 0;
    const largest = largestValue(series, isBar);
    const interval = axisInterval(largest, format);
    return {
      animationDuration: 400,
      animationDurationUpdate: 0,
      aria: { enabled: true, decal: { show: false } },
      grid: { top: 14, right: 14, bottom: 6, left: 8, containLabel: true },
      tooltip: {
        trigger: "axis",
        confine: true,
        ...CHART_TOOLTIP,
        axisPointer: {
          type: isBar ? "shadow" : "line",
          lineStyle: { color: CHART_INK.marker, width: 1, type: "dashed" },
          shadowStyle: { color: withAlpha(seriesColor(0), 0.08) },
        },
        formatter: (
          items: { value: [number, number | null]; seriesIndex: number }[],
        ) => {
          const rows = items
            .filter(
              (item) => item.value[1] !== null && (!isBar || item.value[1]),
            )
            .sort((a, b) => b.value[1]! - a.value[1]!)
            .map((item) => {
              const { name, color, isLowerBound } = series[item.seriesIndex];
              return `<div style="display:flex;align-items:center;justify-content:space-between;gap:16px;margin-top:4px"><span style="display:flex;align-items:center;gap:7px;min-width:0"><span style="width:8px;height:8px;border-radius:2px;background:${color}"></span>${escapeHTML(name)}</span><b style="font-variant-numeric:tabular-nums">${isLowerBound ? "≥ " : ""}${escapeHTML(formatValue(item.value[1]!))}</b></div>`;
            })
            .join("");
          const at = items[0]?.value[0];
          return at === undefined
            ? ""
            : `<div style="min-width:170px"><div style="color:${CHART_INK.onDarkMuted};font-size:11px;font-weight:600">${bucketLabel(at + offset, stepMillis)}</div>${rows || '<div style="margin-top:4px">None</div>'}</div>`;
        },
      },
      xAxis: {
        type: "time",
        min: data?.from,
        max: data?.to,
        axisLine: { lineStyle: { color: CHART_INK.axis } },
        axisTick: { show: false },
        splitLine: { show: false },
        axisLabel: {
          ...axisLabelStyle,
          hideOverlap: true,
          formatter: {
            day: "{MMM} {d}",
            hour: "{HH}:{mm}",
            minute: "{HH}:{mm}",
          },
        },
      },
      yAxis: {
        type: "value",
        min: 0,
        minInterval: format === "count" ? 1 : undefined,
        interval,
        max: interval ? Math.ceil(largest / interval) * interval : undefined,
        splitNumber: 4,
        axisLine: { show: false },
        axisTick: { show: false },
        axisLabel: { ...axisLabelStyle, margin: 10, formatter: formatValue },
        splitLine: splitLineStyle,
      },
      textStyle: { fontFamily: CHART_FONT },
      series: series.map((item) => ({
        name: item.name,
        type: variant,
        data: item.points.map(([at, value], index) => {
          const point = [at - offset, value];
          const isIsolated =
            !isBar &&
            value !== null &&
            (item.points[index - 1]?.[1] ?? null) === null &&
            (item.points[index + 1]?.[1] ?? null) === null;
          return isIsolated
            ? { value: point, symbol: "circle", symbolSize: 6 }
            : point;
        }),
        itemStyle: { color: item.color },
        emphasis: { focus: "series" },
        ...(isBar
          ? { stack: "total", barMaxWidth: 22, barCategoryGap: "18%" }
          : {
              smooth: 0.2,
              smoothMonotone: "x",
              symbol: "none",
              connectNulls: false,
              lineStyle: { color: item.color, width: 2, cap: "round" },
              areaStyle:
                series.length === 1
                  ? {
                      color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
                        { offset: 0, color: withAlpha(item.color, 0.2) },
                        { offset: 1, color: withAlpha(item.color, 0) },
                      ]),
                    }
                  : undefined,
            }),
      })),
    };
  }, [
    series,
    data?.from,
    data?.to,
    stepMillis,
    isBar,
    variant,
    format,
    formatValue,
    colorScheme,
  ]);

  return (
    <figure
      aria-label={title}
      className={twMerge("m-0 flex min-w-0 flex-col gap-2.5", props.className)}
    >
      <figcaption className="flex min-h-7 items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="text-xs font-semibold text-slate-800">{title}</h3>
          {props.description && (
            <p className="text-micro font-normal text-slate-500">
              {props.description}
            </p>
          )}
        </div>
        {!isBlank && (
          <Tooltip label={isTable ? "Show chart" : "Show table"} withArrow>
            <ActionIcon
              variant="subtle"
              color="gray"
              size="sm"
              aria-label={`${title}: ${isTable ? "show the chart" : "show the table"}`}
              onClick={() => setTable((value) => !value)}
            >
              {isTable ? <ChartNoAxesColumn size={14} /> : <Table2 size={14} />}
            </ActionIcon>
          </Tooltip>
        )}
      </figcaption>

      {result.isLoading ? (
        <div
          role="status"
          aria-label={`Loading ${title}`}
          className="w-full motion-safe:animate-pulse rounded-xl border border-slate-200 bg-slate-50"
          style={{ height }}
        />
      ) : !data ? (
        <Message height={height} title="This chart could not be loaded">
          <RpcError error={result.error} />
          <button
            type="button"
            onClick={() => result.refetch()}
            className="mt-1 cursor-pointer rounded-md border border-slate-200 bg-white px-2.5 py-1 text-micro font-semibold text-slate-700 outline-none hover:border-slate-300 focus-visible:ring-2 focus-visible:ring-slate-400"
          >
            Try again
          </button>
        </Message>
      ) : isBlank ? (
        <Message
          height={height}
          title={
            data.isRecorded || props.isRare
              ? (props.emptyLabel ?? "No data in this time range")
              : "Not recorded yet"
          }
        />
      ) : (
        <>
          {isTable ? (
            <DataTable
              title={title}
              series={series}
              stepMillis={stepMillis}
              height={height}
              format={formatValue}
            />
          ) : (
            <div
              className="w-full rounded-xl border border-slate-200/80 bg-slate-50/50 px-1 pt-1"
              style={{ height }}
            >
              <ReactEChartsCore
                key={colorScheme}
                echarts={echarts}
                option={option}
                style={{ height: "100%", width: "100%" }}
                notMerge
                lazyUpdate
              />
            </div>
          )}
          <ul className="flex flex-wrap gap-x-4 gap-y-1">
            {series.map((item) => {
              const value = summarize(item, isBar);
              const label =
                value === undefined
                  ? "—"
                  : `${item.isLowerBound ? "≥ " : ""}${formatValue(value)}`;
              return (
                <li
                  key={item.key}
                  data-agent-label={`${title}: ${item.name}`}
                  data-agent-value={label}
                  title={isBar ? "Total of the time range" : "Latest value"}
                  className="inline-flex min-w-0 items-center gap-1.5 text-micro font-normal text-slate-600"
                >
                  <span
                    aria-hidden="true"
                    className="h-2 w-2 shrink-0 rounded-[2px]"
                    style={{ backgroundColor: item.color }}
                  />
                  <span className="truncate">{item.name}</span>
                  <span className="font-semibold tabular-nums text-slate-800">
                    {label}
                  </span>
                </li>
              );
            })}
          </ul>
          {(hidden > 0 || data.isTruncated) && (
            <p className="text-micro font-normal text-slate-500">
              {hidden > 0
                ? `Shows the ${MAXIMUM_CHART_SERIES} largest of ${series.length + hidden}`
                : "There are more series than one chart can load"}
            </p>
          )}
        </>
      )}

      {result.isError && data && (
        <p role="status" className="text-micro font-semibold text-amber-700">
          The last refresh failed. This chart shows older data.
        </p>
      )}
      {data?.isOverflowed && (
        <p className="text-micro font-semibold text-amber-700">
          A component reached its limit of series for this metric, so the
          numbers are incomplete.
        </p>
      )}
    </figure>
  );
};

export default MetricChart;
