import * as RiskP from "@/apis/riskv1/riskv1";
import { getCountryName } from "@/components/GeoMap/geo";
import { CountryFlag } from "@/components/SelectCountry/CountryFlag";
import { RefLabel, hasRef } from "@/components/ResourceLayout/overviewItems";
import { formatSeconds, toDate } from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { twMerge } from "@/lib/utils";
import React from "react";
import { Link } from "react-router";
import {
  Chip,
  Chips,
  CategoryLabel,
  SIGNAL_STATE_META,
  SeverityBadge,
  withKind,
} from "../common";

const MEASURE_LABELS: Record<string, string> = {
  count: "Events",
  first_step_count: "First-step Events",
  distance_km: "Distance",
  elapsed_seconds: "Time between",
  speed_kmh: "Speed",
};

const LABEL_NAMES: Record<string, string> = {
  user: "User",
  session: "Session",
  device: "Device",
  service: "Service",
  namespace: "Namespace",
  sourceIP: "Source IP",
  country: "Country",
  asn: "ASN",
  action: "Action",
  target: "Target",
  reason: "Reason",
  fromCountry: "From country",
  toCountry: "To country",
  fromSourceIP: "From IP",
  toSourceIP: "To IP",
};

export const measureLabel = (name: string) =>
  MEASURE_LABELS[name] ??
  (name.startsWith("distinct_")
    ? `Distinct ${LABEL_NAMES[name.slice(9)]?.toLowerCase() ?? name.slice(9)}`
    : name);

export const formatMeasure = (measure: RiskP.Signal_Spec_Measure) => {
  switch (measure.name) {
    case "distance_km":
      return `${Math.round(measure.value).toLocaleString()} km`;
    case "speed_kmh":
      return `${Math.round(measure.value).toLocaleString()} km/h`;
    case "elapsed_seconds":
      return measure.value > 0 ? formatSeconds(measure.value) : "Same time";
    default:
      return Number.isInteger(measure.value)
        ? measure.value.toLocaleString()
        : measure.value.toLocaleString(undefined, { maximumFractionDigits: 2 });
  }
};

export const labelName = (name: string) => LABEL_NAMES[name] ?? name;

export const isCountryLabel = (name: string) =>
  name === "country" || name === "fromCountry" || name === "toCountry";

export const LabelValue = (props: { label: RiskP.Signal_Spec_Label }) =>
  isCountryLabel(props.label.name) ? (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <CountryFlag code={props.label.value} />
      <span>{getCountryName(props.label.value)}</span>
      <span className="font-mono text-micro text-slate-500">{props.label.value}</span>
    </span>
  ) : (
    <span className="font-mono [overflow-wrap:anywhere]">{props.label.value}</span>
  );

export const MeasureChips = (props: { measures: RiskP.Signal_Spec_Measure[] }) =>
  props.measures.length > 0 ? (
    <Chips>
      {props.measures.map((measure) => (
        <Chip key={measure.name}>
          <span className="font-normal opacity-80">{measureLabel(measure.name)}</span>
          {formatMeasure(measure)}
        </Chip>
      ))}
    </Chips>
  ) : null;

export const signalUserRef = (signal: RiskP.Signal) =>
  withKind(signal.spec?.userRef, "core/v1", "User");

export const signalSessionRef = (signal: RiskP.Signal) =>
  withKind(signal.spec?.sessionRef, "core/v1", "Session");

export const signalServiceRef = (signal: RiskP.Signal) =>
  withKind(signal.spec?.serviceRef, "core/v1", "Service");

export const signalDetectionRef = (signal: RiskP.Signal) =>
  withKind(signal.spec?.detectionRef, "risk/v1", "Detection");

export const isSignalDismissed = (signal: RiskP.Signal) => !!signal.status?.dismissal;

export const isSignalExpired = (signal: RiskP.Signal, now = Date.now()) => {
  const expiresAt = toDate(signal.status?.expiresAt);
  return !!expiresAt && expiresAt.getTime() <= now;
};

export const signalStateMeta = (signal: RiskP.Signal, now = Date.now()) => {
  if (signal.status?.state === RiskP.Signal_Status_State.RETRACTED) {
    return SIGNAL_STATE_META[RiskP.Signal_Status_State.RETRACTED];
  }
  if (isSignalDismissed(signal)) return { label: "Dismissed", tone: "neutral" as const };
  if (isSignalExpired(signal, now)) return { label: "Expired", tone: "neutral" as const };
  return SIGNAL_STATE_META[RiskP.Signal_Status_State.ACTIVE];
};

