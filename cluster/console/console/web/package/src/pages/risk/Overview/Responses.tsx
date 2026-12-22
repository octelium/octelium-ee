import {
  GetResponseActionDataPointRequest_GroupBy,
  ListResponseActionTopRequest_Dimension as Dimension,
} from "@/apis/visibilityv1/risk/vriskv1";
import SeriesChart from "@/components/Charts/SeriesChart";
import {
  Breakdown,
  MiniStat,
  MiniStatGrid,
  Panel,
  toPoints,
} from "@/components/Dashboard/components";
import { compact } from "@/components/Dashboard/utils";
import { CompositionBar } from "@/components/ResourceInventory/InventoryTable";
import {
  CHART_INK,
  seriesColor,
  STATUS_COLORS,
  useChartColorScheme,
} from "@/utils/charts/palette";
import { n, periodLabel } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import {
  FileText,
  ShieldBan,
  ShieldCheck,
  ShieldX,
  UserCheck,
  UserRound,
  Workflow,
} from "lucide-react";
import { EFFECT_META } from "../common";
import {
  useResponseActionDataPoint,
  useResponseActionTop,
  useRiskCreated,
  useRiskTotals,
} from "./queries";
import { DurationStats, topItemName, TopList } from "./shared";

const EFFECT_SERIES = [
  { key: "RESTRICT_ACCESS", name: EFFECT_META.restrictAccess.label, slot: 0 },
  { key: "REVOKE_SESSIONS", name: EFFECT_META.revokeSessions.label, slot: 1 },
  {
    key: "REQUIRE_REAUTHENTICATION",
    name: EFFECT_META.requireReauthentication.label,
    slot: 2,
  },
];

