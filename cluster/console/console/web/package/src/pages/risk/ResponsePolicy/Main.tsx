import * as RiskP from "@/apis/riskv1/riskv1";
import { ObjectReference } from "@/apis/metav1/metav1";
import {
  MutedValue,
  OverviewHero,
  TonePill,
} from "@/components/ResourceLayout/overview";
import { ResourceMainInfo } from "@/pages/utils/types";
import { CirclePause, Gauge, Users, Workflow, Zap } from "lucide-react";
import {
  ACTION_META,
  Chip,
  Chips,
  MODE_META,
  refValue,
} from "../common";
import {
  DEFAULT_MAX_ACTIONS_PER_HOUR,
  describeAction,
  describeTrigger,
} from "./rules";

const names = (kind: string, values: string[], empty: string) =>
  values.length > 0 ? (
    <Chips>
      {values.map((name) => (
        <span key={name}>
          {refValue(ObjectReference.create({ apiVersion: "core/v1", kind, name }))}
        </span>
      ))}
    </Chips>
  ) : (
    <MutedValue>{empty}</MutedValue>
  );

export const MainInfo = (props: { item: RiskP.ResponsePolicy }): ResourceMainInfo => {
  const spec = props.item.spec;
  const mode = spec?.mode ? MODE_META[spec.mode] : undefined;
  const trigger = spec?.trigger?.type;

  return {
    header: (
      <OverviewHero
        tone={spec?.isDisabled ? "neutral" : (mode?.tone ?? "neutral")}
        icon={spec?.isDisabled ? <CirclePause size={18} /> : <Workflow size={18} />}
        title={spec?.isDisabled ? "Disabled" : (mode?.label ?? "No mode")}
        detail={`${describeTrigger(spec)}: ${(spec?.actions ?? []).map((action) => describeAction(action).toLowerCase()).join(", then ") || "no Action"}.`}
        meta={
          <>
            {mode && <TonePill tone={mode.tone}>{mode.label}</TonePill>}
            {(spec?.actions ?? []).map((action, index) =>
              action.type.oneofKind ? (
                <TonePill key={index} icon={ACTION_META[action.type.oneofKind].icon}>
                  {ACTION_META[action.type.oneofKind].label}
                </TonePill>
              ) : null,
            )}
          </>
        }
      />
    ),
    status: spec?.isDisabled
      ? { label: "Disabled", tone: "neutral" }
      : mode
        ? { label: mode.label, tone: mode.tone }
        : undefined,
    groupOrder: [
      { title: "Trigger", icon: Zap },
      { title: "Scope", icon: Users },
      { title: "Actions", icon: Workflow },
      { title: "Limits", icon: Gauge },
    ],
    items: [
      { label: "When", group: "Trigger", span: "full", value: describeTrigger(spec) },
      {
        label: "Detections",
        group: "Trigger",
        span: "full",
        value:
          trigger?.oneofKind === "signal" ? (
            <Chips>
              {trigger.signal.detections.map((name) => (
                <span key={name}>
                  {refValue(ObjectReference.create({ apiVersion: "risk/v1", kind: "Detection", name }))}
                </span>
              ))}
            </Chips>
          ) : undefined,
      },
      { label: "Users", group: "Scope", value: names("User", spec?.users ?? [], "Everyone") },
      { label: "Groups", group: "Scope", value: names("Group", spec?.groups ?? [], "Any") },
      { label: "Excluded Users", group: "Scope", value: names("User", spec?.excludedUsers ?? [], "None") },
      { label: "Excluded Groups", group: "Scope", value: names("Group", spec?.excludedGroups ?? [], "None") },
      ...(spec?.actions ?? []).map((action, index) => ({
        label: `Action ${index + 1}`,
        group: "Actions",
        span: "full" as const,
        value: (
          <span className="flex flex-col gap-0.5">
            {describeAction(action)}
            {action.reason && <span className="text-micro text-slate-500">{action.reason}</span>}
          </span>
        ),
      })),
      {
        label: "Automatic Actions per hour",
        group: "Limits",
        value:
          spec?.mode === RiskP.ResponsePolicy_Spec_Mode.AUTOMATIC ? (
            <span>
              {(spec.maxActionsPerHour || DEFAULT_MAX_ACTIONS_PER_HOUR).toLocaleString()}
              {!spec.maxActionsPerHour && <span className="text-slate-500"> (default)</span>}
            </span>
          ) : (
            <Chip>Not automatic</Chip>
          ),
      },
    ],
  };
};
