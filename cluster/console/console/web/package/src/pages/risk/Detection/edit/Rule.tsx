import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import { useListKeys } from "@/utils/forms";
import { ActionIcon, Button, NumberInput, SegmentedControl, Select, Tooltip } from "@mantine/core";
import { ArrowRight, Plus, Trash2 } from "lucide-react";
import * as React from "react";
import { FIELDS, FIELD_META, RULE_KINDS, RULE_META, RuleKind } from "../../common";
import { FieldToggles, RadioCards } from "../../edit";
import {
  DEFAULT_LEARNING_PERIOD,
  DEFAULT_MAX_SPAN,
  DEFAULT_MAX_SPEED,
  DEFAULT_MIN_ACTIVE_DAYS,
  DEFAULT_MIN_DISTANCE,
  MAX_CONDITIONS,
  MAX_GROUP_BY,
  MAX_MAX_SPEED,
  MAX_MIN_DISTANCE,
  MAX_NEW_VALUE_FIELDS,
  MAX_STEP_MIN_COUNT,
  MAX_THRESHOLD_MIN,
  MIN_MAX_SPEED,
} from "../rules";
import { FilterEdit } from "./Filter";

const Aggregation = RiskP.Detection_Spec_Threshold_Condition_Aggregation;

export const RuleKindPicker = (props: {
  value?: RuleKind;
  onChange: (kind: RuleKind) => void;
}) => (
  <RadioCards
    label="Rule"
    value={props.value}
    className="@3xl:grid-cols-4"
    options={RULE_KINDS.map((kind) => ({
      value: kind,
      label: RULE_META[kind].label,
      description: RULE_META[kind].description,
      icon: RULE_META[kind].icon,
    }))}
    onChange={props.onChange}
  />
);

const GroupByEdit = (props: {
  value: RiskP.Event_Field[];
  min?: number;
  disabled?: RiskP.Event_Field[];
  description: string;
  onChange: (value: RiskP.Event_Field[]) => void;
}) => (
  <FieldToggles
    label={props.min ? "Group by" : "Group by (optional)"}
    description={props.description}
    value={props.value}
    options={FIELDS}
    disabled={props.disabled}
    max={MAX_GROUP_BY}
    onChange={props.onChange}
  />
);

const ConditionRow = (props: {
  condition: RiskP.Detection_Spec_Threshold_Condition;
  groupBy: RiskP.Event_Field[];
  index: number;
  canRemove: boolean;
  onUpdate: () => void;
  onRemove: () => void;
}) => {
  const { condition, onUpdate } = props;
  const distinct = condition.aggregation === Aggregation.DISTINCT_COUNT;
  return (
    <li className="flex min-w-0 flex-wrap items-end gap-3 rounded-lg border border-slate-200 bg-white px-3 py-2.5">
      <span className="pb-1.5 text-micro font-bold uppercase tracking-[0.06em] text-slate-400">
        {props.index === 0 ? "At least" : "and at least"}
      </span>
      <NumberInput
        className="w-32"
        label="Minimum"
        min={1}
        max={MAX_THRESHOLD_MIN}
        allowDecimal={false}
        allowNegative={false}
        thousandSeparator=","
        value={condition.min || ""}
        onChange={(value) => {
          condition.min = typeof value === "number" ? value : Number(value) || 0;
          onUpdate();
        }}
      />
      <div className="flex min-w-0 flex-col gap-1">
        <span className="text-xs font-semibold text-slate-800">Of</span>
        <SegmentedControl
          size="xs"
          aria-label="Aggregation"
          value={distinct ? "distinct" : "count"}
          data={[
            { value: "count", label: "Events" },
            { value: "distinct", label: "Distinct values" },
          ]}
          onChange={(value) => {
            condition.aggregation =
              value === "distinct" ? Aggregation.DISTINCT_COUNT : Aggregation.COUNT;
            if (value !== "distinct") condition.field = RiskP.Event_Field.FIELD_UNSET;
            onUpdate();
          }}
        />
      </div>
      {distinct && (
        <Select
          className="w-44"
          label="Field"
          placeholder="Choose a field"
          allowDeselect={false}
          data={FIELDS.map((field) => ({
            value: `${field}`,
            label: FIELD_META[field].plural,
            disabled: props.groupBy.includes(field),
          }))}
          value={condition.field ? `${condition.field}` : null}
          onChange={(value) => {
            condition.field = Number(value ?? 0);
            onUpdate();
          }}
        />
      )}
      <Tooltip label="Remove condition" withArrow>
        <ActionIcon
          variant="subtle"
          color="red"
          size="sm"
          className="mb-1.5 ml-auto"
          aria-label={`Remove condition ${props.index + 1}`}
          disabled={!props.canRemove}
          onClick={props.onRemove}
        >
          <Trash2 size={13} />
        </ActionIcon>
      </Tooltip>
    </li>
  );
};

