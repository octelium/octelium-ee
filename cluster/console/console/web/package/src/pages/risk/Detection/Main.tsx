import * as RiskP from "@/apis/riskv1/riskv1";
import {
  HeroStat,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  TonePill,
  formatDuration,
} from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { getResourceRef } from "@/utils/pb";
import { Button } from "@mantine/core";
import {
  AlertTriangle,
  Ban,
  BellRing,
  CirclePause,
  Crosshair,
  Filter,
  Gauge,
  Siren,
} from "lucide-react";
import { Link } from "react-router";
import {
  CategoryLabel,
  Chip,
  Chips,
  RISK_TARGET_META,
  RULE_META,
  SeverityBadge,
  fieldList,
} from "../common";
import { useRiskStatus, useSignals } from "../queries";
import { SignalTable } from "../Signal/shared";
import {
  DEFAULT_INTERVAL,
  DEFAULT_SUPPRESSION,
  describeRule,
  filterEntries,
  getGroupBy,
  getRuleKind,
  ruleDetails,
} from "./rules";

export const findDetectionState = (
  status: RiskP.GetStatusResponse | undefined,
  item: RiskP.Detection,
) =>
  status?.detections.find((state) =>
    state.detectionRef?.uid
      ? state.detectionRef.uid === item.metadata?.uid
      : state.detectionRef?.name === item.metadata?.name,
  );

const LABELED_KEYS = ["kinds", "outcomes", "modes", "flags", "userTypes"];

const FilterView = (props: { filter?: RiskP.EventFilter; empty: string }) => {
  const entries = filterEntries(props.filter);
  if (entries.length === 0) return <MutedValue>{props.empty}</MutedValue>;
  return (
    <span className="flex min-w-0 flex-col gap-1">
      {entries.map((entry) => (
        <span key={entry.key} className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="text-xs text-slate-500">{entry.label}</span>
          <Chips>
            {entry.values.map((value) => (
              <Chip key={value} mono={!LABELED_KEYS.includes(entry.key)}>
                {value}
              </Chip>
            ))}
          </Chips>
        </span>
      ))}
    </span>
  );
};

