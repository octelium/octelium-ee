import * as RiskP from "@/apis/riskv1/riskv1";
import { GetDetectionDataPointRequest_GroupBy } from "@/apis/visibilityv1/risk/vriskv1";
import SeriesChart from "@/components/Charts/SeriesChart";
import {
  Breakdown,
  DeltaStat,
  DeltaStatGrid,
  toPoints,
} from "@/components/Dashboard/components";
import { compact } from "@/components/Dashboard/utils";
import { CompositionBar } from "@/components/ResourceInventory/InventoryTable";
import { formatSeconds } from "@/components/ResourceLayout/overview";
import {
  CHART_INK,
  seriesColor,
  STATUS_COLORS,
  useChartColorScheme,
} from "@/utils/charts/palette";
import { getResourceRef } from "@/utils/pb";
import { pct } from "@/utils/visibility";
import { useDetectionDataPoint, useDetectionRuleSummary } from "../queries";

const PERIOD_MINUTES = 14 * 24 * 60;

const Quality = (props: { item: RiskP.DetectionRule }) => {
  const ref = getResourceRef(props.item);
  useChartColorScheme();
  const summary = useDetectionRuleSummary(PERIOD_MINUTES, ref);
  const points = useDetectionDataPoint(
    PERIOD_MINUTES,
    GetDetectionDataPointRequest_GroupBy.GROUP_BY_UNSET,
    ref,
  );

  if (summary.isLoading) {
    return (
      <div className="m-4 h-40 motion-safe:animate-pulse rounded-lg bg-slate-100" />
    );
  }
  if (!summary.data) {
    return (
      <p className="p-4 text-xs text-slate-500">
        The Detections of this Detection Rule could not be summarized.
      </p>
    );
  }

  const data = summary.data;
  const prev = data.previous;
  const judged =
    data.totalTruePositive +
    data.totalBenignPositive +
    data.totalFalsePositive +
    data.totalUndetermined;
  const decided = judged - data.totalUndetermined;

  return (
    <div className="flex flex-col gap-4 p-4">
      <DeltaStatGrid>
        <DeltaStat
          label="Detections"
          value={data.totalNumber}
          prev={prev?.totalNumber}
          upIsGood={false}
          rangeLabel="14d"
        />
        <DeltaStat
          label="Matches"
          value={data.totalMatch}
          prev={prev?.totalMatch}
          upIsGood={false}
          rangeLabel="14d"
        />
        <DeltaStat
          label="Users"
          value={data.totalUser}
          prev={prev?.totalUser}
          upIsGood={false}
          rangeLabel="14d"
        />
        <DeltaStat
          label="False positives"
          value={data.totalFalsePositive}
          prev={prev?.totalFalsePositive}
          upIsGood={false}
          rangeLabel="14d"
        />
      </DeltaStatGrid>

      <SeriesChart
        height={180}
        variant="bar"
        colors={[seriesColor(0)]}
        series={[
          { name: "Detections", points: toPoints(points.data?.datapoints) },
        ]}
        emptyLabel="No Detection was raised in the last 14 days"
      />

      <Breakdown
        title="Verdicts"
        note={
          decided > 0
            ? `${pct(data.totalTruePositive, decided)}% true positives`
            : "no verdict yet"
        }
      >
        <CompositionBar
          segments={[
            {
              label: "True positive",
              value: data.totalTruePositive,
              color: STATUS_COLORS.critical,
            },
            {
              label: "Benign positive",
              value: data.totalBenignPositive,
              color: seriesColor(0),
            },
            {
              label: "False positive",
              value: data.totalFalsePositive,
              color: STATUS_COLORS.warning,
            },
            {
              label: "Undetermined",
              value: data.totalUndetermined,
              color: CHART_INK.muted,
            },
          ]}
          total={judged}
        />
        {data.triageTime && (
          <span className="text-micro font-normal text-slate-500">
            Triaged within {formatSeconds(data.triageTime.p50Seconds)} (median)
            and {formatSeconds(data.triageTime.p90Seconds)} (p90) for{" "}
            {compact(data.triageTime.count)} Detections
          </span>
        )}
      </Breakdown>
    </div>
  );
};

export default Quality;
