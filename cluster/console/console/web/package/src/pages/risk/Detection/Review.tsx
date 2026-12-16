import * as RiskP from "@/apis/riskv1/riskv1";
import { ResourceActionButton } from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import { getResourceRef } from "@/utils/pb";
import { Ban, CheckCheck, Eye, RotateCcw, ShieldBan } from "lucide-react";
import * as React from "react";
import { useNavigate } from "react-router";
import { REVIEW_META, ReviewState } from "../common";
import { getExceptionFilter } from "../DetectionRule/filter";
import { responseActionYAML } from "../ResponseAction/seed";
import { ReviewModal, useReviewDetections } from "./ReviewModal";
import {
  detectionRuleRef,
  detectionSessionRef,
  detectionUserRef,
} from "./shared";

const Review = (props: { item: RiskP.Detection }) => {
  const { item } = props;
  const navigate = useNavigate();
  const [reviewing, setReviewing] = React.useState(false);
  const mutation = useReviewDetections();
  const state = item.status?.review?.state || ReviewState.OPEN;
  const meta = REVIEW_META[state];
  const ruleRef = detectionRuleRef(item);
  const userRef = detectionUserRef(item);
  const entityRef = hasRef(userRef) ? userRef : detectionSessionRef(item);
  const exception = getExceptionFilter(item);

  return (
    <>
      {state === ReviewState.OPEN && (
        <ResourceActionButton
          icon={Eye}
          loading={mutation.isPending}
          onClick={() =>
            mutation.mutate({ items: [item], state: ReviewState.ACKNOWLEDGED })
          }
        >
          Acknowledge
        </ResourceActionButton>
      )}
      {!meta.isFinal && (
        <ResourceActionButton
          tone="primary"
          icon={CheckCheck}
          onClick={() => setReviewing(true)}
        >
          Review
        </ResourceActionButton>
      )}
      {meta.isFinal && (
        <ResourceActionButton
          icon={RotateCcw}
          loading={mutation.isPending}
          onClick={() =>
            mutation.mutate({ items: [item], state: ReviewState.OPEN })
          }
        >
          Reopen
        </ResourceActionButton>
      )}
      {meta.dismisses && ruleRef?.name && exception && (
        <ResourceActionButton
          icon={Ban}
          title="Stop raising such Detections"
          onClick={() =>
            navigate(`/risk/rules/${ruleRef.name}/edit`, {
              state: {
                detectionRuleUID: ruleRef.uid,
                exceptionJSON: RiskP.DetectionRule_Spec_Exception.toJsonString(
                  RiskP.DetectionRule_Spec_Exception.create({
                    filter: exception,
                    description:
                      item.status?.review?.reason ||
                      `From ${item.metadata?.name}`,
                  }),
                ),
              },
            })
          }
        >
          Add exception
        </ResourceActionButton>
      )}
      {hasRef(entityRef) && !meta.dismisses && (
        <ResourceActionButton
          tone="danger"
          icon={ShieldBan}
          onClick={() =>
            navigate("/risk/responses/create", {
              state: {
                seedYAML: responseActionYAML({
                  entityRef,
                  reason: `Detection ${item.metadata?.name}`,
                  detectionRefs: [getResourceRef(item)],
                }),
                returnTo: `/risk/detections/${item.metadata?.name}`,
              },
            })
          }
        >
          Respond
        </ResourceActionButton>
      )}
      {reviewing && (
        <ReviewModal items={[item]} onClose={() => setReviewing(false)} />
      )}
    </>
  );
};

export default Review;