export const SignalSubject = (props: { signal: RiskP.Signal }) => {
  const userRef = signalUserRef(props.signal);
  const sessionRef = signalSessionRef(props.signal);
  const sourceIP = props.signal.spec?.sourceIP;
  if (!hasRef(userRef) && !hasRef(sessionRef)) {
    return sourceIP ? (
      <span className="font-mono text-xs text-slate-700">{sourceIP}</span>
    ) : (
      <span className="text-xs text-slate-400">No subject</span>
    );
  }
  return (
    <span className="flex min-w-0 flex-col gap-0.5">
      <RefLabel itemRef={userRef ?? sessionRef} />
      {hasRef(userRef) && hasRef(sessionRef) && (
        <span className="truncate text-micro text-slate-500">
          Session {sessionRef.name}
        </span>
      )}
    </span>
  );
};

const useNow = (intervalMs = 30_000) => {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), intervalMs);
    return () => window.clearInterval(timer);
  }, [intervalMs]);
  return now;
};

export const SignalTable = (props: {
  signals: RiskP.Signal[];
  hideDetection?: boolean;
  isPreview?: boolean;
  emptyLabel: string;
}) => {
  const now = useNow();
  if (props.signals.length === 0) {
    return (
      <p className="rounded-lg border border-dashed border-slate-300 bg-slate-50/60 px-3 py-3 text-center text-xs text-slate-500">
        {props.emptyLabel}
      </p>
    );
  }
  return (
    <div className="min-w-0 overflow-x-auto rounded-lg border border-slate-200 bg-white">
      <table className="w-full min-w-[640px] text-left text-xs">
        <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          <tr>
            <th className="px-3 py-2 font-semibold">Severity</th>
            <th className="px-3 py-2 font-semibold">Subject</th>
            {!props.hideDetection && <th className="px-3 py-2 font-semibold">Detection</th>}
            <th className="px-3 py-2 font-semibold">Evidence</th>
            <th className="px-3 py-2 font-semibold">Last Event</th>
            {!props.isPreview && <th className="px-3 py-2 font-semibold">State</th>}
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {props.signals.map((signal, index) => {
            const state = signalStateMeta(signal, now);
            const name = signal.metadata?.name;
            return (
              <tr key={signal.metadata?.uid || name || index} className="align-top">
                <td className="px-3 py-2">
                  <span className="flex flex-col items-start gap-1">
                    <SeverityBadge severity={signal.spec?.severity} />
                    {name && !props.isPreview && (
                      <Link
                        to={`/risk/signals/${name}`}
                        className="max-w-40 truncate font-mono text-micro text-slate-500 underline-offset-2 hover:text-slate-900 hover:underline"
                      >
                        {name}
                      </Link>
                    )}
                  </span>
                </td>
                <td className="max-w-56 px-3 py-2">
                  <SignalSubject signal={signal} />
                </td>
                {!props.hideDetection && (
                  <td className="max-w-56 px-3 py-2">
                    <span className="flex flex-col gap-0.5">
                      <RefLabel itemRef={signalDetectionRef(signal)} />
                      <span className="text-micro text-slate-500">
                        <CategoryLabel category={signal.spec?.category} />
                      </span>
                    </span>
                  </td>
                )}
                <td className="px-3 py-2">
                  <span className="flex flex-col gap-1">
                    <MeasureChips measures={signal.spec?.measures ?? []} />
                    {(signal.spec?.matchCount ?? 0) > 1 && (
                      <span className="text-micro text-slate-500">
                        {signal.spec!.matchCount.toLocaleString()} merged matches
                      </span>
                    )}
                  </span>
                </td>
                <td className="whitespace-nowrap px-3 py-2 text-slate-600">
                  <TimeAgo rfc3339={signal.spec?.lastEventAt} />
                </td>
                {!props.isPreview && (
                  <td className="px-3 py-2">
                    <Chip tone={state.tone}>{state.label}</Chip>
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};

export const SeverityBar = (props: {
  counts: { severity: RiskP.Severity; count: number }[];
  className?: string;
}) => {
  const total = props.counts.reduce((sum, item) => sum + item.count, 0);
  const colors: Record<number, string> = {
    [RiskP.Severity.LOW]: "bg-blue-400",
    [RiskP.Severity.MEDIUM]: "bg-amber-400",
    [RiskP.Severity.HIGH]: "bg-red-400",
    [RiskP.Severity.CRITICAL]: "bg-red-700",
  };
  return (
    <span
      aria-hidden="true"
      className={twMerge("flex h-1.5 w-full overflow-hidden rounded-full bg-slate-100", props.className)}
    >
      {total > 0 &&
        [...props.counts]
          .sort((a, b) => b.severity - a.severity)
          .map((item) => (
            <span
              key={item.severity}
              className={colors[item.severity]}
              style={{ width: `${(item.count / total) * 100}%` }}
            />
          ))}
    </span>
  );
};
