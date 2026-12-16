import * as RiskP from "@/apis/riskv1/riskv1";
import { ObjectReference } from "@/apis/metav1/metav1";
import { TONE_SOFT } from "@/components/ResourceLayout/overview";
import SelectResourceMultiple from "@/components/ResourceLayout/SelectResourceMultiple";
import { twMerge } from "@/lib/utils";
import { Switch } from "@mantine/core";
import { AlertTriangle, Check, Info, LucideIcon } from "lucide-react";
import * as React from "react";
import { FIELD_META, SEVERITIES, SEVERITY_META, Tone } from "./common";
import { mergeRefs } from "./refs";

export const EditSection = (props: {
  icon: LucideIcon;
  title: string;
  hint?: React.ReactNode;
  aside?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) => {
  const Icon = props.icon;
  return (
    <section
      className={twMerge(
        "flex flex-col gap-3 rounded-xl border border-slate-200 bg-white px-4 py-4 shadow-card",
        props.className,
      )}
    >
      <header className="flex items-start gap-2.5">
        <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-slate-200 bg-slate-50 text-slate-500">
          <Icon size={12} strokeWidth={2.3} />
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="text-body font-semibold text-slate-800">
            {props.title}
          </span>
          {props.hint && (
            <span className="text-xs font-normal leading-5 text-slate-500">
              {props.hint}
            </span>
          )}
        </span>
        {props.aside && <span className="shrink-0">{props.aside}</span>}
      </header>
      <div className="flex min-w-0 flex-col gap-3 pl-0 @2xl:pl-8">
        {props.children}
      </div>
    </section>
  );
};

export type RadioCardOption<T> = {
  value: T;
  label: string;
  description?: React.ReactNode;
  icon?: LucideIcon;
  tone?: Tone;
};

export const RadioCards = <T extends string | number>(props: {
  label: string;
  value?: T;
  options: RadioCardOption<T>[];
  onChange: (value: T) => void;
  className?: string;
}) => (
  <div
    role="radiogroup"
    aria-label={props.label}
    className={twMerge("grid grid-cols-1 gap-2 @xl:grid-cols-2", props.className)}
  >
    {props.options.map((option) => {
      const active = option.value === props.value;
      const Icon = option.icon;
      const tone = option.tone ?? "neutral";
      return (
        <button
          key={option.value}
          type="button"
          role="radio"
          aria-checked={active}
          onClick={() => !active && props.onChange(option.value)}
          className={twMerge(
            "flex min-w-0 cursor-pointer flex-col gap-1 rounded-xl border px-3 py-2.5 text-left outline-none transition-[border-color,box-shadow,background-color] duration-150 focus-visible:ring-2 focus-visible:ring-slate-400",
            active
              ? twMerge(
                  tone === "neutral"
                    ? "border-slate-900 bg-slate-50 text-slate-900"
                    : TONE_SOFT[tone],
                  "shadow-sm ring-1 ring-current/20",
                )
              : "border-slate-200 bg-white hover:border-slate-300",
          )}
        >
          <span className="flex min-w-0 items-center gap-2">
            {Icon && (
              <span
                className={twMerge(
                  "flex h-6 w-6 shrink-0 items-center justify-center rounded-md border",
                  active
                    ? "border-current/30 bg-white/60"
                    : "border-slate-200 bg-slate-50 text-slate-500",
                )}
              >
                <Icon size={13} strokeWidth={2.4} />
              </span>
            )}
            <span
              className={twMerge(
                "min-w-0 flex-1 text-xs font-bold",
                active ? "" : "text-slate-800",
              )}
            >
              {option.label}
            </span>
            {active && <Check size={13} strokeWidth={2.6} className="shrink-0" />}
          </span>
          {option.description && (
            <span
              className={twMerge(
                "text-micro leading-4",
                active ? "opacity-90" : "text-slate-500",
              )}
            >
              {option.description}
            </span>
          )}
        </button>
      );
    })}
  </div>
);

export const SeverityPicker = (props: {
  label?: string;
  value?: number;
  onChange: (value: number) => void;
  hideDescriptions?: boolean;
}) => (
  <RadioCards
    label={props.label ?? "Severity"}
    value={props.value}
    className={twMerge(
      "@xl:grid-cols-4",
      props.hideDescriptions && "grid-cols-2",
    )}
    options={SEVERITIES.map((severity) => ({
      value: severity,
      label: SEVERITY_META[severity].label,
      tone: SEVERITY_META[severity].tone,
      description: props.hideDescriptions
        ? undefined
        : SEVERITY_META[severity].description,
    }))}
    onChange={props.onChange}
  />
);

export const ChipToggles = <T extends string | number>(props: {
  label: string;
  hideLabel?: boolean;
  description?: string;
  value: T[];
  options: { value: T; label: string; disabled?: boolean; hint?: string }[];
  onChange: (value: T[]) => void;
  max?: number;
}) => {
  const id = React.useId();
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <span className="flex flex-col">
        <span
          id={id}
          className={twMerge(
            "text-xs font-semibold text-slate-800",
            props.hideLabel && "sr-only",
          )}
        >
          {props.label}
        </span>
        {props.description && (
          <span className="text-micro leading-4 text-slate-500">
            {props.description}
          </span>
        )}
      </span>
      <div role="group" aria-labelledby={id} className="flex flex-wrap gap-1.5">
        {props.options.map((option) => {
          const active = props.value.includes(option.value);
          const full =
            !active && props.max !== undefined && props.value.length >= props.max;
          const disabled = option.disabled || full;
          return (
            <button
              key={option.value}
              type="button"
              aria-pressed={active}
              disabled={disabled && !active}
              title={option.hint}
              onClick={() =>
                props.onChange(
                  active
                    ? props.value.filter((value) => value !== option.value)
                    : [...props.value, option.value],
                )
              }
              className={twMerge(
                "inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-1 text-xs font-semibold outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-slate-400 disabled:cursor-not-allowed disabled:opacity-45",
                active
                  ? "border-slate-900 bg-slate-900 text-white"
                  : "border-slate-200 bg-white text-slate-700 hover:border-slate-300 hover:bg-slate-50",
              )}
            >
              {active && <Check size={11} strokeWidth={2.8} />}
              {option.label}
            </button>
          );
        })}
      </div>
    </div>
  );
};

