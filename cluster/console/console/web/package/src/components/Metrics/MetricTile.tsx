import { StatTile } from "@/components/Dashboard/components";
import { seriesColor, useChartColorScheme } from "@/utils/charts/palette";
import { periodLabel } from "@/utils/visibility";
import * as React from "react";
import { formatMetric, type MetricFormat } from "./format";
import { mergeSeries, type MetricResult } from "./query";
import { useMetricsScope } from "./scope";

const MetricTile = (props: {
  label: string;
  value: number | undefined;
  format?: MetricFormat;
  isLowerBound?: boolean;
  badge?: string;
  footer: React.ReactNode;
  previous?: number;
  upIsGood?: boolean;
  points?: ReturnType<typeof mergeSeries>;
  color?: string;
  to?: string;
  results: MetricResult[];
}) => {
  useChartColorScheme();
  const { periodMinutes } = useMetricsScope();
  const format = props.format ?? "count";
  const { value } = props;
  const isLoading = props.results.some((result) => result.isLoading);
  const scale = format === "seconds" ? 1_000 : 1;

  return (
    <StatTile
      label={props.label}
      value={value ?? 0}
      valueLabel={
        value === undefined
          ? "—"
          : `${props.isLowerBound ? "> " : ""}${formatMetric(value, format)}`
      }
      badge={props.badge}
      footer={value === undefined && !isLoading ? "No data" : props.footer}
      trend={
        value !== undefined && props.previous !== undefined && !isLoading
          ? {
              cur: value * scale,
              prev: props.previous * scale,
              upIsGood: props.upIsGood ?? true,
              rangeLabel: periodLabel(periodMinutes),
            }
          : undefined
      }
      isTrendBelow
      points={props.points}
      color={props.color ?? seriesColor(0)}
      to={props.to}
      isLoading={isLoading}
      isError={props.results.some((result) => result.isError)}
      hasData={props.results.every((result) => result.data)}
    />
  );
};

export const MetricTiles = (props: { children: React.ReactNode }) => (
  <div className="@container">
    <div className="grid grid-cols-1 gap-3 @min-[340px]:grid-cols-2 @min-[620px]:grid-cols-3 @min-[900px]:grid-cols-6">
      {props.children}
    </div>
  </div>
);

export default MetricTile;
