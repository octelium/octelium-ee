import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import { CATEGORY_META, SEVERITY_META } from "../common";
import { describeResult } from "./result";
import { detectionRuleRef, detectionUserRef, reviewMeta } from "./shared";

export const LabelComponent = (props: { item: RiskP.Detection }) => {
  const { item } = props;
  const status = item.status;
  const severity = status?.severity ? SEVERITY_META[status.severity] : undefined;
  const category = status?.category ? CATEGORY_META[status.category] : undefined;
  const review = reviewMeta(item);
  const ruleRef = detectionRuleRef(item);
  const userRef = detectionUserRef(item);

  return (
    <ResourceListLabelWrap>
      {severity && <StatusBadge label={severity.label} tone={severity.tone} compact />}
      <StatusBadge label={review.label} tone={review.tone} compact />
      {ruleRef && <ResourceListLabel itemRef={ruleRef} />}
      {userRef && <ResourceListLabel itemRef={userRef} />}
      {!userRef && status?.sourceIP && <ResourceListLabel>{status.sourceIP}</ResourceListLabel>}
      {category && <ResourceListLabel>{category.label}</ResourceListLabel>}
      <ResourceListLabel>{describeResult(status)}</ResourceListLabel>
    </ResourceListLabelWrap>
  );
};
