import { Panel } from "@/components/Dashboard/components";
import { twMerge } from "@/lib/utils";
import {
  CHART_INK,
  seriesColor,
  STATUS_COLORS,
  useChartColorScheme,
} from "@/utils/charts/palette";
import { ArrowLeftRight, Server } from "lucide-react";
import * as React from "react";
import type { AccessKind } from "./AccessTiles";
import MetricBars from "./MetricBars";
import MetricChart from "./MetricChart";
import { ATTR, eq, METRICS } from "./metrics";
import { totalsBy, useMetric, type MetricSeries } from "./query";

export const LATENCY_QUANTILES = [0.5, 0.95, 0.99];

const NO_RESPONSE = "No response";

const STATUS_CLASSES: Record<string, string> = {
  "1": "1xx",
  "2": "2xx success",
  "3": "3xx redirect",
  "4": "4xx client error",
  "5": "5xx server error",
};

const statusClass = (series: MetricSeries) => {
  const status = series.labels[ATTR.httpStatus];
  return STATUS_CLASSES[status?.[0]] ?? NO_RESPONSE;
};

const statusClassColor = (key: string) => {
  switch (key[0]) {
    case "2":
      return STATUS_COLORS.good;
    case "3":
      return seriesColor(0);
    case "4":
      return STATUS_COLORS.warning;
    case "5":
      return STATUS_COLORS.critical;
    default:
      return key === NO_RESPONSE ? CHART_INK.muted : undefined;
  }
};

const keep = (key: string) => key;

const Responses = () => {
  const result = useMetric({
    metric: METRICS.httpRequestDuration,
    operation: "observations",
    groupBy: [ATTR.httpStatus],
  });

  return (
    <MetricChart
      title="HTTP responses, by status"
      result={result}
      keyOf={statusClass}
      nameOf={keep}
      colorOf={statusClassColor}
      variant="bar"
    />
  );
};

const RequestLatency = () => (
  <MetricChart
    title="HTTP request latency"
    result={useMetric({
      metric: METRICS.httpRequestDuration,
      operation: { quantiles: LATENCY_QUANTILES },
    })}
    nameOf={keep}
    format="seconds"
  />
);

const Bytes = () => (
  <MetricChart
    title="Traffic with the clients"
    result={useMetric({
      metric: METRICS.accessIO,
      operation: "rate",
      groupBy: [ATTR.direction],
    })}
    groupBy={ATTR.direction}
    format="bytesPerSecond"
  />
);

const Sessions = () => (
  <MetricChart
    title="Open sessions"
    result={useMetric({
      metric: METRICS.accessSessionActive,
      operation: "last",
    })}
  />
);

const SessionDuration = () => (
  <MetricChart
    title="Session duration"
    result={useMetric({
      metric: METRICS.accessSessionDuration,
      operation: { quantiles: LATENCY_QUANTILES },
    })}
    nameOf={keep}
    format="seconds"
  />
);

const CHARTS: Record<AccessKind, React.ComponentType[]> = {
  cluster: [RequestLatency, Responses, Sessions, Bytes],
  mixed: [RequestLatency, Responses, Sessions, Bytes],
  requests: [RequestLatency, Responses, Bytes],
  sessions: [Sessions, SessionDuration, Bytes],
  queries: [Bytes],
};

export const Traffic = (props: { kind: AccessKind }) => {
  const charts = CHARTS[props.kind];

  return (
    <Panel
      icon={ArrowLeftRight}
      title="Traffic"
      description="How fast requests are answered, and how much is transferred"
    >
      <div
        className={twMerge(
          "grid gap-6",
          charts.length === 3 && "lg:grid-cols-3",
          charts.length === 4 && "lg:grid-cols-2",
        )}
      >
        {charts.map((Chart, index) => (
          <Chart key={index} />
        ))}
      </div>
    </Panel>
  );
};

export const Upstreams = (props: { serviceLinks?: boolean }) => {
  useChartColorScheme();
  const failures = useMetric({
    metric: METRICS.upstreamOperations,
    operation: "increase",
    groupBy: [ATTR.reason],
    filters: [eq(ATTR.outcome, "FAILURE")],
  });
  const latency = useMetric({
    metric: METRICS.upstreamDuration,
    operation: { quantiles: LATENCY_QUANTILES },
  });
  const unhealthy = useMetric(
    {
      metric: METRICS.upstreamUnhealthy,
      operation: "last",
      window: "now",
      groupBy: [ATTR.service],
      limit: 10,
      isLargestFirst: true,
    },
    { enabled: props.serviceLinks ?? false },
  );
  const failovers = useMetric({
    metric: METRICS.upstreamFailovers,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.reason],
  });
  const services = (unhealthy.data?.series ?? [])
    .map((series) => ({
      key: series.labels[ATTR.service] ?? "",
      value: series.points.at(-1)!.value,
    }))
    .filter((item) => item.key && item.value > 0)
    .map((item) => ({
      ...item,
      name: item.key,
      to: `/core/services/${encodeURIComponent(item.key)}/metrics`,
    }));

  return (
    <Panel
      icon={Server}
      title="Upstreams"
      description="Whether Vigil reaches the applications behind the Services"
    >
      <div className="grid gap-6 lg:grid-cols-3">
        <MetricChart
          title="Failures, by cause"
          result={failures}
          groupBy={ATTR.reason}
          variant="bar"
          isRare
          isProblem
          emptyLabel="No upstream failed in this time range"
        />
        <MetricChart
          title="Time to the first response"
          result={latency}
          nameOf={keep}
          format="seconds"
        />
        <div className="flex min-w-0 flex-col gap-6">
          {props.serviceLinks && (
            <MetricBars
              title="Unhealthy endpoints now"
              items={services}
              color={STATUS_COLORS.warning}
              hasShare={false}
              isLoading={unhealthy.isLoading}
              isError={unhealthy.isError && !unhealthy.data}
              emptyLabel="No unhealthy endpoint"
            />
          )}
          <MetricBars
            title="Failovers, by cause"
            items={totalsBy(failovers.data, ATTR.reason)}
            isLoading={failovers.isLoading}
            isError={failovers.isError && !failovers.data}
            emptyLabel="No failover in this time range"
          />
        </div>
      </div>
    </Panel>
  );
};
