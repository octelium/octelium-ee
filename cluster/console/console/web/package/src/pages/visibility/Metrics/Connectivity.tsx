import { EmptyHint, Panel } from "@/components/Dashboard/components";
import Attention from "@/components/Metrics/Attention";
import {
  formatMetric,
  formatSeconds,
  formatShare,
  humanizeValue,
} from "@/components/Metrics/format";
import MetricBars from "@/components/Metrics/MetricBars";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, eq, METRICS } from "@/components/Metrics/metrics";
import MetricTile, { MetricTiles } from "@/components/Metrics/MetricTile";
import {
  isEverRecorded,
  latestValue,
  mergeSeries,
  sumBy,
  totalsBy,
  useMetric,
  type MetricQuery,
  type MetricSeries,
} from "@/components/Metrics/query";
import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { Cable, Globe, Network, Router } from "lucide-react";

type Labels = Record<string, string>;

const isFailure = (labels: Labels) =>
  labels[ATTR.outcome] === "FAILURE" || labels[ATTR.outcome] === "REJECTED";
const isActivePeer = (labels: Labels) => labels[ATTR.peerState] === "ACTIVE";

const SETUPS: MetricQuery = {
  metric: METRICS.clientConnectionSetups,
  operation: "increase",
  groupBy: [ATTR.outcome, ATTR.reason],
};

const printInstance = (instance: string) =>
  instance.replace(/^octelium-gwagent-/, "");

