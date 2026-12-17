import * as RiskP from "@/apis/riskv1/riskv1";
import EmptyState from "@/components/EmptyState";
import Meta from "@/components/Meta";
import RpcError from "@/components/RpcError";
import { listAllRisk } from "@/utils/pb/risk";
import { TextInput } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { LayoutTemplate, Search } from "lucide-react";
import * as React from "react";
import { useNavigate } from "react-router";
import {
  sortTemplates,
  TemplateCard,
  templateYAML,
  useDetectionRuleTemplates,
} from "../DetectionRule/Templates";

const useDetectionRuleNames = () =>
  useQuery({
    queryKey: ["risk", "detectionRuleNames"],
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      new Set(
        (
          (await listAllRisk("DetectionRule", RiskP.ListDetectionRuleOptions.create(), undefined, {
            abort: signal,
          })) as RiskP.DetectionRule[]
        ).map((item) => item.metadata?.name ?? ""),
      ),
  });

const matches = (template: RiskP.DetectionRuleTemplate, query: string) =>
  !query ||
  [
    template.name,
    template.displayName,
    template.description,
    ...(template.spec?.mitreTechniqueIDs ?? []),
  ].some((value) => value.toLowerCase().includes(query.toLowerCase()));

export default () => {
  const navigate = useNavigate();
  const templates = useDetectionRuleTemplates();
  const names = useDetectionRuleNames();
  const [query, setQuery] = React.useState("");

  const items = sortTemplates(templates.data ?? []).filter((template) =>
    matches(template, query.trim()),
  );

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-4 pb-8">
      <Meta title="Detection Rule templates" />
      <section className="overflow-hidden rounded-xl border border-slate-200 bg-white">
        <div className="flex items-start gap-3 border-b border-slate-100 bg-slate-50/60 px-4 py-4 sm:px-5">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-slate-900 text-white shadow-sm">
            <LayoutTemplate size={18} strokeWidth={2.25} />
          </span>
          <div>
            <h2 className="text-base font-bold tracking-tight text-slate-900">
              Built-in Detection Rules
            </h2>
            <p className="mt-1 max-w-2xl text-xs font-normal leading-relaxed text-slate-500">
              Tuned for well-known attacks. Pick one to create a Detection Rule
              from it; you can review and change every field before it is
              created.
            </p>
          </div>
        </div>
        <div className="px-4 py-3 sm:px-5">
          <TextInput
            size="xs"
            className="w-full sm:w-80"
            aria-label="Search templates"
            placeholder="Name, description or ATT&CK technique"
            leftSection={<Search size={12} />}
            value={query}
            onChange={(event) => setQuery(event.currentTarget.value)}
          />
        </div>
      </section>

      {templates.isError && <RpcError error={templates.error} />}
      {templates.isLoading && (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
          {[0, 1, 2, 3, 4, 5].map((key) => (
            <div key={key} className="h-40 animate-pulse rounded-xl border border-slate-200 bg-white" />
          ))}
        </div>
      )}
      {templates.data && items.length === 0 && <EmptyState title="No template matches" />}
      {items.length > 0 && (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
          {items.map((template) => (
            <TemplateCard
              key={template.name}
              template={template}
              actionLabel="Create Detection Rule"
              installed={names.data?.has(template.name)}
              onPick={(picked) =>
                navigate("/risk/rules/create", {
                  state: { seedYAML: templateYAML(picked) },
                })
              }
            />
          ))}
        </div>
      )}
    </div>
  );
};
