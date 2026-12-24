import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import { getHiddenMode, SEVERITY_META } from "../common";
import { describeResult } from "./result";
import {
  detectionRuleRef,
  detectionUserRef,
  stateMeta,
  triageMeta,
} from "./shared";

export const LabelComponent = (props: { item: RiskP.Detection }) => {
  const { item } = props;
  const status = item.status;
  const severity = status?.severity ? SEVERITY_META[status.severity] : undefined;
  const triage = triageMeta(item);
  const state = stateMeta(item);
  const mode = getHiddenMode(status?.mode);
  const ruleRef = detectionRuleRef(item);
  const userRef = detectionUserRef(item);

  return (
    <ResourceListLabelWrap>
      {severity && <StatusBadge label={severity.label} tone={severity.tone} compact />}
      {mode && <StatusBadge label={mode.label} tone={mode.tone} compact />}
      <StatusBadge label={state.label} tone={state.tone} compact />
      <StatusBadge label={triage.label} tone={triage.tone} compact />
      {ruleRef && <ResourceListLabel itemRef={ruleRef} />}
      {userRef && <ResourceListLabel itemRef={userRef} />}
      <ResourceListLabel>{describeResult(status)}</ResourceListLabel>
      {status?.mitreTechniqueIDs.map((id) => (
        <ResourceListLabel key={id}>{id}</ResourceListLabel>
      ))}
    </ResourceListLabelWrap>
  );
};
