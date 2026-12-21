import { Service, Service_Spec_Criticality as Criticality } from "@/apis/corev1/corev1";
import EditItemWrap from "@/components/ResourceLayout/EditItemWrap";
import { OverviewTone, TonePill, TONE_TEXT } from "@/components/ResourceLayout/overview";
import { useUpdateResource } from "@/pages/utils/resource";
import { isResourceReadOnly } from "@/pages/utils/resourceRegistry";
import { printServiceCriticality, SERVICE_CRITICALITIES } from "@/utils/pb";
import { Select } from "@mantine/core";
import {
  Check,
  CircleHelp,
  LucideIcon,
  OctagonAlert,
  SignalHigh,
  SignalLow,
  SignalMedium,
} from "lucide-react";

const levels: Record<
  Criticality,
  { icon: LucideIcon; tone: OverviewTone; hint: string }
> = {
  [Criticality.CRITICALITY_UNSET]: {
    icon: CircleHelp,
    tone: "neutral",
    hint: "Impact not assessed",
  },
  [Criticality.LOW]: {
    icon: SignalLow,
    tone: "success",
    hint: "Limited impact on operations",
  },
  [Criticality.MEDIUM]: {
    icon: SignalMedium,
    tone: "info",
    hint: "Disruption to a team or workflow",
  },
  [Criticality.HIGH]: {
    icon: SignalHigh,
    tone: "warning",
    hint: "Major disruption or sensitive data exposure",
  },
  [Criticality.CRITICAL]: {
    icon: OctagonAlert,
    tone: "danger",
    hint: "Severe impact on essential operations",
  },
};

const criticalityLevel = (value?: Criticality) =>
  levels[value ?? Criticality.CRITICALITY_UNSET] ??
  levels[Criticality.CRITICALITY_UNSET];

const options = SERVICE_CRITICALITIES.map(({ label, value }) => ({
  label,
  value: String(value),
}));

export const CriticalitySelect = (props: {
  value: Criticality;
  onChange: (value: Criticality) => void;
  compact?: boolean;
  disabled?: boolean;
}) => {
  const { icon: Icon, tone } = criticalityLevel(props.value);
  return (
    <Select
      label={props.compact ? undefined : "Criticality"}
      aria-label="Criticality"
      size={props.compact ? "xs" : "sm"}
      disabled={props.disabled}
      placeholder={printServiceCriticality()}
      clearable
      clearButtonProps={{ "aria-label": "Clear criticality" }}
      allowDeselect={false}
      data={options}
      value={props.value ? String(props.value) : null}
      onChange={(value) => props.onChange(Number(value))}
      leftSection={props.compact ? undefined : (
        <Icon size={16} className={TONE_TEXT[tone]} />
      )}
      comboboxProps={{ width: "min(300px, calc(100vw - 32px))" }}
      renderOption={({ option, checked }) => {
        const level = criticalityLevel(Number(option.value));
        return (
          <span className="flex w-full items-center gap-2.5">
            <level.icon size={18} className={TONE_TEXT[level.tone]} />
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="text-body font-semibold">{option.label}</span>
              <span className="text-xs leading-4 text-slate-500">
                {level.hint}
              </span>
            </span>
            {checked && <Check size={14} />}
          </span>
        );
      }}
    />
  );
};

export const ServiceCriticality = ({ item }: { item: Service }) => {
  const mutation = useUpdateResource();
  const value = item.spec?.criticality;
  const level = criticalityLevel(value);
  const pill = (
    <TonePill tone={level.tone} icon={level.icon}>
      {printServiceCriticality(value)}
    </TonePill>
  );

  const control = value === undefined || isResourceReadOnly(item) ? pill : (
    <EditItemWrap
      label="criticality"
      mutation={mutation}
      showComponent={pill}
      editComponent={
        <CriticalitySelect
          compact
          value={value}
          disabled={mutation.isPending}
          onChange={(criticality) => {
            const next = Service.clone(item);
            next.spec!.criticality = criticality;
            mutation.mutate(next);
          }}
        />
      }
    />
  );

  return (
    <div className="flex flex-col items-start gap-1">
      {control}
      <span className="text-xs font-normal leading-4 text-slate-500">
        {level.hint}
      </span>
    </div>
  );
};
