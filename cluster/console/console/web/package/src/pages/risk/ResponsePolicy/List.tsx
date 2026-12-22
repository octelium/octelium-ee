import * as RiskP from "@/apis/riskv1/riskv1";
import { GetResponsePolicySummaryResponse } from "@/apis/visibilityv1/risk/vriskv1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import StatusBadge from "@/components/StatusBadge";
import {
  SummaryItemCount,
  SummaryItemCountWrap,
  SummaryNoItems,
} from "@/components/Summary";
import { getClientVisibilityRisk } from "@/utils/client";
import { useQuery } from "@tanstack/react-query";
import { CirclePause, ClipboardCheck, FileText, Zap } from "lucide-react";
import { EFFECT_META, MODE_META } from "../common";
import { describeCondition } from "./rules";

export const LabelComponent = (props: { item: RiskP.ResponsePolicy }) => {
  const spec = props.item.spec;
  const mode = spec?.mode ? MODE_META[spec.mode] : undefined;
  const kinds = (spec?.effects ?? []).map((effect) => effect.type.oneofKind);

  return (
    <ResourceListLabelWrap>
      {spec?.isDisabled && <StatusBadge label="Disabled" tone="neutral" compact />}
      {mode && <StatusBadge label={mode.label} tone={mode.tone} compact />}
      <ResourceListLabel>{describeCondition(spec)}</ResourceListLabel>
      {kinds.map((kind) =>
        kind ? (
          <StatusBadge key={kind} label={EFFECT_META[kind].label} icon={EFFECT_META[kind].icon} compact />
        ) : null,
      )}
    </ResourceListLabelWrap>
  );
};

const DoSummary = ({ resp }: { resp: GetResponsePolicySummaryResponse }) => (
  <SummaryItemCountWrap>
    <SummaryItemCount count={resp.totalNumber} to="/risk/responsepolicies">
      Total
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalDisabled}
      to="/risk/responsepolicies?isDisabled=true"
      icon={CirclePause}
    >
      Disabled
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalAutomatic}
      to="/risk/responsepolicies?mode=AUTOMATIC"
      icon={Zap}
    >
      Automatic
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalRequireApproval}
      to="/risk/responsepolicies?mode=REQUIRE_APPROVAL"
      icon={ClipboardCheck}
    >
      Require approval
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalReportOnly}
      to="/risk/responsepolicies?mode=REPORT_ONLY"
      icon={FileText}
    >
      Report only
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalRestrictAccess}
      to="/risk/responsepolicies?effectType=RESTRICT_ACCESS"
      icon={EFFECT_META.restrictAccess.icon}
    >
      {EFFECT_META.restrictAccess.label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalRevokeSessions}
      to="/risk/responsepolicies?effectType=REVOKE_SESSIONS"
      icon={EFFECT_META.revokeSessions.icon}
    >
      {EFFECT_META.revokeSessions.label}
    </SummaryItemCount>
    <SummaryItemCount
      count={resp.totalRequireReauthentication}
      to="/risk/responsepolicies?effectType=REQUIRE_REAUTHENTICATION"
      icon={EFFECT_META.requireReauthentication.icon}
    >
      {EFFECT_META.requireReauthentication.label}
    </SummaryItemCount>
  </SummaryItemCountWrap>
);

export const Summary = (props: { showNoItems?: boolean }) => {
  const qry = useQuery({
    queryKey: ["visibility", "risk", "summary", "ResponsePolicy"],
    queryFn: async () =>
      (await getClientVisibilityRisk().getResponsePolicySummary({})).response,
  });
  if (!qry.isSuccess || !qry.data) return null;

  return (
    <div>
      {qry.data.totalNumber > 0 && <DoSummary resp={qry.data} />}
      {qry.data.totalNumber === 0 && props.showNoItems && <SummaryNoItems />}
    </div>
  );
};
