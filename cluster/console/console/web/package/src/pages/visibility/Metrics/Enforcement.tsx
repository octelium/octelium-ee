import { Panel } from "@/components/Dashboard/components";
import Attention from "@/components/Metrics/Attention";
import {
  formatSeconds,
  formatShare,
  humanizeValue,
} from "@/components/Metrics/format";
import MetricBars from "@/components/Metrics/MetricBars";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, METRICS } from "@/components/Metrics/metrics";
import MetricTile, { MetricTiles } from "@/components/Metrics/MetricTile";
import {
  isEverRecorded,
  mergeSeries,
  sumBy,
  totalsBy,
  useMetric,
  type MetricQuery,
} from "@/components/Metrics/query";
import { LATENCY_QUANTILES } from "@/components/Metrics/traffic";
import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import { toTs } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { FileCheck, RefreshCw } from "lucide-react";

const keep = (key: string) => key;
const isFailure = (labels: Record<string, string>) =>
  labels[ATTR.outcome] === "FAILURE";

const Enforcement = () => {
  useChartColorScheme();
  const latencyQuery: MetricQuery = {
    metric: METRICS.authorizationDuration,
    operation: { quantiles: LATENCY_QUANTILES },
  };
  const latency = useMetric(latencyQuery, { priority: QUERY_PRIORITY.high });
  const latencyTotal = useMetric(
    { ...latencyQuery, window: "total" },
    { priority: QUERY_PRIORITY.critical },
  );
  const checks = useMetric(
    {
      metric: METRICS.authorizationDuration,
      operation: "observations",
      groupBy: [ATTR.outcome],
    },
    { priority: QUERY_PRIORITY.high },
  );
  const validation = useMetric({
    metric: METRICS.sessionValidationFailures,
    operation: "increase",
    groupBy: [ATTR.reason],
  });
  const evaluation = useMetric({
    metric: METRICS.evaluationFailures,
    operation: "increase",
    groupBy: [ATTR.stage, ATTR.reason],
  });
  const lagQuery: MetricQuery = {
    metric: METRICS.watchLag,
    operation: "maximum",
    groupBy: [ATTR.component],
  };
  const lag = useMetric(lagQuery);
  const lagNow = useMetric({ ...lagQuery, window: "now" });
  const changes = useMetric({
    metric: METRICS.watchEventFailures,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.component, ATTR.resourceKind],
  });
  const reconnects = useMetric({
    metric: METRICS.watchReconnects,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.component],
  });
  const sweeps = useMetric({
    metric: METRICS.sweepItems,
    operation: "increase",
    groupBy: [ATTR.sweepType],
  });
  const sweepAge = useMetric({
    metric: METRICS.sweepAge,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.sweepType],
  });

  const p95 = latencyTotal.data?.series.find((item) => item.quantile === 0.95)
    ?.points[0];
  const p99 = latencyTotal.data?.series.find((item) => item.quantile === 0.99)
    ?.points[0];
  const failed = sumBy(checks.data, isFailure);
  const total = sumBy(checks.data);
  const worstLag = Math.max(
    ...(lagNow.data?.series ?? []).map(
      (series) => series.points.at(-1)?.value ?? 0,
    ),
  );
  const oldestSweep = (sweepAge.data?.series ?? [])
    .map((series) => ({
      type: series.labels[ATTR.sweepType] ?? "",
      age: series.points.at(-1)?.value ?? 0,
    }))
    .sort((a, b) => b.age - a.age)[0];

  return (
    <>
      <MetricTiles>
        <MetricTile
          label="Authorization p95"
          value={p95?.value}
          isLowerBound={p95?.isLowerBound}
          format="seconds"
          points={latency.data?.series
            .find((item) => item.quantile === 0.95)
            ?.points.map((point) => ({
              ts: toTs(point.at),
              value: point.value * 1_000_000,
            }))}
          footer={p99 ? `p99 ${formatSeconds(p99.value)}` : "In Octovigil"}
          results={[latencyTotal]}
        />
        <MetricTile
          label="Failed checks"
          value={checks.data?.isRecorded === false ? undefined : failed}
          upIsGood={false}
          color={STATUS_COLORS.critical}
          points={mergeSeries(checks.data, isFailure)}
          footer={`${formatShare(failed, total)} of the checks`}
          results={[checks]}
        />
        <MetricTile
          label="Failed conditions"
          value={
            isEverRecorded(evaluation, checks)
              ? sumBy(evaluation.data)
              : undefined
          }
          upIsGood={false}
          color={STATUS_COLORS.critical}
          points={mergeSeries(evaluation.data)}
          footer="Rules that could not be evaluated"
          results={[evaluation, checks]}
        />
        <MetricTile
          label="Refused tokens"
          value={
            isEverRecorded(validation, checks)
              ? sumBy(validation.data)
              : undefined
          }
          upIsGood={false}
          color={STATUS_COLORS.warning}
          points={mergeSeries(validation.data)}
          footer="Missing, expired or unknown"
          results={[validation, checks]}
        />
        <MetricTile
          label="Data age"
          value={Number.isFinite(worstLag) ? worstLag : undefined}
          format="seconds"
          points={mergeSeries(lag.data)}
          footer="The slowest component now"
          results={[lagNow]}
        />
        <MetricTile
          label="Last cleanup"
          value={oldestSweep?.age}
          format="seconds"
          footer={
            oldestSweep ? `${humanizeValue(oldestSweep.type)} cleanup` : ""
          }
          results={[sweepAge]}
        />
      </MetricTiles>

      <Attention areas={["enforcement", "access"]} />

      <Panel
        icon={FileCheck}
        title="Policy decisions"
        description="How fast Octovigil decides. A failed rule refuses access, a failed Policy trigger or enforcement rule is skipped"
        to="/core/policies"
        toLabel="Policies"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Authorization latency"
            result={latency}
            nameOf={keep}
            format="seconds"
          />
          <MetricChart
            title="Refused tokens, by reason"
            result={validation}
            groupBy={ATTR.reason}
            isProblem
            variant="bar"
            isRare
            emptyLabel="Every access token was valid"
          />
          <MetricChart
            title="Failed conditions, by stage"
            result={evaluation}
            groupBy={ATTR.stage}
            isProblem
            variant="bar"
            isRare
            emptyLabel="Every condition was evaluated"
          />
        </div>
      </Panel>

      <Panel
        icon={RefreshCw}
        title="Freshness"
        description="How recent the Policies, Sessions and Users are that the components work with"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Data age, by component"
            result={lag}
            groupBy={ATTR.component}
            nameOf={keep}
            format="seconds"
          />
          <MetricChart
            title="Cleaned up, by type"
            result={sweeps}
            groupBy={ATTR.sweepType}
            variant="bar"
            isRare
            emptyLabel="Nothing expired in this time range"
          />
          <div className="flex min-w-0 flex-col gap-6">
            <MetricBars
              title="Changes that were not applied"
              items={totalsBy(changes.data, ATTR.component).map((item) => ({
                ...item,
                name: item.key,
              }))}
              color={STATUS_COLORS.critical}
              isLoading={changes.isLoading}
              isError={changes.isError && !changes.data}
              emptyLabel="Every change was applied"
            />
            <MetricBars
              title="Lost connections to the resource server"
              limit={4}
              items={totalsBy(reconnects.data, ATTR.component).map((item) => ({
                ...item,
                name: item.key,
              }))}
              isLoading={reconnects.isLoading}
              isError={reconnects.isError && !reconnects.data}
              emptyLabel="No connection was lost"
            />
          </div>
        </div>
      </Panel>
    </>
  );
};

export default Enforcement;
