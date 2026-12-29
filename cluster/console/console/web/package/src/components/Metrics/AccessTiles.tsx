import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import { toTs } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import {
  isAllowed,
  isDenied,
  isUndecided,
  useDecisions,
  usePreviousDecisions,
} from "./decisions";
import { formatSeconds, formatShare, humanizeValue } from "./format";
import { ATTR, eq, METRICS } from "./metrics";
import MetricTile, { MetricTiles } from "./MetricTile";
import {
  latestValue,
  mergeSeries,
  sumBy,
  useMetric,
  type MetricData,
  type MetricQuery,
} from "./query";
import { LATENCY_QUANTILES } from "./traffic";

export type AccessKind =
  "cluster" | "mixed" | "requests" | "sessions" | "queries";

const isDecided = (labels: Record<string, string>) =>
  isAllowed(labels) || isDenied(labels);

const priority = QUERY_PRIORITY.high;

const quantile = (data: MetricData | undefined, value: number) =>
  data?.series.find((series) => series.quantile === value)?.points[0];

const DecisionTiles = (props: { logs: string }) => {
  const decisions = useDecisions();
  const previous = usePreviousDecisions();
  const { data } = decisions;
  const total = sumBy(data, isDecided);
  const allowed = sumBy(data, isAllowed);
  const denied = sumBy(data, isDenied);
  const undecided = sumBy(data, isUndecided);
  const isRecorded = data?.isRecorded ?? true;
  const before = previous.data?.isRecorded ? previous.data : undefined;

  return (
    <>
      <MetricTile
        label="Decisions"
        value={isRecorded ? total : undefined}
        previous={before && sumBy(before, isDecided)}
        points={mergeSeries(data, isDecided)}
        footer={
          total > 0
            ? `${formatShare(allowed, total)} allowed access`
            : "Nothing was accessed"
        }
        results={[decisions]}
      />
      <MetricTile
        label="Denied"
        value={isRecorded ? denied : undefined}
        previous={before && sumBy(before, isDenied)}
        upIsGood={false}
        points={mergeSeries(data, isDenied)}
        color={STATUS_COLORS.critical}
        footer={`${formatShare(denied, total)} of the decisions`}
        to={props.logs}
        results={[decisions]}
      />
      <MetricTile
        label="Undecided"
        value={isRecorded ? undecided : undefined}
        previous={before && sumBy(before, isUndecided)}
        upIsGood={false}
        points={mergeSeries(data, isUndecided)}
        color={STATUS_COLORS.warning}
        footer={
          undecided > 0
            ? "Refused, authorization failed"
            : total > 0
              ? "Authorization always answered"
              : "Nothing to authorize"
        }
        to="/visibility/metrics/enforcement"
        results={[decisions]}
      />
    </>
  );
};

const LatencyTile = (props: { kind: AccessKind }) => {
  const isQueries = props.kind === "queries";
  const metric = isQueries
    ? METRICS.upstreamDuration
    : METRICS.httpRequestDuration;
  const series = useMetric(
    {
      metric,
      operation: { quantiles: LATENCY_QUANTILES },
    },
    { priority },
  );
  const total = useMetric(
    {
      metric,
      operation: { quantiles: LATENCY_QUANTILES },
      window: "total",
    },
    { priority },
  );
  const previous = useMetric({
    metric,
    operation: { quantiles: [0.95] },
    window: "previous",
  });
  const p95 = quantile(total.data, 0.95);
  const p50 = quantile(total.data, 0.5);
  const p99 = quantile(total.data, 0.99);

  return (
    <MetricTile
      label="Latency p95"
      value={p95?.value}
      isLowerBound={p95?.isLowerBound}
      format="seconds"
      previous={quantile(previous.data, 0.95)?.value}
      upIsGood={false}
      points={series.data?.series
        .find((item) => item.quantile === 0.95)
        ?.points.map((point) => ({
          ts: toTs(point.at),
          value: point.value * 1_000,
        }))}
      footer={
        p50 && p99
          ? `p50 ${formatSeconds(p50.value)} · p99 ${p99.isLowerBound ? "> " : ""}${formatSeconds(p99.value)}`
          : isQueries
            ? "Answers of the upstream"
            : "HTTP requests"
      }
      results={[total]}
    />
  );
};

