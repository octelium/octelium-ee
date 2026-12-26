import * as RiskP from "@/apis/riskv1/riskv1";
import { getCountryName } from "@/components/GeoMap/geo";
import { formatSeconds, toDate } from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import {
  DetectionState,
  FIELD_META,
  measureText,
  SCORE_STEP,
  TriageStatus,
  Verdict,
} from "../common";

type Status = RiskP.Detection_Status;

export const fieldValueText = (item: RiskP.Detection_Status_FieldValue) => {
  if (!item.value) return "unknown";
  switch (item.field) {
    case RiskP.Event_Field.COUNTRY:
      return getCountryName(item.value);
    case RiskP.Event_Field.ASN:
      return `AS${item.value}`;
    default:
      return item.value;
  }
};

const countText = (count: number, one: string, many: string) =>
  `${count.toLocaleString()} ${count === 1 ? one : many}`;

const joinAnd = (items: string[]) =>
  items.length <= 1
    ? (items[0] ?? "")
    : `${items.slice(0, -1).join(", ")} and ${items[items.length - 1]}`;

const locationText = (
  location?: RiskP.Detection_Status_ImpossibleTravel_Location,
) =>
  (location?.country && getCountryName(location.country)) ||
  location?.sourceIP ||
  "an unknown location";

const elapsedText = (travel: RiskP.Detection_Status_ImpossibleTravel) => {
  const from = toDate(travel.from?.createdAt);
  const to = toDate(travel.to?.createdAt);
  if (!from || !to) return "";
  const seconds = Math.abs(to.getTime() - from.getTime()) / 1000;
  return seconds < 1
    ? " at the same time"
    : ` within ${formatSeconds(seconds)}`;
};

export const describeResult = (status?: Status): string => {
  const type = status?.type;
  switch (type?.oneofKind) {
    case "threshold": {
      const { count, distinctCounts, sums } = type.threshold;
      return joinAnd([
        ...(count > 0 ? [countText(count, "Event", "Events")] : []),
        ...distinctCounts.map(
          (item) =>
            `${item.count.toLocaleString()} distinct ${FIELD_META[item.field]?.plural ?? "values"}`,
        ),
        ...sums.map((item) => measureText(item.measure, item.value)),
      ]);
    }
    case "newValue": {
      const { values } = type.newValue;
      const first = (values[0]?.fields ?? [])
        .map(
          (item) =>
            `${FIELD_META[item.field]?.label ?? "Value"} ${fieldValueText(item)}`,
        )
        .join(", ");
      const rest = values.length - 1;
      return `First seen: ${first || "a new value"}${rest > 0 ? ` and ${countText(rest, "other value", "other values")}` : ""}`;
    }
    case "sequence":
      return `${countText(type.sequence.firstCount, "Event", "Events")} of the first step, followed by the last step`;
    case "impossibleTravel": {
      const travel = type.impossibleTravel;
      return `${locationText(travel.from)} to ${locationText(travel.to)}, ${travel.distanceKm.toLocaleString()} km apart${elapsedText(travel)}`;
    }
    case "manual":
      return type.manual.reason || "Created manually";
    default:
      return "";
  }
};

export const isTriageOpen = (status?: Status) =>
  (status?.triage?.status ?? TriageStatus.OPEN) !== TriageStatus.CLOSED;

export const isConfirmed = (status?: Status) =>
  status?.triage?.verdict === Verdict.TRUE_POSITIVE && isTriageOpen(status);

export const raisesRisk = (status?: Status) =>
  status?.state === DetectionState.ACTIVE && hasRef(status.entityRef);

export type ScoreStep = { at: Date; score: number };

export const getScoreSteps = (status?: Status): ScoreStep[] => {
  const score = status?.score ?? 0;
  const lastMatchAt = toDate(status?.lastMatchAt)?.getTime();
  const scoreExpiresAt = toDate(status?.scoreExpiresAt)?.getTime();
  const expiresAt = toDate(status?.expiresAt);
  if (!score || !lastMatchAt || !scoreExpiresAt || !expiresAt) return [];
  const end = { at: expiresAt, score: 0 };
  const steps = Math.round(((status?.baseScore ?? 0) - score) / SCORE_STEP);
  const interval = (scoreExpiresAt - lastMatchAt) / (steps + 1);
  if (score <= 1 || scoreExpiresAt >= expiresAt.getTime() || !(interval > 0)) {
    return [end];
  }
  const ret: ScoreStep[] = [];
  for (let step = steps + 1; ; step++) {
    const at = lastMatchAt + step * interval;
    if (at >= expiresAt.getTime()) break;
    const next = Math.max(1, (status?.baseScore ?? 0) - SCORE_STEP * step);
    ret.push({ at: new Date(at), score: next });
    if (next <= 1) break;
  }
  return [...ret, end];
};
