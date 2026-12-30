import { Panel } from "@/components/Dashboard/components";
import Attention from "@/components/Metrics/Attention";
import { statusColor } from "@/components/Metrics/colors";
import { formatShare } from "@/components/Metrics/format";
import MetricBars from "@/components/Metrics/MetricBars";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, eq, isIn, METRICS } from "@/components/Metrics/metrics";
import MetricTile, { MetricTiles } from "@/components/Metrics/MetricTile";
import {
  latestValue,
  mergeSeries,
  sumBy,
  totalsBy,
  useMetric,
  type MetricResult,
} from "@/components/Metrics/query";
import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { HardDrive, Workflow } from "lucide-react";

type Labels = Record<string, string>;

const isOutcome =
  (...outcomes: string[]) =>
  (labels: Labels) =>
    outcomes.includes(labels[ATTR.outcome]);
const isSuccess = isOutcome("SUCCESS");
const isFailure = isOutcome("FAILURE");
const isNotStored = isOutcome("REJECTED", "FAILURE");

const Logs = () => {
  useChartColorScheme();
  const stored = useMetric(
    {
      metric: METRICS.logStoreRecords,
      operation: "increase",
      groupBy: [ATTR.outcome],
    },
    { priority: QUERY_PRIORITY.critical },
  );
  const sent = useMetric(
    {
      metric: METRICS.logRecords,
      operation: "increase",
      groupBy: [ATTR.outcome],
    },
    { priority: QUERY_PRIORITY.high },
  );
  const forwarded = useMetric(
    {
      metric: METRICS.pipelineRecords,
      operation: "increase",
      groupBy: [ATTR.outcome],
    },
    { priority: QUERY_PRIORITY.high },
  );
  const notSentTypes = useMetric({
    metric: METRICS.logRecords,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.logType],
    filters: [eq(ATTR.outcome, "FAILURE")],
  });
  const lost = useMetric({
    metric: METRICS.pipelineRecords,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.telemetryDestination, ATTR.reason],
    filters: [eq(ATTR.outcome, "FAILURE")],
  });
  const notStoredReasons = useMetric({
    metric: METRICS.logStoreRecords,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.reason],
    filters: [isIn(ATTR.outcome, ["REJECTED", "FAILURE"])],
  });
  const audit = useMetric({
    metric: METRICS.auditPending,
    operation: "maximum",
    window: "now",
  });
  const auditSeries = useMetric({
    metric: METRICS.auditPending,
    operation: "maximum",
  });
  const usage = useMetric({ metric: METRICS.logStoreUsage, operation: "last" });
  const usageNow = useMetric({
    metric: METRICS.logStoreUsage,
    operation: "last",
    window: "now",
  });
  const limit = useMetric({
    metric: METRICS.logStoreLimit,
    operation: "last",
    window: "now",
  });
  const metricUsage = useMetric({
    metric: METRICS.metricStoreUsage,
    operation: "last",
  });
  const removed = useMetric({
    metric: METRICS.logStoreTrimmed,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.reason],
  });
  const points = useMetric({
    metric: METRICS.metricPoints,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.outcome],
  });

  const count = (
    { data }: MetricResult,
    matches: (labels: Labels) => boolean,
  ) => ({
    value: data?.isRecorded === false ? undefined : sumBy(data, matches),
    points: mergeSeries(data, matches),
  });
  const share = (
    { data }: MetricResult,
    matches: (labels: Labels) => boolean,
  ) => formatShare(sumBy(data, matches), sumBy(data));
  const used = latestValue(usageNow.data);
  const maximum = latestValue(limit.data);

  return (
    <>
      <MetricTiles>
        <MetricTile
          {...count(stored, isSuccess)}
          label="Stored logs"
          color={STATUS_COLORS.good}
          footer={`${share(stored, isSuccess)} of the received logs`}
          results={[stored]}
        />
        <MetricTile
          {...count(stored, isNotStored)}
          label="Not stored"
          upIsGood={false}
          color={STATUS_COLORS.critical}
          footer={`${share(stored, isNotStored)} of the received logs`}
          results={[stored]}
        />
        <MetricTile
          {...count(sent, isFailure)}
          label="Lost in components"
          upIsGood={false}
          color={STATUS_COLORS.critical}
          footer={`${share(sent, isFailure)} of the log records`}
          results={[sent]}
        />
        <MetricTile
          {...count(forwarded, isFailure)}
          label="Lost in Collector"
          upIsGood={false}
          color={STATUS_COLORS.critical}
          footer={`${share(forwarded, isFailure)} of the records`}
          results={[forwarded]}
        />
        <MetricTile
          label="Waiting AuditLogs"
          value={latestValue(audit.data)}
          points={mergeSeries(auditSeries.data)}
          footer="Kept until the Collector gets them"
          results={[audit]}
        />
        <MetricTile
          label="LogStore size"
          value={used}
          format="bytes"
          points={mergeSeries(usage.data)}
          footer={
            maximum
              ? `${formatShare(used ?? 0, maximum)} of the limit`
              : "Used space"
          }
          results={[usageNow]}
        />
      </MetricTiles>

      <Attention areas={["logs"]} />

      <Panel
        icon={Workflow}
        title="The way to LogStore"
        description="Every component sends its logs and metrics to the Collector, which forwards them to the stores and your CollectorExporters"
        to="/enterprise/collectorexporters"
        toLabel="CollectorExporters"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <div className="flex min-w-0 flex-col gap-6">
            <MetricChart
              title="Sent by the components"
              result={sent}
              groupBy={ATTR.outcome}
              variant="bar"
            />
            <MetricBars
              title="Lost in components, by log type"
              items={totalsBy(notSentTypes.data, ATTR.logType)}
              color={STATUS_COLORS.critical}
              isLoading={notSentTypes.isLoading}
              isError={notSentTypes.isError && !notSentTypes.data}
              emptyLabel="No record was lost"
            />
          </div>
          <div className="flex min-w-0 flex-col gap-6">
            <MetricChart
              title="Forwarded by the Collector"
              result={forwarded}
              groupBy={ATTR.outcome}
              variant="bar"
            />
            <MetricBars
              title="Lost in the Collector, by destination"
              items={totalsBy(lost.data, ATTR.telemetryDestination)}
              color={STATUS_COLORS.critical}
              isLoading={lost.isLoading}
              isError={lost.isError && !lost.data}
              emptyLabel="No record was lost"
            />
            {sumBy(lost.data) > 0 && (
              <MetricBars
                title="Lost in the Collector, by reason"
                items={totalsBy(lost.data, ATTR.reason)}
                color={STATUS_COLORS.critical}
              />
            )}
          </div>
          <div className="flex min-w-0 flex-col gap-6">
            <MetricChart
              title="Received by LogStore"
              result={stored}
              groupBy={ATTR.outcome}
              variant="bar"
            />
            <MetricBars
              title="Not stored, by reason"
              items={totalsBy(notStoredReasons.data, ATTR.reason)}
              color={STATUS_COLORS.critical}
              isLoading={notStoredReasons.isLoading}
              isError={notStoredReasons.isError && !notStoredReasons.data}
              emptyLabel="Every received log was stored"
            />
          </div>
        </div>
      </Panel>

      <Panel
        icon={HardDrive}
        title="Storage"
        description="The space that the logs and metrics use, and what was removed to keep it small"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart title="Size of LogStore" result={usage} format="bytes" />
          <MetricChart
            title="Size of MetricStore"
            result={metricUsage}
            format="bytes"
          />
          <div className="flex min-w-0 flex-col gap-6">
            <MetricBars
              title="Removed log records, by reason"
              items={totalsBy(removed.data, ATTR.reason)}
              isLoading={removed.isLoading}
              isError={removed.isError && !removed.data}
              emptyLabel="No log record was removed"
            />
            <MetricBars
              title="Metric values, by result"
              items={totalsBy(points.data, ATTR.outcome)}
              colorOf={statusColor}
              isLoading={points.isLoading}
              isError={points.isError && !points.data}
            />
          </div>
        </div>
      </Panel>
    </>
  );
};

export default Logs;
