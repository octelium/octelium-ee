import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import {
  CASE_STATE_META,
  categoryLabel,
  DISPOSITION_META,
  plural,
  SEVERITY_META,
} from "../common";
import { caseUserRef } from "./Main";

export const LabelComponent = (props: { item: RiskP.Case }) => {
  const status = props.item.status;
  const state = CASE_STATE_META[status?.state ?? 0];
  const severity = status?.severity ? SEVERITY_META[status.severity] : undefined;
  const userRef = caseUserRef(props.item);

  return (
    <ResourceListLabelWrap>
      {state && <StatusBadge label={state.label} tone={state.tone} compact />}
      {severity && <StatusBadge label={severity.label} tone={severity.tone} compact />}
      {status?.disposition ? (
        <ResourceListLabel>{DISPOSITION_META[status.disposition]?.label}</ResourceListLabel>
      ) : null}
      {userRef ? (
        <ResourceListLabel itemRef={userRef} />
      ) : (
        status?.sourceIP && <ResourceListLabel>{status.sourceIP}</ResourceListLabel>
      )}
      <ResourceListLabel>{plural(status?.signalCount ?? 0, "Signal")}</ResourceListLabel>
      {(status?.categories ?? []).map((category) => (
        <ResourceListLabel key={category}>{categoryLabel(category)}</ResourceListLabel>
      ))}
    </ResourceListLabelWrap>
  );
};
