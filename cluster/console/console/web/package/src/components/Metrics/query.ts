import { Timestamp } from "@/apis/google/protobuf/timestamp";
import {
  AttributeFilter,
  AttributeValue,
  ComponentSelector,
  CounterOperation_Function,
  GaugeOperation_Function,
  HistogramOperation_Function,
  MetricSelector,
  NumberPoint,
  QueryMetricsRequest,
  QueryMetricsRequest_LimitBehavior,
  QueryMetricsRequest_SeriesAggregation,
  QueryMetricsRequest_SeriesOrder,
  QueryMetricsResponse,
  QueryOperation,
  TimeRange,
} from "@/apis/visibilityv1/metrics/vmetricsv1";
import { useDashboardQueryOptions } from "@/components/Dashboard/utils";
import { getClientVisibilityMetrics } from "@/utils/client";
import { retryQuery } from "@/utils/queryPolicy";
import { rpcErrorCode } from "@/utils/rpcError";
import { createDuration, toTs } from "@/utils/visibility";
import { useQueries, useQuery } from "@tanstack/react-query";
import type { MetricDefinition } from "./metrics";
import { useMetricsScope } from "./scope";

const RETENTION_MINUTES = 48 * 60;
const NOW_WINDOW_MINUTES = 5;
const DEFAULT_LIMIT = 50;

export const MAXIMUM_PERIOD_MINUTES = 24 * 60;
export const DEFAULT_PERIOD_MINUTES = 6 * 60;

export type MetricOperation =
  | "increase"
  | "rate"
  | "last"
  | "average"
  | "minimum"
  | "maximum"
  | "observations"
  | { quantiles: number[] };

export type MetricWindow = "series" | "total" | "previous" | "now";

export type MetricQuery = {
  metric: MetricDefinition;
  operation: MetricOperation;
  window?: MetricWindow;
  groupBy?: string[];
  filters?: AttributeFilter[];
  component?: ComponentSelector;
  limit?: number;
  isLargestFirst?: boolean;
  isUnscoped?: boolean;
};

export type MetricPoint = { at: number; value: number; isLowerBound: boolean };

export type MetricSeries = {
  labels: Record<string, string>;
  quantile?: number;
  points: MetricPoint[];
};

export type MetricData = {
  series: MetricSeries[];
  from: number;
  to: number;
  stepMillis: number;
  isRecorded: boolean;
  isTruncated: boolean;
  isOverflowed: boolean;
};

export type MetricResult = {
  data?: MetricData;
  error: unknown;
  isLoading: boolean;
  isError: boolean;
  refetch: () => unknown;
};

export const stepMinutes = (periodMinutes: number) => {
  if (periodMinutes <= 60) return 1;
  if (periodMinutes <= 180) return 2;
  if (periodMinutes <= 360) return 5;
  if (periodMinutes <= 720) return 10;
  return 15;
};

const toOperation = (operation: MetricOperation): QueryOperation => {
  if (typeof operation === "object" || operation === "observations") {
    return QueryOperation.create({
      type: {
        oneofKind: "histogram",
        histogram: {
          function:
            operation === "observations"
              ? HistogramOperation_Function.COUNT
              : HistogramOperation_Function.QUANTILE,
          quantiles: operation === "observations" ? [] : operation.quantiles,
        },
      },
    });
  }
  if (operation === "increase" || operation === "rate") {
    return QueryOperation.create({
      type: {
        oneofKind: "counter",
        counter: {
          function:
            operation === "rate"
              ? CounterOperation_Function.RATE
              : CounterOperation_Function.INCREASE,
        },
      },
    });
  }
  return QueryOperation.create({
    type: {
      oneofKind: "gauge",
      gauge: {
        function: {
          last: GaugeOperation_Function.LAST,
          average: GaugeOperation_Function.AVG,
          minimum: GaugeOperation_Function.MIN,
          maximum: GaugeOperation_Function.MAX,
        }[operation],
      },
    },
  });
};

const toAggregation = (operation: MetricOperation) => {
  const Aggregation = QueryMetricsRequest_SeriesAggregation;
  if (typeof operation === "object" || operation === "observations") {
    return Aggregation.MERGE;
  }
  if (operation === "average") return Aggregation.AVG;
  if (operation === "minimum") return Aggregation.MIN;
  if (operation === "maximum") return Aggregation.MAX;
  return Aggregation.SUM;
};

