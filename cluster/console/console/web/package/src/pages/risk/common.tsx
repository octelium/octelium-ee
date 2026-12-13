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

export const SEVERITY_META: Record<
  number,
  { label: string; tone: Tone; description: string }
> = {
  [RiskP.Severity.LOW]: {
    label: "Low",
    tone: "info",
    description: "Worth knowing. Contributes for 4 hours.",
  },
  [RiskP.Severity.MEDIUM]: {
    label: "Medium",
    tone: "warning",
    description: "Needs a look. Contributes for 24 hours.",
  },
  [RiskP.Severity.HIGH]: {
    label: "High",
    tone: "danger",
    description: "Likely an attack. Contributes for 24 hours.",
  },
  [RiskP.Severity.CRITICAL]: {
    label: "Critical",
    tone: "danger",
    description: "Act now. Contributes for 72 hours.",
  },
};

export const severityLabel = (severity?: RiskP.Severity) =>
  severity ? (SEVERITY_META[severity]?.label ?? "Unknown") : "None";

export const SeverityBadge = (props: {
  severity?: RiskP.Severity;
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
  [RiskP.Detection_Spec_Category.AUTHENTICATION]: {
    label: "Authentication",
    icon: Fingerprint,
    description: "How the Users authenticate",
  },
  [RiskP.Detection_Spec_Category.ACCESS]: {
    label: "Access",
    icon: DoorOpen,
    description: "How the Users access the Services",
  },
  [RiskP.Detection_Spec_Category.ADMINISTRATION]: {
    label: "Administration",
    icon: Settings2,
    description: "Changes of the Cluster's resources",
  },
  [RiskP.Detection_Spec_Category.AI]: {
    label: "AI",
    icon: BrainCircuit,
    description: "LLM and MCP Services and AI agents",
  },
  [RiskP.Detection_Spec_Category.DATA]: {
    label: "Data",
    icon: Database,
    description: "Access to databases and secrets",
  },
  [RiskP.Detection_Spec_Category.NETWORK]: {
    label: "Network",
    icon: Network,
    description: "DNS and network connections",
  },
};

export const CATEGORIES = Object.keys(CATEGORY_META).map(
  (key) => Number(key) as RiskP.Detection_Spec_Category,
);

export const categoryLabel = (category?: RiskP.Detection_Spec_Category) =>
  category ? (CATEGORY_META[category]?.label ?? "Unknown") : "Uncategorized";

export const CategoryLabel = (props: {
  category?: RiskP.Detection_Spec_Category;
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

export type RuleKind = NonNullable<RiskP.Detection_Spec["type"]["oneofKind"]>;

export const RULE_META: Record<
  RuleKind,
  { label: string; icon: LucideIcon; description: string }
> = {
  threshold: {
    label: "Threshold",
    icon: TrendingUp,
    description: "Too many Events, or too many distinct values, within an interval.",
  },
  newValue: {
    label: "New value",
    icon: Sparkle,
    description: "A value never seen before for a User, a Service or any group.",
  },
  sequence: {
    label: "Sequence",
    icon: GitCompareArrows,
    description: "Some Events followed by another one within a time span.",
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
  [RiskP.Detection_Spec_RiskTarget.RISK_TARGET_UNSET]: {
    label: "Report only",
    description: "The Signals are reported. They do not change any risk.",
  },
  [RiskP.Detection_Spec_RiskTarget.USER]: {
    label: "User",
    description: "A Signal raises the risk of its User to its severity.",
  },
  [RiskP.Detection_Spec_RiskTarget.SESSION]: {
    label: "Session",
    description:
      "A Signal raises the risk of its Session to its severity, and the risk of its User to one level lower.",
  },
};

export const SIGNAL_STATE_META: Record<number, { label: string; tone: Tone }> = {
  [RiskP.Signal_Status_State.ACTIVE]: { label: "Active", tone: "danger" },
  [RiskP.Signal_Status_State.RETRACTED]: { label: "Retracted", tone: "neutral" },
};

export const CASE_STATE_META: Record<number, { label: string; tone: Tone }> = {
  [RiskP.Case_Status_State.OPEN]: { label: "Open", tone: "danger" },
  [RiskP.Case_Status_State.ACKNOWLEDGED]: {
    label: "Acknowledged",
    tone: "warning",
  },
  [RiskP.Case_Status_State.RESOLVED]: { label: "Resolved", tone: "success" },
};

export const DISPOSITION_META: Record<
  number,
  { label: string; description: string; dismisses: boolean }
> = {
  [RiskP.Case_Status_Disposition.TRUE_POSITIVE]: {
    label: "True positive",
    description: "The Signals are real threats.",
    dismisses: false,
  },
  [RiskP.Case_Status_Disposition.BENIGN_POSITIVE]: {
    label: "Benign positive",
    description: "Real but expected, such as a penetration test.",
    dismisses: true,
  },
  [RiskP.Case_Status_Disposition.FALSE_POSITIVE]: {
    label: "False positive",
    description: "The Detection was wrong.",
    dismisses: true,
  },
  [RiskP.Case_Status_Disposition.DUPLICATE]: {
    label: "Duplicate",
    description: "Another Case already covers it.",
    dismisses: false,
  },
};

export const MODE_META: Record<
  number,
  { label: string; tone: Tone; description: string; state: string }
> = {
  [RiskP.ResponsePolicy_Spec_Mode.REPORT_ONLY]: {
    label: "Report only",
    tone: "info",
    description: "Records what would have been done. Nothing is applied.",
    state: "SIMULATED Actions",
  },
  [RiskP.ResponsePolicy_Spec_Mode.REQUIRE_APPROVAL]: {
    label: "Require approval",
    tone: "warning",
    description: "Every Action waits for a person to approve it.",
    state: "PENDING_APPROVAL Actions",
  },
  [RiskP.ResponsePolicy_Spec_Mode.AUTOMATIC]: {
    label: "Automatic",
    tone: "danger",
    description: "The Actions are applied at once, up to the hourly limit.",
    state: "applied Actions",
  },
};

export const ACTION_STATE_META: Record<number, { label: string; tone: Tone }> = {
  [RiskP.Action_Status_State.SIMULATED]: { label: "Simulated", tone: "neutral" },
  [RiskP.Action_Status_State.PENDING_APPROVAL]: {
    label: "Pending approval",
    tone: "warning",
  },
  [RiskP.Action_Status_State.APPROVED]: { label: "Applying", tone: "info" },
  [RiskP.Action_Status_State.APPLIED]: { label: "In effect", tone: "danger" },
  [RiskP.Action_Status_State.COMPLETED]: { label: "Completed", tone: "success" },
  [RiskP.Action_Status_State.REJECTED]: { label: "Rejected", tone: "neutral" },
  [RiskP.Action_Status_State.REVERTING]: { label: "Reverting", tone: "info" },
  [RiskP.Action_Status_State.REVERTED]: { label: "Reverted", tone: "neutral" },
  [RiskP.Action_Status_State.EXPIRED]: { label: "Expired", tone: "neutral" },
  [RiskP.Action_Status_State.FAILED]: { label: "Failed", tone: "danger" },
};

export type ActionKind = NonNullable<RiskP.Action_Spec["type"]["oneofKind"]>;

export const ACTION_META: Record<
  ActionKind,
  { label: string; icon: LucideIcon; description: string; isSession: boolean }
> = {
  restrictAccess: {
    label: "Restrict access",
    icon: Ban,
    description:
      "Deny access to all or some Services for a while. It can be reverted.",
    isSession: false,
  },
  revokeSession: {
    label: "Revoke Session",
    icon: LogOut,
    description: "Delete the Session so that it must authenticate again.",
    isSession: true,
  },
  requireReauthentication: {
    label: "Require re-authentication",
    icon: KeyRound,
    description:
      "Block the Session until it authenticates again with an Authenticator.",
    isSession: true,
  },
};

export const ACTION_KINDS: ActionKind[] = [
  "restrictAccess",
  "revokeSession",
  "requireReauthentication",
];

export const newActionType = (kind: ActionKind): RiskP.Action_Spec["type"] => {
  switch (kind) {
    case "revokeSession":
      return {
        oneofKind: "revokeSession",
        revokeSession: RiskP.Action_Spec_RevokeSession.create(),
      };
    case "requireReauthentication":
      return {
        oneofKind: "requireReauthentication",
        requireReauthentication:
          RiskP.Action_Spec_RequireReauthentication.create(),
      };
    default:
      return {
        oneofKind: "restrictAccess",
        restrictAccess: RiskP.Action_Spec_RestrictAccess.create(),
      };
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
