import { Panel } from "@/components/Dashboard/components";
import Attention from "@/components/Metrics/Attention";
import { statusColor } from "@/components/Metrics/colors";
import { formatShare } from "@/components/Metrics/format";
import MetricBars from "@/components/Metrics/MetricBars";
import MetricChart from "@/components/Metrics/MetricChart";
import { ATTR, eq, isIn, isNotIn, METRICS } from "@/components/Metrics/metrics";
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
import { Fingerprint, FolderSync, UsersRound } from "lucide-react";

type Labels = Record<string, string>;

const LOGS = "/visibility/authenticationlogs";
const isOutcome = (outcome: string) => (labels: Labels) =>
  labels[ATTR.outcome] === outcome;
const isSuccess = isOutcome("SUCCESS");
const isRejected = isOutcome("REJECTED");
const isFailure = isOutcome("FAILURE");
const isActive = (key: string) => (labels: Labels) => labels[key] === "ACTIVE";

const IS_SIGN_IN = isNotIn(ATTR.authenticationType, ["REFRESH_TOKEN"]);

const ATTEMPTS: MetricQuery = {
  metric: METRICS.authenticationAttempts,
  operation: "increase",
  groupBy: [ATTR.outcome, ATTR.reason],
  filters: [IS_SIGN_IN],
  limit: 100,
};

const refusedReason = (series: MetricSeries) =>
  isRejected(series.labels) || isFailure(series.labels)
    ? (series.labels[ATTR.reason] ?? "")
    : undefined;

const isSessionActive = isActive(ATTR.sessionState);
const isDeviceActive = isActive(ATTR.deviceState);

const Directories = () => {
  const changes = useMetric({
    metric: METRICS.directoryChanges,
    operation: "increase",
    groupBy: [ATTR.operation, ATTR.outcome],
  });
  const syncs = useMetric({
    metric: METRICS.directorySyncs,
    operation: "increase",
    groupBy: [ATTR.outcome],
  });
  const failures = useMetric({
    metric: METRICS.directoryChanges,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.operation],
    filters: [isIn(ATTR.outcome, ["REJECTED", "FAILURE"])],
  });
  const refusals = useMetric({
    metric: METRICS.directorySCIMRejections,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.reason],
  });

  if (!isEverRecorded(changes, syncs, refusals)) return null;

  return (
    <Panel
      icon={FolderSync}
      title="Directories"
      description="Changes of Users and Groups that the DirectoryProviders asked for"
      to="/enterprise/directoryproviders"
      toLabel="DirectoryProviders"
    >
      <div className="grid gap-6 lg:grid-cols-3">
        <MetricChart
          title="Applied changes, by type"
          result={changes}
          keyOf={(series) =>
            isSuccess(series.labels)
              ? (series.labels[ATTR.operation] ?? "")
              : undefined
          }
          variant="bar"
          isRare
          emptyLabel="Nothing changed in this time range"
        />
        <MetricChart
          title="Synchronizations, by result"
          result={syncs}
          groupBy={ATTR.outcome}
          variant="bar"
          isRare
          emptyLabel="No directory was synchronized in this time range"
        />
        <div className="flex min-w-0 flex-col gap-6">
          <MetricBars
            title="Changes that were not applied"
            items={totalsBy(failures.data, ATTR.operation)}
            color={STATUS_COLORS.critical}
            isLoading={failures.isLoading}
            isError={failures.isError && !failures.data}
            emptyLabel="Every change was applied"
          />
          <MetricBars
            title="Refused SCIM requests, by reason"
            items={totalsBy(refusals.data, ATTR.reason)}
            color={STATUS_COLORS.warning}
            isLoading={refusals.isLoading}
            isError={refusals.isError && !refusals.data}
            emptyLabel="No request was refused"
          />
        </div>
      </div>
    </Panel>
  );
};

