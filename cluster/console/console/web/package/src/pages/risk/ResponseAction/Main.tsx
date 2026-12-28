import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import {
  HeroStat,
  Meter,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  TonePill,
  formatDuration,
  remainingPercent,
  toDate,
} from "@/components/ResourceLayout/overview";
import { stepUpMethod } from "@/components/StepUp/utils";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import {
  CheckCheck,
  Clock3,
  Crosshair,
  MessageSquareText,
  Undo2,
  Zap,
} from "lucide-react";
import {
  ACTION_STATE_META,
  Chips,
  EFFECT_META,
  effectScope,
  refValue,
  withKind,
} from "../common";
import { describeAction } from "../ResponsePolicy/rules";

export const actionStateMeta = (item: RiskP.ResponseAction) =>
  ACTION_STATE_META[item.status?.state ?? 0] ?? {
    label: "Unknown",
    tone: "neutral" as const,
  };

export const actionUserRef = (item: RiskP.ResponseAction) =>
  withKind(
    item.status?.userRef ??
      (item.spec?.entityRef?.kind === "User" ? item.spec.entityRef : undefined),
    "core/v1",
    "User",
  );

export const actionSessionRef = (item: RiskP.ResponseAction) =>
  item.spec?.entityRef?.kind === "Session" ? item.spec.entityRef : undefined;

export const actionPolicyRef = (item: RiskP.ResponseAction) =>
  withKind(item.status?.responsePolicyRef, "risk/v1", "ResponsePolicy");

const DecisionNotice = (props: {
  title: string;
  icon: typeof CheckCheck;
  decision?: RiskP.ResponseAction_Status_Decision;
}) => {
  const { decision } = props;
  if (!decision) return null;
  return (
    <OverviewNotice tone="neutral" icon={props.icon} title={`${props.title}.`}>
      {decision.reason || "No reason was given."}{" "}
      <span className="text-slate-500">
        {decision.userRef?.name && `${decision.userRef.name}, `}
        <TimeAgo rfc3339={decision.createdAt} />
      </span>
    </OverviewNotice>
  );
};

const refList = (refs: ObjectReference[], apiVersion: string, kind: string) => (
  <Chips>
    {refs.map((ref) => (
      <span key={ref.uid || ref.name}>
        {refValue(withKind(ref, apiVersion, kind))}
      </span>
    ))}
  </Chips>
);

const ActionHero = (props: { item: RiskP.ResponseAction }) => {
  const { item } = props;
  const status = item.status;
  const state = actionStateMeta(item);
  const kind = item.spec?.effect?.type.oneofKind;
  const Icon = kind ? EFFECT_META[kind].icon : Zap;
  const startedAt = toDate(status?.startedAt ?? status?.appliedAt);
  const expiresAt = toDate(status?.expiresAt);
  const approvalExpiresAt = toDate(status?.approvalExpiresAt);
  const pending =
    status?.state === RiskP.ResponseAction_Status_State.PENDING_APPROVAL;
  const applied = status?.state === RiskP.ResponseAction_Status_State.APPLIED;
  const target = item.spec?.entityRef?.name || actionUserRef(item)?.name;

  return (
    <OverviewHero
      tone={state.tone}
      icon={<Icon size={18} />}
      title={
        <span>
          {describeAction(item.spec)}
          {target && (
            <span className="font-normal text-slate-500"> · {target}</span>
          )}
        </span>
      }
      detail={
        pending
          ? "Waiting for an administrator to approve or reject it."
          : status?.state === RiskP.ResponseAction_Status_State.SIMULATED
            ? "Recorded by a report-only Response Policy. It was never applied."
            : status?.state === RiskP.ResponseAction_Status_State.APPLYING
              ? "The effect is being applied."
              : undefined
      }
      meta={
        <>
          <TonePill tone={state.tone}>{state.label}</TonePill>
          <TonePill>
            {actionPolicyRef(item) ? "Response Policy" : "Manual"}
          </TonePill>
        </>
      }
      meter={
        applied && startedAt && expiresAt ? (
          <Meter
            label="Restriction time left"
            tone="danger"
            value={remainingPercent(startedAt, expiresAt) ?? 0}
            caption={
              <>
                Ends <TimeAgo rfc3339={status!.expiresAt} />
              </>
            }
          />
        ) : undefined
      }
      aside={
        pending && approvalExpiresAt ? (
          <HeroStat
            label="Approval expires"
            tone="warning"
            value={<TimeAgo rfc3339={status!.approvalExpiresAt} />}
          />
        ) : undefined
      }
    >
      {status?.message && (
        <OverviewNotice
          tone={
            status.state === RiskP.ResponseAction_Status_State.FAILED
              ? "danger"
              : "neutral"
          }
          icon={MessageSquareText}
          title={`${state.label}:`}
        >
          {status.message}
        </OverviewNotice>
      )}
      <DecisionNotice
        icon={CheckCheck}
        title={
          status?.state === RiskP.ResponseAction_Status_State.REJECTED
            ? "Rejected"
            : "Approved"
        }
        decision={status?.approval}
      />
      <DecisionNotice
        icon={Undo2}
        title="Reverted"
        decision={status?.reversion}
      />
    </OverviewHero>
  );
};

