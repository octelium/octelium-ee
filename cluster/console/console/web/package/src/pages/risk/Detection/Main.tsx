import * as RiskP from "@/apis/riskv1/riskv1";
import LogEditor from "@/components/AccessLogViewer/Editor";
import CopyText from "@/components/CopyText";
import { formatLatLng, hasCoordinates } from "@/components/GeoMap/geo";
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
  CheckCheck,
  Clock3,
  Crosshair,
  FileSearch,
  History,
  Siren,
  TrendingUp,
  User,
} from "lucide-react";
import {
  Chip,
  Chips,
  EVENT_KIND_META,
  FIELD_META,
  FLAG_META,
  OUTCOME_META,
  refValue,
  SEVERITY_META,
  SeverityBadge,
  withKind,
} from "../common";
import { MitreTechniques } from "../MitreTechniques";
import { useEntityRisk } from "../queries";
import { describeEventLog, getEventLog } from "./eventLog";
import { describeResult, isDismissed, isOpen, raisesRisk } from "./result";
import {
  detectionRuleRef,
  detectionServiceRef,
  detectionSessionRef,
  detectionUserRef,
  FieldValue,
  reviewMeta,
} from "./shared";

const EventsTable = (props: { events: RiskP.Event[] }) => {
  if (props.events.length === 0) {
    return (
      <p className="m-4 rounded-lg border border-dashed border-slate-300 px-3 py-3 text-center text-xs text-slate-500">
        No Event is stored for this Detection.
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
            <th className="px-3 py-2 font-semibold">What happened</th>
            <th className="px-3 py-2 font-semibold">Subject</th>
            <th className="px-3 py-2 font-semibold">Source</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {props.events.map((event, index) => {
            const known = !!event.createdAt;
            const outcome = OUTCOME_META[event.outcome];
            const log = getEventLog(event);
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
                      {event.code !== undefined && (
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
                      {log ? (
                        <span className="flex flex-col items-start gap-1">
                          <span className="font-mono text-slate-800 [overflow-wrap:anywhere]">
                            {describeEventLog(event) || "—"}
                          </span>
                          <LogEditor item={log} />
                        </span>
                      ) : (
                        <span className="text-micro text-slate-400">The log is no longer stored</span>
                      )}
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

const getRiskText = (status?: RiskP.Detection_Status) => {
  if (status?.isRetracted) return "Retracted: it no longer raises any risk.";
  if (status?.isPartial) return "Reported only: some logs are missing, so it raises no risk.";
  if (!status?.risk) return "Reported only: its Detection Rule raises no risk.";
  if (isDismissed(status.review?.state)) return "Dismissed: it no longer raises any risk.";
  return raisesRisk(status)
    ? "It raises the risk until it expires, unless it is dismissed."
    : "Its risk has expired.";
};

const DetectionHero = (props: { item: RiskP.Detection }) => {
  const { item } = props;
  const status = item.status;
  const review = reviewMeta(item);
  const severity = status?.severity ? SEVERITY_META[status.severity] : undefined;
  const userRef = detectionUserRef(item);
  const reviewerRef = withKind(status?.review?.userRef, "core/v1", "User");

  return (
    <OverviewHero
      tone={
        isOpen(status?.review?.state) && !status?.isRetracted
          ? (severity?.tone ?? "warning")
          : "neutral"
      }
      icon={<Siren size={18} />}
      title={
        <span className="inline-flex flex-wrap items-center gap-x-1.5">
          {detectionRuleRef(item)?.name ?? "Detection"}
          {hasRef(userRef) && (
            <span className="font-normal text-slate-500">for {userRef.name}</span>
          )}
        </span>
      }
      detail={describeResult(status)}
      meta={
        <>
          <SeverityBadge severity={status?.severity} />
          <TonePill tone={review.tone}>{review.label}</TonePill>
        </>
      }
      aside={
        <>
          <HeroStat label="Last Event" value={<TimeAgo rfc3339={status?.lastEventAt} />} />
          {raisesRisk(status) && (
            <span className="text-xs text-slate-500">
              Raises the risk until <TimeAgo rfc3339={status!.risk!.expiresAt} />
            </span>
          )}
        </>
      }
    >
      {hasRef(reviewerRef) && (
        <OverviewNotice tone={review.tone} icon={CheckCheck} title={`${review.label}.`}>
          {status?.review?.reason || "No reason was given."}{" "}
          <span className="text-slate-500">
            {reviewerRef.name}, <TimeAgo rfc3339={status?.review?.updatedAt} />
          </span>
        </OverviewNotice>
      )}
      {status?.isRetracted && (
        <OverviewNotice tone="neutral" icon={History} title="Retracted.">
          Logs that arrived late show that its Detection Rule does not match
          anymore. It raises no risk and triggers no Response Policy.
        </OverviewNotice>
      )}
      {status?.isPartial && (
        <OverviewNotice tone="warning" icon={AlertTriangle} title="Some logs are missing.">
          This Detection is less certain because some of the logs it depends on
          could not be read. It raises no risk and triggers no Response Policy.
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

const LocationValue = (props: {
  location?: RiskP.Detection_Status_ImpossibleTravel_Location;
}) => {
  const { location } = props;
  if (!location) return <MutedValue>Unknown</MutedValue>;
  return (
    <span className="flex flex-col gap-0.5">
      {location.country ? (
        <FieldValue item={{ field: RiskP.Event_Field.COUNTRY, value: location.country }} />
      ) : (
        "Unknown country"
      )}
      <span className="text-micro text-slate-500">
        <span className="font-mono">{location.sourceIP}</span>
        {hasCoordinates(location.coordinates) &&
          ` · ${formatLatLng({
            lat: location.coordinates!.latitude,
            lng: location.coordinates!.longitude,
          })}`}
        {" · "}
        <TimeAgo rfc3339={location.createdAt} />
      </span>
    </span>
  );
};

const resultItems = (status?: RiskP.Detection_Status): NonNullable<ResourceMainInfo["items"]> => {
  const type = status?.type;
  const group = "What happened";
  switch (type?.oneofKind) {
    case "threshold":
      return [
        ...(type.threshold.count > 0
          ? [{ label: "Events", group, value: type.threshold.count.toLocaleString() }]
          : []),
        ...type.threshold.distinctCounts.map((item) => ({
          label: `Distinct ${FIELD_META[item.field]?.plural ?? "values"}`,
          group,
          value: item.count.toLocaleString(),
        })),
      ];
    case "newValue":
      return [
        {
          label: "First seen",
          group,
          span: "full",
          value: (
            <Chips>
              {type.newValue.values.map((value, index) => (
                <Chip key={index}>
                  {value.fields.map((item) => (
                    <span key={item.field} className="inline-flex items-center gap-1">
                      <span className="font-normal opacity-80">
                        {FIELD_META[item.field]?.label ?? "Value"}
                      </span>
                      <FieldValue item={item} />
                    </span>
                  ))}
                </Chip>
              ))}
            </Chips>
          ),
        },
      ];
    case "sequence":
      return [
        {
          label: "Events of the first step",
          group,
          value: type.sequence.firstCount.toLocaleString(),
        },
      ];
    case "impossibleTravel": {
      const travel = type.impossibleTravel;
      return [
        { label: "From", group, value: <LocationValue location={travel.from} /> },
        { label: "To", group, value: <LocationValue location={travel.to} /> },
        { label: "Distance", group, value: `${travel.distanceKm.toLocaleString()} km` },
        {
          label: "Speed",
          group,
          value: travel.speedKmh ? `${travel.speedKmh.toLocaleString()} km/h` : "At the same time",
        },
      ];
    }
    default:
      return [];
  }
};

export const MainInfo = (props: { item: RiskP.Detection }): ResourceMainInfo => {
  const { item } = props;
  const status = item.status;
  const review = reviewMeta(item);
  const userRef = detectionUserRef(item);
  const entityRef = withKind(status?.risk?.entityRef, "core/v1", "User") ?? userRef;
  const entityRisk = useEntityRisk(entityRef);
  const events = status?.events ?? [];

  return {
    header: <DetectionHero item={item} />,
    status: { label: review.label, tone: review.tone },
    groupOrder: [
      { title: "What happened", icon: Crosshair },
      { title: "Who", icon: User },
      { title: "Risk", icon: TrendingUp },
      { title: "Timeline", icon: Clock3 },
    ],
    items: [
      {
        label: "Detection Rule",
        primary: true,
        value: refValue(detectionRuleRef(item)),
      },
      ...resultItems(status),
      ...(status?.groupBy ?? []).map((value) => ({
        label: `Same ${FIELD_META[value.field]?.label ?? "value"}`,
        group: "What happened",
        value: <FieldValue item={value} />,
      })),
      {
        label: "MITRE ATT&CK",
        group: "What happened",
        value: status?.mitreTechniqueIDs.length ? (
          <MitreTechniques ids={status.mitreTechniqueIDs} />
        ) : undefined,
      },
      { label: "User", group: "Who", value: refValue(userRef) },
      { label: "Session", group: "Who", value: refValue(detectionSessionRef(item)) },
      {
        label: "Device",
        group: "Who",
        value: refValue(withKind(status?.deviceRef, "core/v1", "Device")),
      },
      { label: "Service", group: "Who", value: refValue(detectionServiceRef(item)) },
      {
        label: "Source IP",
        group: "Who",
        value: status?.sourceIP ? <span className="font-mono">{status.sourceIP}</span> : undefined,
      },
      { label: "Effect", group: "Risk", span: "full", value: getRiskText(status) },
      {
        label: "Raises the risk of",
        group: "Risk",
        value: refValue(withKind(status?.risk?.entityRef, "core/v1", "User")),
      },
      {
        label: "Current risk",
        group: "Risk",
        hint: entityRef?.name ? `Of ${entityRef.name}` : undefined,
        value: hasRef(entityRef) ? (
          entityRisk.data ? (
            <SeverityBadge severity={entityRisk.data.level} emptyLabel="No risk" />
          ) : (
            <MutedValue>{entityRisk.isLoading ? "Loading" : "Unknown"}</MutedValue>
          )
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
    ],
    sections: [
      {
        value: "events",
        label: `Events (${events.length}${events.length >= 20 ? "+" : ""})`,
        icon: FileSearch,
        content: <EventsTable events={events} />,
      },
    ],
  };
};
