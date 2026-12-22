import * as RiskP from "@/apis/riskv1/riskv1";
import {
  GetDetectionDataPointRequest_GroupBy,
  ListDetectionTopRequest_Dimension as Dimension,
} from "@/apis/visibilityv1/risk/vriskv1";
import SeriesChart from "@/components/Charts/SeriesChart";
import {
  Breakdown,
  MiniStat,
  MiniStatGrid,
  Panel,
  seriesPoints,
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
  AlertTriangle,
  Globe,
  Server,
  Siren,
  Swords,
  UserCheck,
  UserRound,
  Workflow,
  Zap,
} from "lucide-react";
import * as React from "react";
import { SEVERITY_META } from "../common";
import { useDetectionDataPoint, useDetectionTop, useRiskCreated } from "./queries";
import { detectionsPath, DurationStats, TopItem, topItemName, TopList } from "./shared";

const { Severity } = RiskP;

const SEVERITY_SERIES: { value: RiskP.Severity; color: () => string }[] = [
  { value: Severity.CRITICAL, color: () => STATUS_COLORS.critical },
  { value: Severity.HIGH, color: () => STATUS_COLORS.serious },
  { value: Severity.MEDIUM, color: () => STATUS_COLORS.warning },
  { value: Severity.LOW, color: () => seriesColor(0) },
];

const DetectionTop = (props: {
  dimension: Dimension;
  periodMinutes: number;
  title: string;
  icon: React.ComponentProps<typeof TopList>["icon"];
  param: string;
  emptyLabel: string;
  mono?: boolean;
}) => {
  const query = useDetectionTop(props.dimension, props.periodMinutes);
  return (
    <TopList
      title={props.title}
      icon={props.icon}
      items={query.data?.items}
      totalCount={query.data?.totalCount}
      totalOther={query.data?.totalOther}
      unit="Detections"
      isLoading={query.isLoading}
      isError={query.isError}
      emptyLabel={props.emptyLabel}
      mono={props.mono}
      to={(item: TopItem) =>
        detectionsPath(
          { triage: "all", [props.param]: topItemName(item) },
          props.periodMinutes,
        )
      }
    />
  );
};

