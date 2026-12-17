import { Duration } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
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
  CirclePause,
  Crosshair,
  Filter,
  Gauge,
  Siren,
} from "lucide-react";
import { Link } from "react-router";
import {
  RISK_TARGET_META,
  RULE_META,
  SeverityBadge,
  fieldList,
} from "../common";
import { DetectionTable } from "../Detection/shared";
import { MitreTechniques } from "../MitreTechniques";
import { useDetections, useRiskStatus } from "../queries";
import { FilterView } from "./FilterView";
import {
  describeRule,
  getDefaultMergePeriod,
  getDefaultRiskDuration,
  getGroupBy,
  getRuleKind,
  ruleDetails,
} from "./rules";

export const findRuleState = (
  status: RiskP.GetStatusResponse | undefined,
  item: RiskP.DetectionRule,
) =>
  status?.detectionRules.find((state) =>
    state.detectionRuleRef?.uid
      ? state.detectionRuleRef.uid === item.metadata?.uid
      : state.detectionRuleRef?.name === item.metadata?.name,
  );

const detectionsPath = (item: RiskP.DetectionRule) =>
  `/risk/detections?review=all&detectionRuleRef.name=${encodeURIComponent(item.metadata?.name ?? "")}`;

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
  const failing = !!state?.lastError;
  const RuleIcon = kind ? RULE_META[kind].icon : Crosshair;

  return (
    <OverviewHero
      tone={spec?.isDisabled ? "neutral" : failing ? "danger" : "success"}
      icon={
        spec?.isDisabled ? <CirclePause size={18} /> : <RuleIcon size={18} />
      }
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
          <TonePill tone={spec?.risk ? "warning" : "neutral"}>
            {spec?.risk
              ? `Raises ${RISK_TARGET_META[spec.risk.target]?.label} risk`
              : "Report only"}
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
    </OverviewHero>
  );
};

const RecentDetections = (props: { item: RiskP.DetectionRule }) => {
  const query = useDetections(
    RiskP.ListDetectionOptions.create({
      detectionRuleRef: getResourceRef(props.item),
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
    status: spec?.isDisabled
      ? { label: "Disabled", tone: "neutral" }
      : state?.lastError
        ? { label: "Failing", tone: "danger" }
        : { label: "Enabled", tone: "success" },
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
        value: <FilterView filter={spec?.filter} empty="Every Event" />,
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
        value:
          (spec?.exceptions.length ?? 0) > 0 ? (
            <span className="flex flex-col gap-2">
              {spec!.exceptions.map((exception, index) => (
                <span key={index} className="flex flex-col gap-0.5">
                  <FilterView filter={exception.filter} empty="Empty" />
                  {(exception.description || exception.expiresAt) && (
                    <span className="text-micro text-slate-500">
                      {exception.description}
                      {exception.description && exception.expiresAt && " · "}
                      {exception.expiresAt && (
                        <>
                          {isExpired(exception) ? "Expired " : "Until "}
                          <TimeAgo rfc3339={exception.expiresAt} />
                        </>
                      )}
                    </span>
                  )}
                </span>
              ))}
            </span>
          ) : (
            <MutedValue>None</MutedValue>
          ),
      },
      {
        label: "Severity",
        group: "Detections",
        value: <SeverityBadge severity={spec?.severity} />,
      },
      {
        label: "Raises the risk of",
        group: "Detections",
        value: spec?.risk ? (
          `${RISK_TARGET_META[spec.risk.target]?.label}, for ${formatDuration(
            spec.risk.duration,
            `${formatSeconds(getDefaultRiskDuration(spec.severity))} (default)`,
          )}`
        ) : (
          <MutedValue>Report only</MutedValue>
        ),
      },
      {
        label: "Merge period",
        group: "Detections",
        value: formatDuration(
          spec?.mergePeriod,
          `${formatSeconds(getDefaultMergePeriod(spec))} (default)`,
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
    ],
  };
};
