import { Timestamp } from "@/apis/google/protobuf/timestamp";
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
import RpcErrorView from "@/components/RpcError";
import { CountryFlag } from "@/components/SelectCountry/CountryFlag";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { getResourceRef, printServiceCriticality, printServiceMode } from "@/utils/pb";
import {
  AlertTriangle,
  Archive,
  ClipboardCheck,
  Clock3,
  Crosshair,
  EyeOff,
  FileSearch,
  Hand,
  History,
  MessageSquareText,
  RotateCcw,
  Siren,
  TrendingUp,
  User,
  Workflow,
} from "lucide-react";
import {
  Chip,
  Chips,
  DetectionState,
  EVENT_KIND_META,
  FIELD_META,
  FLAG_META,
  getHiddenMode,
  OUTCOME_META,
  refValue,
  RETIREMENT_META,
  RuleMode,
  ScoreBadge,
  SEVERITY_META,
  SeverityBadge,
  SKIP_REASON_META,
  SkipReason,
  VERDICT_META,
  withKind,
} from "../common";
import { MitreTechniques } from "../MitreTechniques";
import { useDetectionEvents, useEntityRisk } from "../queries";
import { DetectionActivity } from "./Activity";
import { describeEventLog, getEventLog } from "./eventLog";
import { getEventGroups, getMatchHours, getPeak } from "./matches";
import { MatchHours } from "./MatchHours";
import {
  describeResult,
  getScoreSteps,
  isConfirmed,
  isTriageOpen,
  raisesRisk,
} from "./result";
import {
  detectionEntityRef,
  detectionGroupRef,
  detectionRuleRef,
  detectionSessionRef,
  detectionTitle,
  detectionUserRef,
  FieldValue,
  stateMeta,
  triageMeta,
} from "./shared";

