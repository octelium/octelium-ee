import { Duration } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { ListDetectionOptions } from "@/apis/visibilityv1/risk/vriskv1";
import {
  HeroStat,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  TonePill,
  formatDuration,
  formatSeconds,
  toDate,
} from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { getResourceRef } from "@/utils/pb";
import { Button } from "@mantine/core";
import {
  AlertTriangle,
  Ban,
  BellRing,
  ChartColumn,
  CirclePause,
  Crosshair,
  Filter,
  Gauge,
  Siren,
} from "lucide-react";
import * as React from "react";
import { Link } from "react-router";
import {
  getDefaultBaseScore,
  getHiddenMode,
  getRuleMode,
  plural,
  RISK_TARGET_META,
  RULE_META,
  RULE_MODE_META,
  RULE_MODES,
  SeverityBadge,
  fieldList,
} from "../common";
import { DetectionTable } from "../Detection/shared";
import { MitreTechniques } from "../MitreTechniques";
import { useDetections, useRiskStatus } from "../queries";
import { formatLearningEnd, LearningNotice, MatchErrors } from "./Evaluation";
import { FilterView } from "./FilterView";
import {
  describeRule,
  DEFAULT_MERGE_PERIOD,
  findRuleState,
  getDefaultRiskDuration,
  getGroupBy,
  getRuleHealth,
  getRuleKind,
  ruleDetails,
} from "./rules";

const Quality = React.lazy(() => import("./Quality"));

const detectionsPath = (item: RiskP.DetectionRule) =>
  `/risk/detections?triage=all&mode=all&detectionRuleRef.name=${encodeURIComponent(item.metadata?.name ?? "")}`;

const isExpired = (exception: RiskP.DetectionRule_Spec_Exception) => {
  const expiresAt = toDate(exception.expiresAt);
  return !!expiresAt && expiresAt.getTime() <= Date.now();
};

const runText = (duration?: Duration) => {
  if (duration?.type.oneofKind === "milliseconds") {
    return `${duration.type.milliseconds.toLocaleString()} ms`;
  }
  return formatDuration(duration, "0 ms");
};

