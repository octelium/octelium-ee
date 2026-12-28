import * as CoreP from "@/apis/corev1/corev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { ObjectReference } from "@/apis/metav1/metav1";
import type { GetEntityRiskSummaryResponse } from "@/apis/visibilityv1/risk/vriskv1";
import {
  TONE_DOT,
  TONE_SOFT,
  toDate,
} from "@/components/ResourceLayout/overview";
import { hasRef, RefLabel } from "@/components/ResourceLayout/overviewItems";
import { twMerge } from "@/lib/utils";
import TimeAgo from "@/components/TimeAgo";
import type {
  ResourceInfoMainItem,
  ResourceStatusTone,
} from "@/pages/utils/types";
import { formatBytes } from "@/utils";
import { seriesColor, STATUS_COLORS } from "@/utils/charts/palette";
import {
  Ban,
  GitCompareArrows,
  Fingerprint,
  LogOut,
  LucideIcon,
  Plane,
  Sparkle,
  TrendingUp,
} from "lucide-react";
import * as React from "react";

export type Tone = ResourceStatusTone;

export const SEVERITIES = [
  RiskP.Severity.LOW,
  RiskP.Severity.MEDIUM,
  RiskP.Severity.HIGH,
  RiskP.Severity.CRITICAL,
];

export const RiskLevel = CoreP.RiskState_Level;

export const RISK_LEVELS = [
  RiskLevel.LOW,
  RiskLevel.MEDIUM,
  RiskLevel.HIGH,
  RiskLevel.CRITICAL,
];

export const SEVERITY_META: Record<
  number,
  { label: string; tone: Tone; description: string }
> = {
  [RiskP.Severity.LOW]: {
    label: "Low",
    tone: "info",
    description: "Worth knowing. Scores 1 to 25, for 4 hours by default.",
  },
  [RiskP.Severity.MEDIUM]: {
    label: "Medium",
    tone: "warning",
    description: "Needs a look. Scores 26 to 50, for 24 hours by default.",
  },
  [RiskP.Severity.HIGH]: {
    label: "High",
    tone: "danger",
    description: "Likely an attack. Scores 51 to 75, for 24 hours by default.",
  },
  [RiskP.Severity.CRITICAL]: {
    label: "Critical",
    tone: "danger",
    description: "Act now. Scores 76 to 100, for 72 hours by default.",
  },
};

export const SCORE_STEP = 25;

export const getScoreBand = (severity?: number): [number, number] =>
  severity && severity >= RiskP.Severity.LOW && severity <= RiskP.Severity.CRITICAL
    ? [(severity - 1) * SCORE_STEP + 1, severity * SCORE_STEP]
    : [0, 0];

export const getDefaultBaseScore = (severity?: number) => {
  const [low] = getScoreBand(severity);
  return low ? low + 14 : 0;
};

export const getScoreLevel = (score?: number) =>
  score ? Math.ceil(Math.min(score, 100) / SCORE_STEP) : RiskLevel.LEVEL_UNSET;

export const LEVEL_META: Record<number, { label: string; tone: Tone }> = {
  [RiskLevel.LOW]: { label: "Low", tone: "info" },
  [RiskLevel.MEDIUM]: { label: "Medium", tone: "warning" },
  [RiskLevel.HIGH]: { label: "High", tone: "danger" },
  [RiskLevel.CRITICAL]: { label: "Critical", tone: "danger" },
};

export const levelColor = (level: number) =>
  level === RiskLevel.CRITICAL
    ? STATUS_COLORS.critical
    : level === RiskLevel.HIGH
      ? STATUS_COLORS.serious
      : level === RiskLevel.MEDIUM
        ? STATUS_COLORS.warning
        : seriesColor(0);

export const riskLevelSegments = (summary?: GetEntityRiskSummaryResponse) => [
  {
    label: LEVEL_META[RiskLevel.CRITICAL].label,
    value: summary?.totalLevelCritical ?? 0,
    color: levelColor(RiskLevel.CRITICAL),
  },
  {
    label: LEVEL_META[RiskLevel.HIGH].label,
    value: summary?.totalLevelHigh ?? 0,
    color: levelColor(RiskLevel.HIGH),
  },
  {
    label: LEVEL_META[RiskLevel.MEDIUM].label,
    value: summary?.totalLevelMedium ?? 0,
    color: levelColor(RiskLevel.MEDIUM),
  },
  {
    label: LEVEL_META[RiskLevel.LOW].label,
    value: summary?.totalLevelLow ?? 0,
    color: levelColor(RiskLevel.LOW),
  },
];

