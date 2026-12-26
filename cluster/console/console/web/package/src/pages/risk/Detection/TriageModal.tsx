import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { ActionConfirmModal } from "@/components/ResourceLayout/overview";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { invalidateResource } from "@/utils/pb";
import { Checkbox } from "@mantine/core";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { useMutation } from "@tanstack/react-query";
import { ClipboardCheck } from "lucide-react";
import * as React from "react";
import { notifyDone, ReasonField, reasonBlocked } from "../actions";
import {
  plural,
  TRIAGE_STATUS_META,
  TRIAGE_STATUSES,
  TriageStatus,
  Verdict,
  VERDICT_META,
  VERDICTS,
} from "../common";
import { RadioCards } from "../edit";
import { invalidateRisk } from "../queries";
import { toRef } from "../refs";

export const MAX_TRIAGE = 100;

export type TriageChange = {
  status?: RiskP.Detection_Status_Triage_Status;
  verdict?: RiskP.Detection_Status_Triage_Verdict;
  assigneeRef?: ObjectReference;
  unassign?: boolean;
  reason?: string;
};

export const toDetectionRef = (item: RiskP.Detection) =>
  ObjectReference.create({
    apiVersion: "risk/v1",
    kind: "Detection",
    uid: item.metadata?.uid,
    resourceVersion: item.metadata?.resourceVersion,
  });

const doneText = (count: number, change: TriageChange) => {
  const what = plural(count, "Detection");
  switch (change.status) {
    case TriageStatus.OPEN:
      return `${what} reopened`;
    case TriageStatus.INVESTIGATING:
      return `${what} under investigation`;
    case TriageStatus.CLOSED:
      return `${what} closed`;
    default:
      return change.assigneeRef
        ? `${what} assigned to ${change.assigneeRef.name}`
        : change.unassign
          ? `${what} unassigned`
          : `${what} updated`;
  }
};

export const useTriageDetections = (onDone?: () => void) =>
  useMutation({
    mutationFn: async (arg: {
      items: RiskP.Detection[];
      change: TriageChange;
    }) =>
      (
        await getClientRisk().triageDetection(
          RiskP.TriageDetectionRequest.create({
            detectionRefs: arg.items.map(toDetectionRef),
            status: arg.change.status,
            verdict: arg.change.verdict,
            assigneeRef: arg.change.assigneeRef,
            unassign: arg.change.unassign,
            reason: arg.change.reason?.trim() ?? "",
          }),
        )
      ).response,
    onSuccess: (_, arg) => {
      notifyDone(doneText(arg.items.length, arg.change));
      onDone?.();
    },
    onError: (err) => onError(err as RpcError),
    onSettled: (_, __, arg) => {
      invalidateRisk(arg.items[0]);
      arg.items.slice(1).forEach(invalidateResource);
    },
  });

export const triageIssues = (
  items: RiskP.Detection[],
  change: TriageChange,
): string[] => {
  const issues: string[] = [];
  if (
    !change.status &&
    !change.verdict &&
    !change.assigneeRef &&
    !change.unassign
  ) {
    issues.push("Change the status, the verdict or the assignee");
  }
  if (
    change.verdict &&
    VERDICT_META[change.verdict]?.isClosing &&
    change.status !== TriageStatus.CLOSED
  ) {
    issues.push("This verdict closes the Detections");
  }
  if (
    change.status === TriageStatus.CLOSED &&
    !change.verdict &&
    !items.every((item) => item.status?.triage?.verdict)
  ) {
    issues.push("Choose a verdict to close the Detections");
  }
  if (reasonRequired(items, change) && !change.reason?.trim()) {
    issues.push("Explain why");
  }
  return issues;
};

export const reasonRequired = (
  items: RiskP.Detection[],
  change: TriageChange,
) =>
  change.status === TriageStatus.CLOSED ||
  (!!change.verdict &&
    items.some(
      (item) =>
        item.status?.triage?.status === TriageStatus.CLOSED &&
        item.status.triage.verdict !== change.verdict,
    ));

