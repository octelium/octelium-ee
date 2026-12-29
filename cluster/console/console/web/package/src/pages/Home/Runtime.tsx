import SeriesChart from "@/components/Charts/SeriesChart";
import { MiniStat, Panel, toPoints } from "@/components/Dashboard/components";
import {
  useComponentDataPoint,
  useComponentSummary,
  useTopComponents,
} from "@/components/Dashboard/queries";
import {
  isAllowed,
  isDenied,
  useDecisions,
} from "@/components/Metrics/decisions";
import { formatMetric, humanizeValue } from "@/components/Metrics/format";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, METRICS } from "@/components/Metrics/metrics";
import MetricTile from "@/components/Metrics/MetricTile";
import {
  latestValue,
  MAXIMUM_PERIOD_MINUTES,
  mergeSeries,
  sumBy,
  useMetric,
  type MetricSeries,
} from "@/components/Metrics/query";
import { MetricsScopeProvider } from "@/components/Metrics/scope";
import { CompositionBar } from "@/components/ResourceInventory/InventoryTable";
import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import { n, periodLabel } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { ScrollText, ServerCog } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

const isFailure = (labels: Record<string, string>) =>
  labels[ATTR.outcome] === "FAILURE";

const decision = (series: MetricSeries) =>
  isAllowed(series.labels)
    ? "ALLOWED"
    : isDenied(series.labels)
      ? "DENIED"
      : "";

const decisionName = (key: string) =>
  key === "" ? "Without a decision" : humanizeValue(key);

const LiveMetrics = () => {
  useChartColorScheme();
  const priority = QUERY_PRIORITY.low;
  const decisions = useDecisions();
  const requests = useMetric(
    {
      metric: METRICS.httpRequestDuration,
      operation: "observations",
      window: "total",
    },
    { priority },
  );
  const latency = useMetric(
    {
      metric: METRICS.httpRequestDuration,
      operation: { quantiles: [0.95] },
      window: "total",
    },
    { priority },
  );
  const active = useMetric(
    { metric: METRICS.accessRequestActive, operation: "last", window: "now" },
    { priority },
  );
  const sessions = useMetric(
    { metric: METRICS.accessSessionActive, operation: "last", window: "now" },
    { priority },
  );
  const authorization = useMetric(
    {
      metric: METRICS.authorizationDuration,
      operation: { quantiles: [0.95] },
      window: "total",
    },
    { priority },
  );
  const checks = useMetric(
    {
      metric: METRICS.authorizationDuration,
      operation: "observations",
      window: "total",
      groupBy: [ATTR.outcome],
    },
    { priority },
  );
  const cpu = useMetric(
    { metric: METRICS.cpuTime, operation: "rate" },
    { priority },
  );
  const cpuNow = useMetric(
    { metric: METRICS.cpuTime, operation: "rate", window: "now" },
    { priority },
  );
  const p95 = latency.data?.series[0]?.points[0];
  const authorizationP95 = authorization.data?.series[0]?.points[0];

  return (
    <>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <MetricTile
          label="HTTP latency p95"
          value={p95?.value}
          isLowerBound={p95?.isLowerBound}
          format="seconds"
          footer={`${formatMetric(sumBy(requests.data), "count")} HTTP requests`}
          results={[latency]}
        />
        <MetricTile
          label="Open sessions"
          value={latestValue(sessions.data)}
          footer={`${formatMetric(latestValue(active.data) ?? 0, "count")} HTTP requests in progress`}
          results={[sessions]}
        />
        <MetricTile
          label="Authorization p95"
          value={authorizationP95?.value}
          isLowerBound={authorizationP95?.isLowerBound}
          format="seconds"
          footer={`${formatMetric(sumBy(checks.data, isFailure), "count")} failed checks`}
          to="/visibility/metrics/enforcement"
          results={[authorization]}
        />
        <MetricTile
          label="CPU cores in use"
          value={latestValue(cpuNow.data)}
          format="cores"
          points={mergeSeries(cpu.data)}
          footer="All components"
          to="/visibility/metrics/components"
          results={[cpuNow]}
        />
      </div>

      <MetricChart
        title="Access decisions"
        result={decisions}
        keyOf={decision}
        nameOf={decisionName}
        variant="bar"
        height={240}
      />
    </>
  );
};

