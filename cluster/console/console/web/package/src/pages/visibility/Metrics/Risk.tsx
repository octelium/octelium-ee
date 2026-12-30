import { Severity } from "@/apis/riskv1/riskv1";
import { Panel } from "@/components/Dashboard/components";
import Attention from "@/components/Metrics/Attention";
import MetricBars from "@/components/Metrics/MetricBars";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, METRICS } from "@/components/Metrics/metrics";
import MetricTile, { MetricTiles } from "@/components/Metrics/MetricTile";
import {
  latestBy,
  latestValue,
  mergeSeries,
  sumBy,
  totalsBy,
  useMetric,
  type MetricQuery,
} from "@/components/Metrics/query";
import { levelColor } from "@/pages/risk/common";
import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { LaptopMinimalCheck, Radar, Siren } from "lucide-react";

type Labels = Record<string, string>;

const DETECTIONS: MetricQuery = {
  metric: METRICS.riskDetections,
  operation: "increase",
  groupBy: [ATTR.riskSeverity],
};

const isUrgent = (labels: Labels) =>
  ["HIGH", "CRITICAL"].includes(labels[ATTR.riskSeverity]);
const isApplied = (labels: Labels) =>
  labels[ATTR.riskActionState] === "APPLIED";
const isApproved = (labels: Labels) =>
  labels[ATTR.accessRequestStatus] === "APPROVED";
const isValidity = (validity: string) => (labels: Labels) =>
  labels[ATTR.deviceBindingValidity] === validity;

const severityColor = (severity: string) =>
  levelColor(Severity[severity as keyof typeof Severity]);