const ThresholdEdit = (props: {
  rule: RiskP.Detection_Spec_Threshold;
  onUpdate: () => void;
}) => {
  const rows = useListKeys();
  const { rule, onUpdate } = props;
  return (
    <>
      <GroupByEdit
        value={rule.groupBy}
        description="Each group is counted on its own. Events with an empty grouping field are ignored. Without grouping, all the Events are counted together."
        disabled={rule.conditions
          .filter((condition) => condition.aggregation === Aggregation.DISTINCT_COUNT)
          .map((condition) => condition.field)}
        onChange={(value) => {
          rule.groupBy = value;
          onUpdate();
        }}
      />
      <div className="flex min-w-0 flex-col gap-2">
        <span className="flex flex-col">
          <span className="text-xs font-semibold text-slate-800">Conditions</span>
          <span className="text-micro leading-4 text-slate-500">
            Within an interval, a group raises a Signal when every condition is met.
          </span>
        </span>
        <ul className="flex min-w-0 flex-col gap-2">
          {rule.conditions.map((condition, index) => (
            <ConditionRow
              key={rows.keyAt("conditions", index)}
              condition={condition}
              groupBy={rule.groupBy}
              index={index}
              canRemove={rule.conditions.length > 1}
              onUpdate={onUpdate}
              onRemove={() => {
                rule.conditions.splice(index, 1);
                rows.removeAt("conditions", index);
                onUpdate();
              }}
            />
          ))}
        </ul>
        {rule.conditions.length < MAX_CONDITIONS && (
          <Button
            variant="default"
            size="compact-sm"
            className="w-fit"
            leftSection={<Plus size={13} />}
            onClick={() => {
              rule.conditions.push(
                RiskP.Detection_Spec_Threshold_Condition.create({
                  aggregation: Aggregation.DISTINCT_COUNT,
                  min: 5,
                }),
              );
              onUpdate();
            }}
          >
            Add condition
          </Button>
        )}
      </div>
    </>
  );
};

const NewValueEdit = (props: {
  rule: RiskP.Detection_Spec_NewValue;
  onUpdate: () => void;
}) => {
  const { rule, onUpdate } = props;
  return (
    <>
      <FieldToggles
        label="Learn the values of"
        description="Up to 3 fields. Their combination is learned: a new combination raises a Signal."
        value={rule.fields}
        options={FIELDS}
        disabled={rule.groupBy}
        max={MAX_NEW_VALUE_FIELDS}
        onChange={(value) => {
          rule.fields = value;
          onUpdate();
        }}
      />
      <GroupByEdit
        value={rule.groupBy}
        description="The values are learned for each group on its own, for instance the countries of each User. Without grouping, they are learned for the whole Cluster."
        disabled={rule.fields}
        onChange={(value) => {
          rule.groupBy = value;
          onUpdate();
        }}
      />
      <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
        <DurationPicker
          title="Learning period"
          description="How long the values are remembered. Between 1 and 30 days."
          placeholder={`Default: ${DEFAULT_LEARNING_PERIOD / 86400} days`}
          value={rule.learningPeriod}
          onChange={(value) => {
            rule.learningPeriod = value;
            onUpdate();
          }}
        />
        <NumberInput
          label="Active days before alerting"
          description="A group raises no Signal until it has been seen on this many distinct days."
          placeholder={`Default: ${DEFAULT_MIN_ACTIVE_DAYS}`}
          min={0}
          max={30}
          allowDecimal={false}
          allowNegative={false}
          value={rule.minActiveDays || ""}
          onChange={(value) => {
            rule.minActiveDays = typeof value === "number" ? value : 0;
            onUpdate();
          }}
        />
      </div>
    </>
  );
};

const StepCard = (props: {
  step: RiskP.Detection_Spec_Sequence_Step;
  index: number;
  kinds: RiskP.Event_Kind[];
  onUpdate: () => void;
}) => {
  const { step, index, onUpdate } = props;
  if (!step.filter) step.filter = RiskP.EventFilter.create();
  const last = index === 1;
  return (
    <li className="flex min-w-0 flex-1 flex-col gap-3 rounded-lg border border-slate-200 bg-slate-50/40 px-3 py-3">
      <span className="flex items-center gap-2">
        <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-slate-900 text-micro font-bold text-white">
          {index + 1}
        </span>
        <span className="text-xs font-bold text-slate-800">
          {last ? "Then this Event" : "First these Events"}
        </span>
      </span>
      <FilterEdit
        filter={step.filter}
        kinds={props.kinds}
        emptyLabel="Add at least one condition to tell the step apart."
        onUpdate={onUpdate}
      />
      {!last && (
        <NumberInput
          className="max-w-48"
          label="At least"
          description="Events of this step"
          placeholder="Default: 1"
          min={1}
          max={MAX_STEP_MIN_COUNT}
          allowDecimal={false}
          allowNegative={false}
          value={step.minCount || ""}
          onChange={(value) => {
            step.minCount = typeof value === "number" ? value : 0;
            onUpdate();
          }}
        />
      )}
    </li>
  );
};

