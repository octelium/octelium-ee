import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import { EFFECT_META } from "../common";
import {
  actionPolicyRef,
  actionSessionRef,
  actionStateMeta,
  actionUserRef,
} from "./Main";

export const LabelComponent = (props: { item: RiskP.ResponseAction }) => {
  const { item } = props;
  const state = actionStateMeta(item);
  const kind = item.spec?.effect?.type.oneofKind;
  const userRef = actionUserRef(item);
  const sessionRef = actionSessionRef(item);
  const policyRef = actionPolicyRef(item);

  return (
    <ResourceListLabelWrap>
      <StatusBadge label={state.label} tone={state.tone} compact />
      {kind && (
        <StatusBadge
          label={EFFECT_META[kind].label}
          icon={EFFECT_META[kind].icon}
          compact
        />
      )}
      {userRef && <ResourceListLabel itemRef={userRef} />}
      {sessionRef && <ResourceListLabel itemRef={sessionRef} />}
      {policyRef ? (
        <ResourceListLabel itemRef={policyRef} />
      ) : (
        <ResourceListLabel>Manual</ResourceListLabel>
      )}
    </ResourceListLabelWrap>
  );
};
