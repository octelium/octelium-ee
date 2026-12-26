import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as RiskP from "@/apis/riskv1/riskv1";
import { OverviewNotice, toDate } from "@/components/ResourceLayout/overview";
import RpcError from "@/components/RpcError";
import { getClientRisk } from "@/utils/client";
import { Button, SegmentedControl } from "@mantine/core";
import { useMutation } from "@tanstack/react-query";
import { AlertTriangle, FlaskConical, RefreshCw } from "lucide-react";
import * as React from "react";
import { plural } from "../../common";
import { DetectionTable } from "../../Detection/shared";
import { LearningNotice, MatchErrors } from "../Evaluation";

const RANGES = [
  { value: "1h", label: "1 hour", seconds: 3600 },
  { value: "6h", label: "6 hours", seconds: 6 * 3600 },
  { value: "24h", label: "24 hours", seconds: 24 * 3600 },
  { value: "7d", label: "7 days", seconds: 7 * 24 * 3600 },
];

const formatTime = (value?: Timestamp) =>
  toDate(value)?.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }) ?? "";

export const Preview = (props: {
  spec: RiskP.DetectionRule_Spec;
  blocked: boolean;
}) => {
  const [range, setRange] = React.useState("24h");
  const fingerprint = RiskP.DetectionRule_Spec.toJsonString(props.spec);
  const [ranWith, setRanWith] = React.useState<string>();

  const mutation = useMutation({
    mutationFn: async (arg: {
      spec: RiskP.DetectionRule_Spec;
      seconds: number;
    }) => {
      const now = Date.now();
      return (
        await getClientRisk().previewDetectionRule(
          RiskP.PreviewDetectionRuleRequest.create({
            spec: arg.spec,
            from: Timestamp.fromDate(new Date(now - arg.seconds * 1000)),
            to: Timestamp.fromDate(new Date(now)),
          }),
        )
      ).response;
    },
  });

  const run = () => {
    const seconds = RANGES.find((item) => item.value === range)!.seconds;
    setRanWith(`${range}:${fingerprint}`);
    mutation.mutate({
      spec: RiskP.DetectionRule_Spec.clone(props.spec),
      seconds,
    });
  };

  const result = mutation.data;
  const stale = !!result && ranWith !== `${range}:${fingerprint}`;

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <SegmentedControl
          size="xs"
          aria-label="Preview time range"
          value={range}
          data={RANGES.map((item) => ({
            value: item.value,
            label: item.label,
          }))}
          onChange={setRange}
        />
        <Button
          size="compact-sm"
          color="ink"
          leftSection={
            result ? (
              <RefreshCw size={13} strokeWidth={2.3} />
            ) : (
              <FlaskConical size={13} strokeWidth={2.3} />
            )
          }
          loading={mutation.isPending}
          disabled={props.blocked}
          onClick={run}
        >
          {result ? "Run again" : "Run preview"}
        </Button>
        {props.blocked && (
          <span className="text-micro text-slate-500">
            Fix the issues below to run a preview.
          </span>
        )}
      </div>

      {mutation.isError && <RpcError error={mutation.error} />}

      {result && !mutation.isPending && (
        <div className="flex min-w-0 flex-col gap-2">
          {stale && (
            <OverviewNotice
              tone="info"
              icon={RefreshCw}
              title="The Detection Rule has changed."
            >
              Run the preview again to see the Detections of the current rule.
            </OverviewNotice>
          )}
          {result.isPartial && (
            <OverviewNotice
              tone="warning"
              icon={AlertTriangle}
              title="Partial result."
            >
              Some logs of this time range are missing or could not be
              evaluated.
            </OverviewNotice>
          )}
          {result.learningEndsAt && (
            <LearningNotice endsAt={result.learningEndsAt} />
          )}
          <MatchErrors items={result.matchErrors} />
          <p className="text-xs text-slate-600">
            <span className="font-semibold text-slate-900">
              {plural(result.totalCount, "Detection")}
            </span>{" "}
            between {formatTime(result.from)} and {formatTime(result.to)}
            {result.totalCount > result.items.length &&
              ` · showing the newest ${result.items.length}`}
          </p>
          <DetectionTable
            isPreview
            hideRule
            items={result.items}
            emptyLabel="Nothing would have been raised in this time range."
          />
        </div>
      )}
    </div>
  );
};
