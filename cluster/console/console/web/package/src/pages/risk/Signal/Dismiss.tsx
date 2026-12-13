import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ActionConfirmModal,
  ResourceActionButton,
} from "@/components/ResourceLayout/overview";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { getResourceRef } from "@/utils/pb";
import { useDisclosure } from "@mantine/hooks";
import { useMutation } from "@tanstack/react-query";
import { EyeOff } from "lucide-react";
import * as React from "react";
import { notifyDone, ReasonField, reasonBlocked } from "../actions";
import { invalidateRisk } from "../queries";

const Dismiss = (props: { item: RiskP.Signal }) => {
  const [opened, { open, close }] = useDisclosure(false);
  const [reason, setReason] = React.useState("");

  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientRisk().dismissSignal(
          RiskP.DismissSignalRequest.create({
            signalRef: getResourceRef(props.item),
            reason: reason.trim(),
          }),
        )
      ).response,
    onSuccess: () => {
      close();
      setReason("");
      invalidateRisk(props.item);
      notifyDone("Signal dismissed", "It no longer contributes to any risk.");
    },
    onError,
  });

  if (
    props.item.status?.dismissal ||
    props.item.status?.state === RiskP.Signal_Status_State.RETRACTED
  ) {
    return null;
  }

  return (
    <>
      <ResourceActionButton icon={EyeOff} onClick={open}>
        Dismiss
      </ResourceActionButton>
      <ActionConfirmModal
        opened={opened}
        onClose={close}
        icon={EyeOff}
        title="Dismiss the Signal"
        subtitle={props.item.metadata?.name}
        confirmLabel="Dismiss"
        loading={mutation.isPending}
        disabled={reasonBlocked(reason)}
        onConfirm={() => mutation.mutate()}
      >
        <p className="text-xs leading-5 text-slate-600">
          A dismissed Signal no longer contributes to the risk of its User or
          Session. It is kept for the investigation and cannot be restored.
        </p>
        <ReasonField
          value={reason}
          placeholder="False positive: the office VPN changed its exit country."
          onChange={setReason}
        />
      </ActionConfirmModal>
    </>
  );
};

export default Dismiss;
