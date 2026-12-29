import { Service_Spec_Mode } from "@/apis/corev1/corev1";
import { EmptyHint, Panel } from "@/components/Dashboard/components";
import { SegmentedControl } from "@mantine/core";
import { useChartColorScheme } from "@/utils/charts/palette";
import { printServiceMode } from "@/utils/pb";
import { PanelTop } from "lucide-react";
import * as React from "react";
import { Link, useLocation } from "react-router";
import { formatMetric, formatSeconds, formatShare } from "./format";
import {
  ATTR,
  eq,
  isIn,
  isNotIn,
  METRICS,
  NOT_DENIED_REASONS,
} from "./metrics";
import {
  latestValue,
  sumBy,
  useMetric,
  type MetricData,
  type MetricQuery,
} from "./query";

const ROWS = 10;

type Order = "active" | "denied" | "slowest" | "failing";

const GROUP_BY = [ATTR.service, ATTR.namespace, ATTR.mode];
const DECIDED = isNotIn(ATTR.reason, NOT_DENIED_REASONS);

const ORDERS: { value: Order; label: string; query: MetricQuery }[] = [
  {
    value: "active",
    label: "Most active",
    query: {
      metric: METRICS.accessDecisions,
      operation: "increase",
      filters: [DECIDED],
    },
  },
  {
    value: "denied",
    label: "Most denied",
    query: {
      metric: METRICS.accessDecisions,
      operation: "increase",
      filters: [eq(ATTR.decision, "DENIED"), DECIDED],
    },
  },
  {
    value: "slowest",
    label: "Slowest",
    query: {
      metric: METRICS.httpRequestDuration,
      operation: { quantiles: [0.95] },
    },
  },
  {
    value: "failing",
    label: "Failing",
    query: {
      metric: METRICS.upstreamOperations,
      operation: "increase",
      filters: [eq(ATTR.outcome, "FAILURE")],
    },
  },
];

const printMode = (value?: string) => {
  const mode = Service_Spec_Mode[value as keyof typeof Service_Spec_Mode];
  return mode === undefined ? "—" : printServiceMode(mode);
};

const firstPoint = (data: MetricData | undefined, service: string) =>
  data?.series.find((series) => series.labels[ATTR.service] === service)
    ?.points[0];

const Cell = (props: {
  children: React.ReactNode;
  isLoading?: boolean;
  tone?: string;
}) => (
  <td
    className={`px-3 py-2.5 text-right tabular-nums ${props.tone ?? "text-slate-700"}`}
  >
    {props.isLoading ? (
      <span className="ml-auto block h-3 w-10 motion-safe:animate-pulse rounded bg-slate-100" />
    ) : (
      props.children
    )}
  </td>
);