export const ScoreBadge = (props: { score?: number; className?: string }) => {
  const level = getScoreLevel(props.score);
  const meta = LEVEL_META[level];
  return (
    <span
      title={meta ? `${meta.label} risk` : "No risk"}
      className={twMerge(
        "inline-flex shrink-0 items-center gap-1 rounded-md border px-1.5 py-0.5 font-mono text-micro font-semibold leading-4 tabular-nums",
        level === RiskLevel.CRITICAL
          ? "border-red-700 bg-red-600 text-white"
          : TONE_SOFT[meta?.tone ?? "neutral"],
        props.className,
      )}
    >
      {props.score ? props.score : "0"}
      <span className="font-sans font-medium opacity-80">/100</span>
    </span>
  );
};

export const riskStateItems = (
  risk: CoreP.RiskState | undefined,
  group: string,
): ResourceInfoMainItem[] => {
  const expiresAt = toDate(risk?.expiresAt);
  if (!risk?.score || (expiresAt && expiresAt.getTime() <= Date.now())) {
    return [];
  }
  return [
    {
      label: "Risk",
      group,
      value: (
        <span className="flex flex-wrap items-center gap-1.5">
          <ScoreBadge score={risk.score} />
          <span className="font-semibold">
            {LEVEL_META[risk.level]?.label ?? "Unknown"}
          </span>
          {risk.updatedAt && (
            <span className="text-xs font-normal text-slate-500">
              <TimeAgo rfc3339={risk.updatedAt} />
            </span>
          )}
        </span>
      ),
    },
  ];
};

export const severityLabel = (severity?: number) =>
  severity ? (SEVERITY_META[severity]?.label ?? "Unknown") : "None";

export const SeverityBadge = (props: {
  severity?: number;
  emptyLabel?: string;
  className?: string;
}) => {
  const meta = props.severity ? SEVERITY_META[props.severity] : undefined;
  const critical = props.severity === RiskP.Severity.CRITICAL;
  return (
    <span
      className={twMerge(
        "inline-flex shrink-0 items-center gap-1.5 rounded-md border px-1.5 py-0.5 text-micro font-semibold leading-4",
        critical
          ? "border-red-700 bg-red-600 text-white"
          : TONE_SOFT[meta?.tone ?? "neutral"],
        props.className,
      )}
    >
      <span
        aria-hidden="true"
        className={twMerge(
          "h-1.5 w-1.5 rounded-full",
          critical ? "bg-white" : TONE_DOT[meta?.tone ?? "neutral"],
        )}
      />
      {meta?.label ?? props.emptyLabel ?? "None"}
    </span>
  );
};

export const FIELD_META: Record<number, { label: string; plural: string }> = {
  [RiskP.Event_Field.USER]: { label: "User", plural: "Users" },
  [RiskP.Event_Field.SESSION]: { label: "Session", plural: "Sessions" },
  [RiskP.Event_Field.DEVICE]: { label: "Device", plural: "Devices" },
  [RiskP.Event_Field.SERVICE]: { label: "Service", plural: "Services" },
  [RiskP.Event_Field.NAMESPACE]: { label: "Namespace", plural: "Namespaces" },
  [RiskP.Event_Field.SOURCE_IP]: { label: "Source IP", plural: "source IPs" },
  [RiskP.Event_Field.COUNTRY]: { label: "Country", plural: "countries" },
  [RiskP.Event_Field.ASN]: { label: "ASN", plural: "ASNs" },
  [RiskP.Event_Field.REASON]: { label: "Reason", plural: "reasons" },
};

export const FIELDS = Object.keys(FIELD_META).map(
  (key) => Number(key) as RiskP.Event_Field,
);

export const fieldLabel = (field: RiskP.Event_Field) =>
  FIELD_META[field]?.label ?? "Unknown";

export const fieldList = (fields: RiskP.Event_Field[]) =>
  fields.map((field) => fieldLabel(field)).join(", ");

export const MEASURE_META: Record<number, { label: string; text: string }> = {
  [RiskP.Event_Measure.SENT_BYTES]: { label: "Downloaded data", text: "downloaded" },
  [RiskP.Event_Measure.RECEIVED_BYTES]: { label: "Uploaded data", text: "uploaded" },
  [RiskP.Event_Measure.TOKENS]: { label: "LLM tokens", text: "LLM tokens" },
};

