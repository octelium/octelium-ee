import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import { CATEGORY_META, SEVERITY_META } from "../common";
import {
  formatMeasure,
  measureLabel,
  signalDetectionRef,
  signalStateMeta,
  signalUserRef,
} from "./shared";

export const LabelComponent = (props: { item: RiskP.Signal }) => {
  const { item } = props;
  const spec = item.spec;
  const severity = spec?.severity ? SEVERITY_META[spec.severity] : undefined;
  const category = spec?.category ? CATEGORY_META[spec.category] : undefined;
  const state = signalStateMeta(item);
  const detectionRef = signalDetectionRef(item);
  const userRef = signalUserRef(item);
  const measure = spec?.measures[0];

  return (
    <ResourceListLabelWrap>
      {severity && <StatusBadge label={severity.label} tone={severity.tone} compact />}
      {state.label !== "Active" && <StatusBadge label={state.label} tone={state.tone} compact />}
      {detectionRef && <ResourceListLabel itemRef={detectionRef} />}
      {userRef && <ResourceListLabel itemRef={userRef} />}
      {!userRef && spec?.sourceIP && <ResourceListLabel>{spec.sourceIP}</ResourceListLabel>}
      {category && <ResourceListLabel>{category.label}</ResourceListLabel>}
      {measure && (
        <ResourceListLabel>
          {measureLabel(measure.name)} {formatMeasure(measure)}
        </ResourceListLabel>
      )}
    </ResourceListLabelWrap>
  );
};
