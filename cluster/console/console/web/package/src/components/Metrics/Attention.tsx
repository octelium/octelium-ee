import { Panel } from "@/components/Dashboard/components";
import { compact, exact } from "@/components/Dashboard/utils";
import { usePageConditions } from "@/components/PageHeader/context";
import { twMerge } from "@/lib/utils";
import { periodLabel } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import {
  AlertTriangle,
  ArrowUpRight,
  BadgeAlert,
  BellOff,
  ChartNoAxesColumn,
  CircleCheck,
  Crown,
  Database,
  FileWarning,
  Globe,
  HardDrive,
  KeyRound,
  LaptopMinimal,
  LockKeyhole,
  LockOpen,
  Network,
  Plug,
  Radar,
  RefreshCwOff,
  ScrollText,
  ServerOff,
  ShieldAlert,
  ShieldX,
  TimerOff,
  Unplug,
  UserRoundX,
  Workflow,
  type LucideIcon,
} from "lucide-react";
import { Link } from "react-router";
import { formatSeconds, formatShare, humanizeValue } from "./format";
import {
  ATTR,
  component,
  eq,
  isIn,
  METRICS,
  UNDECIDED_REASONS,
} from "./metrics";
import {
  seriesLatest,
  sumBy,
  useMetrics,
  type MetricData,
  type MetricQuery,
} from "./query";
import { useMetricsScope } from "./scope";

type Area =
  | "access"
  | "upstreams"
  | "identity"
  | "connectivity"
  | "enforcement"
  | "risk"
  | "platform"
  | "logs";

type Finding = { count: number; label: string; detail?: string };

type Check = {
  area: Area;
  severity: "critical" | "warning";
  icon: LucideIcon;
  to?: string;
  query: MetricQuery;
  evaluate: (data: MetricData) => Finding;
};

const DAY = 86_400;
const HOUR = 3_600;
const FAILED_QUERIES_SHARE = 0.05;

const latest = (data: MetricData) =>
  data.series
    .map((series) => ({
      labels: series.labels,
      value: seriesLatest(series, data)?.value,
    }))
    .filter(
      (item): item is { labels: Record<string, string>; value: number } =>
        item.value !== undefined,
    );

const events =
  (label: string, detail?: string) =>
  (data: MetricData): Finding => ({ count: sumBy(data), label, detail });

const above =
  (threshold: number, label: string) =>
  (data: MetricData): Finding => {
    const items = latest(data).filter((item) => item.value > threshold);
    return {
      count: items.length,
      label,
      detail:
        items.length > 0
          ? `Up to ${formatSeconds(Math.max(...items.map((item) => item.value)))}`
          : undefined,
    };
  };

const current =
  (label: string, detail?: string) =>
  (data: MetricData): Finding => ({
    count: latest(data).reduce((total, item) => total + item.value, 0),
    label,
    detail,
  });

