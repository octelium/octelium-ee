import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import {
  CATEGORY_META,
  RISK_TARGET_META,
  RULE_META,
  SEVERITY_META,
} from "../common";
import { getRuleKind } from "./rules";

export const LabelComponent = (props: { item: RiskP.DetectionRule }) => {
  const spec = props.item.spec;
  const kind = getRuleKind(spec);
  const severity = spec?.severity ? SEVERITY_META[spec.severity] : undefined;
  const category = spec?.category ? CATEGORY_META[spec.category] : undefined;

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
      {category && <ResourceListLabel>{category.label}</ResourceListLabel>}
      <ResourceListLabel>
        {spec?.risk
          ? `${RISK_TARGET_META[spec.risk.target]?.label} risk`
          : "Report only"}
      </ResourceListLabel>
    </ResourceListLabelWrap>
  );
};