const Gateways = () => {
  const byInstance = (query: Omit<MetricQuery, "window">): MetricQuery => ({
    limit: 200,
    window: "now",
    ...query,
  });
  const running = useMetric(
    byInstance({
      metric: METRICS.tunnelRunning,
      operation: "minimum",
      groupBy: [ATTR.instance, ATTR.tunnelType],
    }),
  );
  const peers = useMetric(
    byInstance({
      metric: METRICS.tunnelPeers,
      operation: "last",
      groupBy: [ATTR.instance, ATTR.peerState],
    }),
  );
  const keyAge = useMetric(
    byInstance({
      metric: METRICS.tunnelKeyAge,
      operation: "maximum",
      groupBy: [ATTR.instance],
    }),
  );
  const instances = [
    ...new Set(
      (running.data?.series ?? []).map(
        (series) => series.labels[ATTR.instance],
      ),
    ),
  ].sort();

  return (
    <Panel
      icon={Router}
      title="Gateways"
      description="The tunnels of every node that accepts clients"
      to="/core/gateways"
    >
      {running.isLoading ? (
        <div className="h-24 motion-safe:animate-pulse rounded-xl bg-slate-50" />
      ) : instances.length === 0 ? (
        <EmptyHint>No Gateway reported its tunnels yet</EmptyHint>
      ) : (
        <div className="overflow-x-auto rounded-xl border border-slate-200">
          <table className="w-full min-w-[560px] text-left text-xs">
            <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
              <tr>
                <th className="px-3 py-2 font-semibold">Gateway agent</th>
                <th className="px-3 py-2 font-semibold">Tunnels</th>
                <th className="px-3 py-2 text-right font-semibold">
                  Active peers
                </th>
                <th className="px-3 py-2 text-right font-semibold">
                  Idle peers
                </th>
                <th className="px-3 py-2 text-right font-semibold">
                  WireGuard key age
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 tabular-nums text-slate-700">
              {instances.map((instance) => {
                const isInstance = (labels: Labels) =>
                  labels[ATTR.instance] === instance;
                const active = latestValue(
                  peers.data,
                  (labels) => isInstance(labels) && isActivePeer(labels),
                );
                const idle = latestValue(
                  peers.data,
                  (labels) => isInstance(labels) && !isActivePeer(labels),
                );
                const age = latestValue(keyAge.data, isInstance);
                return (
                  <tr key={instance}>
                    <td className="px-3 py-2.5 font-semibold text-slate-800">
                      {printInstance(instance)}
                    </td>
                    <td className="px-3 py-2.5">
                      <span className="flex flex-wrap gap-x-3 gap-y-1">
                        {(running.data?.series ?? [])
                          .filter((series) => isInstance(series.labels))
                          .sort((a, b) =>
                            a.labels[ATTR.tunnelType].localeCompare(
                              b.labels[ATTR.tunnelType],
                            ),
                          )
                          .map((series) => {
                            const isRunning =
                              (series.points.at(-1)?.value ?? 0) > 0;
                            return (
                              <span
                                key={series.labels[ATTR.tunnelType]}
                                className="inline-flex items-center gap-1.5"
                              >
                                <span
                                  aria-hidden="true"
                                  className="h-1.5 w-1.5 rounded-full"
                                  style={{
                                    backgroundColor: isRunning
                                      ? STATUS_COLORS.good
                                      : STATUS_COLORS.critical,
                                  }}
                                />
                                {humanizeValue(
                                  series.labels[ATTR.tunnelType] ?? "",
                                )}{" "}
                                {isRunning ? "running" : "down"}
                              </span>
                            );
                          })}
                      </span>
                    </td>
                    <td className="px-3 py-2.5 text-right">
                      {active === undefined
                        ? "—"
                        : formatMetric(active, "count")}
                    </td>
                    <td className="px-3 py-2.5 text-right">
                      {idle === undefined ? "—" : formatMetric(idle, "count")}
                    </td>
                    <td className="px-3 py-2.5 text-right">
                      {age === undefined ? "—" : formatSeconds(age)}
                    </td>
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

const RESOLVER_SOURCES: Record<string, string> = {
  CLUSTER: "Services",
  CACHE: "Cache",
  UPSTREAM: "Other DNS servers",
};

const PrivateDNS = () => {
  const queries = useMetric({
    metric: METRICS.resolverQueries,
    operation: "increase",
    groupBy: [ATTR.resolverSource],
  });
  const duration = useMetric({
    metric: METRICS.resolverUpstreamDuration,
    operation: { quantiles: [0.95] },
  });
  const failures = useMetric({
    metric: METRICS.resolverUpstreamFailures,
    operation: "increase",
    groupBy: [ATTR.reason],
  });

  return (
    <Panel
      icon={Globe}
      title="Private DNS"
      description="Names that the clients resolved with the DNS server of the Cluster"
      to="/core/clusterconfig"
      toLabel="ClusterConfig"
    >
      <div className="grid gap-6 lg:grid-cols-3">
        <MetricChart
          title="Queries, by who answered"
          result={queries}
          groupBy={ATTR.resolverSource}
          nameOf={(key) => RESOLVER_SOURCES[key] ?? "Refused"}
          variant="bar"
        />
        <MetricChart
          title="Time of the other DNS servers, p95"
          result={duration}
          format="seconds"
        />
        <MetricChart
          title="Failed DNS servers, by reason"
          result={failures}
          groupBy={ATTR.reason}
          variant="bar"
          isRare
          isProblem
          emptyLabel="Every DNS server answered in this time range"
        />
      </div>
    </Panel>
  );
};

const Connectivity = () => {
  useChartColorScheme();
  const activeQuery: MetricQuery = {
    metric: METRICS.clientConnectionActive,
    operation: "last",
    groupBy: [ATTR.tunnelType, ATTR.userType],
  };
  const active = useMetric(activeQuery, { priority: QUERY_PRIORITY.high });
  const activeNow = useMetric(
    { ...activeQuery, window: "now" },
    { priority: QUERY_PRIORITY.critical },
  );
  const setups = useMetric(SETUPS, { priority: QUERY_PRIORITY.high });
  const previousSetups = useMetric({ ...SETUPS, window: "previous" });
  const closures = useMetric({
    metric: METRICS.clientConnectionClosures,
    operation: "increase",
    groupBy: [ATTR.reason],
  });
  const setupDuration = useMetric({
    metric: METRICS.clientConnectionSetupDuration,
    operation: { quantiles: [0.95] },
    window: "total",
  });
  const traffic = useMetric({
    metric: METRICS.tunnelIO,
    operation: "rate",
    groupBy: [ATTR.direction],
  });
  const transferred = useMetric({
    metric: METRICS.tunnelIO,
    operation: "increase",
    window: "total",
  });
  const drops = useMetric({
    metric: METRICS.tunnelPacketDrops,
    operation: "increase",
    groupBy: [ATTR.reason],
  });
  const tunnelSetups = useMetric({
    metric: METRICS.tunnelSetups,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.outcome, ATTR.reason],
  });
  const failedOperations = useMetric({
    metric: METRICS.tunnelOperations,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.operation],
    filters: [eq(ATTR.outcome, "FAILURE")],
  });

  const { data } = setups;
  const before = previousSetups.data?.isRecorded
    ? previousSetups.data
    : undefined;
  const failed = sumBy(data, isFailure);
  const total = sumBy(data);
  const p95 = setupDuration.data?.series[0]?.points[0];
  const workloads = latestValue(
    activeNow.data,
    (labels) => labels[ATTR.userType] === "WORKLOAD",
  );

  return (
    <>
      <MetricTiles>
        <MetricTile
          label="Connected clients"
          value={latestValue(activeNow.data)}
          points={mergeSeries(active.data)}
          footer={`${Math.round(workloads ?? 0).toLocaleString()} workloads`}
          results={[activeNow]}
        />
        <MetricTile
          label="New connections"
          value={data?.isRecorded === false ? undefined : total - failed}
          previous={before && sumBy(before, (labels) => !isFailure(labels))}
          points={mergeSeries(data, (labels) => !isFailure(labels))}
          footer="Clients that connected"
          results={[setups]}
        />
        <MetricTile
          label="Failed connections"
          value={data?.isRecorded === false ? undefined : failed}
          previous={before && sumBy(before, isFailure)}
          upIsGood={false}
          color={STATUS_COLORS.critical}
          points={mergeSeries(data, isFailure)}
          footer={`${formatShare(failed, total)} of the attempts`}
          results={[setups]}
        />
        <MetricTile
          label="Connect time p95"
          value={p95?.value}
          isLowerBound={p95?.isLowerBound}
          format="seconds"
          footer="Until the client gets its configuration"
          results={[setupDuration]}
        />
        <MetricTile
          label="Tunnel traffic"
          value={
            transferred.data?.isRecorded === false
              ? undefined
              : sumBy(transferred.data)
          }
          format="bytes"
          points={mergeSeries(traffic.data)}
          footer="Both directions"
          results={[transferred]}
        />
        <MetricTile
          label="Dropped packets"
          value={
            isEverRecorded(drops, transferred) ? sumBy(drops.data) : undefined
          }
          upIsGood={false}
          color={STATUS_COLORS.warning}
          points={mergeSeries(drops.data)}
          footer="In the tunnels of the Gateways"
          results={[drops, transferred]}
        />
      </MetricTiles>

      <Attention areas={["connectivity"]} />

      <Panel
        icon={Cable}
        title="Client connections"
        description="Users and workloads that are connected with the Octelium client"
        to="/core/sessions"
        toLabel="Sessions"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Connected clients, by tunnel"
            result={active}
            groupBy={ATTR.tunnelType}
          />
          <MetricChart
            title="Connection attempts, by result"
            result={setups}
            groupBy={ATTR.outcome}
            variant="bar"
          />
          <MetricChart
            title="Ended connections, by reason"
            result={closures}
            groupBy={ATTR.reason}
            variant="bar"
            isRare
            emptyLabel="No connection ended in this time range"
          />
        </div>
      </Panel>

      <Gateways />

      <Panel
        icon={Network}
        title="Tunnels"
        description="Traffic, dropped packets and failures on the Gateways"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Tunnel traffic"
            result={traffic}
            groupBy={ATTR.direction}
            format="bytesPerSecond"
          />
          <MetricChart
            title="Dropped packets, by reason"
            result={drops}
            groupBy={ATTR.reason}
            variant="bar"
            isRare
            isProblem
            emptyLabel="No packet was dropped in this time range"
          />
          <div className="flex min-w-0 flex-col gap-6">
            <MetricBars
              title="Refused tunnels, by reason"
              items={totalsBy(
                tunnelSetups.data && {
                  ...tunnelSetups.data,
                  series: tunnelSetups.data.series.filter(
                    (series: MetricSeries) => isFailure(series.labels),
                  ),
                },
                ATTR.reason,
              )}
              color={STATUS_COLORS.warning}
              isLoading={tunnelSetups.isLoading}
              isError={tunnelSetups.isError && !tunnelSetups.data}
              emptyLabel="No tunnel was refused in this time range"
            />
            <MetricBars
              title="Failed Gateway operations"
              items={totalsBy(failedOperations.data, ATTR.operation)}
              color={STATUS_COLORS.critical}
              isLoading={failedOperations.isLoading}
              isError={failedOperations.isError && !failedOperations.data}
              emptyLabel="No operation failed in this time range"
            />
          </div>
        </div>
      </Panel>

      <PrivateDNS />
    </>
  );
};

export default Connectivity;
