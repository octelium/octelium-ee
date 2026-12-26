import * as RiskP from "@/apis/riskv1/riskv1";
import { GetDetectionRuleSummaryResponse } from "@/apis/visibilityv1/risk/vriskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import {
  SummaryItemCount,
  SummaryItemCountWrap,
  SummaryNoItems,
} from "@/components/Summary";
import { getClientVisibilityRisk } from "@/utils/client";
import { useQuery } from "@tanstack/react-query";
import { CirclePause, Crosshair, EyeOff, Flame, FlaskConical, Tag } from "lucide-react";
import {
  getHiddenMode,
  RISK_TARGET_META,
  RULE_META,
  RULE_MODE_META,
  RuleMode,
  SEVERITY_META,
} from "../common";
import { useRiskStatus } from "../queries";
import { findRuleState, getRuleHealth, getRuleKind } from "./rules";

export const LabelComponent = (props: { item: RiskP.DetectionRule }) => {
  const spec = props.item.spec;
  const kind = getRuleKind(spec);
  const severity = spec?.severity ? SEVERITY_META[spec.severity] : undefined;
  const mode = getHiddenMode(spec?.mode);
  const status = useRiskStatus();
  const health = getRuleHealth(spec, findRuleState(status.data, props.item));

  return (
    <ResourceListLabelWrap>
      {health && (
        <StatusBadge label={health.label} tone={health.tone} compact />
      )}
      {mode && <StatusBadge label={mode.label} tone={mode.tone} compact />}
      {severity && (
        <StatusBadge label={severity.label} tone={severity.tone} compact />
      )}
      {kind && (
        <StatusBadge
          label={RULE_META[kind].label}
          icon={RULE_META[kind].icon}
          compact
        />
      )}
      <ResourceListLabel>
        {spec?.risk?.target
          ? `${RISK_TARGET_META[spec.risk.target]?.label} risk`
          : "No risk"}
      </ResourceListLabel>
      {spec?.mitreTechniqueIDs.map((id) => (
        <ResourceListLabel key={id}>{id}</ResourceListLabel>
      ))}
    </ResourceListLabelWrap>
  );
};

const DoSummary = ({ resp }: { resp: GetDetectionRuleSummaryResponse }) => (
  <SummaryItemCountWrap>
    <SummaryItemCount count={resp.totalNumber} to="/risk/rules">
      Total
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalDisabled}
      to="/risk/rules?isDisabled=true"
      icon={CirclePause}
    >
      Disabled
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalSignal}
      to="/risk/rules?mode=SIGNAL"
      icon={EyeOff}
    >
      {RULE_MODE_META[RuleMode.SIGNAL].label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalTest}
      to="/risk/rules?mode=TEST"
      icon={FlaskConical}
    >
      {RULE_MODE_META[RuleMode.TEST].label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalSeverityCritical}
      to="/risk/rules?severity=CRITICAL"
      icon={Flame}
    >
      Critical
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalThreshold}
      to="/risk/rules?type=THRESHOLD"
      icon={RULE_META.threshold.icon}
    >
      {RULE_META.threshold.label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalNewValue}
      to="/risk/rules?type=NEW_VALUE"
      icon={RULE_META.newValue.icon}
    >
      {RULE_META.newValue.label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalSequence}
      to="/risk/rules?type=SEQUENCE"
      icon={RULE_META.sequence.icon}
    >
      {RULE_META.sequence.label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalImpossibleTravel}
      to="/risk/rules?type=IMPOSSIBLE_TRAVEL"
      icon={RULE_META.impossibleTravel.icon}
    >
      {RULE_META.impossibleTravel.label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalNoTarget}
      to="/risk/rules?hasNoTarget=true"
      icon={Crosshair}
    >
      Raise no risk
    </SummaryItemCount>
    <SummaryItemCount count={resp.totalMitreTechnique} icon={Tag}>
      Techniques
    </SummaryItemCount>
  </SummaryItemCountWrap>
);

export const Summary = (props: { showNoItems?: boolean }) => {
  const qry = useQuery({
    queryKey: ["visibility", "risk", "summary", "DetectionRule"],
    queryFn: async () =>
      (await getClientVisibilityRisk().getDetectionRuleSummary({})).response,
  });
  if (!qry.isSuccess || !qry.data) return null;

  return (
    <div>
      {qry.data.totalNumber > 0 && <DoSummary resp={qry.data} />}
      {qry.data.totalNumber === 0 && props.showNoItems && <SummaryNoItems />}
    </div>
  );
};
