import * as RiskP from "@/apis/riskv1/riskv1";
import { toDate } from "@/components/ResourceLayout/overview";

type Status = RiskP.Detection_Status;

const HOUR_MS = 3600 * 1000;

export type MatchHour = { startAt: Date; count: number };

export const getMatchHours = (status?: Status): MatchHour[] => {
  const counts = new Map<number, number>();
  for (const bucket of status?.matchBuckets ?? []) {
    const startAt = toDate(bucket.startAt)?.getTime();
    if (startAt !== undefined) counts.set(startAt, bucket.count);
  }
  if (counts.size === 0) return [];

  const last = Math.max(...counts.keys());
  const ret: MatchHour[] = [];
  for (let at = Math.min(...counts.keys()); at <= last; at += HOUR_MS) {
    ret.push({ startAt: new Date(at), count: counts.get(at) ?? 0 });
  }
  return ret;
};

export const getPeak = (hours: MatchHour[]) =>
  hours.reduce((max, hour) => Math.max(max, hour.count), 0);

export type EventGroup = { title?: string; events: RiskP.Event[] };

export const getEventGroups = (
  status: Status | undefined,
  events: RiskP.Event[],
): EventGroup[] => {
  const firstMatchAt = toDate(status?.firstMatchAt)?.getTime();
  if (!firstMatchAt || status?.type.oneofKind === "newValue") return [{ events }];

  const isFirst = (event: RiskP.Event) => {
    const createdAt = toDate(event.createdAt)?.getTime();
    return createdAt !== undefined && createdAt <= firstMatchAt;
  };
  const first = events.filter(isFirst);
  const last = events.filter((event) => !isFirst(event));
  if (first.length === 0 || last.length === 0) return [{ events }];

  return [
    { title: "First match", events: first },
    { title: "Last match", events: last },
  ];
};
