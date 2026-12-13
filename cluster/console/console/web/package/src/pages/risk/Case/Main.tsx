import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as RiskP from "@/apis/riskv1/riskv1";
import {
  HeroStat,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  TonePill,
  toDate,
} from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { getClientRisk } from "@/utils/client";
import { useQuery } from "@tanstack/react-query";
import { BriefcaseBusiness, Clock3, MessageSquareText, Siren, User } from "lucide-react";
import {
  CASE_STATE_META,
  categoryLabel,
  DISPOSITION_META,
  refValue,
  SeverityBadge,
  withKind,
} from "../common";
import { SignalTable } from "../Signal/shared";

const MAX_CASE_PAGES = 5;

export const caseUserRef = (item: RiskP.Case) =>
  withKind(item.status?.userRef, "core/v1", "User");

export const caseSubject = (item: RiskP.Case) => {
  const userRef = caseUserRef(item);
  return hasRef(userRef) ? userRef.name || userRef.uid : item.status?.sourceIP || "unknown";
};

export const listCaseSignals = async (item: RiskP.Case, signal?: AbortSignal) => {
  const userRef = caseUserRef(item);
  const first = toDate(item.status?.firstEventAt);
  const last = toDate(item.status?.lastEventAt);
  const ret: RiskP.Signal[] = [];
  let truncated = false;
  for (let page = 0; page < MAX_CASE_PAGES; page++) {
    const { response } = await getClientRisk().listSignal(
      RiskP.ListSignalOptions.create({
        common: { page, itemsPerPage: 100 },
        userRef: hasRef(userRef) ? userRef : undefined,
        from: first ? Timestamp.fromDate(first) : undefined,
        to: last ? Timestamp.fromDate(new Date(last.getTime() + 1000)) : undefined,
        includeRetracted: true,
      }),
      { abort: signal },
    );
    ret.push(
      ...response.items.filter((signal) =>
        signal.status?.caseRef?.uid
          ? signal.status.caseRef.uid === item.metadata?.uid
          : signal.status?.caseRef?.name === item.metadata?.name,
      ),
    );
    if (!response.listResponseMeta?.hasMore) break;
    truncated = page === MAX_CASE_PAGES - 1;
  }
  return { items: ret, truncated };
};

const CaseSignals = (props: { item: RiskP.Case }) => {
  const query = useQuery({
    queryKey: ["risk", "caseSignals", props.item.metadata?.uid, props.item.metadata?.resourceVersion],
    staleTime: 10_000,
    refetchOnWindowFocus: false,
    queryFn: ({ signal }) => listCaseSignals(props.item, signal),
  });
  if (query.isLoading) {
    return <div className="m-4 h-24 animate-pulse rounded-lg bg-slate-100" />;
  }
  return (
    <div className="flex flex-col gap-2 p-4">
      <SignalTable
        signals={query.data?.items ?? []}
        emptyLabel="The Signals of this Case are no longer stored."
      />
      {query.data?.truncated && (
        <span className="text-micro text-slate-500">
          Only the newest Signals of this Case are shown.
        </span>
      )}
    </div>
  );
};

const useEntityRisk = (item: RiskP.Case) => {
  const userRef = caseUserRef(item);
  return useQuery({
    queryKey: ["risk", "entityRisk", userRef?.uid, userRef?.name],
    enabled: hasRef(userRef),
    staleTime: 15_000,
    refetchOnWindowFocus: false,
    retry: false,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().getEntityRisk(
          RiskP.GetEntityRiskRequest.create({ entityRef: userRef }),
          { abort: signal },
        )
      ).response,
  });
};

const CaseHero = (props: { item: RiskP.Case }) => {
  const { item } = props;
  const status = item.status;
  const state = CASE_STATE_META[status?.state ?? 0] ?? { label: "Unknown", tone: "neutral" as const };
  const disposition = status?.disposition ? DISPOSITION_META[status.disposition] : undefined;
  const risk = useEntityRisk(item);

  return (
    <OverviewHero
      tone={state.tone}
      icon={<BriefcaseBusiness size={18} />}
      title={
        <span>
          {state.label}{" "}
          <span className="font-normal text-slate-500">
            · {hasRef(caseUserRef(item)) ? "User" : "Source IP"} {caseSubject(item)}
          </span>
        </span>
      }
      detail={
        (status?.categories.length ?? 0) > 0
          ? `Signals about ${status!.categories.map((category) => categoryLabel(category).toLowerCase()).join(", ")}.`
          : undefined
      }
      meta={
        <>
          <SeverityBadge severity={status?.severity} />
          {disposition && <TonePill tone="neutral">{disposition.label}</TonePill>}
        </>
      }
      aside={
        <>
          <HeroStat label="Signals" value={(status?.signalCount ?? 0).toLocaleString()} />
          {risk.data && (
            <span className="flex items-center gap-1.5 text-xs text-slate-500">
              Current User risk <SeverityBadge severity={risk.data.level} />
            </span>
          )}
        </>
      }
    >
      {status?.reason && (
        <OverviewNotice tone="neutral" icon={MessageSquareText} title={`${state.label}:`}>
          {status.reason}
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

export const MainInfo = (props: { item: RiskP.Case }): ResourceMainInfo => {
  const { item } = props;
  const status = item.status;
  const state = CASE_STATE_META[status?.state ?? 0];

  return {
    header: <CaseHero item={item} />,
    status: state ? { label: state.label, tone: state.tone } : undefined,
    groupOrder: [
      { title: "Subject", icon: User },
      { title: "Timeline", icon: Clock3 },
    ],
    items: [
      { label: "User", group: "Subject", value: refValue(caseUserRef(item)) },
      {
        label: "Source IP",
        group: "Subject",
        value: status?.sourceIP ? <span className="font-mono">{status.sourceIP}</span> : undefined,
      },
      {
        label: "Disposition",
        group: "Subject",
        value: status?.disposition ? (
          <span className="flex flex-col">
            {DISPOSITION_META[status.disposition]?.label}
            <span className="text-micro text-slate-500">
              {DISPOSITION_META[status.disposition]?.description}
            </span>
          </span>
        ) : status?.state === RiskP.Case_Status_State.RESOLVED ? (
          <MutedValue>None</MutedValue>
        ) : undefined,
      },
      {
        label: "First Event",
        group: "Timeline",
        value: status?.firstEventAt ? <TimeAgo rfc3339={status.firstEventAt} /> : undefined,
      },
      {
        label: "Last Event",
        group: "Timeline",
        value: status?.lastEventAt ? <TimeAgo rfc3339={status.lastEventAt} /> : undefined,
      },
      {
        label: "Resolved",
        group: "Timeline",
        value: status?.resolvedAt ? <TimeAgo rfc3339={status.resolvedAt} /> : undefined,
      },
    ],
    sections: [
      {
        value: "signals",
        label: `Signals (${status?.signalCount ?? 0})`,
        icon: Siren,
        content: <CaseSignals item={item} />,
      },
    ],
  };
};
