import { Panel } from "@/components/Dashboard/components";
import { compact, exact } from "@/components/Dashboard/utils";
import { usePageConditions } from "@/components/PageHeader/context";
import { OverviewNotice } from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { twMerge } from "@/lib/utils";
import { n } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import {
  AlarmClock,
  AlertTriangle,
  ArrowUpRight,
  CheckCircle2,
  Code2,
  Database,
  Flame,
  GraduationCap,
  Hourglass,
  LucideIcon,
  Megaphone,
  PowerOff,
  Radar,
  ShieldAlert,
  ShieldX,
  Siren,
  TriangleAlert,
  Workflow,
} from "lucide-react";
import { Link } from "react-router";
import { plural } from "../common";
import { useClusterConfig } from "../queries";
import { useEngineStatus, useRiskTotals } from "./queries";

type Severity = "critical" | "warning" | "info";

type Item = {
  id: string;
  count: number;
  label: string;
  hint: string;
  severity: Severity;
  to: string;
  icon: LucideIcon;
};

const SEVERITY_RANK: Record<Severity, number> = {
  critical: 0,
  warning: 1,
  info: 2,
};

const SEVERITY_STYLE: Record<Severity, string> = {
  critical: "border-red-200 bg-red-50/60 hover:border-red-300",
  warning: "border-amber-200 bg-amber-50/60 hover:border-amber-300",
  info: "border-blue-200 bg-blue-50/60 hover:border-blue-300",
};

const SEVERITY_TEXT: Record<Severity, string> = {
  critical: "text-red-700",
  warning: "text-amber-700",
  info: "text-blue-700",
};

const Card = (props: { item: Item }) => {
  const { item } = props;
  const Icon = item.icon;

  return (
    <Link
      to={item.to}
      className={twMerge(
        "group relative flex min-w-0 flex-col gap-1.5 rounded-xl border px-3.5 py-3 outline-none transition-[border-color,box-shadow] duration-150 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400",
        SEVERITY_STYLE[item.severity],
      )}
    >
      <div className="flex items-center gap-2">
        <Icon
          size={14}
          strokeWidth={2.3}
          className={twMerge("shrink-0", SEVERITY_TEXT[item.severity])}
        />
        <span
          className={twMerge(
            "text-xl font-bold leading-none tabular-nums",
            SEVERITY_TEXT[item.severity],
          )}
          title={exact(item.count)}
        >
          {compact(item.count)}
        </span>
      </div>
      <span className="text-xs font-semibold leading-4 text-slate-700">
        {item.label}
      </span>
      <span className="text-micro font-normal leading-4 text-slate-500 [overflow-wrap:anywhere]">
        {item.hint}
      </span>
      <ArrowUpRight
        size={12}
        strokeWidth={2.5}
        aria-hidden="true"
        className="absolute right-3 top-3 text-slate-400 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
      />
    </Link>
  );
};

const ClusterConfigLink = () => (
  <Link
    to="/risk/clusterconfig"
    className="font-semibold underline-offset-2 hover:underline"
  >
    ClusterConfig
  </Link>
);

const nameList = (names: (string | undefined)[]) => {
  const shown = names.filter((name): name is string => !!name);
  return shown.length > 3
    ? `${shown.slice(0, 3).join(", ")} and ${shown.length - 3} more`
    : shown.join(", ");
};

