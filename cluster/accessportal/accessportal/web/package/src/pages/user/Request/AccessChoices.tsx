import * as AccessP from "@/apis/accessv1/accessv1";
import { Badge, Eyebrow } from "@/ui";
import { formatDuration, minAALLabel } from "@/utils";
import { twMerge } from "@/lib/utils";
import { ChevronRight, Layers } from "lucide-react";

export const CatalogChoices = (props: {
  catalogs: AccessP.UserCatalog[];
  onSelect: (catalog: AccessP.UserCatalog) => void;
}) => (
  <div className="flex min-w-0 flex-col gap-2">
    <Eyebrow>Choose a catalog</Eyebrow>
    <p className="text-xs leading-5 text-slate-600">
      {props.catalogs.length === 1
        ? "This service is only available as part of the entire catalog."
        : "Compare the services and access levels included with each option."}
    </p>
    {props.catalogs.map((catalog) => {
      const title = catalog.metadata?.displayName || catalog.metadata?.name;
      return (
        <button
          key={catalog.metadata?.name}
          type="button"
          className="flex min-w-0 items-center gap-3 rounded-xl border border-slate-200 bg-white px-3 py-3 text-left shadow-card transition-colors hover:border-slate-400 hover:bg-slate-50 focus-visible:ring-2 focus-visible:ring-slate-400"
          onClick={() => props.onSelect(catalog)}
        >
          <Layers size={16} className="shrink-0 text-slate-500" />
          <span className="flex min-w-0 flex-1 flex-col gap-1.5 text-xs text-slate-600 [overflow-wrap:anywhere]">
            <span className="flex flex-wrap items-center gap-2">
              <span className="text-sm font-semibold text-slate-900">
                {title}
              </span>
              {catalog.allowPartialRequests ? (
                <Badge tone="emerald">This service only</Badge>
              ) : (
                <Badge tone="amber">Entire catalog required</Badge>
              )}
            </span>
            {catalog.metadata?.description && (
              <span>{catalog.metadata.description}</span>
            )}
            <span>
              {catalog.totalService} service
              {catalog.totalService === 1 ? "" : "s"}
              {catalog.membership === AccessP.Catalog_Spec_Membership.DYNAMIC &&
                " · Dynamic membership"}
              {catalog.requirements?.ticket?.isRequired && " · Ticket required"}
              {catalog.requirements?.justification?.isRequired &&
                " · Justification required"}
            </span>
            <span className="flex flex-wrap gap-1">
              {catalog.accessLevels.map((level) => (
                <Badge key={level.name}>
                  {level.displayName || level.name}
                  {level.maxDuration &&
                    " · Up to " + formatDuration(level.maxDuration)}
                </Badge>
              ))}
            </span>
          </span>
          <ChevronRight size={16} className="shrink-0 text-slate-500" />
        </button>
      );
    })}
  </div>
);

export const AccessLevels = (props: {
  levels: AccessP.UserCatalog_AccessLevel[];
  selected?: string;
  fixed: boolean;
  onChange: (name: string) => void;
}) => (
  <div
    role="radiogroup"
    aria-label="Access level"
    className="flex min-w-0 flex-col gap-2"
  >
    <Eyebrow>Access level</Eyebrow>
    {props.levels.map((level) => {
      const selected = props.selected === level.name;
      const title = level.displayName || level.name;
      const full = level.type === AccessP.UserCatalog_AccessLevel_Type.FULL;
      return (
        <label
          key={level.name}
          className={twMerge(
            "flex min-w-0 items-start gap-3 rounded-lg border border-slate-200 bg-white p-3 focus-within:ring-2 focus-within:ring-slate-400",
            !props.fixed && "cursor-pointer hover:border-slate-400",
            selected && "border-slate-500 bg-slate-50",
            props.fixed && !selected && "opacity-60",
          )}
        >
          <input
            type="radio"
            name="access-level"
            aria-label={title}
            className="mt-1 shrink-0 accent-slate-900"
            checked={selected}
            disabled={props.fixed}
            onChange={() => props.onChange(level.name)}
          />
          <span className="flex min-w-0 flex-1 flex-col gap-1 text-xs leading-5 text-slate-600 [overflow-wrap:anywhere]">
            <span className="flex flex-wrap items-center gap-2">
              <span className="text-body font-semibold text-slate-900">
                {title}
              </span>
              {full ? (
                title !== "Full access" && <Badge>Full access</Badge>
              ) : (
                <Badge>Restricted</Badge>
              )}
              {level.overridesGuardrails && (
                <Badge tone="amber">Overrides guardrails</Badge>
              )}
            </span>
            {level.description && <span>{level.description}</span>}
            <span className="flex flex-wrap gap-x-3 text-slate-500">
              {level.defaultDuration && (
                <span>Default {formatDuration(level.defaultDuration)}</span>
              )}
              {level.maxDuration && (
                <span>Up to {formatDuration(level.maxDuration)}</span>
              )}
              {!!level.minAAL && <span>{minAALLabel(level.minAAL)}</span>}
            </span>
          </span>
        </label>
      );
    })}
  </div>
);
