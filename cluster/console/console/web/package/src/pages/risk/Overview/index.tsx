import * as RiskP from "@/apis/riskv1/riskv1";
import SeriesChart from "@/components/Charts/SeriesChart";
import {
  Breakdown,
  Meter,
  MiniStat,
  MiniStatGrid,
  Panel,
} from "@/components/Dashboard/components";
import Meta from "@/components/Meta";
import { OverviewNotice } from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { STATUS_COLORS, seriesColor } from "@/utils/charts/palette";
import { getClientRisk } from "@/utils/client";
import { listAllRisk } from "@/utils/pb/risk";
import { Button, SegmentedControl } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  BriefcaseBusiness,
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
import { ACTION_META, CATEGORY_META, EVENT_KIND_META, refValue, SeverityBadge, withKind } from "../common";
import { useEntityRisks, useRiskStatus, useSignalSummary } from "../queries";
import { caseSubject } from "../Case/Main";
import { describeAction } from "../ResponsePolicy/rules";

const RANGES = [
  { value: "24h", label: "24 hours", seconds: 24 * 3600 },
  { value: "7d", label: "7 days", seconds: 7 * 24 * 3600 },
  { value: "30d", label: "30 days", seconds: 30 * 24 * 3600 },
];

const SEVERITY_SERIES: { key: keyof RiskP.GetSignalSummaryResponse_DataPoint; name: string; color: () => string }[] = [
  { key: "critical", name: "Critical", color: () => STATUS_COLORS.critical },
  { key: "high", name: "High", color: () => STATUS_COLORS.serious },
  { key: "medium", name: "Medium", color: () => STATUS_COLORS.warning },
  { key: "low", name: "Low", color: () => seriesColor(0) },
];

const useRiskList = <T,>(kind: string) =>
  useQuery({
    queryKey: ["risk", "overview", kind],
    staleTime: 15_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await listAllRisk(kind, { common: { page: 0, itemsPerPage: 100 } }, undefined, {
        abort: signal,
      })) as T[],
  });

