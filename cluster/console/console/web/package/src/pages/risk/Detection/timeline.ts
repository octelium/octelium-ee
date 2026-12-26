import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as RiskP from "@/apis/riskv1/riskv1";
import { TriageStatus, VERDICT_META } from "../common";

export type TimelineItem = { key: string; at?: Timestamp } & (
  | { kind: "activity"; activity: RiskP.DetectionActivity }
  | { kind: "raised" }
  | { kind: "response"; response: RiskP.Detection_Status_Response }
  | { kind: "retired"; reason: RiskP.Detection_Status_Retirement_Reason }
);

const toMs = (at?: Timestamp) => (at ? Timestamp.toDate(at).getTime() : 0);

const isSameRef = (
  a?: { uid: string; name: string },
  b?: { uid: string; name: string },
) => (a?.uid && b?.uid ? a.uid === b.uid : (a?.name ?? "") === (b?.name ?? ""));

const verdictLabel = (verdict?: RiskP.Detection_Status_Triage_Verdict) =>
  VERDICT_META[verdict ?? 0]?.label.toLowerCase();

const join = (items: string[]) =>
  items.length < 2
    ? items.join("")
    : `${items.slice(0, -1).join(", ")} and ${items.at(-1)}`;

export const describeTriage = (activity: RiskP.DetectionActivity) => {
  if (activity.type.oneofKind !== "triage") return "";
  const { oldValue, newValue } = activity.type.triage;
  if (!oldValue) return "created the Detection";

  const parts: string[] = [];
  const verdict = verdictLabel(newValue?.verdict);
  const isVerdictChanged = oldValue.verdict !== newValue?.verdict;
  if (oldValue.status !== newValue?.status) {
    switch (newValue?.status) {
      case TriageStatus.CLOSED:
        parts.push(verdict ? `closed it as ${verdict}` : "closed it");
        break;
      case TriageStatus.INVESTIGATING:
        parts.push(
          oldValue.status === TriageStatus.CLOSED
            ? "reopened it to investigate"
            : "started to investigate",
        );
        break;
      case TriageStatus.OPEN:
        parts.push(
          oldValue.status === TriageStatus.CLOSED
            ? "reopened it"
            : "stopped investigating",
        );
        break;
    }
  }
  if (
    isVerdictChanged &&
    (parts.length === 0 || (verdict && newValue?.status !== TriageStatus.CLOSED))
  ) {
    const previous = verdictLabel(oldValue.verdict);
    parts.push(
      !verdict
        ? "removed the verdict"
        : previous
          ? `changed the verdict from ${previous} to ${verdict}`
          : `set the verdict to ${verdict}`,
    );
  }
  if (!isSameRef(oldValue.assigneeRef, newValue?.assigneeRef)) {
    parts.push(
      !newValue?.assigneeRef
        ? `unassigned ${oldValue.assigneeRef?.name}`
        : isSameRef(newValue.assigneeRef, activity.userRef)
          ? "took it over"
          : `assigned it to ${newValue.assigneeRef.name}`,
    );
  }

  return join(parts) || "explained the triage";
};

export const getTimeline = (
  item: RiskP.Detection,
  activities: RiskP.DetectionActivity[],
  hasMore: boolean,
): TimelineItem[] => {
  const seen = new Set<string>();
  const items: TimelineItem[] = activities
    .filter(({ uid }) => !seen.has(uid) && seen.add(uid))
    .map((activity) => ({
      key: activity.uid,
      kind: "activity",
      at: activity.createdAt,
      activity,
    }));

  const facts: TimelineItem[] = (item.status?.responses ?? []).map(
    (response, index) => ({
      key: `response-${index}`,
      kind: "response",
      at: response.createdAt,
      response,
    }),
  );
  if (item.status?.retirement) {
    facts.push({
      key: "retired",
      kind: "retired",
      at: item.status.retirement.createdAt,
      reason: item.status.retirement.reason,
    });
  }
  if (item.status?.type.oneofKind !== "manual") {
    facts.push({ key: "raised", kind: "raised", at: item.metadata?.createdAt });
  }

  const oldest = hasMore ? toMs(items.at(-1)?.at) : 0;
  return [...items, ...facts.filter(({ at }) => toMs(at) >= oldest)].sort(
    (a, b) => toMs(b.at) - toMs(a.at),
  );
};
