import * as RiskP from "@/apis/riskv1/riskv1";
import {
  MutedValue,
  OverviewHero,
  OverviewNotice,
  TonePill,
} from "@/components/ResourceLayout/overview";
import { ResourceMainInfo } from "@/pages/utils/types";
import {
  AlertTriangle,
  CirclePause,
  Code2,
  Gauge,
  UserRound,
  Workflow,
  Zap,
} from "lucide-react";
import { Chip, Chips, EFFECT_META, MODE_META, refValue, severityLabel, withKind } from "../common";
import { useRiskStatus } from "../queries";
import { ConditionView } from "./ConditionView";
import {
  DEFAULT_MAX_ACTIONS_PER_HOUR,
  describeEffect,
  describeTrigger,
} from "./rules";

export const findPolicyState = (
  status: RiskP.GetStatusResponse | undefined,
  item: RiskP.ResponsePolicy,
) =>
  status?.responsePolicies.find((state) =>
    state.responsePolicyRef?.uid
      ? state.responsePolicyRef.uid === item.metadata?.uid
      : state.responsePolicyRef?.name === item.metadata?.name,
  );

export const MainInfo = (props: { item: RiskP.ResponsePolicy }): ResourceMainInfo => {
  const spec = props.item.spec;
  const mode = spec?.mode ? MODE_META[spec.mode] : undefined;
  const trigger = spec?.trigger?.type;
  const effects = spec?.effects ?? [];
  const status = useRiskStatus();
  const lastError = findPolicyState(status.data, props.item)?.lastError;

  return {
    header: (
      <OverviewHero
        tone={spec?.isDisabled ? "neutral" : lastError ? "danger" : (mode?.tone ?? "neutral")}
        icon={spec?.isDisabled ? <CirclePause size={18} /> : <Workflow size={18} />}
        title={spec?.isDisabled ? "Disabled" : (mode?.label ?? "No mode")}
        detail={`${describeTrigger(spec)}: ${effects.map((effect) => describeEffect(effect, spec?.target).toLowerCase()).join(", ") || "no effect"}.`}
        meta={effects.map((effect, index) =>
          effect.type.oneofKind ? (
            <TonePill key={index} icon={EFFECT_META[effect.type.oneofKind].icon}>
              {EFFECT_META[effect.type.oneofKind].label}
            </TonePill>
          ) : null,
        )}
      >
        {lastError && (
          <OverviewNotice tone="danger" icon={AlertTriangle} title="Last evaluation failed.">
            {lastError}
          </OverviewNotice>
        )}
      </OverviewHero>
    ),
    status: spec?.isDisabled
      ? { label: "Disabled", tone: "neutral" }
      : lastError
        ? { label: "Failing", tone: "danger" }
        : mode
          ? { label: mode.label, tone: mode.tone }
          : undefined,
    groupOrder: [
      { title: "Trigger", icon: Zap },
      { title: "Condition", icon: Code2 },
      { title: "Response", icon: UserRound },
      { title: "Limits", icon: Gauge },
    ],
    items: [
      { label: "When", group: "Trigger", span: "full", value: describeTrigger(spec) },
      ...(trigger?.oneofKind === "detection"
        ? [
            {
              label: "Detection Rules",
              group: "Trigger",
              value:
                !trigger.detection.allDetectionRules &&
                trigger.detection.detectionRuleRefs.length > 0 ? (
                  <Chips>
                    {trigger.detection.detectionRuleRefs.map((ref) => (
                      <span key={ref.uid || ref.name}>
                        {refValue(withKind(ref, "risk/v1", "DetectionRule"))}
                      </span>
                    ))}
                  </Chips>
                ) : (
                  <MutedValue>
                    {trigger.detection.allDetectionRules ? "Any Detection Rule" : "None"}
                  </MutedValue>
                ),
            },
            {
              label: "Lowest severity",
              group: "Trigger",
              value: trigger.detection.minSeverity
                ? severityLabel(trigger.detection.minSeverity)
                : "Any",
            },
          ]
        : []),
      {
        label: "Only if",
        group: "Condition",
        layout: "stacked",
        span: "full",
        value: spec?.condition ? (
          <ConditionView condition={spec.condition} />
        ) : (
          <MutedValue>Always</MutedValue>
        ),
      },
      {
        label: "Acts on",
        group: "Response",
        value:
          spec?.target === RiskP.EntityRisk_Kind.SESSION ? "Only the Session" : "The User",
      },
      ...effects.map((effect, index) => ({
        label: effects.length > 1 ? `Effect ${index + 1}` : "Effect",
        group: "Response",
        value: describeEffect(effect, spec?.target),
      })),
      {
        label: "Automatic Response Actions per hour",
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
