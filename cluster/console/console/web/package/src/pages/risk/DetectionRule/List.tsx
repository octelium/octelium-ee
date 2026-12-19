import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import {
  RISK_TARGET_META,
  RULE_META,
  SEVERITY_META,
} from "../common";
import { getRuleKind } from "./rules";

export const LabelComponent = (props: { item: RiskP.DetectionRule }) => {
  const spec = props.item.spec;
  const kind = getRuleKind(spec);
  const severity = spec?.severity ? SEVERITY_META[spec.severity] : undefined;

  return (
    <ResourceListLabelWrap>
      {spec?.isDisabled && (
        <StatusBadge label="Disabled" tone="neutral" compact />
      )}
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
