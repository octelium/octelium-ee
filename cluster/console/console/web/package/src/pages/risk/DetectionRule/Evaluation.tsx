import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as RiskP from "@/apis/riskv1/riskv1";
import { OverviewNotice, toDate } from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { Code2, GraduationCap } from "lucide-react";
import { plural } from "../common";

export const formatLearningEnd = (value: Timestamp) =>
  toDate(value)?.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }) ?? "";

export const LearningNotice = (props: { endsAt: Timestamp }) => (
  <OverviewNotice
    tone="info"
    icon={GraduationCap}
    title={`Learning until ${formatLearningEnd(props.endsAt)}.`}
  >
    Too many logs of the learning period are missing, so Events before this
    time raise no Detection.
  </OverviewNotice>
);

export const MatchErrors = (props: { items?: RiskP.MatchError[] }) => {
  const items = props.items ?? [];
  if (items.length === 0) return null;
  return (
    <OverviewNotice
      tone="warning"
      icon={Code2}
      title={`${plural(items.length, "expression")} could not be evaluated for some logs.`}
    >
      These logs do not match. Fix the expression.
      <span className="mt-1.5 flex flex-col gap-1.5">
        {items.map((item) => (
          <span key={item.match} className="flex min-w-0 flex-col">
            <code className="font-mono text-xs text-slate-900 [overflow-wrap:anywhere]">
              {item.match}
            </code>
            <span className="text-micro text-slate-600">
              {item.error} · <TimeAgo rfc3339={item.createdAt} />
            </span>
          </span>
        ))}
      </span>
    </OverviewNotice>
  );
};