const getWindow = (
  window: MetricWindow,
  operation: MetricOperation,
  periodMinutes: number,
  now: number,
): { from: number; to: number; step?: number } => {
  const ago = (minutes: number) => now - minutes * 60_000;
  switch (window) {
    case "now":
      return {
        from: ago(NOW_WINDOW_MINUTES),
        to: now,
        step: operation === "rate" ? undefined : 1,
      };
    case "previous":
      return {
        from: ago(Math.min(periodMinutes * 2, RETENTION_MINUTES - 1)),
        to: ago(periodMinutes),
      };
    case "total":
      return { from: ago(periodMinutes), to: now };
    default:
      return {
        from: ago(periodMinutes),
        to: now,
        step: stepMinutes(periodMinutes),
      };
  }
};

export const toMetricRequest = (
  query: MetricQuery,
  periodMinutes: number,
  now: number,
) => {
  const { from, to, step } = getWindow(
    query.window ?? "series",
    query.operation,
    periodMinutes,
    now,
  );
  return QueryMetricsRequest.create({
    metric: MetricSelector.create({
      selector: { oneofKind: "name", name: query.metric.name },
      kind: query.metric.kind,
      latest: true,
    }),
    timeRange: TimeRange.create({ from: toTs(from), to: toTs(to) }),
    step: step === undefined ? undefined : createDuration(step, "minute"),
    component: query.component,
    filters: query.filters,
    groupBy: query.groupBy,
    keepMissingGroupBy: (query.groupBy?.length ?? 0) > 0,
    operation: toOperation(query.operation),
    seriesAggregation: toAggregation(query.operation),
    seriesOrder: query.isLargestFirst
      ? QueryMetricsRequest_SeriesOrder.LARGEST_FIRST
      : QueryMetricsRequest_SeriesOrder.SERIES_ORDER_UNSET,
    limitSeries: query.limit ?? DEFAULT_LIMIT,
    limitPointsPerSeries: 1_000,
    limitTotalPoints: 50_000,
    limitBehavior: QueryMetricsRequest_LimitBehavior.TRUNCATE,
  });
};

const toMillis = (value?: Timestamp) =>
  value ? Timestamp.toDate(value).getTime() : NaN;

const toNumber = (point: NumberPoint): number => {
  switch (point.value.oneofKind) {
    case "asDouble":
      return point.value.asDouble;
    case "asInt":
      return Number(point.value.asInt);
    default:
      return NaN;
  }
};

const toLabel = (value?: AttributeValue): string => {
  switch (value?.value.oneofKind) {
    case "stringValue":
      return value.value.stringValue;
    case "boolValue":
      return String(value.value.boolValue);
    case "intValue":
      return String(value.value.intValue);
    case "doubleValue":
      return String(value.value.doubleValue);
    default:
      return "";
  }
};

export const toMetricData = (
  response: QueryMetricsResponse,
  request: QueryMetricsRequest,
): MetricData => {
  const step = request.step?.type;
  const stepMillis = step?.oneofKind === "minutes" ? step.minutes * 60_000 : 0;
  const align = (value: number) =>
    stepMillis > 0 ? Math.floor(value / stepMillis) * stepMillis : value;

  return {
    series: response.series.flatMap((series) => {
      if (series.points.oneofKind !== "number") return [];
      const points = series.points.number.points
        .map((point) => ({
          at: toMillis(point.timestamp),
          value: toNumber(point),
          isLowerBound: point.isLowerBound,
        }))
        .filter(
          (point) => Number.isFinite(point.at) && Number.isFinite(point.value),
        )
        .sort((a, b) => a.at - b.at);
      if (points.length === 0) return [];
      return [
        {
          labels: Object.fromEntries(
            series.labels.map((label) => [label.key, toLabel(label.value)]),
          ),
          quantile: series.quantile,
          points,
        },
      ];
    }),
    from: align(toMillis(request.timeRange?.from)),
    to: align(toMillis(request.timeRange?.to)),
    stepMillis,
    isRecorded: true,
    isTruncated: response.truncation?.seriesTruncated ?? false,
    isOverflowed:
      response.sourceDescriptor?.attributes.some(
        (attribute) => attribute.key === "otel.metric.overflow",
      ) ?? false,
  };
};

const NOT_RECORDED: MetricData = {
  series: [],
  from: 0,
  to: 0,
  stepMillis: 0,
  isRecorded: false,
  isTruncated: false,
  isOverflowed: false,
};

