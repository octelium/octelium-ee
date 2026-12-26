import * as RiskP from "@/apis/riskv1/riskv1";
import { EmptyHint, Panel } from "@/components/Dashboard/components";
import { compact } from "@/components/Dashboard/utils";
import { CompositionBar } from "@/components/ResourceInventory/InventoryTable";
import { formatSeconds, toDate } from "@/components/ResourceLayout/overview";
import { twMerge } from "@/lib/utils";
import { n } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import {
  ChevronRight,
  Hourglass,
  LucideIcon,
  ShieldBan,
  Siren,
  Terminal,
  UserRound,
  UserRoundX,
} from "lucide-react";
import * as React from "react";
import { Link, useLocation } from "react-router";
import {
  EFFECT_META,
  plural,
  riskLevelSegments,
  ScoreBadge,
  SeverityBadge,
} from "../common";
import { describeResult } from "../Detection/result";
import { detectionTitle, detectionUserRef } from "../Detection/shared";
import { actionUserRef } from "../ResponseAction/Main";
import { describeAction } from "../ResponsePolicy/rules";
import {
  useOpenDetections,
  usePendingActions,
  useRiskEntities,
  useRiskTotals,
  useTopEntities,
} from "./queries";
import { waitedFor } from "./shared";

const useNow = () => {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);
  return now;
};

const RowLink = (props: { to: string; children: React.ReactNode }) => {
  const location = useLocation();
  return (
    <Link
      to={props.to}
      state={{ returnTo: `${location.pathname}${location.search}` }}
      preventScrollReset
      className="group flex min-w-0 items-center gap-3 rounded-lg border border-slate-200 bg-white px-3 py-2.5 outline-none transition-[border-color,box-shadow] duration-150 hover:border-slate-300 hover:shadow-raised focus-visible:ring-2 focus-visible:ring-slate-400"
    >
      {props.children}
      <ChevronRight
        size={13}
        strokeWidth={2.4}
        aria-hidden="true"
        className="shrink-0 text-slate-400 transition-colors duration-150 group-hover:text-slate-800"
      />
    </Link>
  );
};

const RowText = (props: { title: React.ReactNode; detail: React.ReactNode }) => (
  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
    <span className="truncate text-body font-semibold text-slate-800">
      {props.title}
    </span>
    <span className="truncate text-micro font-normal text-slate-500">
      {props.detail}
    </span>
  </span>
);

const DetectionRow = (props: { item: RiskP.Detection }) => {
  const { item } = props;
  const user = detectionUserRef(item)?.name;
  return (
    <RowLink to={`/risk/detections/${item.metadata?.name}`}>
      <SeverityBadge severity={item.status?.severity} className="shrink-0" />
      <RowText
        title={detectionTitle(item) || item.metadata?.name}
        detail={[user, describeResult(item.status)].filter(Boolean).join(" · ")}
      />
      <span
        className="shrink-0 text-micro font-semibold tabular-nums text-slate-500"
        title="Open for"
      >
        {waitedFor(item.metadata?.createdAt)}
      </span>
    </RowLink>
  );
};

const ActionRow = (props: { item: RiskP.ResponseAction; now: number }) => {
  const { item, now } = props;
  const kind = item.spec?.effect?.type.oneofKind;
  const Icon = kind ? EFFECT_META[kind].icon : ShieldBan;
  const end = toDate(item.status?.approvalExpiresAt)?.getTime();
  const remaining = end === undefined ? undefined : (end - now) / 1000;
  const user = actionUserRef(item)?.name ?? item.spec?.entityRef?.name;
  const origin = item.status?.responsePolicyRef?.name;
  return (
    <RowLink to={`/risk/responses/${item.metadata?.name}`}>
      <Icon size={14} strokeWidth={2.3} className="shrink-0 text-slate-500" />
      <RowText
        title={describeAction(item.spec)}
        detail={[user, origin].filter(Boolean).join(" · ")}
      />
      {remaining !== undefined && (
        <span
          className={twMerge(
            "shrink-0 text-micro font-semibold tabular-nums",
            remaining < 3600 ? "text-amber-700" : "text-slate-500",
          )}
          title="Time left to approve"
        >
          {remaining <= 0 ? "ending" : `${formatSeconds(remaining)} left`}
        </span>
      )}
    </RowLink>
  );
};