const CHECKS: Check[] = [
  {
    area: "access",
    severity: "critical",
    icon: ShieldAlert,
    to: "/visibility/metrics/enforcement",
    query: {
      metric: METRICS.accessDecisions,
      operation: "increase",
      window: "total",
      filters: [isIn(ATTR.reason, UNDECIDED_REASONS)],
    },
    evaluate: events(
      "Requests refused without a decision",
      "Authorization was unavailable or failed",
    ),
  },
  {
    area: "access",
    severity: "critical",
    icon: ShieldX,
    query: {
      metric: METRICS.pluginResults,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.pluginResult, "ERROR_ALLOWED")],
    },
    evaluate: events(
      "Requests allowed because a Plugin failed",
      "The Plugin is configured to fail open",
    ),
  },
  {
    area: "upstreams",
    severity: "warning",
    icon: ServerOff,
    query: {
      metric: METRICS.upstreamUnhealthy,
      operation: "last",
      window: "now",
    },
    evaluate: current("Unhealthy upstream endpoints"),
  },
  {
    area: "enforcement",
    severity: "critical",
    icon: FileWarning,
    to: "/visibility/metrics/enforcement",
    query: {
      metric: METRICS.evaluationFailures,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Failed Policy conditions",
      "A rule or an enforcement rule could not be evaluated",
    ),
  },
  {
    area: "enforcement",
    severity: "critical",
    icon: RefreshCwOff,
    to: "/visibility/metrics/enforcement",
    query: {
      metric: METRICS.watchEventFailures,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Resource changes that were not applied",
      "A component can still use the previous version",
    ),
  },
  {
    area: "enforcement",
    severity: "critical",
    icon: RefreshCwOff,
    to: "/visibility/metrics/enforcement",
    query: {
      metric: METRICS.watchLag,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.component, ATTR.instance],
      limit: 200,
      isLargestFirst: true,
    },
    evaluate: above(60, "Components that work with old data"),
  },
  {
    area: "enforcement",
    severity: "warning",
    icon: UserRoundX,
    to: "/visibility/metrics/enforcement",
    query: {
      metric: METRICS.sweepAge,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.sweepType],
    },
    evaluate: above(20 * 60, "Late cleanups of Sessions or Credentials"),
  },
  {
    area: "identity",
    severity: "warning",
    icon: KeyRound,
    to: "/visibility/metrics/identity",
    query: {
      metric: METRICS.authenticationProviderFailing,
      operation: "maximum",
      window: "now",
    },
    evaluate: current(
      "Identity providers that cannot be used",
      "They are missing from the login page",
    ),
  },
  {
    area: "identity",
    severity: "warning",
    icon: ScrollText,
    to: "/visibility/metrics/identity",
    query: {
      metric: METRICS.authenticationEventDrops,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Lost authentication events",
      "The authentication logs are incomplete",
    ),
  },
  {
    area: "connectivity",
    severity: "critical",
    icon: Unplug,
    to: "/visibility/metrics/connectivity",
    query: {
      metric: METRICS.tunnelRunning,
      operation: "minimum",
      window: "now",
      groupBy: [ATTR.instance, ATTR.tunnelType],
      limit: 200,
    },
    evaluate: (data) => ({
      count: latest(data).filter((item) => item.value === 0).length,
      label: "Gateways that accept no tunnels",
    }),
  },
  {
    area: "connectivity",
    severity: "critical",
    icon: Network,
    to: "/visibility/metrics/connectivity",
    query: {
      metric: METRICS.tunnelOperations,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "FAILURE"), eq(ATTR.operation, "REMOVE")],
    },
    evaluate: events(
      "Tunnels that could not be removed",
      "A disconnected client can still reach the Gateway",
    ),
  },
  {
    area: "connectivity",
    severity: "critical",
    icon: ShieldX,
    to: "/visibility/metrics/connectivity",
    query: {
      metric: METRICS.tunnelOperations,
      operation: "increase",
      window: "total",
      filters: [isIn(ATTR.operation, ["CHECK_FIREWALL", "RESTORE_FIREWALL"])],
      groupBy: [ATTR.operation, ATTR.outcome],
    },
    evaluate: (data) => ({
      count: sumBy(
        data,
        (labels) =>
          labels[ATTR.operation] === "RESTORE_FIREWALL" ||
          labels[ATTR.outcome] === "FAILURE",
      ),
      label: "Lost firewall rules on Gateways",
      detail: "These rules limit clients to the Services",
    }),
  },
  {
    area: "connectivity",
    severity: "warning",
    icon: LockKeyhole,
    to: "/visibility/metrics/connectivity",
    query: {
      metric: METRICS.tunnelKeyAge,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.instance],
      limit: 200,
      isLargestFirst: true,
    },
    evaluate: above(13 * HOUR, "Gateways with an old WireGuard key"),
  },
  {
    area: "connectivity",
    severity: "warning",
    icon: Globe,
    to: "/visibility/metrics/connectivity",
    query: {
      metric: METRICS.resolverQueries,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.resolverSource, "UPSTREAM")],
      groupBy: [ATTR.dnsCode],
    },
    evaluate: (data) => {
      const failed = sumBy(
        data,
        (labels) => labels[ATTR.dnsCode] === "SERVFAIL",
      );
      const total = sumBy(data);
      return {
        count: failed > total * FAILED_QUERIES_SHARE ? failed : 0,
        label: "Names that other DNS servers could not resolve",
        detail: `${formatShare(failed, total)} of the queries that they got`,
      };
    },
  },
  {
    area: "platform",
    severity: "critical",
    icon: Database,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.storageTimeouts,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Database connection timeouts",
      "The database is slow or cannot be reached",
    ),
  },
  {
    area: "platform",
    severity: "critical",
    icon: Database,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.resourceEventPublishFailures,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Resource changes that were not published",
      "Components can keep using the old resource",
    ),
  },
  {
    area: "platform",
    severity: "critical",
    icon: BadgeAlert,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.certificateUnusable,
      operation: "maximum",
      window: "now",
    },
    evaluate: current("Certificates that cannot be used"),
  },
  {
    area: "platform",
    severity: "warning",
    icon: BadgeAlert,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.certificateValidity,
      operation: "minimum",
      window: "now",
      groupBy: [ATTR.certificate],
      limit: 200,
    },
    evaluate: (data) => {
      const items = latest(data)
        .filter((item) => item.value < 14 * DAY)
        .sort((a, b) => a.value - b.value);
      return {
        count: items.length,
        label: "Certificates that expire within 14 days",
        detail: items[0]
          ? `${items[0].labels[ATTR.certificate]}: ${formatSeconds(Math.max(items[0].value, 0))} left`
          : undefined,
      };
    },
  },
  {
    area: "platform",
    severity: "warning",
    icon: AlertTriangle,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.reconcileFailing,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.resourceKind],
    },
    evaluate: current(
      "Resources that cannot be deployed",
      "The Nocturne logs have the cause",
    ),
  },
  {
    area: "platform",
    severity: "warning",
    icon: Network,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.ingressSnapshotAge,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.instance],
    },
    evaluate: above(15 * 60, "Ingress instances with old routes"),
  },
  {
    area: "platform",
    severity: "warning",
    icon: Network,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.ingressXDSResponses,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "REJECTED")],
    },
    evaluate: events(
      "Configurations that Envoy refused",
      "Envoy keeps the previous configuration",
    ),
  },
  {
    area: "platform",
    severity: "warning",
    icon: KeyRound,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.signingKeyAge,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.signingKeyType],
    },
    evaluate: above(35 * DAY, "Signing keys that are not renewed"),
  },
  {
    area: "platform",
    severity: "critical",
    icon: LockKeyhole,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.secretManagerEnabled,
      operation: "minimum",
      window: "now",
      groupBy: [ATTR.instance],
      component: component("rscserver"),
    },
    evaluate: (data) => ({
      count: latest(data).filter((item) => item.value === 0).length,
      label: "Resource servers without the secret manager",
      detail: "Restart them if a secret manager is configured",
    }),
  },
  {
    area: "platform",
    severity: "warning",
    icon: AlertTriangle,
    to: "/visibility/metrics/components",
    query: {
      metric: METRICS.panics,
      operation: "increase",
      window: "total",
    },
    evaluate: events("Recovered crashes", "The component logs have the cause"),
  },
  {
    area: "platform",
    severity: "warning",
    icon: Crown,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.licenseValidity,
      operation: "minimum",
      window: "now",
    },
    evaluate: (data) => {
      const [license] = latest(data).filter((item) => item.value < 30 * DAY);
      return {
        count: license ? 1 : 0,
        label: "License that expires within 30 days",
        detail:
          license &&
          (license.value > 0
            ? `${formatSeconds(license.value)} left`
            : "It has expired"),
      };
    },
  },
  {
    area: "platform",
    severity: "warning",
    icon: BadgeAlert,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.certificateRenewalsOverdue,
      operation: "maximum",
      window: "now",
    },
    evaluate: current(
      "Certificates that were not renewed in time",
      "Their CertificateIssuer or DNSProvider can have a problem",
    ),
  },
  {
    area: "platform",
    severity: "critical",
    icon: KeyRound,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.secretOperations,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "FAILURE")],
    },
    evaluate: events(
      "Failed Secret operations",
      "Components that need these Secrets can stop working",
    ),
  },
  {
    area: "platform",
    severity: "warning",
    icon: BellOff,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.notificationDeliveries,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "FAILURE")],
    },
    evaluate: events("Notifications that were not delivered"),
  },
  {
    area: "platform",
    severity: "warning",
    icon: BellOff,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.notificationDrops,
      operation: "increase",
      window: "total",
    },
    evaluate: events("Events without the Notifications that they needed"),
  },
  {
    area: "platform",
    severity: "warning",
    icon: Plug,
    to: "/visibility/metrics/platform",
    query: {
      metric: METRICS.integrationDeliveries,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "FAILURE")],
    },
    evaluate: events(
      "Failed messages to Integrations",
      "They are repeated, but a review can be late",
    ),
  },
  {
    area: "risk",
    severity: "critical",
    icon: TimerOff,
    to: "/visibility/metrics/risk",
    query: {
      metric: METRICS.riskActionsOverdue,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.riskActionPhase],
    },
    evaluate: current(
      "Risk responses that are late",
      "They were not applied or reverted in time",
    ),
  },
  {
    area: "risk",
    severity: "critical",
    icon: LockOpen,
    to: "/visibility/metrics/risk",
    query: {
      metric: METRICS.accessGrantsOverdue,
      operation: "maximum",
      window: "now",
      filters: [eq(ATTR.accessRequestPhase, "REMOVE")],
    },
    evaluate: current(
      "Temporary accesses that were not removed",
      "Their access Requests have already ended",
    ),
  },
  {
    area: "risk",
    severity: "critical",
    icon: Radar,
    to: "/visibility/metrics/risk",
    query: {
      metric: METRICS.riskSourceLag,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.logType],
    },
    evaluate: above(10 * 60, "Log types that the risk engine reads late"),
  },
  {
    area: "risk",
    severity: "critical",
    icon: Radar,
    to: "/visibility/metrics/risk",
    query: {
      metric: METRICS.riskSourceGaps,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Gaps in the logs of the risk engine",
      "Detections can be missing",
    ),
  },
  {
    area: "risk",
    severity: "warning",
    icon: Radar,
    to: "/visibility/metrics/risk",
    query: {
      metric: METRICS.riskRulesBehind,
      operation: "maximum",
      window: "now",
    },
    evaluate: current(
      "DetectionRules that are behind",
      "Their last evaluation failed or could not catch up",
    ),
  },
  {
    area: "risk",
    severity: "warning",
    icon: TimerOff,
    to: "/visibility/metrics/risk",
    query: {
      metric: METRICS.accessGrantsOverdue,
      operation: "maximum",
      window: "now",
      filters: [eq(ATTR.accessRequestPhase, "ACTIVATE")],
    },
    evaluate: current("Approved access Requests that are not active yet"),
  },
  {
    area: "risk",
    severity: "warning",
    icon: LaptopMinimal,
    to: "/visibility/metrics/risk",
    query: {
      metric: METRICS.deviceInventoryAge,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.deviceManagerType],
    },
    evaluate: above(DAY, "DeviceManagers with an old inventory"),
  },
  {
    area: "identity",
    severity: "critical",
    icon: UserRoundX,
    to: "/visibility/metrics/identity",
    query: {
      metric: METRICS.directoryChanges,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "FAILURE")],
    },
    evaluate: events(
      "Directory changes that were not applied",
      "A removed User can still have access",
    ),
  },
  {
    area: "identity",
    severity: "warning",
    icon: RefreshCwOff,
    to: "/visibility/metrics/identity",
    query: {
      metric: METRICS.directorySyncAge,
      operation: "maximum",
      window: "now",
    },
    evaluate: above(DAY, "Old directory synchronizations"),
  },
  {
    area: "logs",
    severity: "critical",
    icon: ScrollText,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.logRecords,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "FAILURE")],
    },
    evaluate: events("Lost log records", "A component could not send them"),
  },
  {
    area: "logs",
    severity: "critical",
    icon: ScrollText,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.pipelineRecords,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.outcome, "FAILURE")],
    },
    evaluate: events(
      "Records that the Collector lost",
      "A destination was slow or could not be reached",
    ),
  },
  {
    area: "logs",
    severity: "critical",
    icon: ScrollText,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.logStoreRecords,
      operation: "increase",
      window: "total",
      filters: [isIn(ATTR.outcome, ["REJECTED", "FAILURE"])],
    },
    evaluate: events(
      "Log records that were not stored",
      "The logs are incomplete",
    ),
  },
  {
    area: "logs",
    severity: "warning",
    icon: FileWarning,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.auditExportFailures,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Failed exports of AuditLogs",
      "They are kept and sent again",
    ),
  },
  {
    area: "logs",
    severity: "warning",
    icon: FileWarning,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.authenticationExportFailures,
      operation: "increase",
      window: "total",
    },
    evaluate: events(
      "Failed exports of AuthenticationLogs",
      "They are sent again unless they cannot be read",
    ),
  },
  {
    area: "logs",
    severity: "warning",
    icon: HardDrive,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.logStoreTrimmed,
      operation: "increase",
      window: "total",
      filters: [eq(ATTR.reason, "STORAGE_PRESSURE")],
    },
    evaluate: events(
      "Log records that were removed early",
      "The storage of LogStore is full",
    ),
  },
  {
    area: "logs",
    severity: "warning",
    icon: Workflow,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.pipelineDegraded,
      operation: "maximum",
      window: "now",
      groupBy: [ATTR.reason],
    },
    evaluate: (data) => {
      const reasons = latest(data).filter((item) => item.value > 0);
      return {
        count: reasons.length,
        label: "Problems with the Collector configuration",
        detail: reasons
          .map((item) => humanizeValue(item.labels[ATTR.reason] ?? ""))
          .join(", "),
      };
    },
  },
  {
    area: "logs",
    severity: "warning",
    icon: ChartNoAxesColumn,
    to: "/visibility/metrics/logs",
    query: {
      metric: METRICS.metricPoints,
      operation: "increase",
      window: "total",
      filters: [isIn(ATTR.outcome, ["REJECTED", "FAILURE"])],
    },
    evaluate: events(
      "Metric values that were not stored",
      "The charts can be incomplete",
    ),
  },
];

