import * as RiskP from "@/apis/riskv1/riskv1";
import SeriesChart from "@/components/Charts/SeriesChart";
import {
  Breakdown,
  MiniStat,
  MiniStatGrid,
  Panel,
} from "@/components/Dashboard/components";
import Meta from "@/components/Meta";
import { OverviewNotice } from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { STATUS_COLORS, seriesColor } from "@/utils/charts/palette";
import { getClientRisk } from "@/utils/client";
import { Button, SegmentedControl } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  Database,
  Hourglass,
  LayoutTemplate,
  Megaphone,
  Plus,
  Radar,
  ShieldAlert,
  ShieldBan,
  Siren,
  UserRoundX,
  Workflow,
} from "lucide-react";
import * as React from "react";
import { Link } from "react-router";
import {
  EFFECT_META,
  EVENT_KIND_META,
  plural,
  refValue,
  RiskLevel,
  SeverityBadge,
  TRIAGE_STATUS_META,
  TriageStatus,
  VERDICT_META,
  Verdict,
  withKind,
} from "../common";
import { DETECTION_RANGES, OPEN_STATUSES } from "../Detection/filters";
import { DetectionSubject, detectionTitle } from "../Detection/shared";
import { describeResult } from "../Detection/result";
import {
  useClusterConfig,
  useDetections,
  useDetectionSummary,
  useEntityRisks,
  useResponseActions,
  useRiskStatus,
} from "../queries";
import { describeAction } from "../ResponsePolicy/rules";

const SEVERITY_SERIES: { key: keyof RiskP.GetDetectionSummaryResponse_DataPoint; name: string; color: () => string }[] = [
  { key: "critical", name: "Critical", color: () => STATUS_COLORS.critical },
  { key: "high", name: "High", color: () => STATUS_COLORS.serious },
  { key: "medium", name: "Medium", color: () => STATUS_COLORS.warning },
  { key: "low", name: "Low", color: () => seriesColor(0) },
];

const RefCounts = (props: {
  items: RiskP.GetDetectionSummaryResponse_RefCount[];
  apiVersion: string;
  kind: string;
  empty: string;
}) => {
  const max = Math.max(1, ...props.items.map((item) => item.count));
  if (props.items.length === 0) {
    return <span className="text-xs text-slate-500">{props.empty}</span>;
  }
  return (
    <ul className="flex flex-col gap-2">
      {props.items.slice(0, 6).map((item) => (
        <li key={item.ref?.uid || item.ref?.name} className="flex min-w-0 flex-col gap-1">
          <span className="flex min-w-0 items-center justify-between gap-2 text-xs">
            <span className="min-w-0 truncate">
              {refValue(withKind(item.ref, props.apiVersion, props.kind)) ?? item.ref?.name}
            </span>
            {item.maxSeverity !== RiskP.Severity.SEVERITY_UNSET && (
              <SeverityBadge severity={item.maxSeverity} className="ml-auto" />
            )}
            <span className="shrink-0 font-semibold tabular-nums text-slate-700">
              {item.count.toLocaleString()}
            </span>
          </span>
          <span className="h-1 overflow-hidden rounded-full bg-slate-200">
            <span
              className="block h-full rounded-full bg-slate-500"
              style={{ width: `${(item.count / max) * 100}%` }}
            />
          </span>
        </li>
      ))}
    </ul>
  );
};

