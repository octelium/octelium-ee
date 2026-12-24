import * as RiskP from "@/apis/riskv1/riskv1";
import { RefLabel, hasRef } from "@/components/ResourceLayout/overviewItems";
import { CountryFlag } from "@/components/SelectCountry/CountryFlag";
import TimeAgo from "@/components/TimeAgo";
import { Checkbox } from "@mantine/core";
import { TriangleAlert } from "lucide-react";
import { Link } from "react-router";
import {
  Chip,
  Chips,
  DETECTION_STATE_META,
  DetectionState,
  FIELD_META,
  getHiddenMode,
  ScoreBadge,
  SeverityBadge,
  TRIAGE_STATUS_META,
  TriageStatus,
  VERDICT_META,
  withKind,
} from "../common";
import { describeResult, fieldValueText, raisesRisk } from "./result";

export const detectionUserRef = (item: RiskP.Detection) =>
  withKind(item.status?.userRef, "core/v1", "User");

export const detectionSessionRef = (item: RiskP.Detection) =>
  withKind(item.status?.sessionRef, "core/v1", "Session");

export const detectionGroupRef = (
  item: RiskP.Detection,
  field: RiskP.Event_Field,
  kind: string,
) =>
  withKind(
    item.status?.groupBy.find((value) => value.field === field)?.ref,
    "core/v1",
    kind,
  );

export const detectionEntityRef = (item: RiskP.Detection) =>
  withKind(item.status?.entityRef, "core/v1", "User");

export const detectionRuleRef = (item: RiskP.Detection) =>
  withKind(item.status?.detectionRuleRef, "risk/v1", "DetectionRule");

export const triageMeta = (item: RiskP.Detection) =>
  TRIAGE_STATUS_META[item.status?.triage?.status || TriageStatus.OPEN];

export const stateMeta = (item: RiskP.Detection) =>
  DETECTION_STATE_META[item.status?.state ?? 0] ?? {
    label: "Unknown",
    tone: "neutral" as const,
    description: "",
  };

export const detectionTitle = (item: RiskP.Detection) =>
  detectionRuleRef(item)?.name ||
  (item.status?.type.oneofKind === "manual" ? "Manual Detection" : "");

export const FieldValue = (props: {
  item: RiskP.Detection_Status_FieldValue;
}) => (
  <span className="inline-flex min-w-0 items-center gap-1.5 [overflow-wrap:anywhere]">
    {props.item.field === RiskP.Event_Field.COUNTRY && (
      <CountryFlag code={props.item.value} />
    )}
    {fieldValueText(props.item)}
  </span>
);

export const DetectionSubject = (props: { item: RiskP.Detection }) => {
  const userRef = detectionUserRef(props.item);
  const groups = (props.item.status?.groupBy ?? []).filter(
    (item) => !(hasRef(userRef) && item.field === RiskP.Event_Field.USER),
  );
  return (
    <span className="flex min-w-0 flex-col gap-0.5">
      {hasRef(userRef) && <RefLabel itemRef={userRef} />}
      {groups.map((item) => (
        <span
          key={item.field}
          className={
            hasRef(userRef)
              ? "truncate text-micro text-slate-500"
              : "truncate text-xs text-slate-700"
          }
        >
          {FIELD_META[item.field]?.label ?? "Value"} <FieldValue item={item} />
        </span>
      ))}
    </span>
  );
};

export type DetectionSelection = {
  isSelected: (item: RiskP.Detection) => boolean;
  onToggle: (item: RiskP.Detection) => void;
  onToggleAll: () => void;
};