const RuleHero = (props: {
  item: RiskP.DetectionRule;
  state?: RiskP.GetStatusResponse_DetectionRuleState;
}) => {
  const { item, state } = props;
  const spec = item.spec;
  const kind = getRuleKind(spec);
  const mode = getHiddenMode(spec?.mode);
  const health = getRuleHealth(spec, state);
  const failing = !!state?.lastError;
  const RuleIcon = kind ? RULE_META[kind].icon : Crosshair;

  return (
    <OverviewHero
      tone={health?.tone ?? "success"}
      icon={
        spec?.isDisabled ? <CirclePause size={18} /> : <RuleIcon size={18} />
      }
      title={
        spec?.isDisabled
          ? "Disabled"
          : failing
            ? "The evaluation is failing"
            : health?.label === "Learning"
              ? "Still learning"
              : kind
                ? RULE_META[kind].label
                : "No rule"
      }
      detail={describeRule(spec)}
      meta={
        <>
          <SeverityBadge severity={spec?.severity} />
          {mode && <TonePill tone={mode.tone}>{mode.label}</TonePill>}
          <TonePill tone={spec?.risk?.target ? "warning" : "neutral"}>
            {spec?.risk?.target
              ? `Raises ${RISK_TARGET_META[spec.risk.target]?.label} risk`
              : "Raises no risk"}
          </TonePill>
        </>
      }
      aside={
        <>
          <HeroStat
            label="Last run"
            value={
              state?.lastRunAt ? <TimeAgo rfc3339={state.lastRunAt} /> : "—"
            }
          />
          <Button
            component={Link}
            to={detectionsPath(item)}
            size="compact-xs"
            variant="subtle"
            color="gray"
            leftSection={<Siren size={12} />}
          >
            View Detections
          </Button>
        </>
      }
    >
      {failing && (
        <OverviewNotice
          tone="danger"
          icon={AlertTriangle}
          title="Last evaluation failed."
        >
          {state!.lastError}
        </OverviewNotice>
      )}
      <MatchErrors items={state?.matchErrors} />
      {!spec?.isDisabled && state?.learningEndsAt && (
        <LearningNotice endsAt={state.learningEndsAt} />
      )}
      {!!state?.droppedCount && (
        <OverviewNotice
          tone="warning"
          icon={AlertTriangle}
          title={`${plural(state.droppedCount, "match", "matches")} raised no Detection.`}
        >
          The Detection Rule raised 500 Detections within an hour, so its next
          matches were dropped. Narrow down its Events or its grouping.
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

const RecentDetections = (props: { item: RiskP.DetectionRule }) => {
  const query = useDetections(
    ListDetectionOptions.create({
      detectionRuleRef: getResourceRef(props.item),
      modes: RULE_MODES,
      common: { itemsPerPage: 20 },
    }),
  );
  if (query.isLoading) {
    return <div className="m-4 h-24 animate-pulse rounded-lg bg-slate-100" />;
  }
  return (
    <div className="flex flex-col gap-2 p-4">
      <DetectionTable
        hideRule
        items={query.data?.items ?? []}
        emptyLabel="This Detection Rule has not raised any Detection."
      />
      {(query.data?.listResponseMeta?.hasMore ?? false) && (
        <Link
          to={detectionsPath(props.item)}
          className="w-fit text-xs font-semibold text-slate-700 underline-offset-2 hover:underline"
        >
          View all Detections
        </Link>
      )}
    </div>
  );
};

export const MainInfo = (props: {
  item: RiskP.DetectionRule;
}): ResourceMainInfo => {
  const { item } = props;
  const spec = item.spec;
  const status = useRiskStatus();
  const state = findRuleState(status.data, item);
  const groupBy = getGroupBy(spec);
  const minFirstCount =
    spec?.type.oneofKind === "sequence"
      ? spec.type.sequence.minFirstCount || 1
      : 1;

  return {
    header: <RuleHero item={item} state={state} />,
    status: getRuleHealth(spec, state) ?? { label: "Enabled", tone: "success" },
    groupOrder: [
      { title: "Rule", icon: Crosshair },
      { title: "Events", icon: Filter },
      { title: "Detections", icon: BellRing },
      { title: "Evaluation", icon: Gauge },
    ],
    items: [
      {
        label: "Group by",
        group: "Rule",
        value:
          groupBy.length > 0 ? (
            fieldList(groupBy)
          ) : (
            <MutedValue>Not grouped</MutedValue>
          ),
      },
      ...ruleDetails(spec).map((detail) => ({ ...detail, group: "Rule" })),
      {
        label: "Filter",
        group: "Events",
        layout: "stacked",
        span: "full",
        value: <FilterView filter={spec?.condition} empty="Every Event" />,
      },
      ...(spec?.type.oneofKind === "sequence"
        ? [spec.type.sequence.first, spec.type.sequence.last].map(
            (filter, index) => ({
              label: index === 0 ? "First step" : "Last step",
              group: "Events",
              layout: "stacked" as const,
              span: "full" as const,
              value: (
                <span className="flex flex-col gap-1">
                  <FilterView filter={filter} empty="Every Event" />
                  {index === 0 && minFirstCount > 1 && (
                    <span className="text-xs text-slate-500">
                      At least {minFirstCount.toLocaleString()} Events
                    </span>
                  )}
                </span>
              ),
            }),
          )
        : []),
      {
        label: "Exceptions",
        group: "Events",
        layout: "stacked",
        span: "full",
        icon: Ban,
        value: spec?.exceptions.length ? (
          <ul className="flex flex-col gap-2">
            {spec.exceptions.map((exception, index) => (
              <li
                key={index}
                className="flex min-w-0 flex-col gap-1 border-l-2 border-slate-200 pl-2.5"
              >
                <FilterView filter={exception.condition} empty="Empty" />
                <span className="break-words text-xs text-slate-500">
                  {exception.reason}
                  {exception.expiresAt && (
                    <>
                      {isExpired(exception) ? " · Expired " : " · Until "}
                      <TimeAgo rfc3339={exception.expiresAt} />
                    </>
                  )}
                </span>
              </li>
            ))}
          </ul>
        ) : (
          <MutedValue>None</MutedValue>
        ),
      },
      {
        label: "Mode",
        group: "Detections",
        hint: RULE_MODE_META[getRuleMode(spec?.mode)]?.description,
        value: RULE_MODE_META[getRuleMode(spec?.mode)]?.label,
      },
      {
        label: "Severity",
        group: "Detections",
        value: <SeverityBadge severity={spec?.severity} />,
      },
      {
        label: "Base score",
        group: "Detections",
        value: spec?.risk?.baseScore
          ? `${spec.risk.baseScore}`
          : `${getDefaultBaseScore(spec?.severity)} (default)`,
      },
      {
        label: "Confidence",
        group: "Detections",
        value: spec?.confidence ? (
          `${spec.confidence}`
        ) : (
          <MutedValue>Unknown</MutedValue>
        ),
      },
      {
        label: "Raises the risk of",
        group: "Detections",
        value: spec?.risk?.target ? (
          RISK_TARGET_META[spec.risk.target]?.label
        ) : (
          <MutedValue>Nobody</MutedValue>
        ),
      },
      {
        label: "Behavior",
        group: "Detections",
        hint: "Rules with the same behavior count once in the risk score.",
        value: spec?.risk?.behavior ? (
          <span className="font-mono text-xs">{spec.risk.behavior}</span>
        ) : (
          <MutedValue>Its own</MutedValue>
        ),
      },
      {
        label: "Active for",
        group: "Detections",
        value: formatDuration(
          spec?.risk?.duration,
          `${formatSeconds(getDefaultRiskDuration(spec?.severity))} (default)`,
        ),
      },
      {
        label: "Decay interval",
        group: "Detections",
        value: spec?.risk?.decayInterval ? (
          `-25 every ${formatDuration(spec.risk.decayInterval)}`
        ) : (
          <MutedValue>No decay</MutedValue>
        ),
      },
      {
        label: "Merge period",
        group: "Detections",
        value: formatDuration(
          spec?.mergePeriod,
          `${formatSeconds(DEFAULT_MERGE_PERIOD)} (default)`,
        ),
      },
      {
        label: "MITRE ATT&CK",
        group: "Detections",
        value: spec?.mitreTechniqueIDs.length ? (
          <MitreTechniques ids={spec.mitreTechniqueIDs} />
        ) : undefined,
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
        label: "Learning until",
        group: "Evaluation",
        value:
          !spec?.isDisabled && state?.learningEndsAt
            ? formatLearningEnd(state.learningEndsAt)
            : undefined,
      },
      {
        label: "Revised",
        group: "Evaluation",
        hint: "A change of the Events or of the rule retires the Detections that have not expired yet.",
        value: item.status?.revisedAt ? (
          <TimeAgo rfc3339={item.status.revisedAt} />
        ) : undefined,
      },
      {
        label: "Dropped matches",
        group: "Evaluation",
        value: state?.droppedCount ? (
          <span>
            {state.droppedCount.toLocaleString()}
            {state.lastDroppedAt && (
              <span className="text-slate-500">
                {" "}
                · last <TimeAgo rfc3339={state.lastDroppedAt} />
              </span>
            )}
          </span>
        ) : undefined,
      },
      {
        label: "Last run",
        group: "Evaluation",
        value: state?.lastRunAt ? (
          <span>
            <TimeAgo rfc3339={state.lastRunAt} />
            <span className="text-slate-500">
              {" "}
              · {runText(state.lastRunDuration)}
            </span>
          </span>
        ) : undefined,
      },
    ],
    sections: [
      {
        value: "detections",
        label: "Detections",
        icon: Siren,
        content: <RecentDetections item={item} />,
      },
      {
        value: "quality",
        label: "Last 14 days",
        icon: ChartColumn,
        content: (
          <React.Suspense
            fallback={
              <div className="m-4 h-40 motion-safe:animate-pulse rounded-lg bg-slate-100" />
            }
          >
            <Quality item={item} />
          </React.Suspense>
        ),
      },
    ],
  };
};