const DetectionsPanel = (props: { seconds: number; rangeLabel: string; range: string }) => {
  const summary = useDetectionSummary(props.seconds);
  const data = summary.data;

  return (
    <Panel
      icon={Siren}
      title="Detections"
      description={`Raised in the last ${props.rangeLabel}, by severity`}
      to={`/risk/detections?triage=all&range=${props.range}`}
      toLabel="All Detections"
      actions={
        data && (
          <Button
            component={Link}
            to={`/risk/detections?triage=all&states[]=ACTIVE&range=${props.range}`}
            size="compact-xs"
            variant="default"
          >
            Active · {data.activeCount.toLocaleString()}
          </Button>
        )
      }
    >
      {summary.isLoading ? (
        <div className="h-64 animate-pulse rounded-lg bg-slate-100" />
      ) : (
        <div className="flex flex-col gap-4">
          <SeriesChart
            height={240}
            stacked
            variant="bar"
            colors={SEVERITY_SERIES.map((entry) => entry.color())}
            series={SEVERITY_SERIES.map((entry) => ({
              name: entry.name,
              points: (data?.dataPoints ?? [])
                .filter((point) => !!point.timestamp)
                .map((point) => ({ ts: point.timestamp!, value: Number(point[entry.key]) })),
            }))}
            emptyLabel={`No Detection was raised in the last ${props.rangeLabel}`}
          />
          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
            {!!data?.triageStatuses.length && (
              <Breakdown title="Triage">
                <div className="flex flex-wrap gap-2">
                  {data?.triageStatuses.map(({ status, count }) => (
                    <Button
                      key={status}
                      component={Link}
                      to={`/risk/detections?triage=${TriageStatus[status]}&range=${props.range}`}
                      size="compact-xs"
                      variant="default"
                    >
                      {TRIAGE_STATUS_META[status]?.label} · {count.toLocaleString()}
                    </Button>
                  ))}
                </div>
              </Breakdown>
            )}
            {!!data?.verdicts.length && (
              <Breakdown title="Verdicts">
                <div className="flex flex-wrap gap-2">
                  {data?.verdicts.map(({ verdict, count }) =>
                    verdict ? (
                      <Button
                        key={verdict}
                        component={Link}
                        to={`/risk/detections?triage=all&verdicts[]=${Verdict[verdict]}&range=${props.range}`}
                        size="compact-xs"
                        variant="default"
                      >
                        {VERDICT_META[verdict]?.label} · {count.toLocaleString()}
                      </Button>
                    ) : (
                      <span key={verdict} className="self-center text-xs text-slate-500">
                        No verdict · {count.toLocaleString()}
                      </span>
                    ),
                  )}
                </div>
              </Breakdown>
            )}
            <Breakdown title="Top Detection Rules">
              <RefCounts
                items={data?.topDetectionRules ?? []}
                apiVersion="risk/v1"
                kind="DetectionRule"
                empty="No Detection"
              />
            </Breakdown>
            <Breakdown title="Top Users">
              <RefCounts
                items={data?.topUsers ?? []}
                apiVersion="core/v1"
                kind="User"
                empty="No Detection of a User"
              />
            </Breakdown>
          </div>
        </div>
      )}
    </Panel>
  );
};

