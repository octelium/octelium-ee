import * as CoreP from "@/apis/corev1/corev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { ObjectReference } from "@/apis/metav1/metav1";
import { TONE_DOT, TONE_SOFT } from "@/components/ResourceLayout/overview";
import { hasRef, RefLabel } from "@/components/ResourceLayout/overviewItems";
import { twMerge } from "@/lib/utils";
import type { ResourceStatusTone } from "@/pages/utils/types";
import {
  Ban,
  BrainCircuit,
  Database,
  DoorOpen,
  Fingerprint,
  GitCompareArrows,
  KeyRound,
  LogOut,
  LucideIcon,
  Network,
  Plane,
  Settings2,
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
    description: "Worth knowing. Raises the risk for 4 hours.",
  },
  [RiskP.Severity.MEDIUM]: {
    label: "Medium",
    tone: "warning",
    description: "Needs a look. Raises the risk for 24 hours.",
  },
  [RiskP.Severity.HIGH]: {
    label: "High",
    tone: "danger",
    description: "Likely an attack. Raises the risk for 24 hours.",
  },
  [RiskP.Severity.CRITICAL]: {
    label: "Critical",
    tone: "danger",
    description: "Act now. Raises the risk for 72 hours.",
  },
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

export const CATEGORY_META: Record<
  number,
  { label: string; icon: LucideIcon; description: string }
> = {
  [RiskP.DetectionRule_Spec_Category.AUTHENTICATION]: {
    label: "Authentication",
    icon: Fingerprint,
    description: "How the Users authenticate",
  },
  [RiskP.DetectionRule_Spec_Category.ACCESS]: {
    label: "Access",
    icon: DoorOpen,
    description: "How the Users access the Services",
  },
  [RiskP.DetectionRule_Spec_Category.ADMINISTRATION]: {
    label: "Administration",
    icon: Settings2,
    description: "Changes of the Cluster's resources",
  },
  [RiskP.DetectionRule_Spec_Category.AI]: {
    label: "AI",
    icon: BrainCircuit,
    description: "LLM and MCP Services and AI agents",
  },
  [RiskP.DetectionRule_Spec_Category.DATA]: {
    label: "Data",
    icon: Database,
    description: "Access to databases and secrets",
  },
  [RiskP.DetectionRule_Spec_Category.NETWORK]: {
    label: "Network",
    icon: Network,
    description: "DNS and network connections",
  },
};

export const CATEGORIES = Object.keys(CATEGORY_META).map(
  (key) => Number(key) as RiskP.DetectionRule_Spec_Category,
);

export const categoryLabel = (category?: RiskP.DetectionRule_Spec_Category) =>
  category ? (CATEGORY_META[category]?.label ?? "Unknown") : "Uncategorized";

export const CategoryLabel = (props: {
  category?: RiskP.DetectionRule_Spec_Category;
}) => {
  const meta = props.category ? CATEGORY_META[props.category] : undefined;
  const Icon = meta?.icon;
  return (
    <span className="inline-flex items-center gap-1.5">
      {Icon && <Icon size={12} strokeWidth={2.3} className="shrink-0 text-slate-500" />}
      {meta?.label ?? "Uncategorized"}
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
  [RiskP.Event_Field.ACTION]: { label: "Action", plural: "actions" },
  [RiskP.Event_Field.TARGET]: { label: "Target", plural: "targets" },
  [RiskP.Event_Field.REASON]: { label: "Reason", plural: "reasons" },
};

export const FIELDS = Object.keys(FIELD_META).map(
  (key) => Number(key) as RiskP.Event_Field,
);

export const fieldLabel = (field: RiskP.Event_Field) =>
  FIELD_META[field]?.label ?? "Unknown";

export const fieldList = (fields: RiskP.Event_Field[]) =>
  fields.map((field) => fieldLabel(field)).join(", ");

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
    description: "Too many Events, or too many distinct values, within a window.",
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

export const RISK_TARGET_META: Record<
  number,
  { label: string; description: string }
> = {
  [RiskP.EntityRisk_Kind.KIND_UNSET]: {
    label: "Report only",
    description: "The Detections are reported. They do not change any risk.",
  },
  [RiskP.EntityRisk_Kind.USER]: {
    label: "User",
    description: "Raises the risk of the User to the severity.",
  },
  [RiskP.EntityRisk_Kind.SESSION]: {
    label: "Session",
    description: "Raises the risk of the Session to the severity.",
  },
};

export const ReviewState = RiskP.Detection_Status_Review_State;

export const REVIEW_META: Record<
  number,
  { label: string; tone: Tone; description: string; dismisses: boolean; isFinal: boolean }
> = {
  [ReviewState.OPEN]: {
    label: "Open",
    tone: "danger",
    description: "Nobody has looked at it yet.",
    dismisses: false,
    isFinal: false,
  },
  [ReviewState.ACKNOWLEDGED]: {
    label: "Acknowledged",
    tone: "warning",
    description: "Someone is investigating it.",
    dismisses: false,
    isFinal: false,
  },
  [ReviewState.TRUE_POSITIVE]: {
    label: "True positive",
    tone: "info",
    description: "A real threat. It keeps raising the risk until it expires.",
    dismisses: false,
    isFinal: true,
  },
  [ReviewState.BENIGN_POSITIVE]: {
    label: "Benign positive",
    tone: "neutral",
    description: "Real but expected, such as a penetration test.",
    dismisses: true,
    isFinal: true,
  },
  [ReviewState.FALSE_POSITIVE]: {
    label: "False positive",
    tone: "neutral",
    description: "The Detection Rule was wrong.",
    dismisses: true,
    isFinal: true,
  },
};

export const REVIEW_STATES = [
  ReviewState.OPEN,
  ReviewState.ACKNOWLEDGED,
  ReviewState.TRUE_POSITIVE,
  ReviewState.BENIGN_POSITIVE,
  ReviewState.FALSE_POSITIVE,
];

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
    description: "The Response Actions are applied at once, up to the hourly limit.",
  },
};

export const ACTION_STATE_META: Record<number, { label: string; tone: Tone }> = {
  [RiskP.ResponseAction_Status_State.SIMULATED]: { label: "Simulated", tone: "neutral" },
  [RiskP.ResponseAction_Status_State.PENDING_APPROVAL]: {
    label: "Pending approval",
    tone: "warning",
  },
  [RiskP.ResponseAction_Status_State.APPROVED]: { label: "Applying", tone: "info" },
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
  requireReauthentication: {
    label: "Require re-authentication",
    icon: KeyRound,
    description:
      "Block the Session, or every Session of the User, until it authenticates again.",
  },
};

export const EFFECT_KINDS: EffectKind[] = [
  "restrictAccess",
  "revokeSessions",
  "requireReauthentication",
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
    case "requireReauthentication":
      return RiskP.ResponseAction_Spec_Effect.create({
        type: {
          oneofKind: "requireReauthentication",
          requireReauthentication:
            RiskP.ResponseAction_Spec_Effect_RequireReauthentication.create(),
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

export const MAX_REASON = 1024;

export const reasonTooLong = (reason: string) =>
  Array.from(reason).length > MAX_REASON;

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
