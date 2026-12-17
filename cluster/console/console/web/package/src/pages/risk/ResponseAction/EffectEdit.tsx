import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import { SegmentedControl } from "@mantine/core";
import * as React from "react";
import {
  EFFECT_KINDS,
  EFFECT_META,
  Effect,
  EffectKind,
  newEffect,
} from "../common";
import { RadioCards, RefsPicker } from "../edit";

export const RestrictEdit = (props: {
  restrict: RiskP.ResponseAction_Spec_Effect_RestrictAccess;
  onUpdate: () => void;
}) => {
  const { restrict, onUpdate } = props;
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <DurationPicker
        title="For"
        description="Between 1 minute and 7 days."
        placeholder="Default: 1 hour"
        value={restrict.duration}
        onChange={(value) => {
          restrict.duration = value;
          onUpdate();
        }}
      />
      <div className="flex flex-col gap-1.5">
        <span className="text-xs font-semibold text-slate-800">Access to</span>
        <SegmentedControl
          className="w-fit"
          size="xs"
          aria-label="Access to"
          value={restrict.allServices ? "all" : "chosen"}
          data={[
            { value: "chosen", label: "Chosen Services" },
            { value: "all", label: "Every Service" },
          ]}
          onChange={(value) => {
            restrict.allServices = value === "all";
            if (restrict.allServices) {
              restrict.serviceRefs = [];
              restrict.namespaceRefs = [];
            }
            onUpdate();
          }}
        />
      </div>
      {!restrict.allServices && (
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
          <RefsPicker
            kind="Service"
            label="Services"
            description="Only these Services are restricted."
            value={restrict.serviceRefs}
            onChange={(refs) => {
              restrict.serviceRefs = refs;
              onUpdate();
            }}
          />
          <RefsPicker
            kind="Namespace"
            label="Namespaces"
            description="Every Service of these Namespaces."
            value={restrict.namespaceRefs}
            onChange={(refs) => {
              restrict.namespaceRefs = refs;
              onUpdate();
            }}
          />
        </div>
      )}
    </div>
  );
};

export const EffectEdit = (props: {
  effect?: Effect;
  onChange: (effect: Effect) => void;
  onUpdate: () => void;
}) => {
  const { effect } = props;
  const stash = React.useRef<Partial<Record<EffectKind, Effect>>>({});
  const kind = effect?.type.oneofKind;

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <RadioCards
        label="Effect"
        value={kind}
        className="@3xl:grid-cols-3"
        options={EFFECT_KINDS.map((value) => ({
          value,
          label: EFFECT_META[value].label,
          icon: EFFECT_META[value].icon,
          description: EFFECT_META[value].description,
        }))}
        onChange={(value) => {
          if (kind) stash.current[kind] = effect;
          props.onChange(stash.current[value] ?? newEffect(value));
        }}
      />
      {effect?.type.oneofKind === "restrictAccess" && (
        <RestrictEdit
          restrict={effect.type.restrictAccess}
          onUpdate={props.onUpdate}
        />
      )}
    </div>
  );
};