const Risk = () => {
  useChartColorScheme();
  const detections = useMetric(DETECTIONS, {
    priority: QUERY_PRIORITY.critical,
  });
  const previous = useMetric(
    { ...DETECTIONS, window: "previous" },
    { priority: QUERY_PRIORITY.high },
  );
  const actions = useMetric({
    metric: METRICS.riskActions,
    operation: "increase",
    groupBy: [ATTR.riskActionState],
  });
  const overdue = useMetric({
    metric: METRICS.riskActionsOverdue,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.riskActionPhase],
  });
  const responses = useMetric({
    metric: METRICS.riskResponses,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.reason],
  });
  const lagQuery: MetricQuery = {
    metric: METRICS.riskSourceLag,
    operation: "maximum",
    groupBy: [ATTR.logType],
  };
  const lag = useMetric(lagQuery);
  const lagNow = useMetric({ ...lagQuery, groupBy: undefined, window: "now" });
  const evaluations = useMetric({
    metric: METRICS.riskRuleRuns,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const evaluationTime = useMetric({
    metric: METRICS.riskRuleDuration,
    operation: { quantiles: [0.5, 0.95] },
  });
  const requests = useMetric({
    metric: METRICS.accessRequests,
    operation: "increase",
    groupBy: [ATTR.accessRequestStatus],
  });
  const pending = useMetric({
    metric: METRICS.accessRequestsPending,
    operation: "maximum",
    window: "now",
  });
  const bindings = useMetric({
    metric: METRICS.deviceBindings,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.deviceBindingValidity],
  });
  const inventories = useMetric({
    metric: METRICS.deviceInventoryAge,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.deviceManagerType],
  });
  const polls = useMetric({
    metric: METRICS.deviceManagerPolls,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });

  const urgent = Math.round(sumBy(detections.data, isUrgent));
  const lost = Math.round(latestValue(bindings.data, isValidity("LOST")) ?? 0);
  const approved = Math.round(sumBy(requests.data, isApproved));

  return (
    <>
      <MetricTiles>
        <MetricTile
          label="Detections"
          value={
            detections.data?.isRecorded === false
              ? undefined
              : sumBy(detections.data)
          }
          previous={
            previous.data?.isRecorded ? sumBy(previous.data) : undefined
          }
          upIsGood={false}
          points={mergeSeries(detections.data)}
          footer={`${urgent.toLocaleString()} high or critical`}
          to="/risk/detections"
          results={[detections]}
        />
        <MetricTile
          label="Applied responses"
          value={
            actions.data?.isRecorded === false
              ? undefined
              : sumBy(actions.data, isApplied)
          }
          points={mergeSeries(actions.data, isApplied)}
          footer="Limits on Users and Sessions"
          to="/risk/responses"
          results={[actions]}
        />
        <MetricTile
          label="Late responses"
          value={latestValue(overdue.data)}
          footer="Not applied or reverted in time"
          results={[overdue]}
        />
        <MetricTile
          label="Log delay"
          value={latestValue(lagNow.data)}
          format="seconds"
          points={mergeSeries(lag.data)}
          footer="About 1 min is normal"
          results={[lagNow]}
        />
        <MetricTile
          label="Pending Requests"
          value={latestValue(pending.data)}
          footer={`${approved.toLocaleString()} approved in this time range`}
          to="/access/requests?state=PENDING"
          results={[pending]}
        />
        <MetricTile
          label="Suspended Devices"
          value={latestValue(bindings.data, isValidity("SUSPENDED"))}
          footer={`${lost.toLocaleString()} no longer in the inventory`}
          to="/core/devices"
          results={[bindings]}
        />
      </MetricTiles>

      <Attention areas={["risk"]} />

      <Panel
        icon={Siren}
        title="Detections and responses"
        description="What the DetectionRules found, and what the Cluster did about it"
        to="/risk/detections"
        toLabel="Detections"
      >
        <div className="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
          <div className="flex min-w-0 flex-col gap-5">
            <MetricChart
              title="Detections, by severity"
              result={detections}
              groupBy={ATTR.riskSeverity}
              colorOf={severityColor}
              variant="bar"
              height={200}
              emptyLabel="Nothing was detected in this time range"
            />
            <MetricChart
              title="Responses, by new state"
              result={actions}
              groupBy={ATTR.riskActionState}
              variant="bar"
              height={160}
              isRare
              emptyLabel="No response changed in this time range"
            />
          </div>
          <div className="flex min-w-0 flex-col gap-6">
            <MetricBars
              title="Decisions of the ResponsePolicies"
              items={totalsBy(responses.data, ATTR.reason)}
              isLoading={responses.isLoading}
              isError={responses.isError && !responses.data}
              emptyLabel="No ResponsePolicy matched a Detection"
            />
            <MetricBars
              title="Late responses now"
              items={latestBy(overdue.data, ATTR.riskActionPhase).filter(
                (item) => item.value > 0,
              )}
              color={STATUS_COLORS.critical}
              hasShare={false}
              isLoading={overdue.isLoading}
              isError={overdue.isError && !overdue.data}
              emptyLabel="Every response is on time"
            />
          </div>
        </div>
      </Panel>

      <Panel
        icon={Radar}
        title="Risk engine"
        description="Whether the DetectionRules see every log in time. Detections can be missing while they are behind"
        to="/risk/rules"
        toLabel="DetectionRules"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Log delay, by type"
            result={lag}
            groupBy={ATTR.logType}
            format="seconds"
          />
          <MetricChart
            title="Evaluation time"
            result={evaluationTime}
            format="seconds"
          />
          <MetricChart
            title="Evaluations, by result"
            result={evaluations}
            groupBy={ATTR.outcome}
            variant="bar"
            emptyLabel="No DetectionRule was evaluated in this time range"
          />
        </div>
      </Panel>

      <Panel
        icon={LaptopMinimalCheck}
        title="Access Requests and Devices"
        description="Temporary access, and what the DeviceManagers know about the Devices"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Access Requests, by new status"
            result={requests}
            groupBy={ATTR.accessRequestStatus}
            variant="bar"
            isRare
            emptyLabel="No Request changed in this time range"
          />
          <MetricChart
            title="Inventory updates, by result"
            result={polls}
            groupBy={ATTR.outcome}
            variant="bar"
            isRare
            emptyLabel="No inventory was read in this time range"
          />
          <div className="flex min-w-0 flex-col gap-6">
            <MetricBars
              title="Linked Devices, by state"
              items={latestBy(bindings.data, ATTR.deviceBindingValidity).filter(
                (item) => item.value > 0,
              )}
              isLoading={bindings.isLoading}
              isError={bindings.isError && !bindings.data}
              emptyLabel="No Device is linked to a DeviceManager"
            />
            <MetricBars
              title="Age of the Device inventories"
              items={latestBy(inventories.data, ATTR.deviceManagerType)}
              format="seconds"
              hasShare={false}
              isLoading={inventories.isLoading}
              isError={inventories.isError && !inventories.data}
              emptyLabel="No DeviceManager is used"
            />
          </div>
        </div>
      </Panel>
    </>
  );
};

export default Risk;
