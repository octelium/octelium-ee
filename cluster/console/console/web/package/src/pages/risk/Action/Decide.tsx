import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ActionConfirmModal,
  ResourceActionButton,
} from "@/components/ResourceLayout/overview";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { getResourceRef } from "@/utils/pb";
import { useMutation } from "@tanstack/react-query";
import { Check, Undo2, X } from "lucide-react";
import * as React from "react";
import { notifyDone, ReasonField, reasonBlocked } from "../actions";
import { invalidateRisk } from "../queries";
import { describeAction } from "../ResponsePolicy/rules";

type Decision = "approve" | "reject" | "revert";

const DECISION_META: Record<
  Decision,
  { title: string; confirm: string; icon: typeof Check; text: string; done: string; danger?: boolean }
> = {
  approve: {
    title: "Approve the Action",
    confirm: "Approve and apply",
    icon: Check,
    text: "The Action is applied at once.",
    done: "Action approved",
    danger: true,
  },
  reject: {
    title: "Reject the Action",
    confirm: "Reject",
    icon: X,
    text: "The Action is never applied.",
    done: "Action rejected",
  },
  revert: {
    title: "Revert the Action",
    confirm: "Revert",
    icon: Undo2,
    text: "The restriction is lifted and the target can access the Services again.",
    done: "Action reverted",
  },
};

const Decide = (props: { item: RiskP.Action }) => {
  const { item } = props;
  const [decision, setDecision] = React.useState<Decision>();
  const [reason, setReason] = React.useState("");
  const state = item.status?.state;

  const close = () => {
    setDecision(undefined);
    setReason("");
  };

  const mutation = useMutation({
    mutationFn: async (arg: Decision) => {
      const actionRef = getResourceRef(item);
      const client = getClientRisk();
      switch (arg) {
        case "approve":
          return (await client.approveAction({ actionRef })).response;
        case "reject":
          return (await client.rejectAction({ actionRef, reason: reason.trim() })).response;
        default:
          return (await client.revertAction({ actionRef, reason: reason.trim() })).response;
      }
    },
    onSuccess: (_, arg) => {
      close();
      invalidateRisk(item);
      notifyDone(DECISION_META[arg].done);
    },
    onError,
  });

  const meta = decision ? DECISION_META[decision] : undefined;

  return (
    <>
      {state === RiskP.Action_Status_State.PENDING_APPROVAL && (
        <>
          <ResourceActionButton tone="primary" icon={Check} onClick={() => setDecision("approve")}>
            Approve
          </ResourceActionButton>
          <ResourceActionButton icon={X} onClick={() => setDecision("reject")}>
            Reject
          </ResourceActionButton>
        </>
      )}
      {state === RiskP.Action_Status_State.APPLIED && (
        <ResourceActionButton tone="danger" icon={Undo2} onClick={() => setDecision("revert")}>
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
            <span className="font-semibold text-slate-800">{describeAction(item.spec)}</span>
            {item.spec?.session || item.spec?.user ? ` for ${item.spec.session || item.spec.user}` : ""}.{" "}
            {meta.text}
          </p>
          {decision !== "approve" && <ReasonField value={reason} onChange={setReason} />}
        </ActionConfirmModal>
      )}
    </>
  );
};

export default Decide;
