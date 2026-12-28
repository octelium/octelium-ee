import DurationPicker from "@/components/DurationPicker";
import StepUpFields from "@/pages/core/Policy/edit/StepUpFields";
import { SegmentedControl } from "@mantine/core";
import * as React from "react";
import {
  EFFECT_KINDS,
  EFFECT_META,
  Effect,
  EffectKind,
  effectScope,
  newEffect,
  STEP_UP_DENIED_TEXT,
} from "../common";
import { InfoCallout, RadioCards, RefsPicker } from "../edit";

const SCOPE_TEXT = {
  restrictAccess: {
    access: "Access to",
    duration: "Default: 1 hour",
    services: "Only these Services are restricted.",
  },
  requireStepUp: {
    access: "To access",
    duration: "Default: 24 hours",
    services: "Only these Services require it.",
  },
};

const ScopeEdit = (props: {
  scope: NonNullable<ReturnType<typeof effectScope>>;
  text: (typeof SCOPE_TEXT)[keyof typeof SCOPE_TEXT];
  onUpdate: () => void;
}) => {
  const { scope, text, onUpdate } = props;
  return (
    <>
      <DurationPicker
        title="For"
        description="Between 1 minute and 7 days."
        placeholder={text.duration}
        value={scope.duration}
        onChange={(value) => {
          scope.duration = value;
          onUpdate();
        }}
      />
      <div className="flex flex-col gap-1.5">
        <span className="text-xs font-semibold text-slate-800">
          {text.access}
        </span>
        <SegmentedControl
          className="w-fit"
          size="xs"
          aria-label={text.access}
          value={scope.allServices ? "all" : "chosen"}
          data={[
            { value: "chosen", label: "Chosen Services" },
            { value: "all", label: "Every Service" },
          ]}
          onChange={(value) => {
            scope.allServices = value === "all";
            if (scope.allServices) {
              scope.serviceRefs = [];
              scope.namespaceRefs = [];
            }
            onUpdate();
          }}
        />
      </div>
      {!scope.allServices && (
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
          <RefsPicker
            kind="Service"
            label="Services"
            description={text.services}
            value={scope.serviceRefs}
            onChange={(refs) => {
              scope.serviceRefs = refs;
              onUpdate();
            }}
          />
          <RefsPicker
            kind="Namespace"
            label="Namespaces"
            description="Every Service of these Namespaces."
            value={scope.namespaceRefs}
            onChange={(refs) => {
              scope.namespaceRefs = refs;
              onUpdate();
            }}
          />
        </div>
      )}
    </>
  );
};

export const EffectFields = (props: {
  effect?: Effect;
  onUpdate: () => void;
}) => {
  const type = props.effect?.type;
  switch (type?.oneofKind) {
    case "restrictAccess":
      return (
        <div className="flex min-w-0 flex-col gap-3">
          <ScopeEdit
            scope={type.restrictAccess}
            text={SCOPE_TEXT.restrictAccess}
            onUpdate={props.onUpdate}
          />
        </div>
      );
    case "requireStepUp":
      return (
        <div className="flex min-w-0 flex-col gap-3">
          <ScopeEdit
            scope={type.requireStepUp}
            text={SCOPE_TEXT.requireStepUp}
            onUpdate={props.onUpdate}
          />
          <StepUpFields
            value={type.requireStepUp.stepUp}
            agePlaceholder="Default: once is enough"
            onChange={(stepUp) => {
              type.requireStepUp.stepUp = stepUp;
              props.onUpdate();
            }}
          />
          <InfoCallout>{STEP_UP_DENIED_TEXT}</InfoCallout>
        </div>
      );
    default:
      return null;
  }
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
      <EffectFields effect={effect} onUpdate={props.onUpdate} />
    </div>
  );
};