const SequenceEdit = (props: {
  rule: RiskP.Detection_Spec_Sequence;
  kinds: RiskP.Event_Kind[];
  onUpdate: () => void;
}) => {
  const { rule, onUpdate } = props;
  while (rule.steps.length < 2) rule.steps.push(RiskP.Detection_Spec_Sequence_Step.create());
  return (
    <>
      <GroupByEdit
        min={1}
        value={rule.groupBy}
        description="Both steps must happen for the same group, for instance the same User."
        onChange={(value) => {
          rule.groupBy = value;
          onUpdate();
        }}
      />
      <ol className="flex min-w-0 flex-col items-stretch gap-2 @4xl:flex-row">
        {rule.steps.slice(0, 2).map((step, index) => (
          <StepFragment key={index === 0 ? "first" : "last"} index={index}>
            <StepCard step={step} index={index} kinds={props.kinds} onUpdate={onUpdate} />
          </StepFragment>
        ))}
      </ol>
      <div className="max-w-sm">
        <DurationPicker
          title="Within"
          description="The longest time between the first counted Event and the last step. Between 1 minute and 24 hours."
          placeholder={`Default: ${DEFAULT_MAX_SPAN / 3600} hour`}
          value={rule.maxSpan}
          onChange={(value) => {
            rule.maxSpan = value;
            onUpdate();
          }}
        />
      </div>
    </>
  );
};

const StepFragment = (props: { index: number; children: React.ReactNode }) => (
  <>
    {props.index > 0 && (
      <li
        aria-hidden="true"
        className="flex shrink-0 items-center justify-center self-center text-slate-400"
      >
        <ArrowRight size={16} className="rotate-90 @4xl:rotate-0" />
      </li>
    )}
    {props.children}
  </>
);

const TravelEdit = (props: {
  rule: RiskP.Detection_Spec_ImpossibleTravel;
  onUpdate: () => void;
}) => {
  const { rule, onUpdate } = props;
  return (
    <>
      <p className="text-xs leading-5 text-slate-600">
        Compares the locations of two consecutive successful sign-ins of each
        User. The accuracy of both locations is subtracted from the distance,
        and sign-ins without a known location are skipped.
      </p>
      <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
        <NumberInput
          label="Fastest plausible speed"
          description={`In km/h, between ${MIN_MAX_SPEED} and ${MAX_MAX_SPEED.toLocaleString()}.`}
          placeholder={`Default: ${DEFAULT_MAX_SPEED.toLocaleString()}`}
          suffix=" km/h"
          thousandSeparator=","
          min={0}
          max={MAX_MAX_SPEED}
          allowDecimal={false}
          allowNegative={false}
          value={rule.maxSpeedKmh || ""}
          onChange={(value) => {
            rule.maxSpeedKmh = typeof value === "number" ? value : 0;
            onUpdate();
          }}
        />
        <NumberInput
          label="Shortest distance"
          description="Closer sign-ins are never compared, which absorbs inaccurate locations."
          placeholder={`Default: ${DEFAULT_MIN_DISTANCE}`}
          suffix=" km"
          thousandSeparator=","
          min={0}
          max={MAX_MIN_DISTANCE}
          allowDecimal={false}
          allowNegative={false}
          value={rule.minDistanceKm || ""}
          onChange={(value) => {
            rule.minDistanceKm = typeof value === "number" ? value : 0;
            onUpdate();
          }}
        />
      </div>
    </>
  );
};

export const RuleEdit = (props: {
  spec: RiskP.Detection_Spec;
  kinds: RiskP.Event_Kind[];
  onUpdate: () => void;
}) => {
  const type = props.spec.type;
  return (
    <div className="flex min-w-0 flex-col gap-4">
      {type.oneofKind === "threshold" && (
        <ThresholdEdit rule={type.threshold} onUpdate={props.onUpdate} />
      )}
      {type.oneofKind === "newValue" && (
        <NewValueEdit rule={type.newValue} onUpdate={props.onUpdate} />
      )}
      {type.oneofKind === "sequence" && (
        <SequenceEdit rule={type.sequence} kinds={props.kinds} onUpdate={props.onUpdate} />
      )}
      {type.oneofKind === "impossibleTravel" && (
        <TravelEdit rule={type.impossibleTravel} onUpdate={props.onUpdate} />
      )}
    </div>
  );
};