const Identity = () => {
  useChartColorScheme();
  const attempts = useMetric(ATTEMPTS, { priority: QUERY_PRIORITY.critical });
  const previous = useMetric(
    { ...ATTEMPTS, window: "previous" },
    { priority: QUERY_PRIORITY.high },
  );
  const sessionQuery: MetricQuery = {
    metric: METRICS.sessionCount,
    operation: "maximum",
    groupBy: [ATTR.sessionType, ATTR.sessionState],
  };
  const sessions = useMetric(sessionQuery);
  const sessionsNow = useMetric({ ...sessionQuery, window: "now" });
  const users = useMetric({
    metric: METRICS.userCount,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.userType],
  });
  const devices = useMetric({
    metric: METRICS.deviceCount,
    operation: "maximum",
    window: "now",
    groupBy: [ATTR.deviceState],
  });
  const methods = useMetric({
    metric: METRICS.authenticationAttempts,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.authenticationMethod],
    filters: [IS_SIGN_IN, eq(ATTR.outcome, "SUCCESS")],
  });
  const refreshes = useMetric({
    metric: METRICS.authenticationAttempts,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.outcome],
    filters: [eq(ATTR.authenticationType, "REFRESH_TOKEN")],
  });
  const providers = useMetric({
    metric: METRICS.authenticationProviderDuration,
    operation: { quantiles: [0.95] },
    groupBy: [ATTR.authenticationProvider],
  });
  const registrations = useMetric({
    metric: METRICS.authenticationRegistrations,
    operation: "increase",
    groupBy: [ATTR.registrationType],
  });

  const { data } = attempts;
  const before = previous.data?.isRecorded ? previous.data : undefined;
  const total = sumBy(data);
  const isRecorded = data?.isRecorded ?? true;
  const tile = (matches: (labels: Labels) => boolean) => ({
    value: isRecorded ? sumBy(data, matches) : undefined,
    previous: before && sumBy(before, matches),
    points: mergeSeries(data, matches),
    results: [attempts],
  });

  return (
    <>
      <MetricTiles>
        <MetricTile
          {...tile(isSuccess)}
          label="Sign-ins"
          color={STATUS_COLORS.good}
          footer={`${formatShare(sumBy(data, isSuccess), total)} of the attempts`}
          to={LOGS}
        />
        <MetricTile
          {...tile(isRejected)}
          label="Rejected"
          upIsGood={false}
          color={STATUS_COLORS.warning}
          footer="Wrong or not allowed credentials"
          to={`${LOGS}?status=failure`}
        />
        <MetricTile
          {...tile(isFailure)}
          label="Failed"
          upIsGood={false}
          color={STATUS_COLORS.critical}
          footer="Identity provider or Cluster errors"
        />
        <MetricTile
          label="Active Sessions"
          value={latestValue(sessionsNow.data, isSessionActive)}
          points={mergeSeries(sessions.data, isSessionActive)}
          footer={`${Math.round(latestValue(sessionsNow.data, (labels) => labels[ATTR.sessionState] === "PENDING") ?? 0).toLocaleString()} pending`}
          to="/core/sessions"
          results={[sessionsNow]}
        />
        <MetricTile
          label="Users"
          value={latestValue(users.data)}
          footer={`${Math.round(latestValue(users.data, (labels) => labels[ATTR.userType] === "WORKLOAD") ?? 0).toLocaleString()} workloads`}
          to="/core/users"
          results={[users]}
        />
        <MetricTile
          label="Active Devices"
          value={latestValue(devices.data, isDeviceActive)}
          footer={`${Math.round(latestValue(devices.data, (labels) => labels[ATTR.deviceState] === "PENDING") ?? 0).toLocaleString()} pending`}
          to="/core/devices"
          results={[devices]}
        />
      </MetricTiles>

      <Attention areas={["identity"]} />

      <Panel
        icon={Fingerprint}
        title="Sign-in attempts"
        description="Every attempt with a Credential, an IdentityProvider or an Authenticator"
        to={LOGS}
        toLabel="Authentication logs"
      >
        <div className="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
          <div className="flex min-w-0 flex-col gap-5">
            <MetricChart
              title="Attempts, by result"
              result={attempts}
              groupBy={ATTR.outcome}
              variant="bar"
              height={200}
              emptyLabel="Nobody signed in during this time range"
            />
            <MetricChart
              title="Refused attempts, by reason"
              result={attempts}
              keyOf={refusedReason}
              isProblem
              variant="bar"
              height={160}
              emptyLabel="No attempt was refused in this time range"
            />
          </div>
          <div className="flex min-w-0 flex-col gap-6">
            <MetricBars
              title="Successful sign-ins, by method"
              items={totalsBy(methods.data, ATTR.authenticationMethod)}
              isLoading={methods.isLoading}
              isError={methods.isError && !methods.data}
            />
            <MetricBars
              title="Token refreshes, by result"
              items={totalsBy(refreshes.data, ATTR.outcome)}
              colorOf={statusColor}
              isLoading={refreshes.isLoading}
              isError={refreshes.isError && !refreshes.data}
            />
          </div>
        </div>
      </Panel>

      <Panel
        icon={UsersRound}
        title="Identity providers, Sessions and Devices"
        description="How fast the identity providers answer, and what is active in the Cluster"
      >
        <div className="grid gap-6 lg:grid-cols-3">
          <MetricChart
            title="Identity provider latency p95"
            result={providers}
            groupBy={ATTR.authenticationProvider}
            format="seconds"
          />
          <MetricChart
            title="Active Sessions, by type"
            result={sessions}
            keyOf={(series) =>
              isSessionActive(series.labels)
                ? series.labels[ATTR.sessionType]
                : undefined
            }
          />
          <MetricChart
            title="Registrations"
            result={registrations}
            groupBy={ATTR.registrationType}
            variant="bar"
            isRare
            emptyLabel="Nothing was registered in this time range"
          />
        </div>
      </Panel>

      <Directories />
    </>
  );
};

export default Identity;