export const FieldToggles = (props: {
  label: string;
  description?: string;
  value: RiskP.Event_Field[];
  options: RiskP.Event_Field[];
  disabled?: RiskP.Event_Field[];
  max?: number;
  onChange: (value: RiskP.Event_Field[]) => void;
}) => (
  <ChipToggles
    label={props.label}
    description={props.description}
    value={props.value}
    max={props.max}
    options={props.options.map((field) => ({
      value: field,
      label: FIELD_META[field]?.label ?? `${field}`,
      disabled: props.disabled?.includes(field),
    }))}
    onChange={props.onChange}
  />
);

export const RefsPicker = (props: {
  api?: "core" | "risk";
  kind: string;
  label?: string;
  description?: string;
  required?: boolean;
  value: ObjectReference[];
  onChange: (value: ObjectReference[]) => void;
}) => (
  <SelectResourceMultiple
    api={props.api ?? "core"}
    kind={props.kind}
    label={props.label}
    description={props.description}
    required={props.required}
    clearable
    defaultValue={props.value.map((ref) => ref.name || ref.uid)}
    onChange={(resources, names) =>
      props.onChange(
        mergeRefs(props.value, names ?? [], resources ?? [], {
          apiVersion: `${props.api ?? "core"}/v1`,
          kind: props.kind,
        }),
      )
    }
  />
);

export const EnabledCard = (props: {
  disabled: boolean;
  label: string;
  enabledText: React.ReactNode;
  disabledText: React.ReactNode;
  onChange: (disabled: boolean) => void;
}) => (
  <div
    className={twMerge(
      "flex items-start gap-3 rounded-xl border px-4 py-3",
      props.disabled ? "border-amber-200 bg-amber-50/60" : "border-slate-200 bg-white",
    )}
  >
    <Switch
      checked={!props.disabled}
      aria-label={props.label}
      label={props.disabled ? "Disabled" : "Enabled"}
      description={props.disabled ? props.disabledText : props.enabledText}
      onChange={(event) => props.onChange(!event.target.checked)}
    />
  </div>
);

export const InfoCallout = (props: { children: React.ReactNode }) => (
  <div className="flex items-start gap-2.5 rounded-xl border border-blue-100 bg-blue-50/50 px-4 py-3 text-xs leading-5 text-slate-700">
    <Info size={14} className="mt-0.5 shrink-0 text-blue-700" />
    <span>{props.children}</span>
  </div>
);

export const IssuesBox = (props: { issues: string[]; title?: string }) =>
  props.issues.length > 0 ? (
    <div
      role="status"
      className="flex flex-col gap-1 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2"
    >
      <span className="flex items-center gap-1.5 text-xs font-semibold text-amber-800">
        <AlertTriangle size={12} /> {props.title ?? "Before saving"}
      </span>
      <ul className="list-disc pl-5 text-micro leading-5 text-amber-800">
        {props.issues.map((issue) => (
          <li key={issue}>{issue}</li>
        ))}
      </ul>
    </div>
  ) : null;

export const IssueCount = (props: { count: number }) =>
  props.count > 0 ? (
    <span className="inline-flex items-center gap-1 rounded-full bg-amber-50 px-1.5 py-px text-micro font-semibold text-amber-700">
      <AlertTriangle size={10} strokeWidth={2.5} />
      {props.count} to fix
    </span>
  ) : null;