const ActiveTile = (props: { kind: AccessKind }) => {
  const isRequests = props.kind === "requests";
  const isMixed = props.kind === "mixed" || props.kind === "cluster";
  const metric = isRequests
    ? METRICS.accessRequestActive
    : METRICS.accessSessionActive;
  const now = useMetric(
    { metric, operation: "last", window: "now" },
    { priority },
  );
  const requests = useMetric(
    {
      metric: METRICS.accessRequestActive,
      operation: "last",
      window: "now",
    },
    { priority, enabled: isMixed },
  );
  const series = useMetric({ metric, operation: "last" });
  const active = latestValue(requests.data);

  return (
    <MetricTile
      label={isRequests ? "In progress" : "Open sessions"}
      value={latestValue(now.data)}
      points={mergeSeries(series.data)}
      footer={
        isMixed
          ? active === undefined
            ? "SSH, databases, TCP"
            : `${Math.round(active).toLocaleString()} HTTP requests in progress`
          : isRequests
            ? "HTTP requests right now"
            : "Right now"
      }
      results={[now]}
    />
  );
};

const ClientsTile = () => {
  const query: MetricQuery = {
    metric: METRICS.clientConnectionActive,
    operation: "last",
    groupBy: [ATTR.tunnelType],
  };
  const now = useMetric({ ...query, window: "now" }, { priority });
  const series = useMetric(query);

  return (
    <MetricTile
      label="Clients"
      value={latestValue(now.data)}
      points={mergeSeries(series.data)}
      footer={`Connected: ${(now.data?.series ?? [])
        .map(
          (item) =>
            `${humanizeValue(item.labels[ATTR.tunnelType] ?? "")} ${Math.round(item.points.at(-1)!.value).toLocaleString()}`,
        )
        .join(", ")}`}
      to="/visibility/metrics/connectivity"
      results={[now]}
    />
  );
};

const UpstreamTile = () => {
  const filters = [eq(ATTR.outcome, "FAILURE")];
  const operations = useMetric(
    {
      metric: METRICS.upstreamOperations,
      operation: "increase",
      groupBy: [ATTR.outcome],
    },
    { priority },
  );
  const previous = useMetric({
    metric: METRICS.upstreamOperations,
    operation: "increase",
    window: "previous",
    filters,
  });
  const isFailure = (labels: Record<string, string>) =>
    labels[ATTR.outcome] === "FAILURE";
  const failed = sumBy(operations.data, isFailure);
  const total = sumBy(operations.data);

  return (
    <MetricTile
      label="Failures"
      value={operations.data?.isRecorded === false ? undefined : failed}
      previous={sumBy(previous.data)}
      upIsGood={false}
      color={STATUS_COLORS.critical}
      points={mergeSeries(operations.data, isFailure)}
      footer={`${formatShare(failed, total)} of upstream calls`}
      results={[operations]}
    />
  );
};

const QueriesTile = () => {
  const queries = useMetric(
    {
      metric: METRICS.dnsQueries,
      operation: "increase",
      groupBy: [ATTR.outcome],
    },
    { priority },
  );
  const total = sumBy(queries.data);
  const answered = sumBy(
    queries.data,
    (labels) => labels[ATTR.outcome] === "SUCCESS",
  );

  return (
    <MetricTile
      label="DNS queries"
      value={queries.data?.isRecorded === false ? undefined : total}
      points={mergeSeries(queries.data)}
      footer={`${formatShare(answered, total)} answered`}
      results={[queries]}
    />
  );
};

const DurationTile = () => {
  const total = useMetric(
    {
      metric: METRICS.accessSessionDuration,
      operation: { quantiles: [0.5, 0.95] },
      window: "total",
    },
    { priority },
  );
  const p50 = quantile(total.data, 0.5);
  const p95 = quantile(total.data, 0.95);
  const series = useMetric({
    metric: METRICS.accessSessionDuration,
    operation: { quantiles: [0.5] },
  });

  return (
    <MetricTile
      label="Duration"
      value={p50?.value}
      isLowerBound={p50?.isLowerBound}
      format="seconds"
      points={mergeSeries(series.data)}
      footer={
        p95
          ? `Median session, p95 ${formatSeconds(p95.value)}`
          : "Median session"
      }
      results={[total]}
    />
  );
};

const AccessTiles = (props: { kind: AccessKind; logs: string }) => {
  useChartColorScheme();

  return (
    <MetricTiles>
      <DecisionTiles logs={props.logs} />
      {props.kind === "sessions" ? (
        <DurationTile />
      ) : (
        <LatencyTile kind={props.kind} />
      )}
      {props.kind === "queries" ? (
        <QueriesTile />
      ) : (
        <ActiveTile kind={props.kind} />
      )}
      {props.kind === "cluster" ? <ClientsTile /> : <UpstreamTile />}
    </MetricTiles>
  );
};

export default AccessTiles;
