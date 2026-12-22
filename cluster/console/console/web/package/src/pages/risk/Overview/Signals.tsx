import { GetDetectionDataPointRequest_GroupBy } from "@/apis/visibilityv1/risk/vriskv1";
import { GetClusterSummaryRequest_Kind } from "@/apis/visibilityv1/visibilityv1";
import { StatTile, toPoints } from "@/components/Dashboard/components";
import { summaryTileState } from "@/components/Dashboard/queries";
import { compact } from "@/components/Dashboard/utils";
import { formatSeconds } from "@/components/ResourceLayout/overview";
import {
  seriesColor,
  STATUS_COLORS,
  useChartColorScheme,
} from "@/utils/charts/palette";
import { n, pct, periodLabel } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { plural } from "../common";
import {
  useDetectionDataPoint,
  useRiskCreated,
  useRiskEntities,
  useRiskTotals,
} from "./queries";
import { detectionsPath, waitedFor } from "./shared";

const Signals = (props: { periodMinutes: number }) => {
  const { periodMinutes } = props;
  const rangeLabel = periodLabel(periodMinutes);
  useChartColorScheme();

  const totals = useRiskTotals(periodMinutes, QUERY_PRIORITY.critical);
  const created = useRiskCreated(periodMinutes, QUERY_PRIORITY.critical);
  const entities = useRiskEntities(QUERY_PRIORITY.critical);
  const points = useDetectionDataPoint(
    periodMinutes,
    GetDetectionDataPointRequest_GroupBy.SEVERITY,
  );

  const detections = totals.data?.risk?.detection;
  const actions = totals.data?.risk?.responseAction;
  const fresh = created.data?.risk?.detection;

  const open = n(detections?.totalTriageOpen);
  const investigating = n(detections?.totalTriageInvestigating);
  const toTriage = open + investigating;
  const stale = n(detections?.totalStale);
  const oldest = waitedFor(detections?.oldestOpenAt);
  const severe =
    n(detections?.totalOpenHigh) + n(detections?.totalOpenCritical);

  const risky = entities.data;
  const highRisk = n(risky?.totalLevelHigh) + n(risky?.totalLevelCritical);

  const truePositive = n(fresh?.totalTruePositive);
  const benign = n(fresh?.totalBenignPositive);
  const falsePositive = n(fresh?.totalFalsePositive);
  const judged = truePositive + benign + falsePositive;
  const prev = fresh?.previous;
  const prevJudged =
    n(prev?.totalTruePositive) +
    n(prev?.totalBenignPositive) +
    n(prev?.totalFalsePositive);

  const triage = fresh?.triageTime;
  const prevTriage = prev?.triageTime;

  const pending = n(actions?.totalPendingApproval);
  const applied = n(actions?.totalApplied);
  const oldestApproval = waitedFor(actions?.oldestPendingApprovalAt);

  return (
    <section
      aria-label="Risk signals"
      className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-6"
    >
      <StatTile
        label="To triage"
        value={toTriage}
        badge={oldest && toTriage > 0 ? `oldest ${oldest}` : undefined}
        footer={
          toTriage === 0
            ? "Every Detection has been triaged"
            : `${compact(investigating)} investigating · ${compact(stale)} open > 24h`
        }
        bar={{ value: severe, total: toTriage, label: "high or critical" }}
        color={
          n(detections?.totalOpenCritical) > 0
            ? STATUS_COLORS.critical
            : severe > 0
              ? STATUS_COLORS.serious
              : STATUS_COLORS.warning
        }
        to="/risk/detections"
        {...summaryTileState(
          totals,
          GetClusterSummaryRequest_Kind.RISK_DETECTION,
        )}
      />

      <StatTile
        label="High-risk entities"
        value={highRisk}
        badge={
          n(risky?.maxScore) > 0 ? `top score ${n(risky?.maxScore)}` : undefined
        }
        footer={
          n(risky?.totalNumber) === 0
            ? "No User or Session is at risk"
            : `${plural(n(risky?.totalUser), "User")} · ${plural(n(risky?.totalSession), "Session")} at risk`
        }
        bar={{
          value: highRisk,
          total: n(risky?.totalNumber),
          label: "at high or critical risk",
        }}
        color={
          n(risky?.totalLevelCritical) > 0
            ? STATUS_COLORS.critical
            : STATUS_COLORS.serious
        }
        to="/risk/entities?minLevel=HIGH"
        isLoading={entities.isLoading}
        isError={entities.isError}
        hasData={entities.data !== undefined}
      />

      <StatTile
        label={`Detections · ${rangeLabel}`}
        value={n(fresh?.totalNumber)}
        trend={{
          cur: n(fresh?.totalNumber),
          prev: n(prev?.totalNumber),
          upIsGood: false,
          rangeLabel,
        }}
        points={toPoints(points.data?.datapoints)}
        footer={`${plural(n(fresh?.totalDetectionRule), "rule")} · ${plural(n(fresh?.totalUser), "User")}`}
        color={seriesColor(0)}
        to={detectionsPath({ triage: "all" }, periodMinutes)}
        {...summaryTileState(
          created,
          GetClusterSummaryRequest_Kind.RISK_DETECTION,
        )}
      />

      <StatTile
        label={`True positives · ${rangeLabel}`}
        value={pct(truePositive, judged)}
        valueLabel={judged > 0 ? `${pct(truePositive, judged)}%` : "—"}
        trend={
          judged > 0 && prevJudged > 0
            ? {
                cur: pct(truePositive, judged),
                prev: pct(n(prev?.totalTruePositive), prevJudged),
                upIsGood: true,
                rangeLabel,
              }
            : undefined
        }
        footer={
          judged > 0
            ? `${compact(truePositive)} true · ${compact(benign)} benign · ${compact(falsePositive)} false`
            : "No Detection raised in this window has a verdict yet"
        }
        bar={{ value: truePositive, total: judged, label: "of the verdicts" }}
        color={STATUS_COLORS.good}
        to={detectionsPath(
          { triage: "all", "verdicts[]": "FALSE_POSITIVE" },
          periodMinutes,
        )}
        {...summaryTileState(
          created,
          GetClusterSummaryRequest_Kind.RISK_DETECTION,
        )}
      />

      <StatTile
        label={`Time to triage · ${rangeLabel}`}
        value={triage?.p50Seconds ?? 0}
        valueLabel={triage ? formatSeconds(triage.p50Seconds) : "—"}
        badge={triage ? "median" : undefined}
        trend={
          triage && prevTriage
            ? {
                cur: Math.round(triage.p50Seconds),
                prev: Math.round(prevTriage.p50Seconds),
                upIsGood: false,
                rangeLabel,
              }
            : undefined
        }
        footer={
          triage
            ? `p90 ${formatSeconds(triage.p90Seconds)} · ${compact(n(triage.count))} triaged`
            : "No Detection raised in this window was triaged yet"
        }
        bar={{
          value: n(fresh?.totalTriageInvestigating) + n(fresh?.totalTriageClosed),
          total: n(fresh?.totalNumber),
          label: "of the Detections were triaged",
        }}
        color={seriesColor(4)}
        to={detectionsPath({ triage: "OPEN" }, periodMinutes)}
        {...summaryTileState(
          created,
          GetClusterSummaryRequest_Kind.RISK_DETECTION,
        )}
      />

      <StatTile
        label="Responses to approve"
        value={pending}
        badge={
          oldestApproval && pending > 0 ? `oldest ${oldestApproval}` : undefined
        }
        footer={`${compact(applied)} in effect · ${compact(n(actions?.totalFailed))} failed`}
        bar={{
          value: n(actions?.totalApprovalExpiringSoon),
          total: pending,
          label: "end within an hour",
        }}
        color={
          n(actions?.totalApprovalExpiringSoon) > 0
            ? STATUS_COLORS.serious
            : STATUS_COLORS.warning
        }
        to="/risk/responses?state=PENDING_APPROVAL"
        {...summaryTileState(
          totals,
          GetClusterSummaryRequest_Kind.RISK_RESPONSE_ACTION,
        )}
      />
    </section>
  );
};

export default Signals;
