import * as RiskP from "@/apis/riskv1/riskv1";
import {
  ActionConfirmModal,
  ResourceActionButton,
} from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { getResourceRef } from "@/utils/pb";
import { useMutation } from "@tanstack/react-query";
import { CheckCheck, Eye, RotateCcw, ShieldBan } from "lucide-react";
import * as React from "react";
import { useNavigate } from "react-router";
import { ReasonField, notifyDone, reasonBlocked } from "../actions";
import { DISPOSITION_META } from "../common";
import { RadioCards } from "../edit";
import { invalidateRisk } from "../queries";
import { manualActionYAML } from "../Action/seed";
import { caseUserRef } from "./Main";

type Mode = "acknowledge" | "resolve" | "reopen";

const DISPOSITIONS = [
  RiskP.Case_Status_Disposition.TRUE_POSITIVE,
  RiskP.Case_Status_Disposition.BENIGN_POSITIVE,
  RiskP.Case_Status_Disposition.FALSE_POSITIVE,
  RiskP.Case_Status_Disposition.DUPLICATE,
];

const MODE_META: Record<Mode, { title: string; confirm: string; icon: typeof Eye; text: string }> = {
  acknowledge: {
    title: "Acknowledge the Case",
    confirm: "Acknowledge",
    icon: Eye,
    text: "Tell the other administrators that someone is investigating it. New Signals of the same subject keep joining it.",
  },
  resolve: {
    title: "Resolve the Case",
    confirm: "Resolve",
    icon: CheckCheck,
    text: "Close the investigation. A new Signal of the same subject opens a new Case.",
  },
  reopen: {
    title: "Reopen the Case",
    confirm: "Reopen",
    icon: RotateCcw,
    text: "Open the investigation again. It fails when another Case is already open for the same subject.",
  },
};

const Triage = (props: { item: RiskP.Case }) => {
  const { item } = props;
  const navigate = useNavigate();
  const [mode, setMode] = React.useState<Mode>();
  const [reason, setReason] = React.useState("");
  const [disposition, setDisposition] = React.useState<RiskP.Case_Status_Disposition>();
  const state = item.status?.state;
  const userRef = caseUserRef(item);

  const close = () => {
    setMode(undefined);
    setReason("");
    setDisposition(undefined);
  };

  const mutation = useMutation({
    mutationFn: async (arg: Mode) => {
      const caseRef = getResourceRef(item);
      const client = getClientRisk();
      switch (arg) {
        case "acknowledge":
          return (await client.acknowledgeCase({ caseRef, reason: reason.trim() })).response;
        case "resolve":
          return (
            await client.resolveCase({ caseRef, reason: reason.trim(), disposition: disposition! })
          ).response;
        default:
          return (await client.reopenCase({ caseRef, reason: reason.trim() })).response;
      }
    },
    onSuccess: (_, arg) => {
      close();
      invalidateRisk(item);
      notifyDone(
        arg === "acknowledge" ? "Case acknowledged" : arg === "resolve" ? "Case resolved" : "Case reopened",
      );
    },
    onError,
  });

  const meta = mode ? MODE_META[mode] : undefined;
  const dismisses = disposition ? DISPOSITION_META[disposition].dismisses : false;

  return (
    <>
      {state === RiskP.Case_Status_State.OPEN && (
        <ResourceActionButton icon={Eye} onClick={() => setMode("acknowledge")}>
          Acknowledge
        </ResourceActionButton>
      )}
      {state !== RiskP.Case_Status_State.RESOLVED && (
        <ResourceActionButton tone="primary" icon={CheckCheck} onClick={() => setMode("resolve")}>
          Resolve
        </ResourceActionButton>
      )}
      {state === RiskP.Case_Status_State.RESOLVED && (
        <ResourceActionButton icon={RotateCcw} onClick={() => setMode("reopen")}>
          Reopen
        </ResourceActionButton>
      )}
      {hasRef(userRef) && userRef.name && state !== RiskP.Case_Status_State.RESOLVED && (
        <ResourceActionButton
          tone="danger"
          icon={ShieldBan}
          onClick={() =>
            navigate("/risk/actions/create", {
              state: {
                seedYAML: manualActionYAML({
                  user: userRef.name,
                  reason: `Case ${item.metadata?.name}`,
                }),
              },
            })
          }
        >
          Take action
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
          loading={mutation.isPending}
          disabled={reasonBlocked(reason) || (mode === "resolve" && !disposition)}
          onConfirm={() => mutation.mutate(mode!)}
        >
          <p className="text-xs leading-5 text-slate-600">{meta.text}</p>
          {mode === "resolve" && (
            <div className="@container flex flex-col gap-1.5">
              <span className="text-xs font-semibold text-slate-800">Conclusion</span>
              <RadioCards
                label="Conclusion"
                value={disposition}
                options={DISPOSITIONS.map((value) => ({
                  value,
                  label: DISPOSITION_META[value].label,
                  description: DISPOSITION_META[value].description,
                }))}
                onChange={setDisposition}
              />
              {dismisses && (
                <span className="text-micro leading-4 text-amber-700">
                  Every Signal of the Case is dismissed and stops contributing to any risk.
                </span>
              )}
            </div>
          )}
          <ReasonField value={reason} onChange={setReason} />
        </ActionConfirmModal>
      )}
    </>
  );
};

export default Triage;
