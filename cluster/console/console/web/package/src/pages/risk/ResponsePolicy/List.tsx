import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import { EFFECT_META, MODE_META } from "../common";
import { describeCondition } from "./rules";

export const LabelComponent = (props: { item: RiskP.ResponsePolicy }) => {
  const spec = props.item.spec;
  const mode = spec?.mode ? MODE_META[spec.mode] : undefined;
  const kinds = (spec?.effects ?? []).map((effect) => effect.type.oneofKind);

  return (
    <ResourceListLabelWrap>
      {spec?.isDisabled && <StatusBadge label="Disabled" tone="neutral" compact />}
      {mode && <StatusBadge label={mode.label} tone={mode.tone} compact />}
      <ResourceListLabel>{describeCondition(spec)}</ResourceListLabel>
      {kinds.map((kind) =>
        kind ? (
          <StatusBadge key={kind} label={EFFECT_META[kind].label} icon={EFFECT_META[kind].icon} compact />
        ) : null,
      )}
    </ResourceListLabelWrap>
  );
};