const Responses = (props: { periodMinutes: number }) => {
  const { periodMinutes } = props;
  const rangeLabel = periodLabel(periodMinutes);
  useChartColorScheme();

  const totals = useRiskTotals(periodMinutes, QUERY_PRIORITY.critical);
  const created = useRiskCreated(periodMinutes, QUERY_PRIORITY.critical);
  const byEffect = useResponseActionDataPoint(
    periodMinutes,
    GetResponseActionDataPointRequest_GroupBy.EFFECT_TYPE,
  );
  const topPolicies = useResponseActionTop(
    Dimension.RESPONSE_POLICY,
    periodMinutes,
  );
  const topUsers = useResponseActionTop(Dimension.USER, periodMinutes);

  const policies = totals.data?.risk?.responsePolicy;
  const fresh = created.data?.risk?.responseAction;
  const total = n(fresh?.totalNumber);
  const inProgress =
    n(fresh?.totalApproved) + n(fresh?.totalApplying) + n(fresh?.totalReverting);
  const ended =
    n(fresh?.totalRejected) +
    n(fresh?.totalExpired) +
    n(fresh?.totalCancelled) +
    n(fresh?.totalReverted);

  const series = EFFECT_SERIES.map((entry) => ({
    name: entry.name,
    color: seriesColor(entry.slot),
    points: toPoints(
      byEffect.data?.series.find((item) => item.key === entry.key)?.datapoints,
    ),
  })).filter((entry) => entry.points.some((point) => point.value > 0));

  return (
    <Panel
      icon={ShieldBan}
      title="Response activity"
      description={`Response Actions created in the last ${rangeLabel}, by effect`}
      to="/risk/responses"
      toLabel="All Response Actions"
    >
      <div className="flex flex-col gap-5">
        <MiniStatGrid>
          <MiniStat label="Created" value={total} icon={ShieldBan} />
          <MiniStat
            label="Were applied"
            value={n(fresh?.totalWasApplied)}
            icon={ShieldCheck}
          />
          <MiniStat
            label="Failed"
            value={n(fresh?.totalFailed)}
            icon={ShieldX}
            tone={n(fresh?.totalFailed) > 0 ? "critical" : "default"}
          />
          <MiniStat
            label="Simulated"
            value={n(fresh?.totalSimulated)}
            icon={FileText}
          />
          <MiniStat
            label="Users affected"
            value={n(fresh?.totalUser)}
            icon={UserRound}
          />
          <MiniStat
            label="Created by a User"
            value={n(fresh?.totalFromUser)}
            icon={UserCheck}
          />
        </MiniStatGrid>

        <SeriesChart
          height={220}
          stacked
          variant="bar"
          colors={series.map((entry) => entry.color)}
          series={series.map((entry) => ({
            name: entry.name,
            points: entry.points,
          }))}
          emptyLabel={
            byEffect.isError
              ? "The response activity could not be loaded"
              : `No Response Action was created in the last ${rangeLabel}`
          }
        />

        <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
          <Breakdown title="Outcome" note={`${compact(total)} Response Actions`}>
            <CompositionBar
              segments={[
                {
                  label: "To approve",
                  value: n(fresh?.totalPendingApproval),
                  color: STATUS_COLORS.warning,
                },
                {
                  label: "In progress",
                  value: inProgress,
                  color: seriesColor(0),
                },
                {
                  label: "In effect",
                  value: n(fresh?.totalApplied),
                  color: STATUS_COLORS.serious,
                },
                {
                  label: "Completed",
                  value: n(fresh?.totalCompleted),
                  color: STATUS_COLORS.good,
                },
                {
                  label: "Failed",
                  value: n(fresh?.totalFailed),
                  color: STATUS_COLORS.critical,
                },
                {
                  label: "Ended or rejected",
                  value: ended,
                  color: CHART_INK.muted,
                },
                {
                  label: "Simulated",
                  value: n(fresh?.totalSimulated),
                  color: CHART_INK.axis,
                },
              ]}
              total={total}
            />
          </Breakdown>
          <Breakdown
            title="Time to approve or reject"
            note={
              fresh?.approvalTime
                ? `${compact(n(fresh.approvalTime.count))} decided`
                : "none decided yet"
            }
          >
            <DurationStats value={fresh?.approvalTime} />
          </Breakdown>
          <Breakdown
            title="Response Policies by mode"
            note={`${compact(n(policies?.totalEnforced))} act on Detections`}
          >
            <CompositionBar
              segments={[
                {
                  label: "Automatic",
                  value: n(policies?.totalAutomatic),
                  color: seriesColor(0),
                },
                {
                  label: "Require approval",
                  value: n(policies?.totalRequireApproval),
                  color: seriesColor(1),
                },
                {
                  label: "Report only",
                  value: n(policies?.totalReportOnly),
                  color: CHART_INK.muted,
                },
              ]}
              total={n(policies?.totalNumber)}
            />
          </Breakdown>
        </div>

        <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
          <TopList
            title="Top Response Policies"
            icon={Workflow}
            items={topPolicies.data?.items}
            totalCount={topPolicies.data?.totalCount}
            totalOther={topPolicies.data?.totalOther}
            unit="Response Actions"
            isLoading={topPolicies.isLoading}
            isError={topPolicies.isError}
            emptyLabel={`No Response Policy acted in the last ${rangeLabel}`}
            to={(item) =>
              `/risk/responses?responsePolicyRef.name=${encodeURIComponent(topItemName(item))}`
            }
          />
          <TopList
            title="Most affected Users"
            icon={UserRound}
            items={topUsers.data?.items}
            totalCount={topUsers.data?.totalCount}
            totalOther={topUsers.data?.totalOther}
            unit="Response Actions"
            isLoading={topUsers.isLoading}
            isError={topUsers.isError}
            emptyLabel={`No User was affected in the last ${rangeLabel}`}
            to={(item) =>
              `/risk/responses?userRef.name=${encodeURIComponent(topItemName(item))}`
            }
          />
        </div>
      </div>
    </Panel>
  );
};

export default Responses;
