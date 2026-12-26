import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import { useListKeys } from "@/utils/forms";
import {
  ActionIcon,
  Button,
  NumberInput,
  Select,
  Tooltip,
} from "@mantine/core";
import { ArrowDown, Plus, Trash2 } from "lucide-react";
import * as React from "react";
import {
  FIELDS,
  FIELD_META,
  MEASURES,
  MEASURE_META,
  RULE_KINDS,
  RULE_META,
  RuleKind,
} from "../../common";
import { FieldToggles, RadioCards } from "../../edit";
import {
  DEFAULT_LEARNING_PERIOD,
  DEFAULT_MAX_SPEED,
  DEFAULT_MIN_ACTIVE_DAYS,
  DEFAULT_MIN_DISTANCE,
  DEFAULT_SEQUENCE_WINDOW,
  DEFAULT_THRESHOLD_WINDOW,
  MAX_DISTINCT_COUNTS,
  MAX_FIRST_COUNT,
  MAX_GROUP_BY,
  MAX_MAX_SPEED,
  MAX_MIN_DISTANCE,
  MAX_NEW_VALUE_FIELDS,
  MAX_SUM_MIN,
  MAX_THRESHOLD_MIN,
  MIN_MAX_SPEED,
} from "../rules";
import { FilterEdit } from "./Filter";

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
  disabled?: RiskP.Event_Field[];
  description: string;
  onChange: (value: RiskP.Event_Field[]) => void;
}) => (
  <FieldToggles
    label="Group by"
    description={props.description}
    value={props.value}
    options={FIELDS}
    disabled={props.disabled}
    max={MAX_GROUP_BY}
    onChange={props.onChange}
  />
);

const SIZE_UNITS = ["bytes", "KiB", "MiB", "GiB", "TiB"].map((label, index) => ({
  label,
  size: 1024 ** index,
}));

const getSizeUnit = (value: number) =>
  [...SIZE_UNITS]
    .reverse()
    .find((unit) => value >= unit.size && value % unit.size === 0) ??
  SIZE_UNITS[0];

const newSum = (measure: RiskP.Event_Measure) =>
  RiskP.DetectionRule_Spec_Threshold_Sum.create({
    measure,
    min: measure === RiskP.Event_Measure.TOKENS ? 1_000_000 : 1024 ** 3,
  });

const SumEdit = (props: {
  item: RiskP.DetectionRule_Spec_Threshold_Sum;
  index: number;
  used: RiskP.Event_Measure[];
  onUpdate: () => void;
  onRemove: () => void;
}) => {
  const { item, index, used, onUpdate } = props;
  const isSize = item.measure !== RiskP.Event_Measure.TOKENS;
  const [chosen, setChosen] = React.useState(() => getSizeUnit(item.min));
  const unit = !isSize
    ? SIZE_UNITS[0]
    : item.min % chosen.size === 0
      ? chosen
      : getSizeUnit(item.min);
  return (
    <li className="flex min-w-0 flex-wrap items-center gap-2 rounded-lg border border-slate-200 bg-white px-3 py-2">
      <NumberInput
        className={isSize ? "w-28" : "w-36"}
        aria-label={`Minimum of total ${index + 1}`}
        min={1}
        max={Math.floor(MAX_SUM_MIN / unit.size)}
        allowDecimal={false}
        allowNegative={false}
        thousandSeparator=","
        value={item.min / unit.size || ""}
        onChange={(value) => {
          setChosen(unit);
          item.min = (Number(value) || 0) * unit.size;
          onUpdate();
        }}
      />
      {isSize && (
        <Select
          className="w-24"
          aria-label={`Unit of total ${index + 1}`}
          allowDeselect={false}
          data={SIZE_UNITS.map(({ label }) => label)}
          value={unit.label}
          onChange={(value) => {
            const next = SIZE_UNITS.find(({ label }) => label === value) ?? unit;
            setChosen(next);
            item.min = Math.min(
              (item.min / unit.size) * next.size,
              Math.floor(MAX_SUM_MIN / next.size) * next.size,
            );
            onUpdate();
          }}
        />
      )}
      <Select
        className="w-44"
        aria-label={`Measure of total ${index + 1}`}
        placeholder="Choose what to add up"
        allowDeselect={false}
        data={MEASURES.map((measure) => ({
          value: `${measure}`,
          label: MEASURE_META[measure].label,
          disabled: measure !== item.measure && used.includes(measure),
        }))}
        value={item.measure ? `${item.measure}` : null}
        onChange={(value) => {
          const next = newSum(Number(value ?? 0));
          if (isSize !== (next.measure !== RiskP.Event_Measure.TOKENS)) {
            item.min = next.min;
            setChosen(getSizeUnit(next.min));
          }
          item.measure = next.measure;
          onUpdate();
        }}
      />
      <Tooltip label="Remove total" withArrow>
        <ActionIcon
          variant="subtle"
          color="red"
          size="sm"
          className="ml-auto"
          aria-label={`Remove total ${index + 1}`}
          onClick={props.onRemove}
        >
          <Trash2 size={13} />
        </ActionIcon>
      </Tooltip>
    </li>
  );
};