const STYLE = {
  critical: {
    card: "border-red-200 bg-red-50/60",
    link: "hover:border-red-300",
    text: "text-red-700",
  },
  warning: {
    card: "border-amber-200 bg-amber-50/60",
    link: "hover:border-amber-300",
    text: "text-amber-700",
  },
};

type Item = Check & Finding;

const Card = (props: { item: Item; isCurrentPage: boolean }) => {
  const { item } = props;
  const Icon = item.icon;
  const style = STYLE[item.severity];
  const isLink = !!item.to && !props.isCurrentPage;
  const className = twMerge(
    "group relative flex min-w-0 items-start gap-3 rounded-xl border px-3.5 py-3",
    style.card,
    isLink &&
      `outline-none transition-[border-color,box-shadow] duration-150 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400 ${style.link}`,
  );
  const content = (
    <>
      <Icon
        size={15}
        strokeWidth={2.3}
        aria-hidden="true"
        className={twMerge("mt-0.5 shrink-0", style.text)}
      />
      <span className="flex min-w-0 flex-col gap-0.5">
        <span className="text-xs font-semibold leading-5 text-slate-800">
          <span
            className={twMerge("mr-1.5 tabular-nums", style.text)}
            title={exact(item.count)}
          >
            {compact(item.count)}
          </span>
          {item.label}
        </span>
        {item.detail && (
          <span className="text-micro font-normal text-slate-600">
            {item.detail}
          </span>
        )}
      </span>
      {isLink && (
        <ArrowUpRight
          size={12}
          strokeWidth={2.5}
          aria-hidden="true"
          className="ml-auto mt-1 shrink-0 text-slate-400 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
        />
      )}
    </>
  );
  const agent = {
    "data-agent-label": item.label,
    "data-agent-value": String(item.count),
  };

  return isLink ? (
    <Link to={item.to!} className={className} {...agent}>
      {content}
    </Link>
  ) : (
    <div className={className} {...agent}>
      {content}
    </div>
  );
};