const Activity = (props: { periodMinutes: number }) => {
  const { periodMinutes } = props;
  const rangeLabel = periodLabel(periodMinutes);
  useChartColorScheme();

  const created = useRiskCreated(periodMinutes, QUERY_PRIORITY.critical);
  const bySeverity = useDetectionDataPoint(
    periodMinutes,
    GetDetectionDataPointRequest_GroupBy.SEVERITY,
  );

  const fresh = created.data?.risk?.detection;
  const total = n(fresh?.totalNumber);
  const path = (params: Record<string, string | string[]> = {}) =>
    detectionsPath({ triage: "all", ...params }, periodMinutes);
  const judged =
    n(fresh?.totalTruePositive) +
    n(fresh?.totalBenignPositive) +
    n(fresh?.totalFalsePositive) +
    n(fresh?.totalUndetermined);

  const series = SEVERITY_SERIES.map((entry) => ({
    name: SEVERITY_META[entry.value].label,
    color: entry.color(),
    points: seriesPoints(bySeverity.data?.series, Severity[entry.value]),
  })).filter((entry) => entry.points.some((point) => point.value > 0));

  return (
    <Panel
      icon={Siren}
      title="Detection activity"
      description={`Raised in the last ${rangeLabel}, by severity`}
      to={path()}
      toLabel="All Detections"
    >
      <div className="flex flex-col gap-5">
        <MiniStatGrid>
          <MiniStat label="Raised" value={total} icon={Siren} to={path()} />
          <MiniStat
            label="High & critical"
            value={n(fresh?.totalSeverityHigh) + n(fresh?.totalSeverityCritical)}
            icon={AlertTriangle}
            tone={n(fresh?.totalSeverityCritical) > 0 ? "critical" : "default"}
            to={path({ "severities[]": ["HIGH", "CRITICAL"] })}
          />
          <MiniStat
            label="Still active"
            value={n(fresh?.totalActive)}
            icon={Zap}
            to={path({ "states[]": "ACTIVE" })}
          />
          <MiniStat
            label="Got a response"
            value={n(fresh?.totalResponded)}
            icon={Workflow}
            to={path({ isResponded: "true" })}
          />
          <MiniStat
            label="Users"
            value={n(fresh?.totalUser)}
            icon={UserRound}
          />
          <MiniStat
            label="Created by a User"
            value={n(fresh?.totalManual)}
            icon={UserCheck}
            to={path({ isManual: "true" })}
          />
        </MiniStatGrid>

        <SeriesChart
          height={260}
          stacked
          variant="bar"
          colors={series.map((entry) => entry.color)}
          series={series.map((entry) => ({
            name: entry.name,
            points: entry.points,
          }))}
          emptyLabel={
            bySeverity.isError
              ? "The Detection activity could not be loaded"
              : `No Detection was raised in the last ${rangeLabel}`
          }
        />

        <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
          <Breakdown title="Triage" note={`${compact(total)} Detections`}>
            <CompositionBar
              segments={[
                {
                  label: "Open",
                  value: n(fresh?.totalTriageOpen),
                  color: STATUS_COLORS.warning,
                },
                {
                  label: "Investigating",
                  value: n(fresh?.totalTriageInvestigating),
                  color: seriesColor(0),
                },
                {
                  label: "Closed",
                  value: n(fresh?.totalTriageClosed),
                  color: STATUS_COLORS.good,
                },
              ]}
              total={total}
            />
          </Breakdown>
          <Breakdown title="Verdicts" note={`${compact(judged)} judged`}>
            <CompositionBar
              segments={[
                {
                  label: "True positive",
                  value: n(fresh?.totalTruePositive),
                  color: STATUS_COLORS.critical,
                },
                {
                  label: "Benign positive",
                  value: n(fresh?.totalBenignPositive),
                  color: seriesColor(0),
                },
                {
                  label: "False positive",
                  value: n(fresh?.totalFalsePositive),
                  color: STATUS_COLORS.warning,
                },
                {
                  label: "Undetermined",
                  value: n(fresh?.totalUndetermined),
                  color: CHART_INK.muted,
                },
              ]}
              total={judged}
            />
          </Breakdown>
          <Breakdown
            title="Time to triage"
            note={
              fresh?.triageTime
                ? `${compact(n(fresh.triageTime.count))} triaged`
                : "none triaged yet"
            }
          >
            <DurationStats value={fresh?.triageTime} />
          </Breakdown>
        </div>

        <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
          <DetectionTop
            dimension={Dimension.USER}
            periodMinutes={periodMinutes}
            title="Top Users"
            icon={UserRound}
            param="userRef.name"
            emptyLabel={`No Detection of a User in the last ${rangeLabel}`}
          />
          <DetectionTop
            dimension={Dimension.MITRE_TECHNIQUE}
            periodMinutes={periodMinutes}
            title="Top ATT&CK techniques"
            icon={Swords}
            param="mitreTechniqueIDs[]"
            emptyLabel={`No technique in the last ${rangeLabel}`}
            mono
          />
          <DetectionTop
            dimension={Dimension.SERVICE}
            periodMinutes={periodMinutes}
            title="Top Services"
            icon={Server}
            param="serviceRef.name"
            emptyLabel={`No Detection of a Service in the last ${rangeLabel}`}
          />
          <DetectionTop
            dimension={Dimension.SOURCE_IP}
            periodMinutes={periodMinutes}
            title="Top source IPs"
            icon={Globe}
            param="sourceIP"
            emptyLabel={`No Detection of a source IP in the last ${rangeLabel}`}
            mono
          />
        </div>
      </div>
    </Panel>
  );
};

export default Activity;