const Runtime = (props: { periodMinutes: number }) => {
  const { periodMinutes } = props;
  const rangeLabel = periodLabel(periodMinutes);
  useChartColorScheme();
  const metricsMinutes = Math.min(periodMinutes, MAXIMUM_PERIOD_MINUTES);
  const scope = React.useMemo(
    () => ({ periodMinutes: metricsMinutes, filters: [] }),
    [metricsMinutes],
  );

  const componentSummary = useComponentSummary(
    periodMinutes,
    QUERY_PRIORITY.high,
  );
  const componentPoints = useComponentDataPoint(
    periodMinutes,
    "all",
    QUERY_PRIORITY.low,
  );
  const topComponents = useTopComponents(periodMinutes, QUERY_PRIORITY.low);

  const data = componentSummary.data;
  const levels = [
    { label: "Info", value: n(data?.totalInfo) },
    { label: "Debug", value: n(data?.totalDebug) },
    {
      label: "Warn",
      value: n(data?.totalWarn),
      color: STATUS_COLORS.warning,
    },
    {
      label: "Error",
      value: n(data?.totalError),
      color: STATUS_COLORS.critical,
    },
    {
      label: "Panic",
      value: n(data?.totalPanic),
      color: STATUS_COLORS.critical,
    },
    {
      label: "Fatal",
      value: n(data?.totalFatal),
      color: STATUS_COLORS.critical,
    },
  ];

  return (
    <Panel
      icon={ServerCog}
      title="Runtime & platform"
      description={
        metricsMinutes < periodMinutes
          ? `Latency, access decisions and CPU over the last ${periodLabel(metricsMinutes)}, component logs over the last ${rangeLabel}`
          : `Latency, access decisions, CPU and component logs over the last ${rangeLabel}`
      }
      to="/visibility/metrics"
      toLabel="Metrics"
    >
      <div className="flex flex-col gap-5">
        <MetricsScopeProvider value={scope}>
          <LiveMetrics />
        </MetricsScopeProvider>

        <div className="flex flex-col gap-4 lg:flex-row">
          <div className="flex min-w-0 flex-1 flex-col gap-3">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-2 text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
                <ScrollText size={12} strokeWidth={2.3} />
                Component logs
              </span>
              <span className="text-micro font-normal tabular-nums text-slate-500">
                {n(data?.totalNumber).toLocaleString()} entries
              </span>
            </div>

            <CompositionBar segments={levels} total={n(data?.totalNumber)} />

            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
              <MiniStat
                label="Warnings"
                value={n(data?.totalWarn)}
                tone={n(data?.totalWarn) > 0 ? "warning" : "default"}
                to="/visibility/componentlogs?level=WARN"
              />
              <MiniStat
                label="Errors"
                value={n(data?.totalError)}
                tone={n(data?.totalError) > 0 ? "critical" : "default"}
                to="/visibility/componentlogs?level=ERROR"
              />
              <MiniStat
                label="Panics & fatals"
                value={n(data?.totalPanic) + n(data?.totalFatal)}
                tone={
                  n(data?.totalPanic) + n(data?.totalFatal) > 0
                    ? "critical"
                    : "default"
                }
                to="/visibility/componentlogs?levels=PANIC,FATAL"
              />
            </div>
          </div>

          <div className="flex min-w-0 flex-1 flex-col gap-3">
            <SeriesChart
              height={220}
              series={[
                {
                  name: "Component logs",
                  points: toPoints(componentPoints.data?.datapoints),
                },
              ]}
              emptyLabel={`No component logs in the last ${rangeLabel}`}
            />

            {(topComponents.data?.items ?? []).length > 0 && (
              <div className="flex flex-col gap-1.5">
                <span className="text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
                  Busiest components
                </span>

                {(topComponents.data?.items ?? []).slice(0, 5).map((item) => (
                  <Link
                    key={`${item.component?.namespace}/${item.component?.type}`}
                    to={`/visibility/componentlogs?component.type=${item.component?.type ?? ""}`}
                    className="flex items-center gap-3 rounded-lg border border-slate-200 bg-white px-3 py-1.5 outline-none transition-colors duration-150 hover:border-slate-300 focus-visible:ring-2 focus-visible:ring-slate-400"
                  >
                    <span className="min-w-0 flex-1 truncate text-body font-semibold text-slate-700">
                      {item.component?.type}
                      <span className="ml-1.5 text-micro font-normal text-slate-500">
                        {item.component?.namespace}
                      </span>
                    </span>
                    {n(item.countError) +
                      n(item.countPanic) +
                      n(item.countFatal) >
                      0 && (
                      <span className="shrink-0 text-micro font-semibold tabular-nums text-red-700">
                        {n(item.countError) +
                          n(item.countPanic) +
                          n(item.countFatal)}
                      </span>
                    )}
                    <span className="shrink-0 text-micro font-semibold tabular-nums text-slate-700">
                      {n(item.count).toLocaleString()}
                    </span>
                  </Link>
                ))}
              </div>
            )}
          </div>
        </div>
      </div>
    </Panel>
  );
};

export default Runtime;
