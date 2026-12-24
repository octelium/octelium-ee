import * as RiskP from "@/apis/riskv1/riskv1";
import * as VisibilityRiskP from "@/apis/visibilityv1/risk/vriskv1";
import type { ResourceListFilter } from "@/components/ResourceLayout/ListFilters";
import {
  ACTION_STATE_META,
  ACTION_STATES,
  EFFECT_META,
  MODE_META,
  RISK_TARGET_META,
  RULE_META,
  RULE_MODE_META,
  RULE_MODES,
  RuleMode,
  SEVERITIES,
  SEVERITY_META,
} from "./common";

export type RiskListKind = "DetectionRule" | "ResponsePolicy" | "ResponseAction";

const { EffectType, ListDetectionRuleOptions_Type: RuleType } = VisibilityRiskP;
const EntityKind = RiskP.EntityRisk_Kind;
const Mode = RiskP.ResponsePolicy_Spec_Mode;

const severity: ResourceListFilter = {
  key: "severity",
  label: "Severity",
  options: SEVERITIES.map((value) => ({
    value: RiskP.Severity[value],
    label: SEVERITY_META[value].label,
  })),
};

const effectType: ResourceListFilter = {
  key: "effectType",
  label: "Effect",
  options: [
    {
      value: EffectType[EffectType.RESTRICT_ACCESS],
      label: EFFECT_META.restrictAccess.label,
    },
    {
      value: EffectType[EffectType.REVOKE_SESSIONS],
      label: EFFECT_META.revokeSessions.label,
    },
    {
      value: EffectType[EffectType.REQUIRE_REAUTHENTICATION],
      label: EFFECT_META.requireReauthentication.label,
    },
  ],
};

const getTarget = (label: string): ResourceListFilter => ({
  key: "target",
  label,
  options: [EntityKind.USER, EntityKind.SESSION].map((value) => ({
    value: EntityKind[value],
    label: RISK_TARGET_META[value].label,
  })),
});

const filters: Record<RiskListKind, ResourceListFilter[]> = {
  DetectionRule: [
    {
      key: "type",
      label: "Rule",
      options: [
        {
          value: RuleType[RuleType.THRESHOLD],
          label: RULE_META.threshold.label,
        },
        {
          value: RuleType[RuleType.NEW_VALUE],
          label: RULE_META.newValue.label,
        },
        {
          value: RuleType[RuleType.SEQUENCE],
          label: RULE_META.sequence.label,
        },
        {
          value: RuleType[RuleType.IMPOSSIBLE_TRAVEL],
          label: RULE_META.impossibleTravel.label,
        },
      ],
    },
    {
      key: "mode",
      label: "Mode",
      options: RULE_MODES.map((value) => ({
        value: RuleMode[value],
        label: RULE_MODE_META[value].label,
      })),
    },
    severity,
    getTarget("Risk target"),
    { key: "isEnabled", label: "Enabled Detection Rules" },
    { key: "isDisabled", label: "Disabled Detection Rules" },
    { key: "hasNoTarget", label: "Raising no risk" },
    { key: "hasNoMitreTechnique", label: "No ATT&CK technique" },
  ],
  ResponsePolicy: [
    {
      key: "mode",
      label: "Mode",
      options: [Mode.REPORT_ONLY, Mode.REQUIRE_APPROVAL, Mode.AUTOMATIC].map(
        (value) => ({ value: Mode[value], label: MODE_META[value].label }),
      ),
    },
    effectType,
    getTarget("Target"),
    { key: "isEnabled", label: "Enabled Response Policies" },
    { key: "isDisabled", label: "Disabled Response Policies" },
  ],
  ResponseAction: [
    {
      key: "state",
      label: "State",
      options: ACTION_STATES.map((value) => ({
        value: RiskP.ResponseAction_Status_State[value],
        label: ACTION_STATE_META[value].label,
      })),
    },
    effectType,
    severity,
    {
      key: "origin",
      label: "Created by",
      options: [
        { value: "RESPONSE_POLICY", label: "A Response Policy" },
        { value: "USER", label: "A User" },
      ],
    },
    getTarget("Target"),
    { key: "wasApplied", label: "Applied at some point" },
    { key: "isApprovalExpiringSoon", label: "Approval expiring within an hour" },
  ],
};

export const getRiskListFilters = (kind: string): ResourceListFilter[] =>
  filters[kind as RiskListKind] ?? [];