const SourcesPanel = () => {
  const status = useRiskStatus();
  const sources = status.data?.sources ?? [];
  return (
    <Panel
      icon={Database}
      title="Log sources"
      description="How far the logs of the Cluster have been read"
    >
      {status.isLoading ? (
        <div className="h-24 animate-pulse rounded-lg bg-slate-100" />
      ) : sources.length === 0 ? (
        <span className="text-xs text-slate-500">No log source has been read yet.</span>
      ) : (
        <div className="min-w-0 overflow-x-auto">
          <table className="w-full min-w-[620px] text-left text-xs">
            <thead className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
              <tr>
                <th className="py-1.5 pr-3 font-semibold">Source</th>
                <th className="py-1.5 pr-3 font-semibold">Read through</th>
                <th className="py-1.5 pr-3 font-semibold">Backlog</th>
                <th className="py-1.5 pr-3 font-semibold">Events</th>
                <th className="py-1.5 font-semibold">Gaps</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {sources.map((source) => (
                <tr key={source.kind} className="align-top">
                  <td className="py-2 pr-3">
                    <span className="flex flex-col gap-0.5">
                      <span className="font-semibold text-slate-800">
                        {EVENT_KIND_META[source.kind]?.label ?? "Logs"}
                      </span>
                      {source.lastError && (
                        <span className="text-micro text-red-700 [overflow-wrap:anywhere]">
                          {source.lastError}
                        </span>
                      )}
                    </span>
                  </td>
                  <td className="whitespace-nowrap py-2 pr-3 text-slate-600">
                    {source.readThrough ? <TimeAgo rfc3339={source.readThrough} /> : "—"}
                  </td>
                  <td className="py-2 pr-3">
                    {source.isCaughtUp ? (
                      <span className="font-semibold text-emerald-700">Caught up</span>
                    ) : (
                      <span className="font-semibold text-amber-700">
                        ~{Number(source.pendingCount).toLocaleString()} logs
                      </span>
                    )}
                  </td>
                  <td className="py-2 pr-3 tabular-nums text-slate-700">
                    {Number(source.eventCount).toLocaleString()}
                  </td>
                  <td className="py-2">
                    {source.gaps.length === 0 ? (
                      <span className="text-slate-400">None</span>
                    ) : (
                      <span className="font-semibold text-amber-700">
                        {source.gaps.length} · last <TimeAgo rfc3339={source.gaps[0].to} />
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
};

const DecisionsPanel = (props: {
  detections: RiskP.Detection[];
  detectionCount: number;
  actions: RiskP.ResponseAction[];
  actionCount: number;
}) => (
  <Panel
    icon={Hourglass}
    title="Waiting for a decision"
    description="Detections to triage and Response Actions to approve"
  >
    <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
      <Breakdown title="Detections to triage" note={props.detectionCount.toLocaleString()}>
        {props.detections.length === 0 ? (
          <span className="text-xs text-slate-500">Nothing to triage.</span>
        ) : (
          <ul className="flex flex-col divide-y divide-slate-200">
            {props.detections.map((item) => (
              <li key={item.metadata?.uid} className="flex min-w-0 items-center gap-2 py-1.5">
                <SeverityBadge severity={item.status?.severity} />
                <span className="flex min-w-0 flex-1 flex-col">
                  <Link
                    to={`/risk/detections/${item.metadata?.name}`}
                    className="truncate text-xs font-semibold text-slate-800 hover:underline"
                  >
                    {detectionTitle(item) || item.metadata?.name}
                  </Link>
                  <span className="truncate text-micro text-slate-500">
                    {describeResult(item.status)}
                  </span>
                </span>
                <span className="max-w-40 shrink-0 truncate text-micro text-slate-500">
                  <DetectionSubject item={item} />
                </span>
              </li>
            ))}
          </ul>
        )}
      </Breakdown>
      <Breakdown title="Response Actions to approve" note={props.actionCount.toLocaleString()}>
        {props.actions.length === 0 ? (
          <span className="text-xs text-slate-500">Nothing to approve.</span>
        ) : (
          <ul className="flex flex-col divide-y divide-slate-200">
            {props.actions.map((item) => {
              const kind = item.spec?.effect?.type.oneofKind;
              const Icon = kind ? EFFECT_META[kind].icon : ShieldBan;
              return (
                <li key={item.metadata?.uid} className="flex min-w-0 items-center gap-2 py-1.5">
                  <Icon size={13} className="shrink-0 text-slate-500" />
                  <Link
                    to={`/risk/responses/${item.metadata?.name}`}
                    className="min-w-0 flex-1 truncate text-xs font-semibold text-slate-800 hover:underline"
                  >
                    {describeAction(item.spec)}
                  </Link>
                  <span className="max-w-40 shrink-0 truncate text-micro text-slate-500">
                    {item.spec?.entityRef?.name}
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </Breakdown>
    </div>
  </Panel>
);

const Overview = () => {
  const [range, setRange] = React.useState("24h");
  const current = DETECTION_RANGES.find((item) => item.value === range)!;
  const summary = useDetectionSummary(current.seconds);
  const status = useRiskStatus();
  const users = useEntityRisks(
    RiskP.ListEntityRiskOptions.create({
      kind: RiskP.EntityRisk_Kind.USER,
      minLevel: RiskLevel.HIGH,
      common: { itemsPerPage: 1 },
    }),
  );
  const open = useDetections(
    RiskP.ListDetectionOptions.create({
      triageStatuses: OPEN_STATUSES,
      common: { itemsPerPage: 6 },
    }),
  );
  const pending = useResponseActions(
    RiskP.ListResponseActionOptions.create({
      state: RiskP.ResponseAction_Status_State.PENDING_APPROVAL,
      common: { itemsPerPage: 6 },
    }),
  );
  const applied = useResponseActions(
    RiskP.ListResponseActionOptions.create({
      state: RiskP.ResponseAction_Status_State.APPLIED,
      common: { itemsPerPage: 1 },
    }),
  );
  const rules = useQuery({
    queryKey: ["risk", "overview", "rules"],
    staleTime: 15_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().listDetectionRule(
          RiskP.ListDetectionRuleOptions.create({ common: { itemsPerPage: 1 } }),
          { abort: signal },
        )
      ).response,
  });
  const config = useClusterConfig();

  const severityCount = (severity: RiskP.Severity) =>
    summary.data?.severities.find((item) => item.severity === severity)?.count ?? 0;
  const openCount = open.data?.listResponseMeta?.totalCount ?? 0;
  const pendingCount = pending.data?.listResponseMeta?.totalCount ?? 0;
  const failingRules = (status.data?.detectionRules ?? []).filter((item) => item.lastError);
  const failingPolicies = (status.data?.responsePolicies ?? []).filter((item) => item.lastError);
  const brokenSources = (status.data?.sources ?? []).filter((item) => item.lastError);
  const spec = config.data?.response.spec;
  const response = status.data?.responseState;
  const dropped = (status.data?.detectionRules ?? []).reduce(
    (total, rule) => total + rule.droppedCount,
    0,
  );

  return (
    <div className="mx-auto flex w-full max-w-7xl flex-col gap-4 pb-8">
      <Meta title="Risk" />
      <section className="overflow-hidden rounded-xl border border-slate-200 bg-white">
        <div className="flex flex-col gap-3 border-b border-slate-100 bg-slate-50/60 px-4 py-4 sm:flex-row sm:items-start sm:px-5">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-slate-900 text-white shadow-sm">
            <ShieldAlert size={18} strokeWidth={2.25} />
          </span>
          <div className="min-w-0 flex-1">
            <h2 className="text-base font-bold tracking-tight text-slate-900">
              Threat detection and response
            </h2>
            <p className="mt-1 max-w-2xl text-xs font-normal leading-relaxed text-slate-500">
              Detection Rules read the access, authentication and audit logs and
              raise Detections. Active Detections can raise the risk of Users and Sessions
              and trigger Response Policies.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              component={Link}
              to="/risk/templates"
              size="compact-sm"
              variant="default"
              leftSection={<LayoutTemplate size={13} />}
            >
              Templates
            </Button>
            <Button
              component={Link}
              to="/risk/rules/create"
              size="compact-sm"
              color="ink"
              leftSection={<Plus size={13} />}
            >
              New Detection Rule
            </Button>
          </div>
        </div>
        <div className="flex flex-col gap-3 px-4 py-3 sm:px-5">
          <SegmentedControl
            className="w-fit"
            size="xs"
            aria-label="Time range"
            value={range}
            data={DETECTION_RANGES.map((item) => ({ value: item.value, label: item.label }))}
            onChange={setRange}
          />
          {rules.data && (rules.data.listResponseMeta?.totalCount ?? 0) === 0 && (
            <OverviewNotice tone="info" icon={Radar} title="No Detection Rule yet.">
              <Link to="/risk/templates" className="font-semibold underline-offset-2 hover:underline">
                Start from a built-in Detection Rule
              </Link>{" "}
              to begin detecting attacks.
            </OverviewNotice>
          )}
          {brokenSources.length > 0 && (
            <OverviewNotice tone="danger" icon={AlertTriangle} title="Some logs cannot be read.">
              {brokenSources.map((item) => EVENT_KIND_META[item.kind]?.label).join(", ")}:{" "}
              {brokenSources[0].lastError}
            </OverviewNotice>
          )}
          {failingRules.length > 0 && (
            <OverviewNotice
              tone="danger"
              icon={AlertTriangle}
              title={`${plural(failingRules.length, "Detection Rule")} cannot be evaluated.`}
            >
              {failingRules.map((item) => item.detectionRuleRef?.name).join(", ")}
            </OverviewNotice>
          )}
          {dropped > 0 && (
            <OverviewNotice tone="warning" icon={AlertTriangle} title="Detection Rules reached their hourly limit.">
              {plural(dropped, "match", "matches")} raised no Detection across the current rule revisions.
            </OverviewNotice>
          )}
          {response?.lastError && (
            <OverviewNotice tone="danger" icon={AlertTriangle} title="Response evaluation failed.">
              {response.lastError}
            </OverviewNotice>
          )}
          {!!response?.pendingCount && (
            <OverviewNotice tone="warning" icon={Hourglass} title="Waiting for Response Policies">
              {plural(response.pendingCount, "active Detection")} pending
              {response.oldestPendingAt && <> · oldest <TimeAgo rfc3339={response.oldestPendingAt} /></>}
              {response.lastRunAt && <> · last run <TimeAgo rfc3339={response.lastRunAt} /></>}
            </OverviewNotice>
          )}
          {failingPolicies.length > 0 && (
            <OverviewNotice
              tone="danger"
              icon={AlertTriangle}
              title={`${plural(failingPolicies.length, "Response Policy", "Response Policies")} cannot be evaluated.`}
            >
              {failingPolicies.map((item) => item.responsePolicyRef?.name).join(", ")}
            </OverviewNotice>
          )}
          {spec?.response?.isDisabled && (
            <OverviewNotice tone="warning" icon={Workflow} title="Response Policies are turned off.">
              Only manual Response Actions can be created. Turn policies on for new Detections in the{" "}
              <Link to="/risk/clusterconfig" className="font-semibold underline-offset-2 hover:underline">
                ClusterConfig
              </Link>
              .
            </OverviewNotice>
          )}
          {spec?.publication?.isDisabled && (
            <OverviewNotice tone="warning" icon={Megaphone} title="The risk is not published to Policies.">
              Policies that use the risk of the Users and Sessions see no risk
              until it is turned on again in the{" "}
              <Link to="/risk/clusterconfig" className="font-semibold underline-offset-2 hover:underline">
                ClusterConfig
              </Link>
              .
            </OverviewNotice>
          )}
        </div>
      </section>

      <MiniStatGrid>
        <MiniStat label="Detections" value={summary.data?.totalCount ?? 0} to={`/risk/detections?triage=all&range=${range}`} icon={Radar} />
        <MiniStat
          label="High & critical"
          value={severityCount(RiskP.Severity.HIGH) + severityCount(RiskP.Severity.CRITICAL)}
          to={`/risk/detections?triage=all&severities[]=HIGH&severities[]=CRITICAL&range=${range}`}
          icon={AlertTriangle}
          tone={severityCount(RiskP.Severity.CRITICAL) > 0 ? "critical" : "default"}
        />
        <MiniStat
          label="High-risk Users"
          value={users.data?.listResponseMeta?.totalCount ?? 0}
          to="/risk/entities?kind=USER&minLevel=HIGH"
          icon={UserRoundX}
          tone={(users.data?.listResponseMeta?.totalCount ?? 0) > 0 ? "critical" : "default"}
        />
        <MiniStat
          label="To triage"
          value={openCount}
          to="/risk/detections"
          icon={Siren}
          tone={openCount > 0 ? "warning" : "default"}
        />
        <MiniStat
          label="To approve"
          value={pendingCount}
          to="/risk/responses?state=PENDING_APPROVAL"
          icon={Hourglass}
          tone={pendingCount > 0 ? "warning" : "default"}
        />
        <MiniStat
          label="In effect"
          value={applied.data?.listResponseMeta?.totalCount ?? 0}
          to="/risk/responses?state=APPLIED"
          icon={ShieldBan}
        />
      </MiniStatGrid>

      <DetectionsPanel range={range} seconds={current.seconds} rangeLabel={current.label} />
      <DecisionsPanel
        detections={open.data?.items ?? []}
        detectionCount={openCount}
        actions={pending.data?.items ?? []}
        actionCount={pendingCount}
      />
      <SourcesPanel />
    </div>
  );
};

export default Overview;