export const DetectionTable = (props: {
  items: RiskP.Detection[];
  hideRule?: boolean;
  isPreview?: boolean;
  emptyLabel: string;
  returnTo?: string;
  selection?: DetectionSelection;
}) => {
  const { selection } = props;
  if (props.items.length === 0) {
    return (
      <p className="rounded-lg border border-dashed border-slate-300 bg-slate-50/60 px-3 py-3 text-center text-xs text-slate-500">
        {props.emptyLabel}
      </p>
    );
  }
  const selectedCount = selection
    ? props.items.filter(selection.isSelected).length
    : 0;
  const search = props.returnTo?.includes("?")
    ? props.returnTo.slice(props.returnTo.indexOf("?"))
    : "";
  return (
    <div className="min-w-0 overflow-x-auto rounded-lg border border-slate-200 bg-white">
      <table className="w-full min-w-[800px] text-left text-xs">
        <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          <tr>
            {selection && (
              <th className="w-9 py-2 pl-3">
                <Checkbox
                  size="xs"
                  aria-label="Select every Detection of the page"
                  checked={selectedCount === props.items.length}
                  indeterminate={
                    selectedCount > 0 && selectedCount < props.items.length
                  }
                  onChange={selection.onToggleAll}
                />
              </th>
            )}
            <th className="px-3 py-2 font-semibold">Severity</th>
            <th className="px-3 py-2 font-semibold">What happened</th>
            <th className="px-3 py-2 font-semibold">Who</th>
            <th className="px-3 py-2 font-semibold">Score</th>
            <th className="px-3 py-2 font-semibold">Last match</th>
            {!props.isPreview && (
              <th className="px-3 py-2 font-semibold">Triage</th>
            )}
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {props.items.map((item, index) => {
            const status = item.status;
            const triage = triageMeta(item);
            const state = stateMeta(item);
            const verdict = VERDICT_META[status?.triage?.verdict ?? 0];
            const mode = props.isPreview ? undefined : getHiddenMode(status?.mode);
            const assignee = status?.triage?.assigneeRef?.name;
            const name = item.metadata?.name;
            const title =
              (props.hideRule ? "" : detectionTitle(item)) ||
              describeResult(status);
            return (
              <tr
                key={item.metadata?.uid || name || index}
                className="align-top"
              >
                {selection && (
                  <td className="py-2 pl-3">
                    <Checkbox
                      size="xs"
                      aria-label={`Select ${name}`}
                      checked={selection.isSelected(item)}
                      onChange={() => selection.onToggle(item)}
                    />
                  </td>
                )}
                <td className="px-3 py-2">
                  <SeverityBadge severity={status?.severity} />
                </td>
                <td className="max-w-96 px-3 py-2">
                  <span className="flex flex-col gap-0.5">
                    {name && !props.isPreview ? (
                      <Link
                        to={`/risk/detections/${name}${search}`}
                        state={
                          props.returnTo
                            ? { returnTo: props.returnTo }
                            : undefined
                        }
                        preventScrollReset
                        className="font-semibold text-slate-900 underline-offset-2 [overflow-wrap:anywhere] hover:underline"
                      >
                        {title}
                      </Link>
                    ) : (
                      <span className="font-semibold text-slate-900">
                        {title}
                      </span>
                    )}
                    {!props.hideRule && (
                      <span className="text-slate-600">
                        {describeResult(status)}
                      </span>
                    )}
                    <span className="flex flex-wrap items-center gap-1.5 text-micro text-slate-500">
                      {mode && <Chip tone={mode.tone}>{mode.label}</Chip>}
                      {!props.hideRule &&
                        status?.mitreTechniqueIDs.map((id) => (
                          <span key={id} className="font-mono">
                            {id}
                          </span>
                        ))}
                      {status?.isPartial && (
                        <Chip tone="warning">
                          <TriangleAlert size={10} /> Some logs are missing
                        </Chip>
                      )}
                    </span>
                  </span>
                </td>
                <td className="max-w-56 px-3 py-2">
                  <DetectionSubject item={item} />
                </td>
                <td className="px-3 py-2">
                  <span className="flex flex-col items-start gap-1">
                    {status?.state === DetectionState.ACTIVE ? (
                      <ScoreBadge score={status.score} />
                    ) : (
                      <Chip tone={state.tone}>{state.label}</Chip>
                    )}
                    {raisesRisk(status) && (
                      <span className="text-micro text-slate-500">
                        Raises the risk
                      </span>
                    )}
                  </span>
                </td>
                <td className="whitespace-nowrap px-3 py-2 text-slate-600">
                  <TimeAgo rfc3339={status?.lastMatchAt} />
                </td>
                {!props.isPreview && (
                  <td className="px-3 py-2">
                    <span className="flex flex-col items-start gap-1">
                      <Chips>
                        <Chip tone={triage.tone}>{triage.label}</Chip>
                        {verdict && <Chip>{verdict.label}</Chip>}
                      </Chips>
                      {assignee && (
                        <span className="text-micro text-slate-500">
                          {assignee}
                        </span>
                      )}
                    </span>
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};
