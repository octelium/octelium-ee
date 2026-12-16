import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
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
    <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-3">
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
      <RefsPicker
        kind="Service"
        label="Services"
        description="Leave both empty to restrict every Service."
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