const ThresholdEdit = (props: {
  rule: RiskP.DetectionRule_Spec_Threshold;
  onUpdate: () => void;
}) => {
  const rows = useListKeys();
  const { rule, onUpdate } = props;
  const counted = rule.distinctCounts.map((item) => item.field);
  const summed = rule.sums.map((item) => item.measure);
  const unused = MEASURES.find((measure) => !summed.includes(measure));
  return (
    <>
      <GroupByEdit
        value={rule.groupBy}
        description="Each group is counted on its own, for instance each User. Events with an empty grouping field are ignored."
        disabled={counted}
        onChange={(value) => {
          rule.groupBy = value;
          onUpdate();
        }}
      />
      <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
        <NumberInput
          label="At least this many Events"
          description="Leave empty to only use the other minimums."
          placeholder="Not counted"
          min={0}
          max={MAX_THRESHOLD_MIN}
          allowDecimal={false}
          allowNegative={false}
          thousandSeparator=","
          value={rule.minCount || ""}
          onChange={(value) => {
            rule.minCount = Number(value) || 0;
            onUpdate();
          }}
        />
        <DurationPicker
          title="Within"
          description="The window that the Events are counted in. Between 1 minute and 24 hours."
          placeholder={`Default: ${DEFAULT_THRESHOLD_WINDOW / 60} minutes`}
          value={rule.window}
          onChange={(value) => {
            rule.window = value;
            onUpdate();
          }}
        />
      </div>
      <div className="flex min-w-0 flex-col gap-2">
        <span className="flex flex-col">
          <span className="text-xs font-semibold text-slate-800">
            At least this many distinct values
          </span>
          <span className="text-micro leading-4 text-slate-500">
            For instance 10 distinct Users from the same source IP. Every
            minimum must be reached within the same window.
          </span>
        </span>
        {rule.distinctCounts.length > 0 && (
          <ul className="flex min-w-0 flex-col gap-2">
            {rule.distinctCounts.map((item, index) => (
              <li
                key={rows.keyAt("distinctCounts", index)}
                className="flex min-w-0 flex-wrap items-center gap-2 rounded-lg border border-slate-200 bg-white px-3 py-2"
              >
                <NumberInput
                  className="w-28"
                  aria-label={`Minimum of distinct count ${index + 1}`}
                  min={1}
                  max={MAX_THRESHOLD_MIN}
                  allowDecimal={false}
                  allowNegative={false}
                  thousandSeparator=","
                  value={item.min || ""}
                  onChange={(value) => {
                    item.min = Number(value) || 0;
                    onUpdate();
                  }}
                />
                <span className="text-xs text-slate-500">distinct</span>
                <Select
                  className="w-44"
                  aria-label={`Field of distinct count ${index + 1}`}
                  placeholder="Choose a field"
                  allowDeselect={false}
                  data={FIELDS.map((field) => ({
                    value: `${field}`,
                    label: FIELD_META[field].plural,
                    disabled:
                      rule.groupBy.includes(field) ||
                      (field !== item.field && counted.includes(field)),
                  }))}
                  value={item.field ? `${item.field}` : null}
                  onChange={(value) => {
                    item.field = Number(value ?? 0);
                    onUpdate();
                  }}
                />
                <Tooltip label="Remove distinct count" withArrow>
                  <ActionIcon
                    variant="subtle"
                    color="red"
                    size="sm"
                    className="ml-auto"
                    aria-label={`Remove distinct count ${index + 1}`}
                    onClick={() => {
                      rule.distinctCounts.splice(index, 1);
                      rows.removeAt("distinctCounts", index);
                      onUpdate();
                    }}
                  >
                    <Trash2 size={13} />
                  </ActionIcon>
                </Tooltip>
              </li>
            ))}
          </ul>
        )}
        {rule.distinctCounts.length < MAX_DISTINCT_COUNTS && (
          <Button
            variant="default"
            size="compact-sm"
            className="w-fit"
            leftSection={<Plus size={13} />}
            onClick={() => {
              rule.distinctCounts.push(
                RiskP.DetectionRule_Spec_Threshold_DistinctCount.create({
                  min: 5,
                }),
              );
              onUpdate();
            }}
          >
            Count distinct values
          </Button>
        )}
      </div>
      <div className="flex min-w-0 flex-col gap-2">
        <span className="flex flex-col">
          <span className="text-xs font-semibold text-slate-800">
            At least this much data or this many LLM tokens
          </span>
          <span className="text-micro leading-4 text-slate-500">
            For instance 5 GiB that the same User downloads. The logs without a
            size, such as the SSH, PostgreSQL and MySQL ones, are ignored. The
            size of a TCP, RDP or SOCKS5 connection is only counted when it ends.
          </span>
        </span>
        {rule.sums.length > 0 && (
          <ul className="flex min-w-0 flex-col gap-2">
            {rule.sums.map((item, index) => (
              <SumEdit
                key={rows.keyAt("sums", index)}
                item={item}
                index={index}
                used={summed}
                onUpdate={onUpdate}
                onRemove={() => {
                  rule.sums.splice(index, 1);
                  rows.removeAt("sums", index);
                  onUpdate();
                }}
              />
            ))}
          </ul>
        )}
        {unused !== undefined && (
          <Button
            variant="default"
            size="compact-sm"
            className="w-fit"
            leftSection={<Plus size={13} />}
            onClick={() => {
              rule.sums.push(newSum(unused));
              onUpdate();
            }}
          >
            Add up data or tokens
          </Button>
        )}
      </div>
    </>
  );
};