const ServicesTable = () => {
  useChartColorScheme();
  const { search } = useLocation();
  const [order, setOrder] = React.useState<Order>("active");
  const selected = ORDERS.find((item) => item.value === order)!;
  const ranked = useMetric({
    ...selected.query,
    window: "total",
    groupBy: GROUP_BY,
    limit: ROWS,
    isLargestFirst: true,
  });
  const rows = (ranked.data?.series ?? []).filter(
    (series) => series.labels[ATTR.service] && series.points[0].value > 0,
  );
  const names = rows.map((series) => series.labels[ATTR.service]).sort();
  const enabled = names.length > 0;
  const filters = [isIn(ATTR.service, names)];

  const decisions = useMetric(
    {
      metric: METRICS.accessDecisions,
      operation: "increase",
      window: "total",
      groupBy: [ATTR.service, ATTR.decision],
      filters: [...filters, DECIDED],
      limit: ROWS * 2,
    },
    { enabled },
  );
  const latency = useMetric(
    {
      metric: METRICS.httpRequestDuration,
      operation: { quantiles: [0.95] },
      window: "total",
      groupBy: [ATTR.service],
      filters,
      limit: ROWS,
    },
    { enabled },
  );
  const failures = useMetric(
    {
      metric: METRICS.upstreamOperations,
      operation: "increase",
      window: "total",
      groupBy: [ATTR.service],
      filters: [...filters, eq(ATTR.outcome, "FAILURE")],
      limit: ROWS,
    },
    { enabled },
  );
  const sessions = useMetric(
    {
      metric: METRICS.accessSessionActive,
      operation: "last",
      window: "now",
      groupBy: [ATTR.service],
      filters,
      limit: ROWS,
    },
    { enabled },
  );

  return (
    <Panel
      icon={PanelTop}
      title="Services"
      description="The top Services of this time range. Open one to see its own metrics"
      actions={
        <SegmentedControl
          size="xs"
          aria-label="Order of the Services"
          value={order}
          onChange={(value) => setOrder(value as Order)}
          data={ORDERS.map(({ value, label }) => ({ value, label }))}
        />
      }
    >
      {ranked.isLoading ? (
        <div
          role="status"
          aria-label="Loading the Services"
          className="h-72 motion-safe:animate-pulse rounded-xl bg-slate-50"
        />
      ) : ranked.isError && !ranked.data ? (
        <EmptyHint>The Services could not be loaded</EmptyHint>
      ) : rows.length === 0 ? (
        <EmptyHint>
          {order === "denied"
            ? "No Service denied access in this time range"
            : order === "failing"
              ? "No upstream failed in this time range"
              : "No Service was accessed in this time range"}
        </EmptyHint>
      ) : (
        <div className="overflow-x-auto rounded-xl border border-slate-200">
          <table className="w-full min-w-[760px] text-left text-xs">
            <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
              <tr>
                <th className="px-3 py-2 font-semibold">Service</th>
                <th className="px-3 py-2 font-semibold">Mode</th>
                <th className="px-3 py-2 text-right font-semibold">
                  Decisions
                </th>
                <th className="px-3 py-2 text-right font-semibold">Denied</th>
                <th className="px-3 py-2 text-right font-semibold">
                  Denied share
                </th>
                <th className="px-3 py-2 text-right font-semibold">
                  Latency p95
                </th>
                <th className="px-3 py-2 text-right font-semibold">
                  Upstream failures
                </th>
                <th className="px-3 py-2 text-right font-semibold">
                  Open sessions
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {rows.map((row) => {
                const name = row.labels[ATTR.service];
                const matches = (labels: Record<string, string>) =>
                  labels[ATTR.service] === name;
                const total = sumBy(decisions.data, matches);
                const denied = sumBy(
                  decisions.data,
                  (labels) =>
                    matches(labels) && labels[ATTR.decision] === "DENIED",
                );
                const p95 = firstPoint(latency.data, name);
                const failed = sumBy(failures.data, matches);
                const active = latestValue(sessions.data, matches);
                return (
                  <tr
                    key={name}
                    data-agent-label={name}
                    data-agent-value={`${Math.round(total)} decisions, ${Math.round(denied)} denied`}
                    className="transition-colors duration-150 hover:bg-slate-50"
                  >
                    <td className="max-w-72 px-3 py-2.5">
                      <Link
                        to={`/core/services/${encodeURIComponent(name)}/metrics${search}`}
                        className="block truncate rounded font-semibold text-slate-800 underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-slate-400"
                      >
                        {name}
                      </Link>
                    </td>
                    <td className="whitespace-nowrap px-3 py-2.5 text-slate-500">
                      {printMode(row.labels[ATTR.mode])}
                    </td>
                    <Cell isLoading={decisions.isLoading}>
                      {formatMetric(total, "count")}
                    </Cell>
                    <Cell isLoading={decisions.isLoading}>
                      {formatMetric(denied, "count")}
                    </Cell>
                    <Cell
                      isLoading={decisions.isLoading}
                      tone={
                        total > 0 && denied / total >= 0.2
                          ? "font-semibold text-red-700"
                          : undefined
                      }
                    >
                      {formatShare(denied, total)}
                    </Cell>
                    <Cell isLoading={latency.isLoading}>
                      {p95
                        ? `${p95.isLowerBound ? "> " : ""}${formatSeconds(p95.value)}`
                        : "—"}
                    </Cell>
                    <Cell
                      isLoading={failures.isLoading}
                      tone={
                        failed >= 1 && failed / Math.max(total, 1) >= 0.01
                          ? "font-semibold text-red-700"
                          : undefined
                      }
                    >
                      {formatMetric(failed, "count")}
                    </Cell>
                    <Cell isLoading={sessions.isLoading}>
                      {active === undefined
                        ? "—"
                        : formatMetric(active, "count")}
                    </Cell>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
};

export default ServicesTable;
