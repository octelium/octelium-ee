import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { ActionConfirmModal } from "@/components/ResourceLayout/overview";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { invalidateResource } from "@/utils/pb";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { useMutation } from "@tanstack/react-query";
import { CheckCheck } from "lucide-react";
import * as React from "react";
import { notifyDone, ReasonField, reasonBlocked } from "../actions";
import { plural, REVIEW_META, REVIEW_STATES, ReviewState } from "../common";
import { RadioCards } from "../edit";
import { invalidateRisk } from "../queries";

export const MAX_REVIEW = 100;

export const useReviewDetections = (onDone?: () => void) =>
  useMutation({
    mutationFn: async (arg: {
      items: RiskP.Detection[];
      state: RiskP.Detection_Status_Review_State;
      reason?: string;
    }) =>
      (
        await getClientRisk().reviewDetection(
          RiskP.ReviewDetectionRequest.create({
            detectionRefs: arg.items.map((item) =>
              ObjectReference.create({
                apiVersion: "risk/v1",
                kind: "Detection",
                uid: item.metadata?.uid,
                resourceVersion: item.metadata?.resourceVersion,
              }),
            ),
            state: arg.state,
            reason: arg.reason?.trim() ?? "",
          }),
        )
      ).response,
    onSuccess: (_, arg) => {
      invalidateRisk(arg.items[0]);
      arg.items.slice(1).forEach(invalidateResource);
      notifyDone(
        arg.state === ReviewState.OPEN
          ? `${plural(arg.items.length, "Detection")} reopened`
          : `${plural(arg.items.length, "Detection")} marked as ${REVIEW_META[arg.state].label.toLowerCase()}`,
      );
      onDone?.();
    },
    onError: (err) => {
      onError(err as RpcError);
      invalidateRisk();
    },
  });

export const ReviewModal = (props: {
  items: RiskP.Detection[];
  onClose: () => void;
  onDone?: () => void;
}) => {
  const [items] = React.useState(props.items);
  const [state, setState] =
    React.useState<RiskP.Detection_Status_Review_State>();
  const [reason, setReason] = React.useState("");
  const mutation = useReviewDetections(() => {
    props.onClose();
    props.onDone?.();
  });
  const current =
    items.length === 1 ? items[0].status?.review?.state : undefined;

  return (
    <ActionConfirmModal
      opened
      onClose={props.onClose}
      icon={CheckCheck}
      title={
        items.length === 1
          ? "Review the Detection"
          : `Review ${items.length} Detections`
      }
      subtitle={items.length === 1 ? items[0].metadata?.name : undefined}
      confirmLabel="Save review"
      loading={mutation.isPending}
      disabled={!state || reasonBlocked(reason)}
      onConfirm={() =>
        mutation.mutate(
          { items, state: state!, reason },
          {
            onError: (err) => {
              if ((err as RpcError).code === "FAILED_PRECONDITION")
                props.onClose();
            },
          },
        )
      }
    >
      <div className="@container flex flex-col gap-2">
        <RadioCards
          label="Conclusion"
          value={state}
          options={REVIEW_STATES.filter(
            (value) => value !== ReviewState.OPEN && value !== current,
          ).map((value) => ({
            value,
            label: REVIEW_META[value].label,
            description: REVIEW_META[value].description,
          }))}
          onChange={setState}
        />
        {state && REVIEW_META[state].dismisses && (
          <span className="text-micro leading-4 text-amber-700">
            {items.length === 1
              ? "It no longer raises"
              : "They no longer raise"}{" "}
            any risk.
          </span>
        )}
      </div>
      <ReasonField
        value={reason}
        placeholder="The office VPN changed its exit country."
        onChange={setReason}
      />
    </ActionConfirmModal>
  );
};