export const MEASURES = Object.keys(MEASURE_META).map(
  (key) => Number(key) as RiskP.Event_Measure,
);

export const measureValueText = (measure: RiskP.Event_Measure, value: number) =>
  measure === RiskP.Event_Measure.TOKENS
    ? value.toLocaleString()
    : formatBytes(value, { useBinaryUnits: true }).replace(".00 ", " ");

export const measureText = (measure: RiskP.Event_Measure, value: number) =>
  `${measureValueText(measure, value)} ${MEASURE_META[measure]?.text ?? "of an unknown measure"}`;

export const eventMeasuresText = (event: RiskP.Event) =>
  (
    [
      [RiskP.Event_Measure.SENT_BYTES, event.sentBytes],
      [RiskP.Event_Measure.RECEIVED_BYTES, event.receivedBytes],
      [RiskP.Event_Measure.TOKENS, event.tokens],
    ] as const
  )
    .filter(([, value]) => value > 0)
    .map(([measure, value]) => measureText(measure, value))
    .join(" · ");

export const EVENT_KIND_META: Record<number, { label: string; short: string }> = {
  [RiskP.Event_Kind.ACCESS]: { label: "Access logs", short: "Access" },
  [RiskP.Event_Kind.AUTHENTICATION]: {
    label: "Authentication logs",
    short: "Authentication",
  },
  [RiskP.Event_Kind.AUDIT]: { label: "Audit logs", short: "Audit" },
};

export const EVENT_KINDS = [
  RiskP.Event_Kind.ACCESS,
  RiskP.Event_Kind.AUTHENTICATION,
  RiskP.Event_Kind.AUDIT,
];

export const OUTCOME_META: Record<number, { label: string; tone: Tone }> = {
  [RiskP.Event_Outcome.ALLOWED]: { label: "Allowed", tone: "success" },
  [RiskP.Event_Outcome.DENIED]: { label: "Denied", tone: "danger" },
  [RiskP.Event_Outcome.SUCCESS]: { label: "Success", tone: "success" },
  [RiskP.Event_Outcome.FAILURE]: { label: "Failure", tone: "danger" },
};

export const OUTCOMES = [
  RiskP.Event_Outcome.ALLOWED,
  RiskP.Event_Outcome.DENIED,
  RiskP.Event_Outcome.SUCCESS,
  RiskP.Event_Outcome.FAILURE,
];

export const FLAG_META: Record<number, string> = {
  [RiskP.Event_Flag.GUARDRAIL_DENIED]: "Guardrail denied",
  [RiskP.Event_Flag.GUARDRAIL_MODIFIED]: "Guardrail modified",
  [RiskP.Event_Flag.GUARDRAIL_ERROR]: "Guardrail error",
  [RiskP.Event_Flag.TOKEN_RATE_LIMITED]: "Token rate limited",
  [RiskP.Event_Flag.CONTENT_FILTERED]: "Content filtered",
  [RiskP.Event_Flag.PROTOCOL_ERROR]: "MCP protocol error",
  [RiskP.Event_Flag.TOOL_ERROR]: "MCP tool error",
  [RiskP.Event_Flag.RESPONSE_DENIED]: "Response denied",
};

export const FLAGS = Object.keys(FLAG_META).map(
  (key) => Number(key) as RiskP.Event_Flag,
);

export type RuleKind = NonNullable<RiskP.DetectionRule_Spec["type"]["oneofKind"]>;

export const RULE_META: Record<
  RuleKind,
  { label: string; icon: LucideIcon; description: string }
> = {
  threshold: {
    label: "Threshold",
    icon: TrendingUp,
    description: "Too many Events, distinct values, data or LLM tokens within a window.",
  },
  newValue: {
    label: "New value",
    icon: Sparkle,
    description: "A value never seen before for a User, a Service or any group.",
  },
  sequence: {
    label: "Sequence",
    icon: GitCompareArrows,
    description: "Some Events followed by another one within a window.",
  },
  impossibleTravel: {
    label: "Impossible travel",
    icon: Plane,
    description: "Two sign-ins of a User too far apart to travel between.",
  },
};