const DetectionHero = (props: {
  item: RiskP.Detection;
  state?: RiskP.GetStatusResponse_DetectionState;
}) => {
  const { item, state } = props;
  const spec = item.spec;
  const kind = getRuleKind(spec);
  const failing = !!state?.lastError;
  const RuleIcon = kind ? RULE_META[kind].icon : Crosshair;

  return (
    <OverviewHero
      tone={spec?.isDisabled ? "neutral" : failing ? "danger" : "success"}
      icon={spec?.isDisabled ? <CirclePause size={18} /> : <RuleIcon size={18} />}
      title={
        spec?.isDisabled
          ? "Disabled"
          : failing
            ? "The evaluation is failing"
            : kind
              ? RULE_META[kind].label
              : "No rule"
      }
      detail={describeRule(spec)}
      meta={
        <>
          <SeverityBadge severity={spec?.severity} />
          <TonePill>
            <CategoryLabel category={spec?.category} />
          </TonePill>
          <TonePill tone={spec?.riskTarget ? "warning" : "neutral"}>
            {spec?.riskTarget
              ? `Raises ${RISK_TARGET_META[spec.riskTarget].label} risk`
              : "Report only"}
          </TonePill>
        </>
      }
      aside={
        <>
          <HeroStat
            label="Active Signals"
            value={state ? Number(state.activeSignalCount).toLocaleString() : "—"}
            tone={state && Number(state.activeSignalCount) > 0 ? "danger" : "neutral"}
          />
          <Button
            component={Link}
            to={`/risk/signals?detectionRef.name=${encodeURIComponent(item.metadata?.name ?? "")}`}
            size="compact-xs"
            variant="subtle"
            color="gray"
            leftSection={<Siren size={12} />}
          >
            View Signals
          </Button>
        </>
      }
    >
      {failing && (
        <OverviewNotice tone="danger" icon={AlertTriangle} title="Last evaluation failed.">
          {state!.lastError}
          {state!.consecutiveFailures > 1 &&
            ` (${state!.consecutiveFailures} failures in a row)`}
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

const RecentSignals = (props: { item: RiskP.Detection }) => {
  const query = useSignals(
    RiskP.ListSignalOptions.create({
      detectionRef: getResourceRef(props.item),
      includeRetracted: true,
      common: { itemsPerPage: 20 },
    }),
  );
  if (query.isLoading) {
    return <div className="m-4 h-24 animate-pulse rounded-lg bg-slate-100" />;
  }
  return (
    <div className="flex flex-col gap-2 p-4">
      <SignalTable
        hideDetection
        signals={query.data?.items ?? []}
        emptyLabel="This Detection has not raised any Signal."
      />
      {(query.data?.listResponseMeta?.hasMore ?? false) && (
        <Link
          to={`/risk/signals?detectionRef.name=${encodeURIComponent(props.item.metadata?.name ?? "")}`}
          className="w-fit text-xs font-semibold text-slate-700 underline-offset-2 hover:underline"
        >
          View all Signals
        </Link>
      )}
    </div>
  );
};

export const MainInfo = (props: { item: RiskP.Detection }): ResourceMainInfo => {
  const { item } = props;
  const spec = item.spec;
  const status = useRiskStatus();
  const state = findDetectionState(status.data, item);
  const groupBy = getGroupBy(spec);

  return {
    header: <DetectionHero item={item} state={state} />,
    status: spec?.isDisabled
      ? { label: "Disabled", tone: "neutral" }
      : state?.lastError
        ? { label: "Failing", tone: "danger" }
        : { label: "Enabled", tone: "success" },
    groupOrder: [
      { title: "Rule", icon: Crosshair },
      { title: "Events", icon: Filter },
      { title: "Signals", icon: BellRing },
      { title: "Evaluation", icon: Gauge },
    ],
    items: [
      {
        label: "Group by",
        group: "Rule",
        value: groupBy.length > 0 ? fieldList(groupBy) : <MutedValue>Not grouped</MutedValue>,
      },
      ...ruleDetails(spec).map((detail) => ({ ...detail, group: "Rule" })),
      {
        label: "Filter",
        group: "Events",
        layout: "stacked",
        span: "full",
        value: <FilterView filter={spec?.filter} empty="Every Event" />,
      },
      ...(spec?.type.oneofKind === "sequence"
        ? spec.type.sequence.steps.map((step, index) => ({
            label: index === 0 ? "First step" : "Last step",
            group: "Events",
            layout: "stacked" as const,
            span: "full" as const,
            value: (
              <span className="flex flex-col gap-1">
                <FilterView filter={step.filter} empty="Every Event" />
                {index === 0 && (step.minCount || 1) > 1 && (
                  <span className="text-xs text-slate-500">
                    At least {(step.minCount || 1).toLocaleString()} Events
                  </span>
                )}
              </span>
            ),
          }))
        : []),
      {
        label: "Exceptions",
        group: "Events",
        layout: "stacked",
        span: "full",
        icon: Ban,
        value:
          (spec?.exceptions.length ?? 0) > 0 ? (
            <span className="flex flex-col gap-2">
              {spec!.exceptions.map((exception, index) => (
                <FilterView key={index} filter={exception} empty="Empty" />
              ))}
            </span>
          ) : (
            <MutedValue>None</MutedValue>
          ),
      },
      {
        label: "Severity",
        group: "Signals",
        value: <SeverityBadge severity={spec?.severity} />,
      },
      {
        label: "Raises the risk of",
        group: "Signals",
        value: RISK_TARGET_META[spec?.riskTarget ?? 0]?.label,
      },
      {
        label: "Interval",
        group: "Signals",
        value: formatDuration(spec?.interval, `${DEFAULT_INTERVAL / 60}m (default)`),
      },
      {
        label: "Suppression",
        group: "Signals",
        value: formatDuration(spec?.suppression, `${DEFAULT_SUPPRESSION / 3600}h (default)`),
      },
      {
        label: "Evaluated through",
        group: "Evaluation",
        value: state?.evaluatedThrough ? (
          <TimeAgo rfc3339={state.evaluatedThrough} />
        ) : (
          <MutedValue>Not evaluated yet</MutedValue>
        ),
      },
      {
        label: "Last run",
        group: "Evaluation",
        value: state?.lastRunAt ? (
          <span>
            <TimeAgo rfc3339={state.lastRunAt} />
            <span className="text-slate-500"> · {state.lastRunDurationMs.toLocaleString()} ms</span>
          </span>
        ) : undefined,
      },
      {
        label: "Rule active since",
        group: "Evaluation",
        hint: "Older Events are only history",
        value: state?.activeFrom ? <TimeAgo rfc3339={state.activeFrom} /> : undefined,
      },
    ],
    sections: [
      {
        value: "signals",
        label: "Signals",
        icon: Siren,
        content: <RecentSignals item={item} />,
      },
    ],
  };
};