const RANK = { critical: 0, warning: 1 };

const Attention = (props: { areas?: Area[] }) => {
  const { periodMinutes } = useMetricsScope();
  const checks = props.areas
    ? CHECKS.filter((check) => props.areas!.includes(check.area))
    : CHECKS;
  const results = useMetrics(
    checks.map((check) => check.query),
    { priority: QUERY_PRIORITY.low, refetchMillis: 120_000 },
  );

  const items = checks
    .flatMap((check, index): Item[] => {
      const data = results[index].data;
      if (!data) return [];
      const finding = check.evaluate(data);
      return finding.count >= 1
        ? [{ ...check, ...finding, count: Math.round(finding.count) }]
        : [];
    })
    .sort((a, b) => RANK[a.severity] - RANK[b.severity]);
  const pending = results.filter((result) => result.isLoading).length;
  const failed = results.filter(
    (result) => result.isError && !result.data,
  ).length;
  const recorded = results.filter((result) => result.data?.isRecorded).length;

  usePageConditions(
    items.map((item) => ({
      label: item.label,
      count: item.count,
      to: item.to,
    })),
  );

  if (props.areas && items.length === 0 && failed === 0) return null;

  const isClear = items.length === 0 && failed === 0 && pending === 0;

  if (isClear) {
    return (
      <section
        aria-label="Needs attention"
        className="flex items-center gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3 sm:px-5"
      >
        <CircleCheck
          size={16}
          strokeWidth={2.3}
          aria-hidden="true"
          className={recorded > 0 ? "text-emerald-600" : "text-slate-400"}
        />
        <p className="text-xs font-normal text-slate-600">
          {recorded > 0 ? (
            <>
              <span className="font-semibold text-slate-800">
                No problems found.
              </span>{" "}
              Authorization, sign-in, connectivity, risk, certificates and logs
              were checked for the last {periodLabel(periodMinutes)}.
            </>
          ) : (
            "There is no data to check yet."
          )}
        </p>
      </section>
    );
  }

  return (
    <Panel
      icon={AlertTriangle}
      title="Needs attention"
      description={
        items.length === 0
          ? pending > 0
            ? "Checking authorization, sign-in, connectivity, risk, certificates and logs"
            : "Some checks could not be made"
          : `${items.length} problem${items.length === 1 ? "" : "s"} in the last ${periodLabel(periodMinutes)}`
      }
    >
      <div className="flex flex-col gap-3">
        {items.length > 0 ? (
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {items.map((item) => (
              <Card
                key={`${item.query.metric.name} ${item.label}`}
                item={item}
                isCurrentPage={!!props.areas}
              />
            ))}
          </div>
        ) : (
          pending > 0 && (
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {[0, 1, 2].map((index) => (
                <div
                  key={index}
                  className="h-16 motion-safe:animate-pulse rounded-xl border border-slate-200 bg-slate-50"
                />
              ))}
            </div>
          )
        )}
        {failed > 0 && (
          <p role="alert" className="text-micro font-semibold text-amber-700">
            {failed} check{failed === 1 ? "" : "s"} could not be made, so this
            list can be incomplete.
          </p>
        )}
      </div>
    </Panel>
  );
};

export default Attention;