type MetricOptions = {
  enabled?: boolean;
  priority?: number;
  refetchMillis?: number;
};

const useMetricOptions = () => {
  const { periodMinutes, filters: scopeFilters } = useMetricsScope();
  const toOptions = useDashboardQueryOptions();

  return (query: MetricQuery, options: MetricOptions = {}) => {
    const filters = [
      ...(query.metric.isService && !query.isUnscoped ? scopeFilters : []),
      ...(query.filters ?? []),
    ];

    return toOptions({
      ...options,
      queryKey: [
        "visibility",
        "queryMetrics",
        query.metric.name,
        query.window ?? "series",
        query.window === "now" ? null : periodMinutes,
        JSON.stringify([
          query.operation,
          query.groupBy,
          filters.map((item) => AttributeFilter.toJson(item)),
          query.component && ComponentSelector.toJson(query.component),
          query.limit,
          query.isLargestFirst,
        ]),
      ],
      retry: retryQuery,
      fetch: async (signal) => {
        const request = toMetricRequest(
          { ...query, filters },
          periodMinutes,
          Date.now(),
        );
        try {
          const { response } = await getClientVisibilityMetrics().queryMetrics(
            request,
            { abort: signal },
          );
          return toMetricData(response, request);
        } catch (error) {
          if (rpcErrorCode(error) === "NOT_FOUND") return NOT_RECORDED;
          throw error;
        }
      },
    });
  };
};

export const useMetric = (
  query: MetricQuery,
  options?: MetricOptions,
): MetricResult => useQuery(useMetricOptions()(query, options));

export const useMetrics = (
  queries: MetricQuery[],
  options?: MetricOptions,
): MetricResult[] => {
  const toOptions = useMetricOptions();
  return useQueries({
    queries: queries.map((query) => toOptions(query, options)),
  });
};

const sum = (values: number[]) =>
  values.reduce((total, value) => total + value, 0);

export const seriesTotal = (series: MetricSeries) =>
  sum(series.points.map((point) => point.value));

export const seriesLatest = (
  series: MetricSeries,
  data: Pick<MetricData, "to" | "stepMillis">,
): MetricPoint | undefined => {
  const latest = series.points.at(-1);
  return latest && latest.at >= data.to - data.stepMillis ? latest : undefined;
};

export const sumBy = (
  data: MetricData | undefined,
  matches: (labels: Record<string, string>) => boolean = () => true,
) =>
  sum(
    (data?.series ?? [])
      .filter((series) => matches(series.labels))
      .map(seriesTotal),
  );

export const latestValue = (
  data: MetricData | undefined,
  matches: (labels: Record<string, string>) => boolean = () => true,
): number | undefined => {
  const values = (data?.series ?? [])
    .filter((series) => matches(series.labels))
    .map((series) => seriesLatest(series, data!)?.value)
    .filter((value): value is number => value !== undefined);
  return values.length > 0 ? sum(values) : undefined;
};

export const latestBy = (
  data: MetricData | undefined,
  key: string,
): { key: string; value: number }[] =>
  (data?.series ?? []).flatMap((series) => {
    const point = seriesLatest(series, data!);
    return point ? [{ key: series.labels[key] ?? "", value: point.value }] : [];
  });

export const isEverRecorded = (...results: MetricResult[]) =>
  results.some((result) => result.data?.isRecorded);

export const mergeSeries = (
  data: MetricData | undefined,
  matches: (labels: Record<string, string>) => boolean = () => true,
): { ts: Timestamp; value: number }[] => {
  const values = new Map<number, number>();
  for (const series of data?.series ?? []) {
    if (!matches(series.labels)) continue;
    for (const point of series.points) {
      values.set(point.at, (values.get(point.at) ?? 0) + point.value);
    }
  }
  return [...values]
    .sort(([a], [b]) => a - b)
    .map(([at, value]) => ({ ts: toTs(at), value }));
};

export const totalsBy = (
  data: MetricData | undefined,
  key: string,
): { key: string; value: number }[] => {
  const totals = new Map<string, number>();
  for (const series of data?.series ?? []) {
    const label = series.labels[key] ?? "";
    totals.set(label, (totals.get(label) ?? 0) + seriesTotal(series));
  }
  return [...totals]
    .map(([label, value]) => ({ key: label, value }))
    .filter((item) => item.value > 0)
    .sort((a, b) => b.value - a.value);
};
