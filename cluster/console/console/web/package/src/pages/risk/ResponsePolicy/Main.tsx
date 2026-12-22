import * as RiskP from "@/apis/riskv1/riskv1";
import {
  HeroStat,
  OverviewHero,
  OverviewNotice,
  TonePill,
} from "@/components/ResourceLayout/overview";
import { ResourceMainInfo } from "@/pages/utils/types";
import { getResourceRef } from "@/utils/pb";
import { Button } from "@mantine/core";
import {
  AlertTriangle,
  CirclePause,
  Gauge,
  ShieldBan,
  UserRound,
  Workflow,
  Zap,
} from "lucide-react";
import { Link } from "react-router";
import { EFFECT_META, MODE_META } from "../common";
import { useResponsePolicyActionSummary, useRiskStatus } from "../queries";
import { FilterView } from "./FilterView";
import {
  DEFAULT_MAX_ACTIONS_PER_HOUR,
  describeCondition,
  describeEffect,
} from "./rules";

export const findPolicyState = (
  status: RiskP.GetStatusResponse | undefined,
  item: RiskP.ResponsePolicy,
) =>
  status?.responsePolicies.find((state) =>
    state.responsePolicyRef?.uid
      ? state.responsePolicyRef.uid === item.metadata?.uid
      : state.responsePolicyRef?.name === item.metadata?.name,
  );

const ACTIONS_MINUTES = 14 * 24 * 60;

const RecentActions = (props: { item: RiskP.ResponsePolicy }) => {
  const summary = useResponsePolicyActionSummary(
    ACTIONS_MINUTES,
    getResourceRef(props.item),
  );
  const data = summary.data;
  return (
    <>
      <HeroStat
        label="Response Actions · 14d"
        value={data ? data.totalNumber.toLocaleString() : "—"}
      />
      {!!data?.totalNumber && (
        <span className="text-micro font-normal text-slate-500">
          {[
            [data.totalWasApplied, "applied"],
            [data.totalPendingApproval, "to approve"],
            [data.totalSimulated, "simulated"],
            [data.totalFailed, "failed"],
          ]
            .filter(([count]) => Number(count) > 0)
            .map(([count, label]) => `${count.toLocaleString()} ${label}`)
            .join(" · ")}
        </span>
      )}
      <Button
        component={Link}
        to={`/risk/responses?responsePolicyRef.name=${encodeURIComponent(props.item.metadata?.name ?? "")}`}
        size="compact-xs"
        variant="subtle"
        color="gray"
        leftSection={<ShieldBan size={12} />}
      >
        View Response Actions
      </Button>
    </>
  );
};

export const MainInfo = (props: { item: RiskP.ResponsePolicy }): ResourceMainInfo => {
  const spec = props.item.spec;
  const mode = spec?.mode ? MODE_META[spec.mode] : undefined;
  const effects = spec?.effects ?? [];
  const status = useRiskStatus();
  const lastError = findPolicyState(status.data, props.item)?.lastError;

  return {
    header: (
      <OverviewHero
        tone={spec?.isDisabled ? "neutral" : lastError ? "danger" : (mode?.tone ?? "neutral")}
        icon={spec?.isDisabled ? <CirclePause size={18} /> : <Workflow size={18} />}
        title={spec?.isDisabled ? "Disabled" : (mode?.label ?? "No mode")}
        detail={`${describeCondition(spec)}: ${effects.map((effect) => describeEffect(effect, spec?.target).toLowerCase()).join(", ") || "no effect"}.`}
        meta={effects.map((effect, index) =>
          effect.type.oneofKind ? (
            <TonePill key={index} icon={EFFECT_META[effect.type.oneofKind].icon}>
              {EFFECT_META[effect.type.oneofKind].label}
            </TonePill>
          ) : null,
        )}
        aside={<RecentActions item={props.item} />}
      >
        {lastError && (
          <OverviewNotice tone="danger" icon={AlertTriangle} title="Last evaluation failed.">
            {lastError}
          </OverviewNotice>
        )}
      </OverviewHero>
    ),
    status: spec?.isDisabled
      ? { label: "Disabled", tone: "neutral" }
      : lastError
        ? { label: "Failing", tone: "danger" }
        : mode
          ? { label: mode.label, tone: mode.tone }
          : undefined,
    groupOrder: [
      { title: "Detections", icon: Zap },
      { title: "Response", icon: UserRound },
      { title: "Limits", icon: Gauge },
    ],
    items: [
      { label: "When", group: "Detections", span: "full", value: describeCondition(spec) },
      {
        label: "Only if",
        group: "Detections",
        layout: "stacked",
        span: "full",
        value: <FilterView filter={spec?.condition} empty="Always" />,
      },
      {
        label: "Acts on",
        group: "Response",
        value:
          spec?.target === RiskP.EntityRisk_Kind.SESSION ? "Only the Session" : "The User",
      },
      ...effects.map((effect, index) => ({
        label: effects.length > 1 ? `Effect ${index + 1}` : "Effect",
        group: "Response",
        value: describeEffect(effect, spec?.target),
      })),
      {
        label: "Response Actions per hour",
        group: "Limits",
        hint: "A Detection whose Response Actions do not all fit gets none.",
        value: (
          <span>
            {(spec?.maxActionsPerHour || DEFAULT_MAX_ACTIONS_PER_HOUR).toLocaleString()}
            {!spec?.maxActionsPerHour && <span className="text-slate-500"> (default)</span>}
          </span>
        ),
      },
    ],
  };
};
