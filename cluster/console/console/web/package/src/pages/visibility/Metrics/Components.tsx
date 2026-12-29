import { EmptyHint, Panel } from "@/components/Dashboard/components";
import { formatMetric, formatSeconds } from "@/components/Metrics/format";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, component, METRICS } from "@/components/Metrics/metrics";
import {
  seriesLatest,
  sumBy,
  useMetric,
  type MetricData,
  type MetricQuery,
} from "@/components/Metrics/query";
import { useChartColorScheme } from "@/utils/charts/palette";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { ArrowLeft, Boxes, Cpu } from "lucide-react";
import { useSearchParams } from "react-router";

const COMPONENT_PARAM = "component";
const INSTANCES = [ATTR.component, ATTR.componentNamespace, ATTR.instance];

type Row = {
  type: string;
  namespace: string;
  instances: number;
  cpu?: number;
  memory?: number;
  goroutines?: number;
  youngest?: number;
  restarted: boolean;
};

const HOUR = 3_600;

const byInstance = (query: Omit<MetricQuery, "groupBy" | "limit">) => ({
  ...query,
  groupBy: INSTANCES,
  limit: 200,
  isLargestFirst: true,
});

const rowKey = (labels: Record<string, string>) =>
  `${labels[ATTR.componentNamespace] ?? ""}/${labels[ATTR.component] ?? ""}`;

const values = (data: MetricData | undefined, key: string) =>
  (data?.series ?? []).flatMap((series) => {
    const point = rowKey(series.labels) === key && seriesLatest(series, data!);
    return point ? [point.value] : [];
  });

const add = (items: number[]) =>
  items.length > 0
    ? items.reduce((total, value) => total + value, 0)
    : undefined;

const toRows = (args: {
  uptime?: MetricData;
  cpu?: MetricData;
  memory?: MetricData;
  goroutines?: MetricData;
}): Row[] => {
  const keys = new Map(
    (args.uptime?.series ?? []).map((series) => [
      rowKey(series.labels),
      series.labels,
    ]),
  );
  return [...keys]
    .map(([key, labels]) => {
      const uptimes = values(args.uptime, key);
      const youngest = uptimes.length > 0 ? Math.min(...uptimes) : undefined;
      return {
        type: labels[ATTR.component] ?? "",
        namespace: labels[ATTR.componentNamespace] ?? "",
        instances: uptimes.length,
        cpu: add(values(args.cpu, key)),
        memory: add(values(args.memory, key)),
        goroutines: add(values(args.goroutines, key)),
        youngest,
        restarted: youngest !== undefined && youngest < HOUR,
      };
    })
    .filter((row) => row.type && row.instances > 0)
    .sort(
      (a, b) =>
        (b.memory ?? 0) - (a.memory ?? 0) || a.type.localeCompare(b.type),
    );
};