export const RULE_KINDS: RuleKind[] = [
  "threshold",
  "newValue",
  "sequence",
  "impossibleTravel",
];

export const RuleMode = RiskP.DetectionRule_Spec_Mode;

export const RULE_MODES = [RuleMode.ALERT, RuleMode.SIGNAL, RuleMode.TEST];

export const getRuleMode = (mode?: RiskP.DetectionRule_Spec_Mode) =>
  mode || RuleMode.ALERT;

export const RULE_MODE_META: Record<
  number,
  { label: string; tone: Tone; description: string }
> = {
  [RuleMode.ALERT]: {
    label: "Alert",
    tone: "neutral",
    description:
      "Listed for triage. Can be notified, trigger the Response Policies and raise risk.",
  },
  [RuleMode.SIGNAL]: {
    label: "Signal",
    tone: "info",
    description:
      "Too weak to triage alone. Only raises the risk of the User or Session.",
  },
  [RuleMode.TEST]: {
    label: "Test",
    tone: "warning",
    description: "Only shows what the rule finds. Raises no risk.",
  },
};

export const getHiddenMode = (mode?: RiskP.DetectionRule_Spec_Mode) =>
  getRuleMode(mode) === RuleMode.ALERT ? undefined : RULE_MODE_META[mode!];

export const RISK_TARGET_META: Record<
  number,
  { label: string; description: string }
> = {
  [RiskP.EntityRisk_Kind.KIND_UNSET]: {
    label: "Nobody",
    description:
      "The Detections are scored and can trigger the Response Policies. They raise no risk.",
  },
  [RiskP.EntityRisk_Kind.USER]: {
    label: "User",
    description: "Raises the risk score of the User.",
  },
  [RiskP.EntityRisk_Kind.SESSION]: {
    label: "Session",
    description: "Raises the risk score of the Session.",
  },
};

export const DetectionState = RiskP.Detection_Status_State;

export const DETECTION_STATE_META: Record<
  number,
  { label: string; tone: Tone; description: string }
> = {
  [DetectionState.ACTIVE]: {
    label: "Active",
    tone: "danger",
    description: "It has a risk score and it can trigger the Response Policies.",
  },
  [DetectionState.EXPIRED]: {
    label: "Expired",
    tone: "neutral",
    description: "It was not matched again within its duration.",
  },
  [DetectionState.CLOSED]: {
    label: "Closed",
    tone: "neutral",
    description: "Its triage is closed.",
  },
  [DetectionState.RETRACTED]: {
    label: "Retracted",
    tone: "neutral",
    description: "Logs that arrived late show that none of its matches is valid.",
  },
  [DetectionState.RETIRED]: {
    label: "Retired",
    tone: "neutral",
    description: "Its Detection Rule was revised, disabled or deleted.",
  },
};

export const DETECTION_STATES = [
  DetectionState.ACTIVE,
  DetectionState.EXPIRED,
  DetectionState.CLOSED,
  DetectionState.RETRACTED,
  DetectionState.RETIRED,
];

export const TriageStatus = RiskP.Detection_Status_Triage_Status;

export const TRIAGE_STATUS_META: Record<
  number,
  { label: string; tone: Tone; description: string }
> = {
  [TriageStatus.OPEN]: {
    label: "Open",
    tone: "danger",
    description: "Nobody has looked at it yet.",
  },
  [TriageStatus.INVESTIGATING]: {
    label: "Investigating",
    tone: "warning",
    description: "Someone is investigating it.",
  },
  [TriageStatus.CLOSED]: {
    label: "Closed",
    tone: "neutral",
    description: "The investigation is over. It no longer raises any risk.",
  },
};

export const TRIAGE_STATUSES = [
  TriageStatus.OPEN,
  TriageStatus.INVESTIGATING,
  TriageStatus.CLOSED,
];

export const Verdict = RiskP.Detection_Status_Triage_Verdict;

export const VERDICT_META: Record<
  number,
  { label: string; tone: Tone; description: string; isClosing: boolean }
> = {
  [Verdict.TRUE_POSITIVE]: {
    label: "True positive",
    tone: "danger",
    description: "A real threat.",
    isClosing: false,
  },
  [Verdict.BENIGN_POSITIVE]: {
    label: "Benign positive",
    tone: "neutral",
    description: "Real but expected, such as a penetration test.",
    isClosing: true,
  },
  [Verdict.FALSE_POSITIVE]: {
    label: "False positive",
    tone: "neutral",
    description: "The Detection Rule was wrong.",
    isClosing: true,
  },
  [Verdict.UNDETERMINED]: {
    label: "Undetermined",
    tone: "neutral",
    description: "The investigation could not conclude.",
    isClosing: true,
  },
};