export const MainInfo = (props: {
  item: RiskP.ResponseAction;
}): ResourceMainInfo => {
  const { item } = props;
  const spec = item.spec;
  const status = item.status;
  const state = actionStateMeta(item);
  const effect = spec?.effect?.type;
  const scope = effectScope(spec?.effect);

  return {
    header: <ActionHero item={item} />,
    status: { label: state.label, tone: state.tone },
    groupOrder: [
      { title: "Target", icon: Crosshair },
      { title: "Effect", icon: Zap },
      { title: "Timeline", icon: Clock3 },
    ],
    items: [
      {
        label: "Response Policy",
        primary: true,
        value: refValue(actionPolicyRef(item)) ?? (
          <MutedValue>Created manually</MutedValue>
        ),
      },
      {
        label: "Created by",
        primary: true,
        value: refValue(withKind(status?.creatorRef, "core/v1", "User")),
      },
      {
        label: "Detection",
        primary: true,
        value: refValue(withKind(spec?.detectionRef, "risk/v1", "Detection")),
      },
      { label: "User", group: "Target", value: refValue(actionUserRef(item)) },
      {
        label: "Session",
        group: "Target",
        value: refValue(actionSessionRef(item)),
      },
      {
        label: "Type",
        group: "Effect",
        value: effect?.oneofKind
          ? EFFECT_META[effect.oneofKind].label
          : undefined,
      },
      {
        label: "Duration",
        group: "Effect",
        value: scope
          ? formatDuration(
              scope.duration,
              effect?.oneofKind === "requireStepUp"
                ? "1d (default)"
                : "1h (default)",
            )
          : undefined,
      },
      {
        label: "Via",
        group: "Effect",
        value:
          effect?.oneofKind === "requireStepUp"
            ? `${stepUpMethod(effect.requireStepUp.stepUp)}${
                effect.requireStepUp.stepUp?.maxAge
                  ? ` within the last ${formatDuration(effect.requireStepUp.stepUp.maxAge)}`
                  : ""
              }`
            : undefined,
      },
      {
        label: "Services",
        group: "Effect",
        value: scope?.allServices
          ? "Every Service"
          : scope?.serviceRefs.length
            ? refList(scope.serviceRefs, "core/v1", "Service")
            : undefined,
      },
      {
        label: "Namespaces",
        group: "Effect",
        value: scope?.namespaceRefs.length
          ? refList(scope.namespaceRefs, "core/v1", "Namespace")
          : undefined,
      },
      {
        label: "Reason",
        group: "Effect",
        span: "full",
        value: spec?.reason || undefined,
      },
      {
        label: "Started",
        group: "Timeline",
        value: status?.startedAt ? (
          <TimeAgo rfc3339={status.startedAt} />
        ) : undefined,
      },
      {
        label: "Applied",
        group: "Timeline",
        value: status?.appliedAt ? (
          <TimeAgo rfc3339={status.appliedAt} />
        ) : undefined,
      },
      {
        label: "Expires",
        group: "Timeline",
        value: status?.expiresAt ? (
          <TimeAgo rfc3339={status.expiresAt} />
        ) : undefined,
      },
      {
        label: "Approval expires",
        group: "Timeline",
        value: status?.approvalExpiresAt ? (
          <TimeAgo rfc3339={status.approvalExpiresAt} />
        ) : undefined,
      },
    ],
  };
};
