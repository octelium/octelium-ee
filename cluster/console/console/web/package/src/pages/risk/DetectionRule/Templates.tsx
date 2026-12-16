import * as RiskP from "@/apis/riskv1/riskv1";
import { Metadata } from "@/apis/metav1/metav1";
import { twMerge } from "@/lib/utils";
import { getClientRisk } from "@/utils/client";
import { resourceToYAML } from "@/utils/pb";
import { useQuery } from "@tanstack/react-query";
import {
  CATEGORY_META,
  CategoryLabel,
  RULE_META,
  SeverityBadge,
} from "../common";
import { describeRule, getRuleKind } from "./rules";

export const useDetectionRuleTemplates = () =>
  useQuery({
    queryKey: ["risk", "detectionRuleTemplates"],
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().listDetectionRuleTemplate(
          RiskP.ListDetectionRuleTemplateOptions.create(),
          { abort: signal },
        )
      ).response.items,
  });

export const templateYAML = (template: RiskP.DetectionRuleTemplate) =>
  resourceToYAML(
    RiskP.DetectionRule.create({
      apiVersion: "risk/v1",
      kind: "DetectionRule",
      metadata: Metadata.create({
        name: template.name,
        displayName: template.displayName,
        description: template.description,
      }),
      spec: template.spec,
    }),
  );

export const TemplateCard = (props: {
  template: RiskP.DetectionRuleTemplate;
  onPick: (template: RiskP.DetectionRuleTemplate) => void;
  actionLabel: string;
  installed?: boolean;
  compact?: boolean;
}) => {
  const { template } = props;
  const kind = getRuleKind(template.spec);
  const Icon = kind ? RULE_META[kind].icon : undefined;
  return (
    <button
      type="button"
      onClick={() => props.onPick(template)}
      aria-label={`${props.actionLabel}: ${template.displayName || template.name}`}
      className="group flex min-w-0 cursor-pointer flex-col gap-2 rounded-xl border border-slate-200 bg-white px-3.5 py-3 text-left shadow-card outline-none transition-colors duration-150 hover:border-slate-400 focus-visible:ring-2 focus-visible:ring-slate-400"
    >
      <span className="flex min-w-0 items-start gap-2.5">
        {Icon && (
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-slate-200 bg-slate-50 text-slate-600 group-hover:text-slate-900">
            <Icon size={14} strokeWidth={2.3} />
          </span>
        )}
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="text-body font-semibold text-slate-900 [overflow-wrap:anywhere]">
            {template.displayName || template.name}
          </span>
          <span className="truncate font-mono text-micro text-slate-500">
            {template.name}
          </span>
        </span>
        <SeverityBadge severity={template.spec?.severity} />
      </span>
      <span
        className={twMerge(
          "text-xs leading-5 text-slate-600",
          props.compact && "line-clamp-3",
        )}
      >
        {template.description}
      </span>
      {!props.compact && (
        <span className="rounded-lg border border-slate-100 bg-slate-50 px-2.5 py-1.5 text-micro leading-4 text-slate-600">
          {describeRule(template.spec)}
        </span>
      )}
      <span className="mt-auto flex min-w-0 items-center gap-3 border-t border-slate-100 pt-2 text-micro text-slate-500">
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
          <CategoryLabel category={template.spec?.category} />
          {kind && <span>{RULE_META[kind].label}</span>}
          {props.installed && (
            <span className="font-semibold text-emerald-700">
              Already created
            </span>
          )}
        </span>
        <span className="shrink-0 font-semibold text-slate-700 group-hover:text-slate-900">
          {props.actionLabel} →
        </span>
      </span>
    </button>
  );
};

export const sortTemplates = (templates: RiskP.DetectionRuleTemplate[]) =>
  [...templates].sort(
    (a, b) =>
      (a.spec?.category ?? 0) - (b.spec?.category ?? 0) ||
      (b.spec?.severity ?? 0) - (a.spec?.severity ?? 0) ||
      a.name.localeCompare(b.name),
  );

export const templateCategories = (templates: RiskP.DetectionRuleTemplate[]) =>
  [...new Set(templates.map((template) => template.spec?.category ?? 0))]
    .filter((category) => CATEGORY_META[category])
    .sort((a, b) => a - b);