const Attention = (props: { periodMinutes: number }) => {
  const totals = useRiskTotals(props.periodMinutes, QUERY_PRIORITY.critical);
  const status = useEngineStatus(QUERY_PRIORITY.critical);
  const config = useClusterConfig();

  const detections = totals.data?.risk?.detection;
  const rules = totals.data?.risk?.detectionRule;
  const policies = totals.data?.risk?.responsePolicy;
  const actions = totals.data?.risk?.responseAction;

  const ruleStates = status.data?.detectionRules ?? [];
  const failingRules = ruleStates.filter((item) => item.lastError);
  const matchErrorRules = ruleStates.filter(
    (item) => item.matchErrors.length > 0,
  );
  const learningRules = ruleStates.filter((item) => item.learningEndsAt);
  const droppingRules = ruleStates.filter((item) => item.droppedCount > 0);
  const failingPolicies = (status.data?.responsePolicies ?? []).filter(
    (item) => item.lastError,
  );
  const failingSources = (status.data?.sources ?? []).filter(
    (item) => item.lastError,
  );
  const response = status.data?.responseState;
  const spec = config.data?.response.spec;

  const singleRule = (items: typeof ruleStates) =>
    items.length === 1 && items[0].detectionRuleRef?.name
      ? `/risk/rules/${items[0].detectionRuleRef.name}`
      : "/risk/rules";

  const candidates: Item[] = [
    {
      id: "critical",
      count: n(detections?.totalOpenCritical),
      label: "Critical Detections to triage",
      hint: "Still open or being investigated.",
      severity: "critical",
      to: "/risk/detections?severities[]=CRITICAL",
      icon: Flame,
    },
    {
      id: "confirmed",
      count: n(detections?.totalConfirmed),
      label: "Confirmed threats to resolve",
      hint: "They raise the risk until they are closed.",
      severity: "critical",
      to: "/risk/detections?verdicts[]=TRUE_POSITIVE",
      icon: ShieldAlert,
    },
    {
      id: "failedActions",
      count: n(actions?.totalFailed),
      label: "Response Actions failed",
      hint: "Their effect was not applied. Check the User or Session.",
      severity: "critical",
      to: "/risk/responses?state=FAILED",
      icon: ShieldX,
    },
    {
      id: "rules",
      count: failingRules.length,
      label: "Detection Rules failing",
      hint: `Cannot be evaluated: ${nameList(failingRules.map((item) => item.detectionRuleRef?.name))}`,
      severity: "critical",
      to: singleRule(failingRules),
      icon: Radar,
    },
    {
      id: "policies",
      count: failingPolicies.length,
      label: "Response Policies failing",
      hint: `Cannot be evaluated: ${nameList(failingPolicies.map((item) => item.responsePolicyRef?.name))}`,
      severity: "critical",
      to:
        failingPolicies.length === 1 &&
        failingPolicies[0].responsePolicyRef?.name
          ? `/risk/responsepolicies/${failingPolicies[0].responsePolicyRef.name}`
          : "/risk/responsepolicies",
      icon: Workflow,
    },
    {
      id: "sources",
      count: failingSources.length,
      label: "Log sources failing",
      hint: failingSources[0]?.lastError ?? "",
      severity: "critical",
      to: "/risk#section-sources",
      icon: Database,
    },
    {
      id: "high",
      count: n(detections?.totalOpenHigh),
      label: "High-severity Detections to triage",
      hint: "Still open or being investigated.",
      severity: "warning",
      to: "/risk/detections?severities[]=HIGH",
      icon: Siren,
    },
    {
      id: "stale",
      count: n(detections?.totalStale),
      label: "Detections open for over a day",
      hint: `${compact(n(detections?.totalUnassigned))} of the Detections to triage have no assignee.`,
      severity: "warning",
      to: "/risk/detections?isStale=true",
      icon: Hourglass,
    },
    {
      id: "expiring",
      count: n(actions?.totalApprovalExpiringSoon),
      label: "Approvals ending within the hour",
      hint: "Response Actions expire when nobody approves them.",
      severity: "warning",
      to: "/risk/responses?isApprovalExpiringSoon=true",
      icon: AlarmClock,
    },
    {
      id: "dropped",
      count: droppingRules.reduce((sum, item) => sum + item.droppedCount, 0),
      label: "Matches that raised no Detection",
      hint: `Over the hourly limit: ${nameList(droppingRules.map((item) => item.detectionRuleRef?.name))}`,
      severity: "warning",
      to: singleRule(droppingRules),
      icon: TriangleAlert,
    },
    {
      id: "matchErrors",
      count: matchErrorRules.length,
      label: "Detection Rules with expression errors",
      hint: `Some logs are not matched: ${nameList(matchErrorRules.map((item) => item.detectionRuleRef?.name))}`,
      severity: "warning",
      to: singleRule(matchErrorRules),
      icon: Code2,
    },
    {
      id: "learning",
      count: learningRules.length,
      label: "Detection Rules still learning",
      hint: `They raise no Detection yet: ${nameList(learningRules.map((item) => item.detectionRuleRef?.name))}`,
      severity: "info",
      to: singleRule(learningRules),
      icon: GraduationCap,
    },
    {
      id: "rulesDisabled",
      count: n(rules?.totalDisabled),
      label: "Detection Rules disabled",
      hint: "They raise no Detection until they are enabled.",
      severity: "info",
      to: "/risk/rules?isDisabled=true",
      icon: PowerOff,
    },
    {
      id: "policiesDisabled",
      count: n(policies?.totalDisabled),
      label: "Response Policies disabled",
      hint: "They ignore every Detection until they are enabled.",
      severity: "info",
      to: "/risk/responsepolicies?isDisabled=true",
      icon: PowerOff,
    },
  ];

  const items = candidates
    .filter((item) => item.count > 0)
    .sort(
      (a, b) =>
        SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity] ||
        b.count - a.count,
    );
  const critical = items.filter((item) => item.severity === "critical").length;
  const hasNoRule = !!rules && n(rules.totalNumber) === 0;
  const hasNotice =
    hasNoRule ||
    !!response?.lastError ||
    !!response?.pendingCount ||
    !!spec?.response?.isDisabled ||
    !!spec?.publication?.isDisabled;
  const isLoading = totals.isLoading || status.isLoading;
  usePageConditions(
    items.map((item) => ({ label: item.label, count: item.count, to: item.to })),
  );
  const incomplete =
    !totals.data || !status.data || totals.data.unavailables.length > 0;

  return (
    <Panel
      icon={critical > 0 ? ShieldAlert : TriangleAlert}
      title="Needs attention"
      description={
        isLoading
          ? "Checking Detections, responses and the detection engine"
          : items.length === 0 && incomplete
            ? "Some signals are unavailable; the assessment is incomplete"
            : items.length === 0
              ? "No severe Detection, failing rule or response to act on"
              : `${items.length} signal${items.length === 1 ? "" : "s"}${critical > 0 ? ` · ${critical} critical` : ""}`
      }
    >
      <div className="flex flex-col gap-3">
        {hasNoRule && (
          <OverviewNotice tone="info" icon={Radar} title="No Detection Rule yet.">
            <Link
              to="/risk/templates"
              className="font-semibold underline-offset-2 hover:underline"
            >
              Start from a built-in Detection Rule
            </Link>{" "}
            to begin detecting attacks.
          </OverviewNotice>
        )}
        {response?.lastError && (
          <OverviewNotice
            tone="danger"
            icon={AlertTriangle}
            title="Response evaluation failed."
          >
            {response.lastError}
          </OverviewNotice>
        )}
        {!!response?.pendingCount && (
          <OverviewNotice
            tone="warning"
            icon={Hourglass}
            title="Waiting for Response Policies"
          >
            {plural(response.pendingCount, "active Detection")} pending
            {response.oldestPendingAt && (
              <>
                {" "}
                · oldest <TimeAgo rfc3339={response.oldestPendingAt} />
              </>
            )}
            {response.lastRunAt && (
              <>
                {" "}
                · last run <TimeAgo rfc3339={response.lastRunAt} />
              </>
            )}
          </OverviewNotice>
        )}
        {spec?.response?.isDisabled && (
          <OverviewNotice
            tone="warning"
            icon={Workflow}
            title="Response Policies are turned off."
          >
            Only manual Response Actions can be created. Turn policies on for new
            Detections in the <ClusterConfigLink />.
          </OverviewNotice>
        )}
        {spec?.publication?.isDisabled && (
          <OverviewNotice
            tone="warning"
            icon={Megaphone}
            title="The risk is not published to Policies."
          >
            Policies that use the risk of the Users and Sessions see no risk
            until it is turned on again in the <ClusterConfigLink />.
          </OverviewNotice>
        )}

        {isLoading && items.length === 0 ? (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
            {[0, 1, 2, 3].map((index) => (
              <div
                key={index}
                className="h-[104px] motion-safe:animate-pulse rounded-xl border border-slate-200 bg-slate-50"
              />
            ))}
          </div>
        ) : items.length === 0 && incomplete ? (
          <div
            role="status"
            className="rounded-xl border border-amber-200 bg-amber-50/60 px-4 py-4 text-body text-amber-700"
          >
            Incomplete assessment
          </div>
        ) : items.length === 0 ? (
          !hasNotice && (
            <div className="flex min-h-20 items-center justify-center gap-3 rounded-xl border border-dashed border-emerald-200 bg-emerald-50/50 px-6 py-5 text-center">
              <CheckCircle2
                size={17}
                strokeWidth={2.2}
                className="text-emerald-600"
              />
              <span className="text-body font-semibold text-slate-700">
                Nothing to act on
              </span>
            </div>
          )
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
            {items.map((item) => (
              <Card key={item.id} item={item} />
            ))}
          </div>
        )}
        {!isLoading && incomplete && (
          <p role="alert" className="text-micro font-semibold text-amber-700">
            Some summaries could not be loaded, so this list may be incomplete.
          </p>
        )}
      </div>
    </Panel>
  );
};

export default Attention;
