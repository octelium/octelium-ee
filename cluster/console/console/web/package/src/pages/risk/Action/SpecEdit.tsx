import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import SelectResourceMultiple from "@/components/ResourceLayout/SelectResourceMultiple";
import { Textarea } from "@mantine/core";
import * as React from "react";
import {
  ACTION_KINDS,
  ACTION_META,
  ActionKind,
  MAX_REASON,
  newActionType,
  reasonTooLong,
} from "../common";
import { RadioCards } from "../edit";

export const ActionSpecEdit = (props: {
  action: RiskP.Action_Spec;
  isPolicy: boolean;
  disabledKinds?: ActionKind[];
  onUpdate: () => void;
}) => {
  const { action, onUpdate } = props;
  const stash = React.useRef<Partial<Record<ActionKind, RiskP.Action_Spec["type"]>>>({});
  const kind = action.type.oneofKind;
  const restrict = action.type.oneofKind === "restrictAccess" ? action.type.restrictAccess : undefined;

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <RadioCards
        label="Action"
        value={kind}
        className="@3xl:grid-cols-3"
        options={ACTION_KINDS.map((value) => ({
          value,
          label: ACTION_META[value].label,
          icon: ACTION_META[value].icon,
          description:
            props.disabledKinds?.includes(value)
              ? "Needs a Session."
              : props.isPolicy && ACTION_META[value].isSession
                ? `${ACTION_META[value].description} Skipped for Users without a Session.`
                : ACTION_META[value].description,
        }))}
        onChange={(value) => {
          if (kind) stash.current[kind] = action.type;
          action.type = stash.current[value] ?? newActionType(value);
          onUpdate();
        }}
      />
      {restrict && (
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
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
          <SelectResourceMultiple
            api="core"
            kind="Service"
            label="Services"
            description="Leave empty to restrict every Service."
            clearable
            defaultValue={restrict.services}
            onChange={(resources) => {
              restrict.services = resources?.map((resource) => resource.metadata!.name) ?? [];
              onUpdate();
            }}
          />
        </div>
      )}
      <Textarea
        label="Reason"
        description={
          props.isPolicy
            ? "Optional. Shown on every Action this Response Policy creates."
            : "Optional. Shown on the Action and to other administrators."
        }
        autosize
        minRows={2}
        maxRows={4}
        value={action.reason}
        error={reasonTooLong(action.reason) ? `Use at most ${MAX_REASON} characters` : undefined}
        onChange={(event) => {
          action.reason = event.currentTarget.value;
          onUpdate();
        }}
      />
    </div>
  );
};