export const VERDICTS = [
  Verdict.TRUE_POSITIVE,
  Verdict.BENIGN_POSITIVE,
  Verdict.FALSE_POSITIVE,
  Verdict.UNDETERMINED,
];

export const RETIREMENT_META: Record<number, string> = {
  [RiskP.Detection_Status_Retirement_Reason.REVISED]:
    "Its Detection Rule got a new revision",
  [RiskP.Detection_Status_Retirement_Reason.DISABLED]:
    "Its Detection Rule was disabled",
  [RiskP.Detection_Status_Retirement_Reason.DELETED]:
    "Its Detection Rule was deleted",
};

export const SkipReason = RiskP.Detection_Status_Response_SkipReason;

export const SKIP_REASON_META: Record<number, string> = {
  [SkipReason.PROTECTED]: "The User is protected by the ClusterConfig",
  [SkipReason.NO_TARGET]: "No User or Session to act on",
  [SkipReason.DISABLED]: "The Response Policies were disabled",
  [SkipReason.RATE_LIMITED]: "Over the hourly limit of Response Actions",
  [SkipReason.ALREADY_RESPONDED]:
    "Another Response Action is already pending or in effect",
};

export const MODE_META: Record<
  number,
  { label: string; tone: Tone; description: string }
> = {
  [RiskP.ResponsePolicy_Spec_Mode.REPORT_ONLY]: {
    label: "Report only",
    tone: "info",
    description: "Records what would have been done. Nothing is applied.",
  },
  [RiskP.ResponsePolicy_Spec_Mode.REQUIRE_APPROVAL]: {
    label: "Require approval",
    tone: "warning",
    description: "Every Response Action waits for a person to approve it.",
  },
  [RiskP.ResponsePolicy_Spec_Mode.AUTOMATIC]: {
    label: "Automatic",
    tone: "danger",
    description: "Applies at once unless the Detection Rule changed after this policy, other than its exceptions. In that case, approval is required.",
  },
};

export const ACTION_STATE_META: Record<number, { label: string; tone: Tone }> = {
  [RiskP.ResponseAction_Status_State.SIMULATED]: { label: "Simulated", tone: "neutral" },
  [RiskP.ResponseAction_Status_State.PENDING_APPROVAL]: {
    label: "Pending approval",
    tone: "warning",
  },
  [RiskP.ResponseAction_Status_State.APPROVED]: { label: "Approved", tone: "info" },
  [RiskP.ResponseAction_Status_State.APPLYING]: { label: "Applying", tone: "info" },
  [RiskP.ResponseAction_Status_State.APPLIED]: { label: "In effect", tone: "danger" },
  [RiskP.ResponseAction_Status_State.COMPLETED]: { label: "Completed", tone: "success" },
  [RiskP.ResponseAction_Status_State.REJECTED]: { label: "Rejected", tone: "neutral" },
  [RiskP.ResponseAction_Status_State.REVERTING]: { label: "Reverting", tone: "info" },
  [RiskP.ResponseAction_Status_State.REVERTED]: { label: "Reverted", tone: "neutral" },
  [RiskP.ResponseAction_Status_State.EXPIRED]: { label: "Expired", tone: "neutral" },
  [RiskP.ResponseAction_Status_State.CANCELLED]: { label: "Cancelled", tone: "neutral" },
  [RiskP.ResponseAction_Status_State.FAILED]: { label: "Failed", tone: "danger" },
};

export const ACTION_STATES = [
  RiskP.ResponseAction_Status_State.PENDING_APPROVAL,
  RiskP.ResponseAction_Status_State.APPROVED,
  RiskP.ResponseAction_Status_State.APPLYING,
  RiskP.ResponseAction_Status_State.APPLIED,
  RiskP.ResponseAction_Status_State.COMPLETED,
  RiskP.ResponseAction_Status_State.REVERTED,
  RiskP.ResponseAction_Status_State.REJECTED,
  RiskP.ResponseAction_Status_State.EXPIRED,
  RiskP.ResponseAction_Status_State.CANCELLED,
  RiskP.ResponseAction_Status_State.FAILED,
  RiskP.ResponseAction_Status_State.SIMULATED,
];