const NewValueEdit = (props: {
  rule: RiskP.DetectionRule_Spec_NewValue;
  onUpdate: () => void;
}) => {
  const { rule, onUpdate } = props;
  return (
    <>
      <FieldToggles
        label="Learn the values of"
        description="Up to 3 fields. Their combination is learned: a new combination raises a Detection."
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
        description="The values are learned for each group on its own, for instance the countries of each User."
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
          description="A group raises no Detection until it has been seen on this many distinct days."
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
  index: number;
  title: string;
  value?: RiskP.DetectionRule_Spec_Condition;
  onChange: (value?: RiskP.DetectionRule_Spec_Condition) => void;
  children?: React.ReactNode;
}) => (
  <li className="flex min-w-0 flex-col gap-3 rounded-lg border border-slate-200 bg-slate-50/40 px-3 py-3">
    <span className="flex items-center gap-2">
      <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-slate-900 text-micro font-bold text-white">
        {props.index}
      </span>
      <span className="text-xs font-bold text-slate-800">{props.title}</span>
    </span>
    <FilterEdit
      value={props.value}
      emptyLabel="Add at least one condition to tell the step apart."
      onChange={props.onChange}
    />
    {props.children}
  </li>
);

const SequenceEdit = (props: {
  rule: RiskP.DetectionRule_Spec_Sequence;
  onUpdate: () => void;
}) => {
  const { rule, onUpdate } = props;
  return (
    <>
      <GroupByEdit
        value={rule.groupBy}
        description="Both steps must happen for the same group, for instance the same User."
        onChange={(value) => {
          rule.groupBy = value;
          onUpdate();
        }}
      />
      <ol className="flex min-w-0 flex-col items-stretch gap-2">
        <StepCard
          index={1}
          title="First these Events"
          value={rule.first}
          onChange={(value) => {
            rule.first = value;
            onUpdate();
          }}
        >
          <NumberInput
            className="max-w-48"
            label="At least"
            description="Events of this step"
            placeholder="Default: 1"
            min={1}
            max={MAX_FIRST_COUNT}
            allowDecimal={false}
            allowNegative={false}
            value={rule.minFirstCount || ""}
            onChange={(value) => {
              rule.minFirstCount = Number(value) || 0;
              onUpdate();
            }}
          />
        </StepCard>
        <li aria-hidden="true" className="flex justify-center text-slate-400">
          <ArrowDown size={16} />
        </li>
        <StepCard
          index={2}
          title="Then this Event"
          value={rule.last}
          onChange={(value) => {
            rule.last = value;
            onUpdate();
          }}
        />
      </ol>
      <div className="max-w-sm">
        <DurationPicker
          title="Within"
          description="The longest time between the first counted Event and the last step. Between 1 minute and 24 hours."
          placeholder={`Default: ${DEFAULT_SEQUENCE_WINDOW / 3600} hour`}
          value={rule.window}
          onChange={(value) => {
            rule.window = value;
            onUpdate();
          }}
        />
      </div>
    </>
  );
};

const TravelEdit = (props: {
  rule: RiskP.DetectionRule_Spec_ImpossibleTravel;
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
  spec: RiskP.DetectionRule_Spec;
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
        <SequenceEdit rule={type.sequence} onUpdate={props.onUpdate} />
      )}
      {type.oneofKind === "impossibleTravel" && (
        <TravelEdit rule={type.impossibleTravel} onUpdate={props.onUpdate} />
      )}
    </div>
  );
};
