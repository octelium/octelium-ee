import * as RiskP from "@/apis/riskv1/riskv1";
import CopyText from "@/components/CopyText";
import { RefLabel, hasRef } from "@/components/ResourceLayout/overviewItems";
import {
  HeroStat,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  TonePill,
} from "@/components/ResourceLayout/overview";
import { CountryFlag } from "@/components/SelectCountry/CountryFlag";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { printServiceMode } from "@/utils/pb";
import {
  AlertTriangle,
  BriefcaseBusiness,
  Clock3,
  EyeOff,
  FileSearch,
  Ruler,
  Siren,
  Undo2,
  User,
} from "lucide-react";
import {
  CategoryLabel,
  Chip,
  Chips,
  EVENT_KIND_META,
  FLAG_META,
  OUTCOME_META,
  refValue,
  SEVERITY_META,
  SeverityBadge,
  withKind,
} from "../common";
import {
  LabelValue,
  formatMeasure,
  labelName,
  measureLabel,
  signalDetectionRef,
  signalServiceRef,
  signalSessionRef,
  signalStateMeta,
  signalUserRef,
} from "./shared";

const EvidenceTable = (props: { events: RiskP.Event[] }) => {
  if (props.events.length === 0) {
    return (
      <p className="m-4 rounded-lg border border-dashed border-slate-300 px-3 py-3 text-center text-xs text-slate-500">
        No evidence is stored for this Signal.
      </p>
    );
  }
  return (
    <div className="m-4 min-w-0 overflow-x-auto rounded-lg border border-slate-200 bg-white">
      <table className="w-full min-w-[720px] text-left text-xs">
        <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          <tr>
            <th className="px-3 py-2 font-semibold">Event</th>
            <th className="px-3 py-2 font-semibold">Outcome</th>
            <th className="px-3 py-2 font-semibold">Action and target</th>
            <th className="px-3 py-2 font-semibold">Subject</th>
            <th className="px-3 py-2 font-semibold">Source</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {props.events.map((event, index) => {
            const known = !!event.createdAt;
            const outcome = OUTCOME_META[event.outcome];
            return (
              <tr key={`${event.id}-${index}`} className="align-top">
                <td className="px-3 py-2">
                  <span className="flex flex-col gap-0.5">
                    <span className="font-semibold text-slate-800">
                      {EVENT_KIND_META[event.kind]?.label ?? "Event"}
                    </span>
                    {known ? (
                      <span className="text-slate-500">
                        <TimeAgo rfc3339={event.createdAt} />
                      </span>
                    ) : (
                      <span className="text-micro text-slate-400">No longer stored</span>
                    )}
                    <span className="flex items-center gap-1 font-mono text-micro text-slate-400">
                      <span className="max-w-32 truncate">{event.id}</span>
                      <CopyText value={event.id} hide />
                    </span>
                  </span>
                </td>
                <td className="px-3 py-2">
                  {known && (
                    <span className="flex flex-col items-start gap-1">
                      {outcome && <Chip tone={outcome.tone}>{outcome.label}</Chip>}
                      {event.reason && (
                        <span className="font-mono text-micro text-slate-500">{event.reason}</span>
                      )}
                      {event.code !== 0 && (
                        <span className="text-micro text-slate-500">Code {event.code}</span>
                      )}
                    </span>
                  )}
                </td>
                <td className="max-w-72 px-3 py-2">
                  {known && (
                    <span className="flex flex-col gap-0.5">
                      {event.mode !== 0 && (
                        <span className="text-micro font-semibold text-slate-500">
                          {printServiceMode(event.mode)}
                        </span>
                      )}
                      <span className="font-mono text-slate-800 [overflow-wrap:anywhere]">
                        {[event.action, event.target].filter(Boolean).join(" ") || "—"}
                      </span>
                      {event.flags.length > 0 && (
                        <Chips>
                          {event.flags.map((flag) => (
                            <Chip key={flag} tone="warning">
                              {FLAG_META[flag] ?? flag}
                            </Chip>
                          ))}
                        </Chips>
                      )}
                    </span>
                  )}
                </td>
                <td className="max-w-56 px-3 py-2">
                  {known && (
                    <span className="flex flex-col gap-0.5">
                      <RefLabel itemRef={withKind(event.userRef, "core/v1", "User")} />
                      <RefLabel itemRef={withKind(event.serviceRef, "core/v1", "Service")} />
                    </span>
                  )}
                </td>
                <td className="px-3 py-2">
                  {known && (
                    <span className="flex flex-col gap-0.5">
                      <span className="font-mono text-slate-700">{event.sourceIP || "—"}</span>
                      {event.country && (
                        <span className="inline-flex items-center gap-1 text-slate-500">
                          <CountryFlag code={event.country} />
                          {event.country}
                          {Number(event.asn) > 0 && ` · AS${event.asn}`}
                        </span>
                      )}
                    </span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};

const SignalHero = (props: { item: RiskP.Signal }) => {
  const { item } = props;
  const spec = item.spec;
  const status = item.status;
  const state = signalStateMeta(item);
  const severity = spec?.severity ? SEVERITY_META[spec.severity] : undefined;
  const active = state.label === "Active";
  const detectionRef = signalDetectionRef(item);
  const userRef = signalUserRef(item);

  return (
    <OverviewHero
      tone={active ? (severity?.tone ?? "warning") : "neutral"}
      icon={<Siren size={18} />}
      title={
        <span className="inline-flex flex-wrap items-center gap-x-1.5">
          {detectionRef?.name ?? "Signal"}
          {hasRef(userRef) && (
            <span className="font-normal text-slate-500">for {userRef.name}</span>
          )}
        </span>
      }
      detail={
        active && status?.coverage === RiskP.Signal_Status_Coverage.PARTIAL
          ? "This Signal is reported, but it does not contribute to any risk."
          : active
          ? "This Signal contributes to the risk until it expires, unless it is dismissed."
          : state.label === "Dismissed"
            ? "Dismissed: it no longer contributes to any risk."
            : state.label === "Retracted"
              ? "Retracted: its matches disappeared after late logs were read."
              : "Expired: it no longer contributes to any risk."
      }
      meta={
        <>
          <SeverityBadge severity={spec?.severity} />
          <TonePill tone={state.tone}>{state.label}</TonePill>
          <TonePill>
            <CategoryLabel category={spec?.category} />
          </TonePill>
          {status?.coverage === RiskP.Signal_Status_Coverage.PARTIAL && (
            <TonePill tone="warning" icon={AlertTriangle}>
              Partial logs
            </TonePill>
          )}
        </>
      }
      aside={
        <>
          <HeroStat label="Matches" value={(spec?.matchCount ?? 0).toLocaleString()} />
          {status?.expiresAt && (
            <span className="text-xs text-slate-500">
              {active ? "Expires " : "Expired "}
              <TimeAgo rfc3339={status.expiresAt} />
            </span>
          )}
        </>
      }
    >
      {status?.dismissal && (
        <OverviewNotice tone="neutral" icon={EyeOff} title="Dismissed.">
          {status.dismissal.reason || "No reason was given."}
        </OverviewNotice>
      )}
      {status?.state === RiskP.Signal_Status_State.RETRACTED && (
        <OverviewNotice tone="info" icon={Undo2} title="Retracted.">
          A re-evaluation that included late logs no longer matches. The
          details below are the ones it had before.
        </OverviewNotice>
      )}
      {status?.coverage === RiskP.Signal_Status_Coverage.PARTIAL && (
        <OverviewNotice tone="warning" icon={AlertTriangle} title="Some logs are missing.">
          This Signal never contributes to any risk because some of the logs
          it depends on could not be read.
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

export const MainInfo = (props: { item: RiskP.Signal }): ResourceMainInfo => {
  const { item } = props;
  const spec = item.spec;
  const state = signalStateMeta(item);
  const caseRef = withKind(item.status?.caseRef, "risk/v1", "Case");

  return {
    header: <SignalHero item={item} />,
    status: { label: state.label, tone: state.tone },
    groupOrder: [
      { title: "Subject", icon: User },
      { title: "Measures", icon: Ruler },
      { title: "Timeline", icon: Clock3 },
    ],
    items: [
      {
        label: "Detection",
        primary: true,
        value: refValue(signalDetectionRef(item)),
      },
      {
        label: "Case",
        primary: true,
        icon: BriefcaseBusiness,
        value: refValue(caseRef) ?? <MutedValue>No Case</MutedValue>,
      },
      {
        label: "User",
        group: "Subject",
        value: refValue(signalUserRef(item)),
      },
      {
        label: "Session",
        group: "Subject",
        value: refValue(signalSessionRef(item)),
      },
      {
        label: "Device",
        group: "Subject",
        value: refValue(withKind(spec?.deviceRef, "core/v1", "Device")),
      },
      {
        label: "Service",
        group: "Subject",
        value: refValue(signalServiceRef(item)),
      },
      {
        label: "Source IP",
        group: "Subject",
        value: spec?.sourceIP ? <span className="font-mono">{spec.sourceIP}</span> : undefined,
      },
      ...(spec?.measures ?? []).map((measure) => ({
        label: measureLabel(measure.name),
        group: "Measures",
        value: formatMeasure(measure),
      })),
      ...(spec?.labels ?? []).map((label) => ({
        label: labelName(label.name),
        group: "Measures",
        value: <LabelValue label={label} />,
      })),
      {
        label: "First Event",
        group: "Timeline",
        value: spec?.firstEventAt ? <TimeAgo rfc3339={spec.firstEventAt} /> : undefined,
      },
      {
        label: "Last Event",
        group: "Timeline",
        value: spec?.lastEventAt ? <TimeAgo rfc3339={spec.lastEventAt} /> : undefined,
      },
      {
        label: "Merged matches",
        group: "Timeline",
        value: (spec?.matchCount ?? 0).toLocaleString(),
      },
      {
        label: "Dismissed",
        group: "Timeline",
        value: item.status?.dismissal?.createdAt ? (
          <TimeAgo rfc3339={item.status.dismissal.createdAt} />
        ) : undefined,
      },
    ],
    sections: [
      {
        value: "evidence",
        label: `Evidence (${spec?.evidence.length ?? 0})`,
        icon: FileSearch,
        content: <EvidenceTable events={spec?.evidence ?? []} />,
      },
    ],
  };
};