export const TriageModal = (props: {
  items: RiskP.Detection[];
  status?: RiskP.Detection_Status_Triage_Status;
  onClose: () => void;
  onDone?: () => void;
}) => {
  const [items] = React.useState(props.items);
  const [change, setChange] = React.useState<TriageChange>({
    status: props.status,
  });
  const mutation = useTriageDetections(() => {
    props.onClose();
    props.onDone?.();
  });
  const set = (patch: Partial<TriageChange>) =>
    setChange((prev) => ({ ...prev, ...patch }));
  const single = items.length === 1 ? items[0].status?.triage : undefined;
  const isClosing = change.status === TriageStatus.CLOSED;
  const isThreat =
    (change.verdict || single?.verdict) === Verdict.TRUE_POSITIVE;
  const required = reasonRequired(items, change);
  const issues = triageIssues(items, change);

  return (
    <ActionConfirmModal
      opened
      onClose={props.onClose}
      icon={ClipboardCheck}
      title={
        items.length === 1
          ? "Triage the Detection"
          : `Triage ${items.length} Detections`
      }
      subtitle={items.length === 1 ? items[0].metadata?.name : undefined}
      confirmLabel="Save triage"
      loading={mutation.isPending}
      disabled={issues.length > 0 || reasonBlocked(change.reason ?? "", required)}
      onConfirm={() =>
        mutation.mutate(
          { items, change },
          {
            onError: (err) => {
              if ((err as RpcError).code === "FAILED_PRECONDITION")
                props.onClose();
            },
          },
        )
      }
    >
      <div className="@container flex flex-col gap-3">
        <RadioCards
          label="Status"
          className="@lg:grid-cols-3"
          value={change.status}
          options={TRIAGE_STATUSES.filter(
            (value) => value !== single?.status,
          ).map((value) => ({
            value,
            label: TRIAGE_STATUS_META[value].label,
            tone: TRIAGE_STATUS_META[value].tone,
            description: TRIAGE_STATUS_META[value].description,
          }))}
          onChange={(status) =>
            set({
              status,
              verdict:
                status !== TriageStatus.CLOSED &&
                change.verdict &&
                VERDICT_META[change.verdict].isClosing
                  ? undefined
                  : change.verdict,
            })
          }
        />
        <RadioCards
          label="Verdict"
          className="@lg:grid-cols-2"
          value={change.verdict}
          options={VERDICTS.filter((value) => value !== single?.verdict).map(
            (value) => ({
              value,
              label: VERDICT_META[value].label,
              tone: VERDICT_META[value].tone,
              description: isClosing
                ? VERDICT_META[value].description
                : `${VERDICT_META[value].description} ${
                    VERDICT_META[value].isClosing
                      ? "Closes the Detection."
                      : "It keeps its full score until it is closed."
                  }`,
            }),
          )}
          onChange={(verdict) =>
            set({
              verdict,
              status: VERDICT_META[verdict].isClosing
                ? TriageStatus.CLOSED
                : change.status,
            })
          }
        />
        {isClosing && (
          <span className="text-micro leading-4 text-amber-700">
            {isThreat && "Close a real threat only once it is handled. "}
            {items.length === 1 ? "It no longer raises" : "They no longer raise"}{" "}
            any risk. New matches raise separate Detections. Pending actions
            from Response Policies are cancelled.
          </span>
        )}
        <SelectResource
          api="core"
          kind="User"
          label="Assignee"
          description={
            single?.assigneeRef?.name
              ? `Optional. Currently ${single.assigneeRef.name}.`
              : "Optional. The User who investigates."
          }
          clearable
          defaultValue={change.assigneeRef?.name}
          onChange={(resource) =>
            set({
              assigneeRef: toRef(resource, {
                apiVersion: "core/v1",
                kind: "User",
              }),
              unassign: false,
            })
          }
        />
        {(items.length > 1 || !!single?.assigneeRef) && (
          <Checkbox
            size="xs"
            label="Remove the assignee"
            checked={!!change.unassign}
            onChange={(event) =>
              set({
                unassign: event.currentTarget.checked,
                assigneeRef: event.currentTarget.checked
                  ? undefined
                  : change.assigneeRef,
              })
            }
          />
        )}
      </div>
      <ReasonField
        value={change.reason ?? ""}
        required={required}
        placeholder="The office VPN changed its exit country."
        onChange={(reason) => set({ reason })}
      />
    </ActionConfirmModal>
  );
};
