import { Panel } from "@/components/Dashboard/components";
import {
  CHART_INK,
  seriesColor,
  STATUS_COLORS,
  useChartColorScheme,
} from "@/utils/charts/palette";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { ShieldCheck } from "lucide-react";
import * as React from "react";
import MetricBars from "./MetricBars";
import MetricChart from "./MetricChart";
import { ATTR, METRICS, UNDECIDED_REASONS } from "./metrics";
import {
  sumBy,
  totalsBy,
  useMetric,
  type MetricData,
  type MetricQuery,
  type MetricSeries,
} from "./query";

type Labels = Record<string, string>;

export const isAllowed = (labels: Labels) =>
  labels[ATTR.decision] === "ALLOWED";

export const isUndecided = (labels: Labels) =>
  UNDECIDED_REASONS.includes(labels[ATTR.reason]);

const isUnauthenticated = (labels: Labels) =>
  labels[ATTR.reason] === "UNAUTHENTICATED";

export const isDenied = (labels: Labels) =>
  labels[ATTR.decision] === "DENIED" &&
  !isUndecided(labels) &&
  !isUnauthenticated(labels);

const DECISIONS: MetricQuery = {
  metric: METRICS.accessDecisions,
  operation: "increase",
  groupBy: [ATTR.decision, ATTR.reason],
  limit: 100,
};

export const useDecisions = () =>
  useMetric(DECISIONS, { priority: QUERY_PRIORITY.critical });

export const usePreviousDecisions = () =>
  useMetric(
    { ...DECISIONS, window: "previous" },
    { priority: QUERY_PRIORITY.high },
  );

const only = (
  data: MetricData | undefined,
  matches: (labels: Labels) => boolean,
): MetricData | undefined =>
  data && {
    ...data,
    series: data.series.filter((series) => matches(series.labels)),
  };

const REASON_COLORS: Record<string, number> = {
  NO_POLICY_MATCH: 0,
  POLICY_MATCH: 4,
  DEVICE_NOT_ACTIVE: 2,
  STEP_UP_REQUIRED: 3,
  SCOPE_UNAUTHORIZED: 5,
  SESSION_NOT_ACTIVE: 7,
  AUTHENTICATOR_AUTHENTICATION_REQUIRED: 6,
};

const reasonColor = (key: string) =>
  key in REASON_COLORS ? seriesColor(REASON_COLORS[key]) : CHART_INK.muted;

const deniedReason = (series: MetricSeries) => {
  if (!isDenied(series.labels)) return undefined;
  const reason = series.labels[ATTR.reason];
  return reason in REASON_COLORS ? reason : "OTHER_REASONS";
};

const allowedDecision = (series: MetricSeries) =>
  isAllowed(series.labels) ? "ALLOWED" : undefined;

export const Decisions = (props: { description: string; logs: string }) => {
  useChartColorScheme();
  const result = useDecisions();
  const rejections = useMetric({
    metric: METRICS.accessRejections,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.reason],
  });
  const { data } = result;
  const total = sumBy(data) + sumBy(rejections.data);
  const notDecided = [
    ...totalsBy(
      only(data, (labels) => isUndecided(labels) || isUnauthenticated(labels)),
      ATTR.reason,
    ),
    ...totalsBy(rejections.data, ATTR.reason),
  ]
    .filter((item) => item.value > 0)
    .sort((a, b) => b.value - a.value);

  return (
    <Panel
      icon={ShieldCheck}
      title="Access decisions"
      description={props.description}
      to={props.logs}
      toLabel="Denied requests"
    >
      <div className="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-5">
          <MetricChart
            title="Denied, by reason"
            result={result}
            keyOf={deniedReason}
            colorOf={reasonColor}
            variant="bar"
            height={200}
            emptyLabel="Nothing was denied in this time range"
          />
          <MetricChart
            title="Allowed"
            result={result}
            keyOf={allowedDecision}
            variant="bar"
            height={120}
          />
        </div>
        <div className="flex min-w-0 flex-col gap-6">
          <MetricBars
            title="Why access was denied"
            items={totalsBy(only(data, isDenied), ATTR.reason).map((item) => ({
              ...item,
              color: reasonColor(item.key),
            }))}
            isLoading={result.isLoading}
            isError={result.isError && !data}
            emptyLabel="Nothing was denied in this time range"
          />
          {notDecided.length > 0 && (
            <MetricBars
              title="Refused without a decision"
              items={notDecided}
              color={STATUS_COLORS.warning}
              total={total}
            />
          )}
        </div>
      </div>
    </Panel>
  );
};
