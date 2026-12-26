import * as RiskP from "@/apis/riskv1/riskv1";
import { Metadata } from "@/apis/metav1/metav1";
import { ListDetectionRuleOptions } from "@/apis/visibilityv1/risk/vriskv1";
import { twMerge } from "@/lib/utils";
import { getClientRisk, getClientVisibilityRisk } from "@/utils/client";
import { resourceToYAML } from "@/utils/pb";
import { TextInput } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { getHiddenMode, RULE_META, SeverityBadge } from "../common";
import { ChipToggles } from "../edit";
import { describeRule, getRuleKind } from "./rules";

export const TEMPLATE_CATEGORIES: {
  value: RiskP.DetectionRuleTemplate_Category;
  label: string;
}[] = [
  {
    value: RiskP.DetectionRuleTemplate_Category.AUTHENTICATION,
    label: "Authentication",
  },
  { value: RiskP.DetectionRuleTemplate_Category.ACCESS, label: "Access" },
  {
    value: RiskP.DetectionRuleTemplate_Category.INFRASTRUCTURE,
    label: "Infrastructure",
  },
  {
    value: RiskP.DetectionRuleTemplate_Category.NETWORK,
    label: "Web and network",
  },
  { value: RiskP.DetectionRuleTemplate_Category.AI, label: "AI" },
  {
    value: RiskP.DetectionRuleTemplate_Category.ADMINISTRATION,
    label: "Administration",
  },
];

const categoryLabel = (category: RiskP.DetectionRuleTemplate_Category) =>
  TEMPLATE_CATEGORIES.find((item) => item.value === category)?.label ?? "";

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

export const useAllDetectionRules = () =>
  useQuery({
    queryKey: ["risk", "allDetectionRules"],
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientVisibilityRisk().listDetectionRule(
          ListDetectionRuleOptions.create({ common: { itemsPerPage: 1000 } }),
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
  const mode = getHiddenMode(template.spec?.mode);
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
          {categoryLabel(template.category) && (
            <span>{categoryLabel(template.category)}</span>
          )}
          {kind && <span>{RULE_META[kind].label}</span>}
          {mode && <span title={mode.description}>{mode.label}</span>}
          {(template.spec?.mitreTechniqueIDs ?? []).map((id) => (
            <span key={id} className="font-mono">
              {id}
            </span>
          ))}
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

const sortTemplates = (templates: RiskP.DetectionRuleTemplate[]) =>
  [...templates].sort(
    (a, b) =>
      (b.spec?.severity ?? 0) - (a.spec?.severity ?? 0) ||
      a.name.localeCompare(b.name),
  );

export type TemplateFilterValue = {
  query: string;
  categories: RiskP.DetectionRuleTemplate_Category[];
};

export const EMPTY_TEMPLATE_FILTER: TemplateFilterValue = {
  query: "",
  categories: [],
};

const matchesQuery = (template: RiskP.DetectionRuleTemplate, query: string) =>
  !query ||
  [
    template.name,
    template.displayName,
    template.description,
    categoryLabel(template.category),
    ...(template.spec?.mitreTechniqueIDs ?? []),
  ].some((value) => value.toLowerCase().includes(query.toLowerCase()));

export const filterTemplates = (
  templates: RiskP.DetectionRuleTemplate[],
  filter: TemplateFilterValue,
) =>
  sortTemplates(templates).filter(
    (template) =>
      (filter.categories.length === 0 ||
        filter.categories.includes(template.category)) &&
      matchesQuery(template, filter.query.trim()),
  );

export const TemplateFilter = (props: {
  templates: RiskP.DetectionRuleTemplate[];
  value: TemplateFilterValue;
  onChange: (value: TemplateFilterValue) => void;
}) => {
  const options = TEMPLATE_CATEGORIES.map((item) => ({
    ...item,
    count: props.templates.filter(
      (template) => template.category === item.value,
    ).length,
  })).filter((item) => item.count > 0);
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
      <TextInput
        size="xs"
        className="w-full sm:w-80"
        aria-label="Search templates"
        placeholder="Name, description or ATT&CK technique"
        leftSection={<Search size={12} />}
        value={props.value.query}
        onChange={(event) =>
          props.onChange({ ...props.value, query: event.currentTarget.value })
        }
      />
      {options.length > 1 && (
        <ChipToggles
          label="Template categories"
          hideLabel
          value={props.value.categories}
          options={options.map((item) => ({
            value: item.value,
            label: `${item.label} (${item.count})`,
          }))}
          onChange={(categories) => props.onChange({ ...props.value, categories })}
        />
      )}
    </div>
  );
};
