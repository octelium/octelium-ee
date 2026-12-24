import { ListDetectionTopRequest_Dimension } from "@/apis/visibilityv1/risk/vriskv1";
import {
  Breakdown,
  EmptyHint,
  MiniStat,
  MiniStatGrid,
  Panel,
} from "@/components/Dashboard/components";
import { compact } from "@/components/Dashboard/utils";
import { CompositionBar } from "@/components/ResourceInventory/InventoryTable";
import TimeAgo from "@/components/TimeAgo";
import {
  seriesColor,
  STATUS_COLORS,
  useChartColorScheme,
} from "@/utils/charts/palette";
import { n, pct, periodLabel } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { Button } from "@mantine/core";
import {
  Crosshair,
  LayoutTemplate,
  Plus,
  PowerOff,
  Radar,
  Siren,
  Swords,
} from "lucide-react";
import { Link } from "react-router";
import { SeverityBadge } from "../common";
import { useDetectionTop, useRiskCreated, useRiskTotals } from "./queries";
import { detectionsPath, topItemName } from "./shared";

const Rules = (props: { periodMinutes: number }) => {
  const { periodMinutes } = props;
  const rangeLabel = periodLabel(periodMinutes);
  useChartColorScheme();

  const totals = useRiskTotals(periodMinutes, QUERY_PRIORITY.critical);
  const created = useRiskCreated(periodMinutes, QUERY_PRIORITY.critical);
  const top = useDetectionTop(
    ListDetectionTopRequest_Dimension.DETECTION_RULE,
    periodMinutes,
    QUERY_PRIORITY.normal,
  );

  const rules = totals.data?.risk?.detectionRule;
  const items = top.data?.items ?? [];
  const enabled = Math.max(0, n(rules?.totalNumber) - n(rules?.totalDisabled));
  const raising = n(created.data?.risk?.detection?.totalDetectionRule);

  return (
    <Panel
      icon={Radar}
      title="Detection Rules"
      description={`What each Detection Rule raised in the last ${rangeLabel}, and how it was judged`}
      to="/risk/rules"
      toLabel="All Detection Rules"
      actions={
        <span className="flex flex-wrap gap-2">
          <Button
            component={Link}
            to="/risk/templates"
            size="compact-xs"
            variant="default"
            leftSection={<LayoutTemplate size={12} />}
          >
            Templates
          </Button>
          <Button
            component={Link}
            to="/risk/rules/create"
            size="compact-xs"
            color="ink"
            leftSection={<Plus size={12} />}
          >
            New Detection Rule
          </Button>
        </span>
      }
    >
      <div className="flex flex-col gap-5">
        <MiniStatGrid>
          <MiniStat
            label="Enabled"
            value={enabled}
            icon={Radar}
            to="/risk/rules?isEnabled=true"
          />
          <MiniStat
            label="Disabled"
            value={n(rules?.totalDisabled)}
            icon={PowerOff}
            to="/risk/rules?isDisabled=true"
          />
          <MiniStat
            label={`Active · ${rangeLabel}`}
            value={raising}
            icon={Siren}
          />
          <MiniStat
            label="Raise no risk"
            value={n(rules?.totalNoTarget)}
            icon={Crosshair}
            to="/risk/rules?hasNoTarget=true"
          />
          <MiniStat
            label="ATT&CK techniques"
            value={n(rules?.totalMitreTechnique)}
            icon={Swords}
          />
          <MiniStat
            label="No technique"
            value={n(rules?.totalNoMitreTechnique)}
            icon={Swords}
            to="/risk/rules?hasNoMitreTechnique=true"
          />
        </MiniStatGrid>

        {top.isLoading ? (
          <div className="h-40 motion-safe:animate-pulse rounded-lg bg-slate-100" />
        ) : items.length === 0 ? (
          <EmptyHint>
            {top.isError
              ? "The Detection Rules could not be loaded."
              : `No Detection Rule raised a Detection in the last ${rangeLabel}.`}
          </EmptyHint>
        ) : (
          <div className="min-w-0 overflow-x-auto rounded-lg border border-slate-200">
            <table className="w-full min-w-[760px] text-left text-xs">
              <thead className="border-b border-slate-200 bg-slate-50/70 text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
                <tr>
                  <th className="px-3 py-2 font-semibold">Detection Rule</th>
                  <th className="px-3 py-2 font-semibold">Severity</th>
                  <th className="px-3 py-2 text-right font-semibold">Raised</th>
                  <th className="px-3 py-2 text-right font-semibold">
                    To triage
                  </th>
                  <th className="w-2/5 px-3 py-2 font-semibold">Verdicts</th>
                  <th className="px-3 py-2 font-semibold">Last match</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {items.map((item) => {
                  const name = topItemName(item);
                  const judged =
                    item.totalTruePositive +
                    item.totalBenignPositive +
                    item.totalFalsePositive;
                  const path = (params: Record<string, string>) =>
                    detectionsPath(
                      { ...params, "detectionRuleRef.name": name },
                      periodMinutes,
                    );
                  return (
                    <tr key={item.key} className="align-top">
                      <td className="max-w-64 px-3 py-2">
                        <Link
                          to={`/risk/rules/${encodeURIComponent(name)}`}
                          className="font-semibold text-slate-900 underline-offset-2 [overflow-wrap:anywhere] hover:underline"
                        >
                          {item.displayName || name}
                        </Link>
                      </td>
                      <td className="px-3 py-2">
                        <SeverityBadge severity={item.maxSeverity} />
                      </td>
                      <td className="px-3 py-2 text-right font-semibold tabular-nums text-slate-800">
                        <Link
                          to={path({ triage: "all" })}
                          className="underline-offset-2 hover:underline"
                        >
                          {compact(item.count)}
                        </Link>
                      </td>
                      <td className="px-3 py-2 text-right tabular-nums text-slate-700">
                        {item.totalOpen > 0 ? (
                          <Link
                            to={path({})}
                            className="font-semibold underline-offset-2 hover:underline"
                          >
                            {compact(item.totalOpen)}
                          </Link>
                        ) : (
                          "0"
                        )}
                      </td>
                      <td className="px-3 py-2">
                        {judged === 0 ? (
                          <span className="text-slate-500">No verdict yet</span>
                        ) : (
                          <span className="flex flex-col gap-1">
                            <CompositionBar
                              segments={[
                                {
                                  label: "True",
                                  value: item.totalTruePositive,
                                  color: STATUS_COLORS.critical,
                                },
                                {
                                  label: "Benign",
                                  value: item.totalBenignPositive,
                                  color: seriesColor(0),
                                },
                                {
                                  label: "False",
                                  value: item.totalFalsePositive,
                                  color: STATUS_COLORS.warning,
                                },
                              ]}
                              total={judged}
                            />
                            {judged >= 5 &&
                              item.totalFalsePositive * 2 >= judged && (
                                <span className="text-micro font-semibold text-amber-700">
                                  {pct(item.totalFalsePositive, judged)}% false:
                                  tune this rule
                                </span>
                              )}
                          </span>
                        )}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2 text-slate-600">
                        <TimeAgo rfc3339={item.lastMatchAt} />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {(top.data?.totalCount ?? 0) > items.length && (
          <span className="text-micro font-normal text-slate-500">
            + {compact(top.data?.totalOther ?? 0)} Detections from{" "}
            {compact((top.data?.totalCount ?? 0) - items.length)} more
          </span>
        )}

        <Breakdown
          title="Rules by type"
          note={`${compact(n(rules?.totalNumber))} rules`}
        >
          <CompositionBar
            segments={[
              { label: "Threshold", value: n(rules?.totalThreshold) },
              { label: "New value", value: n(rules?.totalNewValue) },
              { label: "Sequence", value: n(rules?.totalSequence) },
              {
                label: "Impossible travel",
                value: n(rules?.totalImpossibleTravel),
              },
            ]}
            total={n(rules?.totalNumber)}
          />
        </Breakdown>

        <Breakdown title="Rules by mode">
          <CompositionBar
            segments={[
              { label: "Alert", value: n(rules?.totalAlert) },
              { label: "Signal", value: n(rules?.totalSignal) },
              { label: "Test", value: n(rules?.totalTest) },
            ]}
            total={n(rules?.totalNumber)}
          />
        </Breakdown>
      </div>
    </Panel>
  );
};

export default Rules;
