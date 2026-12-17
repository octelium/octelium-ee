import * as RiskP from "@/apis/riskv1/riskv1";
import { getCountryName } from "@/components/GeoMap/geo";
import { formatSeconds, toDate } from "@/components/ResourceLayout/overview";
import { FIELD_META } from "../common";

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
      const { count, distinctCounts } = type.threshold;
      return joinAnd([
        ...(count > 0 ? [countText(count, "Event", "Events")] : []),
        ...distinctCounts.map(
          (item) =>
            `${item.count.toLocaleString()} distinct ${FIELD_META[item.field]?.plural ?? "values"}`,
        ),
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
    default:
      return "";
  }
};

export const isOpen = (state?: RiskP.Detection_Status_Review_State) =>
  !state ||
  state === RiskP.Detection_Status_Review_State.OPEN ||
  state === RiskP.Detection_Status_Review_State.ACKNOWLEDGED;

export const isDismissed = (state?: RiskP.Detection_Status_Review_State) =>
  state === RiskP.Detection_Status_Review_State.BENIGN_POSITIVE ||
  state === RiskP.Detection_Status_Review_State.FALSE_POSITIVE;

export const raisesRisk = (status?: Status, now = Date.now()) => {
  const expiresAt = toDate(status?.risk?.expiresAt);
  return (
    !!expiresAt &&
    expiresAt.getTime() > now &&
    !status?.isPartial &&
    !status?.isRetracted &&
    !isDismissed(status?.review?.state)
  );
};