const Table = (props: { onSelect: (row: Row) => void }) => {
  const uptime = useMetric(
    byInstance({
      metric: METRICS.uptime,
      operation: "last",
      window: "now",
    }),
    { priority: QUERY_PRIORITY.critical },
  );
  const cpu = useMetric(
    byInstance({ metric: METRICS.cpuTime, operation: "rate", window: "now" }),
  );
  const memory = useMetric(
    byInstance({
      metric: METRICS.memoryUsage,
      operation: "last",
      window: "now",
    }),
  );
  const goroutines = useMetric(
    byInstance({
      metric: METRICS.goroutines,
      operation: "last",
      window: "now",
    }),
  );
  const rows = toRows({
    uptime: uptime.data,
    cpu: cpu.data,
    memory: memory.data,
    goroutines: goroutines.data,
  });
  const cell = (value: number | undefined, print: (value: number) => string) =>
    value === undefined ? "—" : print(value);

  return (
    <Panel
      icon={Boxes}
      title="Components"
      description="What every component of the Cluster uses right now, added up over its instances"
    >
      {uptime.isLoading ? (
        <div
          role="status"
          aria-label="Loading the components"
          className="h-72 motion-safe:animate-pulse rounded-xl bg-slate-50"
        />
      ) : uptime.isError && !uptime.data ? (
        <EmptyHint>The components could not be loaded</EmptyHint>
      ) : rows.length === 0 ? (
        <EmptyHint>No component reported its metrics yet</EmptyHint>
      ) : (
        <div className="overflow-x-auto rounded-xl border border-slate-200">
          <table className="w-full min-w-[680px] text-left text-xs">
            <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
              <tr>
                <th className="px-3 py-2 font-semibold">Component</th>
                <th className="px-3 py-2 text-right font-semibold">
                  Instances
                </th>
                <th className="px-3 py-2 text-right font-semibold">Memory</th>
                <th className="px-3 py-2 text-right font-semibold">
                  CPU cores
                </th>
                <th className="px-3 py-2 text-right font-semibold">
                  Goroutines
                </th>
                <th className="px-3 py-2 text-right font-semibold">
                  Last start
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 tabular-nums text-slate-700">
              {rows.map((row) => (
                <tr
                  key={`${row.namespace}/${row.type}`}
                  data-agent-label={row.type}
                  data-agent-value={`${row.instances} instances, ${cell(row.memory, (value) => formatMetric(value, "bytes"))}`}
                  className="transition-colors duration-150 hover:bg-slate-50"
                >
                  <td className="px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => props.onSelect(row)}
                      className="cursor-pointer rounded text-left font-semibold text-slate-800 underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-slate-400"
                    >
                      {row.type}
                    </button>
                    {row.namespace !== "octelium" && (
                      <span className="ml-2 text-micro text-slate-500">
                        {row.namespace}
                      </span>
                    )}
                  </td>
                  <td className="px-3 py-2.5 text-right">
                    {row.instances.toLocaleString()}
                  </td>
                  <td className="px-3 py-2.5 text-right">
                    {cell(row.memory, (value) => formatMetric(value, "bytes"))}
                  </td>
                  <td className="px-3 py-2.5 text-right">
                    {cell(row.cpu, (value) => formatMetric(value, "cores"))}
                  </td>
                  <td className="px-3 py-2.5 text-right">
                    {cell(row.goroutines, (value) =>
                      formatMetric(value, "count"),
                    )}
                  </td>
                  <td
                    className={`px-3 py-2.5 text-right ${
                      row.restarted ? "font-semibold text-amber-700" : ""
                    }`}
                  >
                    {cell(
                      row.youngest,
                      (value) => `${formatSeconds(value)} ago`,
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {uptime.data?.isTruncated && (
        <p className="mt-3 text-micro font-normal text-slate-500">
          The Cluster has more instances than this table can load, so some are
          missing.
        </p>
      )}
    </Panel>
  );
};

const goMemoryName = (key: string) =>
  key === "stack" ? "Goroutine stacks" : "Heap and runtime";

const Details = (props: {
  type: string;
  namespace: string;
  onClose: () => void;
}) => {
  const selector = component(props.type, props.namespace);
  const query = (
    metric: MetricQuery["metric"],
    operation: MetricQuery["operation"],
  ): MetricQuery => ({
    metric,
    operation,
    component: selector,
    groupBy: [ATTR.instance],
    limit: 200,
    isLargestFirst: true,
  });
  const cpu = useMetric(query(METRICS.cpuTime, "rate"));
  const memory = useMetric(query(METRICS.memoryUsage, "last"));
  const goroutines = useMetric(query(METRICS.goroutines, "last"));
  const goMemory = useMetric({
    ...query(METRICS.goMemoryUsed, "last"),
    groupBy: [ATTR.goMemoryType],
  });
  const calls = useMetric({
    metric: METRICS.rpcServerDuration,
    operation: { quantiles: [0.95] },
    component: selector,
    groupBy: [ATTR.rpcMethod],
    limit: 200,
    isLargestFirst: true,
  });
  const panics = useMetric({
    ...query(METRICS.panics, "increase"),
    window: "total",
  });
  const crashes = sumBy(panics.data);
  const nameOf = (key: string) =>
    key.replace(`${props.namespace}-${props.type}-`, "") || "Unknown instance";

  return (
    <Panel
      icon={Cpu}
      title={props.type}
      description={
        crashes >= 1
          ? `${Math.round(crashes).toLocaleString()} recovered crashes in this time range`
          : "The use of resources, by instance"
      }
      actions={
        <button
          type="button"
          onClick={props.onClose}
          className="inline-flex cursor-pointer items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 py-1 text-micro font-semibold text-slate-700 outline-none hover:border-slate-300 focus-visible:ring-2 focus-visible:ring-slate-400"
        >
          <ArrowLeft size={12} strokeWidth={2.5} aria-hidden="true" />
          All components
        </button>
      }
    >
      <div className="grid gap-6 lg:grid-cols-2">
        <MetricChart
          title="CPU cores in use"
          result={cpu}
          groupBy={ATTR.instance}
          nameOf={nameOf}
          format="cores"
        />
        <MetricChart
          title="Memory"
          result={memory}
          groupBy={ATTR.instance}
          nameOf={nameOf}
          format="bytes"
        />
        <MetricChart
          title="Goroutines"
          result={goroutines}
          groupBy={ATTR.instance}
          nameOf={nameOf}
        />
        <MetricChart
          title="Go memory, by type"
          result={goMemory}
          groupBy={ATTR.goMemoryType}
          nameOf={goMemoryName}
          format="bytes"
        />
        {calls.data?.isRecorded !== false && (
          <MetricChart
            title="API latency p95, by method"
            result={calls}
            keyOf={(series) => series.labels[ATTR.rpcMethod] ?? ""}
            nameOf={(key) => key.split("/").at(-1) || "Unknown method"}
            format="seconds"
            emptyLabel="This component received no calls in this time range"
            className="lg:col-span-2"
          />
        )}
      </div>
    </Panel>
  );
};

const Components = () => {
  useChartColorScheme();
  const [searchParams, setSearchParams] = useSearchParams();
  const [namespace, type] = (searchParams.get(COMPONENT_PARAM) ?? "").split(
    "/",
  );
  const select = (value?: string) =>
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      if (value) next.set(COMPONENT_PARAM, value);
      else next.delete(COMPONENT_PARAM);
      return next;
    });

  return namespace && type ? (
    <Details
      key={`${namespace}/${type}`}
      namespace={namespace}
      type={type}
      onClose={() => select()}
    />
  ) : (
    <Table onSelect={(row) => select(`${row.namespace}/${row.type}`)} />
  );
};

export default Components;