const EntityRow = (props: { item: RiskP.EntityRisk; now: number }) => {
  const { item, now } = props;
  const isSession = item.entityRef?.kind === "Session";
  const name = item.entityRef?.name || item.entityRef?.uid || "Unknown";
  const Icon = isSession ? Terminal : UserRound;
  const end = toDate(item.scoreExpiresAt)?.getTime();
  return (
    <RowLink
      to={`/risk/entities?kind=${isSession ? "SESSION" : "USER"}&query=${encodeURIComponent(name)}`}
    >
      <Icon size={14} strokeWidth={2.3} className="shrink-0 text-slate-500" />
      <RowText
        title={name}
        detail={[
          isSession ? item.userRef?.name : undefined,
          plural(item.contributionCount, "active Detection"),
          end === undefined
            ? "until closed"
            : end > now
              ? `ends in ${formatSeconds((end - now) / 1000)}`
              : undefined,
        ]
          .filter(Boolean)
          .join(" · ")}
      />
      <ScoreBadge score={item.score} />
    </RowLink>
  );
};

const Skeleton = () => (
  <div className="flex flex-col gap-1.5">
    {[0, 1, 2, 3].map((index) => (
      <div
        key={index}
        className="h-[56px] motion-safe:animate-pulse rounded-lg border border-slate-200 bg-slate-50"
      />
    ))}
  </div>
);

const Queue = (props: {
  icon: LucideIcon;
  title: string;
  description: string;
  to: string;
  toLabel: string;
  query: { isLoading: boolean; isError: boolean };
  rows: React.ReactNode[];
  total: number;
  errorLabel: string;
  emptyLabel: string;
  header?: React.ReactNode;
}) => (
  <Panel
    icon={props.icon}
    title={props.title}
    description={props.description}
    to={props.to}
    toLabel={props.toLabel}
  >
    {props.query.isLoading ? (
      <Skeleton />
    ) : props.rows.length === 0 ? (
      <EmptyHint>
        {props.query.isError ? props.errorLabel : props.emptyLabel}
      </EmptyHint>
    ) : (
      <div className="flex flex-col gap-1.5">
        {props.header}
        {props.rows}
        {props.total > props.rows.length && (
          <span className="px-1 text-micro font-normal text-slate-500">
            {compact(props.total - props.rows.length)} more
          </span>
        )}
      </div>
    )}
  </Panel>
);

export const ToTriage = (props: { periodMinutes: number }) => {
  const totals = useRiskTotals(props.periodMinutes, QUERY_PRIORITY.critical);
  const query = useOpenDetections();
  const detection = totals.data?.risk?.detection;
  const total = n(detection?.totalTriageOpen) + n(detection?.totalTriageInvestigating);
  return (
    <Queue
      icon={Siren}
      title="Detections to triage"
      description="The most severe first"
      to="/risk/detections"
      toLabel="View all"
      query={query}
      rows={(query.data?.items ?? []).map((item) => (
        <DetectionRow key={item.metadata?.uid} item={item} />
      ))}
      total={total}
      errorLabel="The Detections could not be loaded."
      emptyLabel="Nothing to triage."
    />
  );
};

export const ToApprove = (props: { periodMinutes: number }) => {
  const now = useNow();
  const totals = useRiskTotals(props.periodMinutes, QUERY_PRIORITY.critical);
  const query = usePendingActions();
  return (
    <Queue
      icon={Hourglass}
      title="Responses to approve"
      description="The approvals ending first"
      to="/risk/responses?state=PENDING_APPROVAL"
      toLabel="View all"
      query={query}
      rows={(query.data?.items ?? []).map((item) => (
        <ActionRow key={item.metadata?.uid} item={item} now={now} />
      ))}
      total={n(totals.data?.risk?.responseAction?.totalPendingApproval)}
      errorLabel="The Response Actions could not be loaded."
      emptyLabel="Nothing to approve."
    />
  );
};

export const TopEntities = () => {
  const now = useNow();
  const summary = useRiskEntities();
  const query = useTopEntities();
  const total = n(summary.data?.totalNumber);
  return (
    <Queue
      icon={UserRoundX}
      title="Entities at risk"
      description="The highest score first"
      to="/risk/entities"
      toLabel="View all"
      query={query}
      rows={(query.data?.items ?? []).map((item) => (
        <EntityRow
          key={item.entityRef?.uid || item.entityRef?.name}
          item={item}
          now={now}
        />
      ))}
      header={
        total > 0 && (
          <div className="px-1 pb-1.5">
            <CompositionBar
              segments={riskLevelSegments(summary.data)}
              total={total}
            />
          </div>
        )
      }
      total={total}
      errorLabel="The entities could not be loaded."
      emptyLabel="No User or Session is at risk."
    />
  );
};