const EventsTable = (props: { item: RiskP.Detection; events: RiskP.Event[] }) => {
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
        {getEventGroups(props.item.status, props.events).map((group, groupIndex) => (
          <tbody key={groupIndex} className="divide-y divide-slate-100">
            {group.title && (
              <tr className="bg-slate-50/70">
                <th
                  scope="rowgroup"
                  colSpan={5}
                  className="px-3 py-1.5 text-left text-micro font-semibold text-slate-600"
                >
                  {group.title}
                </th>
              </tr>
            )}
            {group.events.map((event, index) => {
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
                        {event.kind === RiskP.Event_Kind.ACCESS && (
                          <span className="text-micro text-slate-500">
                            {printServiceCriticality(event.serviceCriticality)} criticality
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
                          <span className="text-micro text-slate-400">The log is not available</span>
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
        ))}
      </table>
    </div>
  );
};

const DetectionEvents = (props: { item: RiskP.Detection }) => {
  const query = useDetectionEvents(getResourceRef(props.item));
  if (query.isError) {
    return (
      <div className="m-4">
        <RpcErrorView error={query.error} />
      </div>
    );
  }
  if (!query.data) {
    return <div className="m-4 h-24 animate-pulse rounded-lg bg-slate-100" />;
  }
  return <EventsTable item={props.item} events={query.data.items} />;
};

const ResponsesTable = (props: { item: RiskP.Detection }) => {
  const responses = props.item.status?.responses ?? [];
  if (responses.length === 0) {
    return (
      <p className="m-4 rounded-lg border border-dashed border-slate-300 px-3 py-3 text-center text-xs text-slate-500">
        No Response Policy has responded to this Detection.
      </p>
    );
  }
  return (
    <div className="m-4 min-w-0 overflow-x-auto rounded-lg border border-slate-200 bg-white">
      <table className="w-full min-w-[640px] text-left text-xs">
        <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          <tr>
            <th className="px-3 py-2 font-semibold">Response Policy</th>
            <th className="px-3 py-2 font-semibold">Outcome</th>
            <th className="px-3 py-2 font-semibold">When</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {responses.map((response, index) => (
            <tr key={index} className="align-top">
              <td className="px-3 py-2">
                <RefLabel
                  itemRef={withKind(
                    response.responsePolicyRef,
                    "risk/v1",
                    "ResponsePolicy",
                  )}
                />
              </td>
              <td className="px-3 py-2">
                <Chips>
                  {!!response.skipReason && (
                    <Chip
                      tone={
                        response.skipReason === SkipReason.ALREADY_RESPONDED
                          ? "info"
                          : "warning"
                      }
                    >
                      Skipped: {SKIP_REASON_META[response.skipReason] ?? "Unknown"}
                    </Chip>
                  )}
                  {response.responseActionRefs.map((ref) => (
                    <span key={ref.name}>
                      {refValue(withKind(ref, "risk/v1", "ResponseAction"))}
                    </span>
                  ))}
                </Chips>
              </td>
              <td className="whitespace-nowrap px-3 py-2 text-slate-600">
                <TimeAgo rfc3339={response.createdAt} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
};

const getRiskText = (status?: RiskP.Detection_Status) => {
  switch (status?.state) {
    case DetectionState.RETRACTED:
      return "Retracted: it no longer raises any risk.";
    case DetectionState.RETIRED:
      return "Retired: it no longer raises any risk.";
    case DetectionState.CLOSED:
      return "Closed: it no longer raises any risk.";
    case DetectionState.EXPIRED:
      return "Expired: it no longer raises any risk.";
    case DetectionState.PARTIAL:
      return "Partial: some logs are missing, so it has no score until a complete match.";
    case DetectionState.ACTIVE:
      if (raisesRisk(status))
        return isConfirmed(status)
          ? "Confirmed: it raises the risk with its full score until it is closed."
          : "It raises the risk until it expires, unless it is closed.";
      if (status.mode === RuleMode.TEST)
        return "Its Detection Rule was in the test mode, so it raises no risk.";
      return status.mode === RuleMode.SIGNAL
        ? "Its Detection Rule raises no risk."
        : "Its Detection Rule raises no risk. It can still trigger the Response Policies.";
    default:
      return undefined;
  }
};

const ScoreSteps = (props: { status?: RiskP.Detection_Status }) => {
  const steps = getScoreSteps(props.status);
  if (steps.length === 0) return null;
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
      <ScoreBadge score={props.status?.score} />
      {steps.map((step, index) => (
        <span
          key={index}
          className="inline-flex items-center gap-1 text-xs text-slate-600"
        >
          <span aria-hidden="true" className="text-slate-400">
            →
          </span>
          {step.score ? (
            <Chip mono>{step.score}</Chip>
          ) : (
            <span className="font-semibold">Expires</span>
          )}
          <TimeAgo rfc3339={Timestamp.fromDate(step.at)} />
        </span>
      ))}
    </span>
  );
};

const DetectionHero = (props: { item: RiskP.Detection }) => {
  const { item } = props;
  const status = item.status;
  const triage = status?.triage;
  const triageInfo = triageMeta(item);
  const state = stateMeta(item);
  const verdict = VERDICT_META[triage?.verdict ?? 0];
  const severity = status?.severity ? SEVERITY_META[status.severity] : undefined;
  const userRef = detectionUserRef(item);
  const changedBy = withKind(triage?.userRef, "core/v1", "User");
  const manual =
    status?.type.oneofKind === "manual" ? status.type.manual : undefined;
  const mode = getHiddenMode(status?.mode);
  const isActive = status?.state === DetectionState.ACTIVE;
  const isReopened = !!status?.closedAt && isTriageOpen(status);

  return (
    <OverviewHero
      tone={
        isActive && isTriageOpen(status) && !mode
          ? (severity?.tone ?? "warning")
          : "neutral"
      }
      icon={manual ? <Hand size={18} /> : <Siren size={18} />}
      title={
        <span className="inline-flex flex-wrap items-center gap-x-1.5">
          {detectionTitle(item) || "Detection"}
          {hasRef(userRef) && (
            <span className="font-normal text-slate-500">for {userRef.name}</span>
          )}
        </span>
      }
      detail={describeResult(status)}
      meta={
        <>
          <SeverityBadge severity={status?.severity} />
          {mode && <TonePill tone={mode.tone}>{mode.label}</TonePill>}
          <TonePill tone={state.tone}>{state.label}</TonePill>
          <TonePill tone={triageInfo.tone}>{triageInfo.label}</TonePill>
          {verdict && <TonePill>{verdict.label}</TonePill>}
        </>
      }
      aside={
        <>
          {isActive ? (
            <HeroStat label="Score" value={<ScoreBadge score={status?.score} />} />
          ) : (
            <HeroStat
              label="Last match"
              value={<TimeAgo rfc3339={status?.lastMatchAt} />}
            />
          )}
          {raisesRisk(status) && (
            <span className="text-xs text-slate-500">
              Raises the risk until{" "}
              {status!.expiresAt ? (
                <TimeAgo rfc3339={status!.expiresAt} />
              ) : (
                "it is closed"
              )}
            </span>
          )}
        </>
      }
    >
      {mode && (
        <OverviewNotice tone={mode.tone} icon={EyeOff} title={`${mode.label}.`}>
          Its Detection Rule was in the {mode.label.toLowerCase()} mode, so it is
          not listed for triage by default, it is not notified and it triggers no
          Response Policy.
        </OverviewNotice>
      )}
      {manual && (
        <OverviewNotice tone="neutral" icon={Hand} title="Created manually.">
          {manual.reason || "No reason was given."}{" "}
          {manual.userRef?.name && (
            <span className="text-slate-500">{manual.userRef.name}</span>
          )}
        </OverviewNotice>
      )}
      {hasRef(changedBy) && (
        <OverviewNotice
          tone={triageInfo.tone}
          icon={ClipboardCheck}
          title={`${triageInfo.label}${verdict ? `: ${verdict.label.toLowerCase()}` : ""}.`}
        >
          {triage?.reason || "No reason was given."}{" "}
          <span className="text-slate-500">
            {changedBy.name}, <TimeAgo rfc3339={triage?.updatedAt} />
          </span>
        </OverviewNotice>
      )}
      {isReopened && (
        <OverviewNotice tone="neutral" icon={RotateCcw} title="Reopened.">
          It was closed before, so the Response Policies never respond to it
          and the next matches of its group raise another Detection.
        </OverviewNotice>
      )}
      {status?.state === DetectionState.RETRACTED && (
        <OverviewNotice tone="neutral" icon={History} title="Retracted.">
          Logs that arrived late show that its Detection Rule does not match
          anymore. It raises no risk and triggers no Response Policy.
        </OverviewNotice>
      )}
      {status?.state === DetectionState.RETIRED && (
        <OverviewNotice tone="neutral" icon={Archive} title="Retired.">
          {RETIREMENT_META[status.retirement?.reason ?? 0] ??
            "Its Detection Rule changed"}
          , so it no longer raises any risk.
        </OverviewNotice>
      )}
      {status?.isPartial && !isConfirmed(status) && (
        <OverviewNotice tone="warning" icon={AlertTriangle} title="Some logs are missing.">
          This Detection is less certain because some of the logs it depends on
          could not be read. It has no score and triggers no Response Policy
          until a complete match.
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
        {
          label: "Window started",
          group,
          value: type.threshold.windowStartAt ? <TimeAgo rfc3339={type.threshold.windowStartAt} /> : undefined,
        },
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
                  {value.seenAt && <TimeAgo rfc3339={value.seenAt} />}
                </Chip>
              ))}
            </Chips>
          ),
        },
      ];
    case "sequence":
      return [
        {
          label: "First Event",
          group,
          value: type.sequence.firstAt ? <TimeAgo rfc3339={type.sequence.firstAt} /> : undefined,
        },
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
          value: travel.speedKmh !== undefined ? `${travel.speedKmh.toLocaleString()} km/h` : "At the same time",
        },
      ];
    }
    case "manual":
      return [
        {
          label: "Reason",
          group,
          span: "full",
          value: type.manual.reason || undefined,
        },
      ];
    default:
      return [];
  }
};

export const MainInfo = (props: { item: RiskP.Detection }): ResourceMainInfo => {
  const { item } = props;
  const status = item.status;
  const triage = triageMeta(item);
  const userRef = detectionUserRef(item);
  const entityRef = detectionEntityRef(item);
  const riskOf = hasRef(entityRef) ? entityRef : userRef;
  const entityRisk = useEntityRisk(riskOf);
  const responses = status?.responses ?? [];
  const isActive = status?.state === DetectionState.ACTIVE;
  const matchHours = getMatchHours(status);

  return {
    header: <DetectionHero item={item} />,
    status: {
      label: `${stateMeta(item).label} · ${triage.label}`,
      tone: isActive && isTriageOpen(status) ? triage.tone : "neutral",
    },
    groupOrder: [
      { title: "What happened", icon: Crosshair },
      { title: "Who", icon: User },
      { title: "Risk", icon: TrendingUp },
      { title: "Triage", icon: ClipboardCheck },
      { title: "Timeline", icon: Clock3 },
    ],
    items: [
      {
        label: "Detection Rule",
        primary: true,
        value: refValue(detectionRuleRef(item)) ?? (
          <MutedValue>Created manually</MutedValue>
        ),
      },
      {
        label: "Score",
        primary: true,
        value: isActive ? (
          <ScoreBadge score={status?.score} />
        ) : (
          <MutedValue>{stateMeta(item).label}</MutedValue>
        ),
      },
      {
        label: "Confidence",
        primary: true,
        value: status?.confidence ? (
          `${status.confidence}`
        ) : (
          <MutedValue>Unknown</MutedValue>
        ),
      },
      ...resultItems(status),
      ...(status?.groupBy ?? []).map((value) => ({
        label: `Same ${FIELD_META[value.field]?.label ?? "value"}`,
        group: "What happened",
        value: <FieldValue item={value} />,
      })),
      {
        label: "Matches",
        group: "What happened",
        hint:
          matchHours.length > 1
            ? `At most ${getPeak(matchHours).toLocaleString()} in an hour`
            : undefined,
        value: status?.matchCount ? status.matchCount.toLocaleString() : undefined,
      },
      {
        label: "Matches per hour",
        group: "What happened",
        span: "full",
        value:
          matchHours.length > 1 ? <MatchHours hours={matchHours} /> : undefined,
      },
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
        value: refValue(detectionGroupRef(item, RiskP.Event_Field.DEVICE, "Device")),
      },
      {
        label: "Service",
        group: "Who",
        value: refValue(detectionGroupRef(item, RiskP.Event_Field.SERVICE, "Service")),
      },
      { label: "Effect", group: "Risk", span: "full", value: getRiskText(status) },
      {
        label: "Raises the risk of",
        group: "Risk",
        value: refValue(entityRef),
      },
      {
        label: "Base score",
        group: "Risk",
        value: status?.baseScore ? `${status.baseScore}` : undefined,
      },
      {
        label: "Score timeline",
        group: "Risk",
        span: "full",
        value:
          isActive && !isConfirmed(status) ? (
            <ScoreSteps status={status} />
          ) : undefined,
      },
      {
        label: "Current risk",
        group: "Risk",
        hint: riskOf?.name ? `Of ${riskOf.name}` : undefined,
        value: hasRef(riskOf) ? (
          entityRisk.data ? (
            entityRisk.data.score ? (
              <ScoreBadge score={entityRisk.data.score} />
            ) : (
              <MutedValue>No risk</MutedValue>
            )
          ) : (
            <MutedValue>{entityRisk.isLoading ? "Loading" : "Unknown"}</MutedValue>
          )
        ) : undefined,
      },
      {
        label: "Status",
        group: "Triage",
        value: <Chip tone={triage.tone}>{triage.label}</Chip>,
      },
      {
        label: "Verdict",
        group: "Triage",
        value: VERDICT_META[status?.triage?.verdict ?? 0]?.label ?? (
          <MutedValue>None</MutedValue>
        ),
      },
      {
        label: "Assignee",
        group: "Triage",
        value: refValue(withKind(status?.triage?.assigneeRef, "core/v1", "User")) ?? (
          <MutedValue>Nobody</MutedValue>
        ),
      },
      {
        label: "First match",
        group: "Timeline",
        value: status?.firstMatchAt ? <TimeAgo rfc3339={status.firstMatchAt} /> : undefined,
      },
      {
        label: "Last match",
        group: "Timeline",
        value: status?.lastMatchAt ? <TimeAgo rfc3339={status.lastMatchAt} /> : undefined,
      },
      {
        label: "Active since",
        group: "Timeline",
        value: status?.activeAt ? <TimeAgo rfc3339={status.activeAt} /> : undefined,
      },
      {
        label: "Expires",
        group: "Timeline",
        hint: isConfirmed(status) ? undefined : "Unless it is matched again",
        value: status?.expiresAt ? (
          <TimeAgo rfc3339={status.expiresAt} />
        ) : isConfirmed(status) ? (
          "When it is closed"
        ) : undefined,
      },
      {
        label: "Merges matches until",
        group: "Timeline",
        value: status?.mergeExpiresAt ? (
          <TimeAgo rfc3339={status.mergeExpiresAt} />
        ) : undefined,
      },
      {
        label: "Closed",
        group: "Timeline",
        value: status?.closedAt ? <TimeAgo rfc3339={status.closedAt} /> : undefined,
      },
      {
        label: "Retired",
        group: "Timeline",
        value: status?.retirement?.createdAt ? (
          <TimeAgo rfc3339={status.retirement.createdAt} />
        ) : undefined,
      },
    ],
    sections: [
      {
        value: "events",
        label: "Events",
        icon: FileSearch,
        content: <DetectionEvents item={item} />,
      },
      {
        value: "activity",
        label: "Activity",
        icon: MessageSquareText,
        content: <DetectionActivity item={item} />,
      },
      {
        value: "responses",
        label: responses.length ? `Responses (${responses.length})` : "Responses",
        icon: Workflow,
        content: <ResponsesTable item={item} />,
      },
    ],
  };
};