export type Effect = RiskP.ResponseAction_Spec_Effect;

export type EffectKind = NonNullable<Effect["type"]["oneofKind"]>;

export const EFFECT_META: Record<
  EffectKind,
  { label: string; icon: LucideIcon; description: string }
> = {
  restrictAccess: {
    label: "Restrict access",
    icon: Ban,
    description:
      "Deny access to all or some Services for a while. It can be reverted.",
  },
  revokeSessions: {
    label: "Revoke Sessions",
    icon: LogOut,
    description: "Delete the Session, or every Session of the User.",
  },
  requireStepUp: {
    label: "Require step-up",
    icon: Fingerprint,
    description:
      "Only for human Users with a FIDO or TOTP Authenticator. Deny each of their Sessions until they verify themselves on it. It can be reverted.",
  },
};

export const EFFECT_KINDS: EffectKind[] = [
  "restrictAccess",
  "revokeSessions",
  "requireStepUp",
];

export const newEffect = (kind: EffectKind): Effect => {
  switch (kind) {
    case "revokeSessions":
      return RiskP.ResponseAction_Spec_Effect.create({
        type: {
          oneofKind: "revokeSessions",
          revokeSessions: RiskP.ResponseAction_Spec_Effect_RevokeSessions.create(),
        },
      });
    case "requireStepUp":
      return RiskP.ResponseAction_Spec_Effect.create({
        type: {
          oneofKind: "requireStepUp",
          requireStepUp: RiskP.ResponseAction_Spec_Effect_RequireStepUp.create({
            allServices: true,
          }),
        },
      });
    default:
      return RiskP.ResponseAction_Spec_Effect.create({
        type: {
          oneofKind: "restrictAccess",
          restrictAccess: RiskP.ResponseAction_Spec_Effect_RestrictAccess.create(),
        },
      });
  }
};

export const effectScope = (effect?: Effect) => {
  switch (effect?.type.oneofKind) {
    case "restrictAccess":
      return effect.type.restrictAccess;
    case "requireStepUp":
      return effect.type.requireStepUp;
    default:
      return undefined;
  }
};

export const STEP_UP_DENIED_TEXT =
  "The Sessions that cannot ask the User, such as the ones of workspaces and SDKs, are denied until it ends.";

export const MAX_REASON = 1024;

export const reasonTooLong = (reason: string) =>
  Array.from(reason).length > MAX_REASON;

export const MAX_COMMENT = 4096;

export const commentTooLong = (text: string) =>
  Array.from(text).length > MAX_COMMENT;

export const coreRef = (kind: string, name?: string, uid?: string) =>
  name || uid
    ? ObjectReference.create({ apiVersion: "core/v1", kind, name, uid })
    : undefined;

export const riskRef = (kind: string, name?: string, uid?: string) =>
  name || uid
    ? ObjectReference.create({ apiVersion: "risk/v1", kind, name, uid })
    : undefined;

export const withKind = (
  ref: ObjectReference | undefined,
  apiVersion: string,
  kind: string,
) =>
  ref && (ref.name || ref.uid)
    ? ObjectReference.create({
        ...ref,
        apiVersion: ref.apiVersion || apiVersion,
        kind: ref.kind || kind,
      })
    : undefined;

export const refValue = (ref?: ObjectReference, label?: string) =>
  hasRef(ref) ? <RefLabel itemRef={ref} label={label} /> : undefined;

export const Chips = (props: { children: React.ReactNode; className?: string }) => (
  <span className={twMerge("flex min-w-0 flex-wrap items-center gap-1", props.className)}>
    {props.children}
  </span>
);

export const Chip = (props: {
  children: React.ReactNode;
  mono?: boolean;
  tone?: Tone;
}) => (
  <span
    className={twMerge(
      "inline-flex max-w-full items-center gap-1 rounded-md border px-1.5 py-0.5 text-micro font-semibold leading-4 [overflow-wrap:anywhere]",
      TONE_SOFT[props.tone ?? "neutral"],
      props.mono && "font-mono font-medium",
    )}
  >
    {props.children}
  </span>
);

export const plural = (count: number, singular: string, many?: string) =>
  `${count.toLocaleString()} ${count === 1 ? singular : (many ?? `${singular}s`)}`;
