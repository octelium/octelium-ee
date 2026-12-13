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
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { Clock3, Crosshair, MessageSquareText, Zap } from "lucide-react";
import {
  ACTION_META,
  ACTION_STATE_META,
  refValue,
  withKind,
} from "../common";
import { describeAction } from "../ResponsePolicy/rules";

export const actionStateMeta = (item: RiskP.Action) =>
  ACTION_STATE_META[item.status?.state ?? 0] ?? { label: "Unknown", tone: "neutral" as const };

export const actionUserRef = (item: RiskP.Action) =>
  withKind(item.status?.userRef, "core/v1", "User");

export const actionSessionRef = (item: RiskP.Action) =>
  withKind(item.status?.sessionRef, "core/v1", "Session");

export const actionPolicyRef = (item: RiskP.Action) =>
  withKind(item.status?.responsePolicyRef, "risk/v1", "ResponsePolicy");

const ActionHero = (props: { item: RiskP.Action }) => {
  const { item } = props;
  const status = item.status;
  const state = actionStateMeta(item);
  const kind = item.spec?.type.oneofKind;
  const Icon = kind ? ACTION_META[kind].icon : Zap;
  const appliedAt = toDate(status?.appliedAt);
  const expiresAt = toDate(status?.expiresAt);
  const approvalExpiresAt = toDate(status?.approvalExpiresAt);
  const pending = status?.state === RiskP.Action_Status_State.PENDING_APPROVAL;
  const applied = status?.state === RiskP.Action_Status_State.APPLIED;
  const target = item.spec?.session || item.spec?.user || actionUserRef(item)?.name;

  return (
    <OverviewHero
      tone={state.tone}
      icon={<Icon size={18} />}
      title={
        <span>
          {describeAction(item.spec)}
          {target && <span className="font-normal text-slate-500"> · {target}</span>}
        </span>
      }
      detail={
        pending
          ? "Waiting for an administrator to approve or reject it."
          : status?.state === RiskP.Action_Status_State.SIMULATED
            ? "Recorded by a report-only Response Policy. It was never applied."
            : undefined
      }
      meta={
        <>
          <TonePill tone={state.tone}>{state.label}</TonePill>
          <TonePill>{actionPolicyRef(item) ? "Response Policy" : "Manual"}</TonePill>
        </>
      }
      meter={
        applied && appliedAt && expiresAt ? (
          <Meter
            label="Restriction time left"
            tone="danger"
            value={remainingPercent(appliedAt, expiresAt) ?? 0}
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
          tone={status.state === RiskP.Action_Status_State.FAILED ? "danger" : "neutral"}
          icon={MessageSquareText}
          title={`${state.label}:`}
        >
          {status.message}
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

export const MainInfo = (props: { item: RiskP.Action }): ResourceMainInfo => {
  const { item } = props;
  const spec = item.spec;
  const status = item.status;
  const state = actionStateMeta(item);
  const restrict = spec?.type.oneofKind === "restrictAccess" ? spec.type.restrictAccess : undefined;

  return {
    header: <ActionHero item={item} />,
    status: { label: state.label, tone: state.tone },
    groupOrder: [
      { title: "Target", icon: Crosshair },
      { title: "Action", icon: Zap },
      { title: "Timeline", icon: Clock3 },
    ],
    items: [
      {
        label: "Response Policy",
        primary: true,
        value: refValue(actionPolicyRef(item)) ?? <MutedValue>Created manually</MutedValue>,
      },
      { label: "User", group: "Target", value: refValue(actionUserRef(item)) },
      { label: "Session", group: "Target", value: refValue(actionSessionRef(item)) },
      {
        label: "Type",
        group: "Action",
        value: spec?.type.oneofKind ? ACTION_META[spec.type.oneofKind].label : undefined,
      },
      {
        label: "Duration",
        group: "Action",
        value: restrict ? formatDuration(restrict.duration, "1h (default)") : undefined,
      },
      {
        label: "Services",
        group: "Action",
        value: restrict
          ? restrict.services.length > 0
            ? restrict.services.join(", ")
            : "Every Service"
          : undefined,
      },
      {
        label: "PolicyTrigger",
        group: "Action",
        hint: "Enforces the restriction",
        value: status?.policyTriggerRef?.name ? (
          <span className="font-mono">{status.policyTriggerRef.name}</span>
        ) : undefined,
      },
      {
        label: "Reason",
        group: "Action",
        span: "full",
        value: spec?.reason || undefined,
      },
      {
        label: "Applied",
        group: "Timeline",
        value: status?.appliedAt ? <TimeAgo rfc3339={status.appliedAt} /> : undefined,
      },
      {
        label: "Expires",
        group: "Timeline",
        value: status?.expiresAt ? <TimeAgo rfc3339={status.expiresAt} /> : undefined,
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
