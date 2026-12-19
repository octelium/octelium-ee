import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import { ActionConfirmModal } from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import { onError } from "@/utils";
import { getClientRisk } from "@/utils/client";
import { NumberInput, SegmentedControl } from "@mantine/core";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { useMutation } from "@tanstack/react-query";
import { Siren } from "lucide-react";
import * as React from "react";
import { notifyDone, ReasonField, reasonBlocked } from "../actions";
import { getDefaultBaseScore, getScoreBand } from "../common";
import { IssuesBox, SeverityPicker } from "../edit";
import { invalidateRisk } from "../queries";
import { toRef } from "../refs";
import { durationRangeIssue } from "../ResponsePolicy/rules";

export const MIN_MANUAL_DURATION = 15 * 60;
export const MAX_MANUAL_DURATION = 7 * 24 * 3600;
export const DEFAULT_MANUAL_DURATION = 24 * 3600;

export const CreateDetectionModal = (props: {
  target?: ObjectReference;
  onClose: () => void;
}) => {
  const [kind, setKind] = React.useState<"User" | "Session">("User");
  const [selected, setSelected] = React.useState<ObjectReference>();
  const [severity, setSeverity] = React.useState<RiskP.Severity>();
  const [baseScore, setBaseScore] = React.useState(0);
  const [duration, setDuration] =
    React.useState<RiskP.CreateDetectionRequest["duration"]>();
  const [reason, setReason] = React.useState("");
  const ref = props.target ?? selected;
  const [low, high] = getScoreBand(severity);
  const issues = [
    ...(baseScore && (baseScore < low || baseScore > high)
      ? [`The base score must be between ${low} and ${high} for this severity`]
      : []),
    ...[
      durationRangeIssue(
        "duration",
        duration,
        MIN_MANUAL_DURATION,
        MAX_MANUAL_DURATION,
      ),
    ].filter((issue): issue is string => !!issue),
  ];

  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientRisk().createDetection(
          RiskP.CreateDetectionRequest.create({
            entityRef: ref,
            severity,
            baseScore,
            duration,
            reason: reason.trim(),
          }),
        )
      ).response,
    onSuccess: (item) => {
      invalidateRisk(item);
      notifyDone("Detection created", item.metadata?.name);
      props.onClose();
    },
    onError: (err) => {
      onError(err as RpcError);
      invalidateRisk();
    },
  });

  return (
    <ActionConfirmModal
      opened
      onClose={props.onClose}
      icon={Siren}
      title="Create a Detection"
      subtitle={props.target?.name}
      confirmLabel="Create Detection"
      loading={mutation.isPending}
      disabled={
        mutation.isPending ||
        !hasRef(ref) ||
        !severity ||
        issues.length > 0 ||
        reasonBlocked(reason, true)
      }
      onConfirm={() => mutation.mutate()}
    >
      <p className="text-xs leading-5 text-slate-600">
        A manual Detection raises the risk score of the User or the Session
        for its duration. Its score does not decay and it triggers no Response
        Policy. You start as the assignee with an investigating status and
        a true positive verdict.
      </p>
      {!props.target && (
        <div className="flex flex-col gap-2">
          <SegmentedControl
            className="w-fit"
            size="xs"
            aria-label="Entity kind"
            value={kind}
            data={[
              { value: "User", label: "User" },
              { value: "Session", label: "Session" },
            ]}
            onChange={(value) => {
              setKind(value as "User" | "Session");
              setSelected(undefined);
            }}
          />
          <SelectResource
            key={kind}
            api="core"
            kind={kind}
            label={kind}
            required
            defaultValue={selected?.name}
            onChange={(resource) =>
              setSelected(toRef(resource, { apiVersion: "core/v1", kind }))
            }
          />
        </div>
      )}
      <div className="@container flex flex-col gap-1.5">
        <span className="text-xs font-semibold text-slate-800">Severity</span>
        <SeverityPicker
          hideDescriptions
          value={severity}
          onChange={(value) => {
            setSeverity(value);
            setBaseScore(0);
          }}
        />
      </div>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <NumberInput
          label="Score"
          description={
            low ? `Between ${low} and ${high}.` : "Choose a severity first."
          }
          placeholder={low ? `Default: ${getDefaultBaseScore(severity)}` : undefined}
          disabled={!low}
          min={low || undefined}
          max={high || undefined}
          allowDecimal={false}
          allowNegative={false}
          value={baseScore || ""}
          onChange={(value) => setBaseScore(Number(value) || 0)}
        />
        <DurationPicker
          title="For"
          description="Between 15 minutes and 7 days."
          placeholder={`Default: ${DEFAULT_MANUAL_DURATION / 3600} hours`}
          value={duration}
          onChange={setDuration}
        />
      </div>
      {issues.length > 0 && <IssuesBox title="Fix the Detection" issues={issues} />}
      <ReasonField
        required
        value={reason}
        placeholder="Confirmed phishing victim: keep restricted until the password reset."
        onChange={setReason}
      />
    </ActionConfirmModal>
  );
};
