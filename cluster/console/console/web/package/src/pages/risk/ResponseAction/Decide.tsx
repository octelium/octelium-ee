import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ActionConfirmModal,
  ResourceActionButton,
} from "@/components/ResourceLayout/overview";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { getResourceRef } from "@/utils/pb";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { useMutation } from "@tanstack/react-query";
import { Check, Undo2, X } from "lucide-react";
import * as React from "react";
import { notifyDone, ReasonField, reasonBlocked } from "../actions";
import { STEP_UP_DENIED_TEXT } from "../common";
import { invalidateRisk } from "../queries";
import { describeAction } from "../ResponsePolicy/rules";

type Decision = "approve" | "reject" | "revert";

const DECISION_META: Record<
  Decision,
  {
    title: string;
    confirm: string;
    icon: typeof Check;
    text: string;
    done: string;
    danger?: boolean;
  }
> = {
  approve: {
    title: "Approve the Response Action",
    confirm: "Approve and apply",
    icon: Check,
    text: "It is applied within moments.",
    done: "Response Action approved. It is being applied",
    danger: true,
  },
  reject: {
    title: "Reject the Response Action",
    confirm: "Reject",
    icon: X,
    text: "It is never applied.",
    done: "Response Action rejected",
  },
  revert: {
    title: "Revert the Response Action",
    confirm: "Revert",
    icon: Undo2,
    text: "The restriction of this Response Action is lifted. Any other restriction stays in place.",
    done: "Revert requested. The restriction is being lifted",
  },
};

const Decide = (props: { item: RiskP.ResponseAction }) => {
  const { item } = props;
  const [decision, setDecision] = React.useState<Decision>();
  const [actionRef, setActionRef] = React.useState<ObjectReference>();
  const [reason, setReason] = React.useState("");
  const state = item.status?.state;

  const open = (arg: Decision) => {
    setDecision(arg);
    setActionRef(
      ObjectReference.create({
        ...getResourceRef(item),
        resourceVersion: item.metadata?.resourceVersion,
      }),
    );
  };

  const close = () => {
    setDecision(undefined);
    setActionRef(undefined);
    setReason("");
  };

  const mutation = useMutation({
    mutationFn: async (arg: Decision) => {
      const req = {
        responseActionRef: actionRef,
        reason: reason.trim(),
      };
      const client = getClientRisk();
      switch (arg) {
        case "approve":
          return (await client.approveResponseAction(req)).response;
        case "reject":
          return (await client.rejectResponseAction(req)).response;
        default:
          return (await client.revertResponseAction(req)).response;
      }
    },
    onSuccess: (_, arg) => {
      close();
      invalidateRisk(item);
      notifyDone(DECISION_META[arg].done);
    },
    onError: (err) => {
      onError(err as RpcError);
      invalidateRisk(item);
    },
  });

  const meta = decision ? DECISION_META[decision] : undefined;
  const target = item.spec?.entityRef?.name;

  return (
    <>
      {state === RiskP.ResponseAction_Status_State.PENDING_APPROVAL && (
        <>
          <ResourceActionButton
            tone="primary"
            icon={Check}
            onClick={() => open("approve")}
          >
            Approve
          </ResourceActionButton>
          <ResourceActionButton icon={X} onClick={() => open("reject")}>
            Reject
          </ResourceActionButton>
        </>
      )}
      {state === RiskP.ResponseAction_Status_State.APPLIED && (
        <ResourceActionButton
          tone="danger"
          icon={Undo2}
          onClick={() => open("revert")}
        >
          Revert
        </ResourceActionButton>
      )}
      {meta && (
        <ActionConfirmModal
          opened
          onClose={close}
          icon={meta.icon}
          title={meta.title}
          subtitle={item.metadata?.name}
          confirmLabel={meta.confirm}
          danger={meta.danger}
          loading={mutation.isPending}
          disabled={reasonBlocked(reason)}
          onConfirm={() => mutation.mutate(decision!)}
        >
          <p className="text-xs leading-5 text-slate-600">
            <span className="font-semibold text-slate-800">
              {describeAction(item.spec)}
            </span>
            {target ? ` for ${target}` : ""}. {meta.text}
            {decision === "approve" &&
              item.spec?.effect?.type.oneofKind === "requireStepUp" &&
              ` ${STEP_UP_DENIED_TEXT}`}
          </p>
          <ReasonField value={reason} onChange={setReason} />
        </ActionConfirmModal>
      )}
    </>
  );
};

export default Decide;
