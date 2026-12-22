import { GetClusterSummaryResponse } from "@/apis/visibilityv1/visibilityv1";
import {
  InventoryEntry,
  InventoryRail,
  Panel,
} from "@/components/Dashboard/components";
import { isKindAvailable, summaryKindOf } from "@/components/Dashboard/queries";
import { n, periodLabel } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import {
  Layers,
  LucideIcon,
  Radar,
  ShieldBan,
  Siren,
  Workflow,
} from "lucide-react";
import { useRiskCreated, useRiskTotals } from "./queries";

type Risk = GetClusterSummaryResponse["risk"];

type Row = {
  kind: string;
  label: string;
  to: string;
  icon: LucideIcon;
  pick: (risk: Risk) => { totalNumber?: unknown } | undefined;
  attention: (risk: Risk) => InventoryEntry["attention"];
};

const ROWS: Row[] = [
  {
    kind: "Detection",
    label: "Detections",
    to: "/risk/detections?triage=all",
    icon: Siren,
    pick: (risk) => risk?.detection,
    attention: (risk) => [
      { label: "active ", value: n(risk?.detection?.totalActive) },
      {
        label: "stale ",
        value: n(risk?.detection?.totalStale),
        tone: "warning",
      },
    ],
  },
  {
    kind: "DetectionRule",
    label: "Detection Rules",
    to: "/risk/rules",
    icon: Radar,
    pick: (risk) => risk?.detectionRule,
    attention: (risk) => [
      { label: "disabled ", value: n(risk?.detectionRule?.totalDisabled) },
    ],
  },
  {
    kind: "ResponsePolicy",
    label: "Response Policies",
    to: "/risk/responsepolicies",
    icon: Workflow,
    pick: (risk) => risk?.responsePolicy,
    attention: (risk) => [
      { label: "disabled ", value: n(risk?.responsePolicy?.totalDisabled) },
    ],
  },
  {
    kind: "ResponseAction",
    label: "Response Actions",
    to: "/risk/responses",
    icon: ShieldBan,
    pick: (risk) => risk?.responseAction,
    attention: (risk) => [
      {
        label: "to approve ",
        value: n(risk?.responseAction?.totalPendingApproval),
        tone: "warning",
      },
      {
        label: "failed ",
        value: n(risk?.responseAction?.totalFailed),
        tone: "critical",
      },
    ],
  },
];

const Inventory = (props: { periodMinutes: number }) => {
  const { periodMinutes } = props;
  const rangeLabel = periodLabel(periodMinutes);

  const totals = useRiskTotals(periodMinutes, QUERY_PRIORITY.critical);
  const created = useRiskCreated(periodMinutes, QUERY_PRIORITY.high);

  const entries: InventoryEntry[] = ROWS.map((row) => ({
    kind: row.kind,
    label: row.label,
    to: row.to,
    icon: row.icon,
    total: n(row.pick(totals.data?.risk)?.totalNumber),
    created: n(row.pick(created.data?.risk)?.totalNumber),
    attention: row.attention(totals.data?.risk),
    unavailable: !isKindAvailable(totals.data, summaryKindOf("risk", row.kind)),
  }));

  const unavailable = totals.data?.unavailables ?? [];

  return (
    <Panel
      icon={Layers}
      title="Risk inventory"
      description={`Every risk resource kind · green badges show what was created in the last ${rangeLabel}`}
    >
      <div className="flex flex-col gap-3">
        <InventoryRail
          entries={entries}
          isLoading={totals.isLoading}
          rangeLabel={rangeLabel}
        />

        {unavailable.length > 0 && (
          <p role="alert" className="text-micro font-semibold text-amber-700">
            {unavailable.length} summar
            {unavailable.length === 1 ? "y" : "ies"} could not be loaded, so
            some counts may be missing.
          </p>
        )}
      </div>
    </Panel>
  );
};

export default Inventory;