const RefCounts = (props: {
  items: RiskP.GetSignalSummaryResponse_RefCount[];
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

const SignalsPanel = (props: { seconds: number; rangeLabel: string }) => {
  const summary = useSignalSummary(props.seconds);
  const data = summary.data;
  const total = data?.totalCount ?? 0;

  return (
    <Panel
      icon={Siren}
      title="Signals"
      description={`Raised in the last ${props.rangeLabel}, by severity`}
      to="/risk/signals"
      toLabel="All Signals"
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
            emptyLabel={`No Signal was raised in the last ${props.rangeLabel}`}
          />
          <div className="grid grid-cols-1 gap-3 lg:grid-cols-3">
            <Breakdown title="By category" note={total.toLocaleString()}>
              {(data?.categories ?? []).length === 0 ? (
                <span className="text-xs text-slate-500">No Signal</span>
              ) : (
                (data?.categories ?? [])
                  .slice()
                  .sort((a, b) => b.count - a.count)
                  .map((item) => (
                    <div key={item.category} className="flex flex-col gap-1">
                      <span className="text-xs font-semibold text-slate-700">
                        {CATEGORY_META[item.category]?.label ?? "Uncategorized"}
                      </span>
                      <Meter
                        value={item.count}
                        total={total}
                        label={item.count.toLocaleString()}
                        color={seriesColor(0)}
                      />
                    </div>
                  ))
              )}
            </Breakdown>
            <Breakdown title="Top Detections">
              <RefCounts
                items={data?.topDetections ?? []}
                apiVersion="risk/v1"
                kind="Detection"
                empty="No Signal"
              />
            </Breakdown>
            <Breakdown title="Top Users">
              <RefCounts
                items={data?.topUsers ?? []}
                apiVersion="core/v1"
                kind="User"
                empty="No Signal with a User"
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
      description="How far the Detections have read the logs of the Cluster"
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
                <th className="py-1.5 pr-3 font-semibold">Late logs</th>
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
                    {source.watermark ? <TimeAgo rfc3339={source.watermark} /> : "—"}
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
                  <td className="py-2 pr-3 tabular-nums text-slate-700">
                    {Number(source.lateCount).toLocaleString()}
                  </td>
                  <td className="py-2">
                    {source.gaps.length === 0 ? (
                      <span className="text-slate-400">None</span>
                    ) : (
                      <span className="font-semibold text-amber-700">
                        {source.gaps.length} · last <TimeAgo rfc3339={source.gaps[0].detectedAt} />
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

const DecisionsPanel = (props: { cases: RiskP.Case[]; actions: RiskP.Action[] }) => (
  <Panel icon={Hourglass} title="Waiting for a decision" description="Open Cases and Actions to approve">
    <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
      <Breakdown title="Open Cases" note={props.cases.length.toLocaleString()}>
        {props.cases.length === 0 ? (
          <span className="text-xs text-slate-500">No open Case.</span>
        ) : (
          <ul className="flex flex-col divide-y divide-slate-200">
            {props.cases.slice(0, 6).map((item) => (
              <li key={item.metadata?.uid} className="flex min-w-0 items-center gap-2 py-1.5">
                <SeverityBadge severity={item.status?.severity} />
                <Link
                  to={`/risk/cases/${item.metadata?.name}`}
                  className="min-w-0 flex-1 truncate text-xs font-semibold text-slate-800 hover:underline"
                >
                  {caseSubject(item)}
                </Link>
                <span className="shrink-0 text-micro text-slate-500">
                  {item.status?.signalCount ?? 0} Signals
                </span>
              </li>
            ))}
          </ul>
        )}
      </Breakdown>
      <Breakdown title="Actions to approve" note={props.actions.length.toLocaleString()}>
        {props.actions.length === 0 ? (
          <span className="text-xs text-slate-500">Nothing to approve.</span>
        ) : (
          <ul className="flex flex-col divide-y divide-slate-200">
            {props.actions.slice(0, 6).map((item) => {
              const kind = item.spec?.type.oneofKind;
              const Icon = kind ? ACTION_META[kind].icon : ShieldBan;
              return (
                <li key={item.metadata?.uid} className="flex min-w-0 items-center gap-2 py-1.5">
                  <Icon size={13} className="shrink-0 text-slate-500" />
                  <Link
                    to={`/risk/actions/${item.metadata?.name}`}
                    className="min-w-0 flex-1 truncate text-xs font-semibold text-slate-800 hover:underline"
                  >
                    {describeAction(item.spec)}
                  </Link>
                  <span className="shrink-0 truncate text-micro text-slate-500">
                    {item.status?.sessionRef?.name || item.status?.userRef?.name}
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
  const current = RANGES.find((item) => item.value === range)!;
  const summary = useSignalSummary(current.seconds);
  const status = useRiskStatus();
  const users = useEntityRisks(
    RiskP.ListEntityRiskOptions.create({
      entityKind: RiskP.ListEntityRiskOptions_EntityKind.USER,
      minLevel: RiskP.Severity.HIGH,
      common: { itemsPerPage: 1 },
    }),
  );
  const detections = useRiskList<RiskP.Detection>("Detection");
  const cases = useRiskList<RiskP.Case>("Case");
  const actions = useRiskList<RiskP.Action>("Action");
  const config = useQuery({
    queryKey: ["risk", "clusterconfig"],
    queryFn: async () => getClientRisk().getClusterConfig({}),
  });

  const severityCount = (severity: RiskP.Severity) =>
    summary.data?.severities.find((item) => item.severity === severity)?.count ?? 0;
  const openCases = (cases.data ?? []).filter(
    (item) => item.status?.state !== RiskP.Case_Status_State.RESOLVED,
  );
  const pending = (actions.data ?? []).filter(
    (item) => item.status?.state === RiskP.Action_Status_State.PENDING_APPROVAL,
  );
  const restricting = (actions.data ?? []).filter(
    (item) => item.status?.state === RiskP.Action_Status_State.APPLIED,
  );
  const failing = (status.data?.detections ?? []).filter((item) => item.lastError);
  const brokenSources = (status.data?.sources ?? []).filter((item) => item.lastError);
  const spec = config.data?.response.spec;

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
              Detections read the access, authentication and audit logs and
              raise Signals. Signals raise the risk of Users and Sessions, open
              Cases and trigger Response Policies.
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
              to="/risk/detections/create"
              size="compact-sm"
              color="ink"
              leftSection={<Plus size={13} />}
            >
              New Detection
            </Button>
          </div>
        </div>
        <div className="flex flex-col gap-3 px-4 py-3 sm:px-5">
          <SegmentedControl
            className="w-fit"
            size="xs"
            aria-label="Time range"
            value={range}
            data={RANGES.map((item) => ({ value: item.value, label: item.label }))}
            onChange={setRange}
          />
          {detections.data && detections.data.length === 0 && (
            <OverviewNotice tone="info" icon={Radar} title="No Detection yet.">
              <Link to="/risk/templates" className="font-semibold underline-offset-2 hover:underline">
                Start from a built-in Detection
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
          {failing.length > 0 && (
            <OverviewNotice tone="danger" icon={AlertTriangle} title={`${failing.length} ${failing.length === 1 ? "Detection is" : "Detections are"} failing.`}>
              {failing.map((item) => item.detectionRef?.name).join(", ")}
            </OverviewNotice>
          )}
          {spec?.responses?.isDisabled && (
            <OverviewNotice tone="warning" icon={Workflow} title="Response Policies are turned off.">
              No Action is created until they are turned on again in the{" "}
              <Link to="/risk/clusterconfig" className="font-semibold underline-offset-2 hover:underline">
                ClusterConfig
              </Link>
              .
            </OverviewNotice>
          )}
          {config.data && !spec?.publication?.isEnabled && (
            <OverviewNotice tone="neutral" icon={Megaphone} title="The risk is not published to Policies.">
              Turn on the publication in the{" "}
              <Link to="/risk/clusterconfig" className="font-semibold underline-offset-2 hover:underline">
                ClusterConfig
              </Link>{" "}
              to deny or step up the access of risky Users in your Policies.
            </OverviewNotice>
          )}
        </div>
      </section>

      <MiniStatGrid>
        <MiniStat label="Signals" value={summary.data?.totalCount ?? 0} to="/risk/signals" icon={Siren} />
        <MiniStat
          label="High & critical"
          value={severityCount(RiskP.Severity.HIGH) + severityCount(RiskP.Severity.CRITICAL)}
          to="/risk/signals?severities[]=HIGH&severities[]=CRITICAL"
          icon={AlertTriangle}
          tone={severityCount(RiskP.Severity.CRITICAL) > 0 ? "critical" : "default"}
        />
        <MiniStat
          label="High-risk Users"
          value={users.data?.listResponseMeta?.totalCount ?? 0}
          to="/risk/entities?entityKind=USER&minLevel=HIGH"
          icon={UserRoundX}
          tone={(users.data?.listResponseMeta?.totalCount ?? 0) > 0 ? "critical" : "default"}
        />
        <MiniStat
          label="Open Cases"
          value={openCases.length}
          to="/risk/cases"
          icon={BriefcaseBusiness}
          tone={openCases.length > 0 ? "warning" : "default"}
        />
        <MiniStat
          label="To approve"
          value={pending.length}
          to="/risk/actions"
          icon={Hourglass}
          tone={pending.length > 0 ? "warning" : "default"}
        />
        <MiniStat label="Restrictions" value={restricting.length} to="/risk/actions" icon={ShieldBan} />
      </MiniStatGrid>

      <SignalsPanel seconds={current.seconds} rangeLabel={current.label} />
      <DecisionsPanel cases={openCases} actions={pending} />
      <SourcesPanel />
    </div>
  );
};

export default Overview;
