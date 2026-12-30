import { EmptyHint, Panel } from "@/components/Dashboard/components";
import Attention from "@/components/Metrics/Attention";
import { statusColor } from "@/components/Metrics/colors";
import { formatSeconds, formatShare } from "@/components/Metrics/format";
import MetricBars from "@/components/Metrics/MetricBars";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, eq, METRICS } from "@/components/Metrics/metrics";
import MetricTile, { MetricTiles } from "@/components/Metrics/MetricTile";
import {
  isEverRecorded,
  latestBy,
  latestValue,
  mergeSeries,
  sumBy,
  totalsBy,
  useMetric,
  type MetricQuery,
} from "@/components/Metrics/query";
import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import {
  BadgeCheck,
  BellRing,
  Database,
  Rocket,
  Waypoints,
} from "lucide-react";

type Labels = Record<string, string>;

const DAY = 86_400;
const CERTIFICATE_WARNING = 14 * DAY;
const LICENSE_WARNING = 30 * DAY;
const CERTIFICATE_ROWS = 6;

const keep = (key: string) => key;
const isFailure = (labels: Labels) => labels[ATTR.outcome] === "FAILURE";

const printCertificate = (name: string) =>
  name === "ns-default" ? "ns-default (whole Cluster)" : name;

const Certificates = () => {
  const validity = useMetric({
    metric: METRICS.certificateValidity,
    operation: "minimum",
    window: "now",
    groupBy: [ATTR.certificate],
    limit: 200,
  });
  const keys = useMetric({
    metric: METRICS.signingKeyAge,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.signingKeyType],
  });
  const license = useMetric({
    metric: METRICS.licenseValidity,
    operation: "minimum",
    window: "now",
  });
  const issuances = useMetric({
    metric: METRICS.certificateIssuances,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.outcome],
  });
  const licenseValidity = latestValue(license.data);
  const items = latestBy(validity.data, ATTR.certificate)
    .map((item) => ({
      ...item,
      name: printCertificate(item.key),
      warning: CERTIFICATE_WARNING,
    }))
    .concat(
      licenseValidity === undefined
        ? []
        : [
            {
              key: "license",
              name: "License of the Cluster",
              value: licenseValidity,
              warning: LICENSE_WARNING,
            },
          ],
    )
    .sort((a, b) => a.value - b.value);

  return (
    <Panel
      icon={BadgeCheck}
      title="Certificates, License and signing keys"
      description="What expires first, whether certificates are issued, and the age of the keys that sign tokens"
    >
      <div className="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        {validity.isLoading ? (
          <div
            role="status"
            aria-label="Loading the certificates"
            className="h-40 motion-safe:animate-pulse rounded-xl bg-slate-50"
          />
        ) : validity.isError && !validity.data ? (
          <EmptyHint>The certificates could not be loaded</EmptyHint>
        ) : items.length === 0 ? (
          <EmptyHint>No certificate was reported yet</EmptyHint>
        ) : (
          <div className="overflow-x-auto rounded-xl border border-slate-200">
            <table className="w-full min-w-[360px] text-left text-xs">
              <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
                <tr>
                  <th className="px-3 py-2 font-semibold">Name</th>
                  <th className="px-3 py-2 text-right font-semibold">
                    Expires in
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 tabular-nums text-slate-700">
                {items.slice(0, CERTIFICATE_ROWS).map((item) => (
                  <tr
                    key={item.key}
                    data-agent-label={item.name}
                    data-agent-value={formatSeconds(item.value)}
                  >
                    <td className="max-w-72 truncate px-3 py-2.5 font-semibold text-slate-800">
                      {item.name}
                    </td>
                    <td
                      className={`px-3 py-2.5 text-right ${
                        item.value < item.warning
                          ? "font-semibold text-red-700"
                          : ""
                      }`}
                    >
                      {item.value <= 0 ? "Expired" : formatSeconds(item.value)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {items.length > CERTIFICATE_ROWS && (
              <p className="border-t border-slate-100 px-3 py-2 text-micro font-normal text-slate-500">
                {(items.length - CERTIFICATE_ROWS).toLocaleString()} more expire
                later.
              </p>
            )}
          </div>
        )}
        <div className="flex min-w-0 flex-col gap-6">
          <MetricBars
            title="Age of the signing keys"
            items={latestBy(keys.data, ATTR.signingKeyType)}
            format="seconds"
            hasShare={false}
            isLoading={keys.isLoading}
            isError={keys.isError && !keys.data}
            emptyLabel="No signing key was reported yet"
          />
          {isEverRecorded(issuances) && (
            <MetricBars
              title="Issued certificates, by result"
              items={totalsBy(issuances.data, ATTR.outcome)}
              colorOf={statusColor}
              emptyLabel="No certificate was issued in this time range"
            />
          )}
        </div>
      </div>
    </Panel>
  );
};

const Messages = () => {
  const secrets = useMetric({
    metric: METRICS.secretOperations,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const notifications = useMetric({
    metric: METRICS.notificationDeliveries,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const integrations = useMetric({
    metric: METRICS.integrationDeliveries,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const callbacks = useMetric({
    metric: METRICS.integrationCallbacks,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.outcome],
  });

  return (
    <Panel
      icon={BellRing}
      title="Secrets, Notifications and Integrations"
      description="Whether Secrets can be read, and whether messages reach your team"
    >
      <div className="grid gap-6 lg:grid-cols-3">
        <MetricChart
          title="Secret operations, by result"
          result={secrets}
          groupBy={ATTR.outcome}
          variant="bar"
          isRare
          emptyLabel="No Secret was used in this time range"
        />
        <MetricChart
          title="Notifications, by result"
          result={notifications}
          groupBy={ATTR.outcome}
          variant="bar"
          isRare
          emptyLabel="Nothing was sent in this time range"
        />
        <div className="flex min-w-0 flex-col gap-6">
          <MetricBars
            title="Messages to Integrations, by result"
            items={totalsBy(integrations.data, ATTR.outcome)}
            colorOf={statusColor}
            isLoading={integrations.isLoading}
            isError={integrations.isError && !integrations.data}
            emptyLabel="Nothing was sent in this time range"
          />
          <MetricBars
            title="Answers from Integrations, by result"
            items={totalsBy(callbacks.data, ATTR.outcome)}
            colorOf={statusColor}
            isLoading={callbacks.isLoading}
            isError={callbacks.isError && !callbacks.data}
            emptyLabel="No answer in this time range"
          />
        </div>
      </div>
    </Panel>
  );
};

const Platform = () => {
  useChartColorScheme();
  const operations = useMetric(
    {
      metric: METRICS.resourceOperations,
      operation: "increase",
      groupBy: [ATTR.outcome],
    },
    { priority: QUERY_PRIORITY.critical },
  );
  const latencyQuery: MetricQuery = {
    metric: METRICS.resourceOperationDuration,
    operation: { quantiles: [0.95] },
    groupBy: [ATTR.operation],
  };
  const latency = useMetric(latencyQuery);
  const latencyTotal = useMetric(
    { ...latencyQuery, groupBy: undefined, window: "total" },
    { priority: QUERY_PRIORITY.high },
  );
  const failedOperations = useMetric({
    metric: METRICS.resourceOperations,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.resourceKind],
    filters: [eq(ATTR.outcome, "FAILURE")],
  });
  const connections = useMetric({
    metric: METRICS.storageConnections,
    operation: "last",
    window: "now",
  });
  const connectionLimit = useMetric({
    metric: METRICS.storageConnectionLimit,
    operation: "last",
    window: "now",
  });
  const connectionSeries = useMetric({
    metric: METRICS.storageConnections,
    operation: "last",
  });
  const wait = useMetric({
    metric: METRICS.storageWaitDuration,
    operation: { quantiles: [0.95] },
  });
  const updates = useMetric({
    metric: METRICS.ingressSnapshotUpdates,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const responses = useMetric({
    metric: METRICS.ingressXDSResponses,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const streams = useMetric({
    metric: METRICS.ingressXDSStreams,
    operation: "last",
    window: "now",
    groupBy: [ATTR.xdsType],
  });
  const validity = useMetric({
    metric: METRICS.certificateValidity,
    operation: "minimum",
    window: "now",
  });
  const queue = useMetric({
    metric: METRICS.reconcileQueue,
    operation: "maximum",
    groupBy: [ATTR.resourceKind],
  });
  const reconciles = useMetric({
    metric: METRICS.reconcileOperations,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const failing = useMetric({
    metric: METRICS.reconcileFailing,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.resourceKind],
  });
  const logs = useMetric({
    metric: METRICS.logRecords,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });

  const isRecorded = operations.data?.isRecorded ?? true;
  const failed = sumBy(operations.data, isFailure);
  const total = sumBy(operations.data);
  const p95 = latencyTotal.data?.series[0]?.points[0];
  const used = latestValue(connections.data);
  const limit = latestValue(connectionLimit.data);
  const expiry = latestValue(validity.data);
  const failingCount = latestValue(failing.data);
  const lost = sumBy(logs.data, isFailure);

  return (
    <>
      <MetricTiles>
        <MetricTile
          label="Failed operations"
          value={isRecorded ? failed : undefined}
          upIsGood={false}
          color={STATUS_COLORS.critical}
          points={mergeSeries(operations.data, isFailure)}
          footer={`${formatShare(failed, total)} of the resource operations`}
          results={[operations]}
        />
        <MetricTile
          label="Operation p95"
          value={p95?.value}
          isLowerBound={p95?.isLowerBound}
          format="seconds"
          footer="Time to read or change a resource"
          results={[latencyTotal]}
        />
        <MetricTile
          label="DB connections"
          value={used}
          points={mergeSeries(connectionSeries.data)}
          footer={
            limit ? `${formatShare(used ?? 0, limit)} of the limit` : "In use"
          }
          results={[connections]}
        />
        <MetricTile
          label="Next expiry"
          value={expiry === undefined ? undefined : Math.max(expiry, 0)}
          format="seconds"
          footer="Until a certificate expires"
          results={[validity]}
        />
        <MetricTile
          label="Not deployed"
          value={failingCount}
          upIsGood={false}
          color={STATUS_COLORS.warning}
          footer="Resources that fail in Nocturne"
          results={[failing]}
        />
        <MetricTile
          label="Lost log records"
          value={logs.data?.isRecorded === false ? undefined : lost}
          upIsGood={false}
          color={STATUS_COLORS.critical}
          points={mergeSeries(logs.data, isFailure)}
          footer={`${formatShare(lost, sumBy(logs.data))} of the records`}
          to="/visibility/metrics/logs"
          results={[logs]}
        />
      </MetricTiles>

      <Attention areas={["platform"]} />

      <Panel
        icon={Database}
        title="Resource server and database"
        description="Every component reads its Policies, Sessions and Services from here"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Operation latency p95"
            result={latency}
            groupBy={ATTR.operation}
            format="seconds"
          />
          <MetricChart
            title="Wait for a database connection p95"
            result={wait}
            nameOf={keep}
            format="seconds"
          />
          <MetricBars
            title="Failed operations, by resource"
            items={totalsBy(failedOperations.data, ATTR.resourceKind)}
            color={STATUS_COLORS.critical}
            isLoading={failedOperations.isLoading}
            isError={failedOperations.isError && !failedOperations.data}
            emptyLabel="No operation failed in this time range"
          />
        </div>
      </Panel>

      <Certificates />

      <Panel
        icon={Waypoints}
        title="Ingress"
        description="How Envoy gets the routes and certificates of the Services"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Configuration updates, by result"
            result={updates}
            groupBy={ATTR.outcome}
            variant="bar"
            isRare
            emptyLabel="No update in this time range"
          />
          <MetricChart
            title="Answers of Envoy, by result"
            result={responses}
            groupBy={ATTR.outcome}
            variant="bar"
            isRare
            emptyLabel="No update was sent to Envoy in this time range"
          />
          <MetricBars
            title="Open Envoy streams, by type"
            items={latestBy(streams.data, ATTR.xdsType)}
            hasShare={false}
            isLoading={streams.isLoading}
            isError={streams.isError && !streams.data}
            emptyLabel="Envoy is not connected"
          />
        </div>
      </Panel>

      <Panel
        icon={Rocket}
        title="Deployment"
        description="How Nocturne applies the resources"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Applied resources, by result"
            result={reconciles}
            groupBy={ATTR.outcome}
            variant="bar"
            isRare
            emptyLabel="Nothing was applied in this time range"
          />
          <MetricChart
            title="Waiting resources, by kind"
            result={queue}
            groupBy={ATTR.resourceKind}
          />
          <MetricBars
            title="Failing resources now"
            items={latestBy(failing.data, ATTR.resourceKind).filter(
              (item) => item.value > 0,
            )}
            color={STATUS_COLORS.warning}
            hasShare={false}
            isLoading={failing.isLoading}
            isError={failing.isError && !failing.data}
            emptyLabel="Every resource is applied"
          />
        </div>
      </Panel>

      <Messages />
    </>
  );
};

export default Platform;
