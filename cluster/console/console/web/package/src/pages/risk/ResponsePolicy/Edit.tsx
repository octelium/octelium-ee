import * as RiskP from "@/apis/riskv1/riskv1";
import { Duration } from "@/apis/metav1/metav1";
import SelectResourceMultiple from "@/components/ResourceLayout/SelectResourceMultiple";
import { useFormIssues, useListKeys } from "@/utils/forms";
import { ActionIcon, Button, NumberInput, SegmentedControl, Tooltip } from "@mantine/core";
import {
  ArrowDown,
  ArrowUp,
  Eye,
  FilePlus2,
  Gauge,
  LogOut,
  Plus,
  ShieldBan,
  Siren,
  Trash2,
  Users,
  Workflow,
  Zap,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import * as React from "react";
import { ActionSpecEdit } from "../Action/SpecEdit";
import { MODE_META } from "../common";
import {
  EditSection,
  EnabledCard,
  InfoCallout,
  IssueCount,
  IssuesBox,
  RadioCards,
  SeverityPicker,
} from "../edit";
import {
  DEFAULT_MAX_ACTIONS_PER_HOUR,
  MAX_ACTIONS_PER_HOUR,
  MAX_POLICY_ACTIONS,
  actionIssues,
  describeAction,
  describeTrigger,
  responsePolicyIssues,
} from "./rules";

const EntityKind = RiskP.ResponsePolicy_Spec_Trigger_RiskLevel_EntityKind;
const Mode = RiskP.ResponsePolicy_Spec_Mode;

const restrictAction = (hours: number) =>
  RiskP.Action_Spec.create({
    type: {
      oneofKind: "restrictAccess",
      restrictAccess: RiskP.Action_Spec_RestrictAccess.create({
        duration: Duration.create({ type: { oneofKind: "hours", hours } }),
      }),
    },
  });

const riskLevelTrigger = (entityKind: RiskP.ResponsePolicy_Spec_Trigger_RiskLevel_EntityKind, minLevel: RiskP.Severity) =>
  RiskP.ResponsePolicy_Spec_Trigger.create({
    type: {
      oneofKind: "riskLevel",
      riskLevel: RiskP.ResponsePolicy_Spec_Trigger_RiskLevel.create({ entityKind, minLevel }),
    },
  });

type Preset = {
  id: string;
  label: string;
  description: string;
  icon: LucideIcon;
  build: () => Partial<RiskP.ResponsePolicy_Spec>;
};

const PRESETS: Preset[] = [
  {
    id: "observe",
    label: "Observe risky Users",
    description: "Record what would be restricted at high risk",
    icon: Eye,
    build: () => ({
      mode: Mode.REPORT_ONLY,
      trigger: riskLevelTrigger(EntityKind.USER, RiskP.Severity.HIGH),
      actions: [restrictAction(1)],
    }),
  },
  {
    id: "restrict",
    label: "Restrict on approval",
    description: "High-risk Users lose access once approved",
    icon: ShieldBan,
    build: () => ({
      mode: Mode.REQUIRE_APPROVAL,
      trigger: riskLevelTrigger(EntityKind.USER, RiskP.Severity.HIGH),
      actions: [restrictAction(4)],
    }),
  },
  {
    id: "revoke",
    label: "Revoke critical Sessions",
    description: "Sign out a Session at critical risk",
    icon: LogOut,
    build: () => ({
      mode: Mode.AUTOMATIC,
      trigger: riskLevelTrigger(EntityKind.SESSION, RiskP.Severity.CRITICAL),
      actions: [
        RiskP.Action_Spec.create({
          type: { oneofKind: "revokeSession", revokeSession: RiskP.Action_Spec_RevokeSession.create() },
        }),
      ],
    }),
  },
  {
    id: "signal",
    label: "React to a Detection",
    description: "Act on the Signals of chosen Detections",
    icon: Siren,
    build: () => ({
      mode: Mode.REQUIRE_APPROVAL,
      trigger: RiskP.ResponsePolicy_Spec_Trigger.create({
        type: {
          oneofKind: "signal",
          signal: RiskP.ResponsePolicy_Spec_Trigger_Signal.create({ minSeverity: RiskP.Severity.HIGH }),
        },
      }),
      actions: [restrictAction(1)],
    }),
  },
  {
    id: "blank",
    label: "Blank",
    description: "Start from scratch",
    icon: FilePlus2,
    build: () => ({ mode: Mode.REPORT_ONLY }),
  },
];

const PresetGrid = (props: { onPick: (preset: Preset) => void }) => (
  <div className="grid grid-cols-1 gap-2 @2xl:grid-cols-3 @5xl:grid-cols-5">
    {PRESETS.map((preset) => {
      const Icon = preset.icon;
      return (
        <button
          key={preset.id}
          type="button"
          onClick={() => props.onPick(preset)}
          className="group flex min-w-0 cursor-pointer items-start gap-2 rounded-lg border border-dashed border-slate-300 bg-white px-3 py-2 text-left outline-none transition-colors duration-150 hover:border-slate-400 hover:bg-slate-50 focus-visible:ring-2 focus-visible:ring-slate-400"
        >
          <Icon size={14} className="mt-0.5 shrink-0 text-slate-500 group-hover:text-slate-800" />
          <span className="flex min-w-0 flex-col">
            <span className="text-xs font-semibold text-slate-800">{preset.label}</span>
            <span className="text-micro leading-4 text-slate-500">{preset.description}</span>
          </span>
        </button>
      );
    })}
  </div>
);

const NamesPicker = (props: {
  kind: "User" | "Group";
  label: string;
  description: string;
  value: string[];
  onChange: (value: string[]) => void;
}) => (
  <SelectResourceMultiple
    api="core"
    kind={props.kind}
    label={props.label}
    description={props.description}
    clearable
    defaultValue={props.value}
    onChange={(resources) =>
      props.onChange(resources?.map((resource) => resource.metadata!.name) ?? [])
    }
  />
);

const ActionCard = (props: {
  action: RiskP.Action_Spec;
  index: number;
  count: number;
  onUpdate: () => void;
  onMove: (delta: number) => void;
  onRemove: () => void;
}) => {
  const { action, index } = props;
  const issues = actionIssues(action, true, `Action ${index + 1}`);
  return (
    <li className="flex min-w-0 flex-col gap-3 rounded-xl border border-slate-200 bg-white p-3.5 shadow-card">
      <div className="flex min-w-0 items-start gap-3">
        <span className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-slate-100 text-micro font-bold text-slate-600">
          {index + 1}
        </span>
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-2 pt-0.5">
          <span className="text-body font-semibold text-slate-900">{describeAction(action)}</span>
          <IssueCount count={issues.length} />
        </span>
        <div className="flex shrink-0 items-center gap-0.5">
          <Tooltip label="Move up" withArrow>
            <ActionIcon variant="subtle" color="gray" size="sm" aria-label="Move Action up" disabled={index === 0} onClick={() => props.onMove(-1)}>
              <ArrowUp size={13} />
            </ActionIcon>
          </Tooltip>
          <Tooltip label="Move down" withArrow>
            <ActionIcon variant="subtle" color="gray" size="sm" aria-label="Move Action down" disabled={index === props.count - 1} onClick={() => props.onMove(1)}>
              <ArrowDown size={13} />
            </ActionIcon>
          </Tooltip>
          <Tooltip label="Remove Action" withArrow>
            <ActionIcon variant="subtle" color="red" size="sm" aria-label={`Remove Action ${index + 1}`} onClick={props.onRemove}>
              <Trash2 size={13} />
            </ActionIcon>
          </Tooltip>
        </div>
      </div>
      <ActionSpecEdit action={action} isPolicy onUpdate={props.onUpdate} />
    </li>
  );
};

const Edit = (props: {
  item: RiskP.ResponsePolicy;
  onUpdate: (item: RiskP.ResponsePolicy) => void;
}) => {
  const { item, onUpdate } = props;
  const [req, setReq] = React.useState(() => RiskP.ResponsePolicy.clone(item));
  const rows = useListKeys();

  const updateReq = () => {
    const next = RiskP.ResponsePolicy.clone(req);
    setReq(next);
    onUpdate(RiskP.ResponsePolicy.clone(next));
  };

  if (!req.spec) req.spec = RiskP.ResponsePolicy_Spec.create();
  const spec = req.spec;
  const issues = responsePolicyIssues(spec);
  useFormIssues(issues);
  const trigger = spec.trigger?.type;

  if (!trigger?.oneofKind && !spec.mode && !item.metadata?.uid) {
    return (
      <div className="@container flex w-full flex-col gap-3 rounded-xl border border-dashed border-slate-300 bg-slate-50/50 px-4 py-5">
        <span className="flex flex-col">
          <span className="text-body font-semibold text-slate-800">Start with a response</span>
          <span className="text-xs leading-5 text-slate-500">
            Pick a starting point; every field can be changed afterwards. Start
            in report-only mode to see what would happen before acting.
          </span>
        </span>
        <PresetGrid
          onPick={(preset) => {
            Object.assign(spec, preset.build());
            updateReq();
          }}
        />
      </div>
    );
  }

  const setTriggerKind = (kind: "riskLevel" | "signal") => {
    spec.trigger =
      kind === "riskLevel"
        ? riskLevelTrigger(EntityKind.USER, RiskP.Severity.HIGH)
        : RiskP.ResponsePolicy_Spec_Trigger.create({
            type: {
              oneofKind: "signal",
              signal: RiskP.ResponsePolicy_Spec_Trigger_Signal.create({
                minSeverity: RiskP.Severity.HIGH,
              }),
            },
          });
    updateReq();
  };

  return (
    <div className="@container flex w-full min-w-0 flex-col gap-4">
      <EnabledCard
        label="Response Policy enabled"
        disabled={spec.isDisabled}
        enabledText="Matching Users and Sessions get its Actions."
        disabledText="No Action is created. The existing Actions are kept."
        onChange={(disabled) => {
          spec.isDisabled = disabled;
          updateReq();
        }}
      />

      <InfoCallout>
        {describeTrigger(spec)}, this Response Policy creates its Actions for
        the matching User or Session. Users and Groups protected in the risk
        ClusterConfig are never acted upon.
      </InfoCallout>

      <EditSection icon={Gauge} title="Mode" hint="Whether the Actions are applied, approved first or only recorded.">
        <RadioCards
          label="Mode"
          className="@3xl:grid-cols-3"
          value={spec.mode || undefined}
          options={[Mode.REPORT_ONLY, Mode.REQUIRE_APPROVAL, Mode.AUTOMATIC].map((mode) => ({
            value: mode,
            label: MODE_META[mode].label,
            tone: MODE_META[mode].tone,
            description: MODE_META[mode].description,
          }))}
          onChange={(value) => {
            spec.mode = value;
            updateReq();
          }}
        />
        {spec.mode === Mode.AUTOMATIC && (
          <NumberInput
            className="max-w-xs"
            label="Automatic Actions per hour"
            description="Beyond it, the Actions wait for an approval instead, which limits the damage of a false positive."
            placeholder={`Default: ${DEFAULT_MAX_ACTIONS_PER_HOUR}`}
            min={0}
            max={MAX_ACTIONS_PER_HOUR}
            allowDecimal={false}
            allowNegative={false}
            value={spec.maxActionsPerHour || ""}
            onChange={(value) => {
              spec.maxActionsPerHour = typeof value === "number" ? value : 0;
              updateReq();
            }}
          />
        )}
      </EditSection>

      <EditSection icon={Zap} title="Trigger" hint={describeTrigger(spec)}>
        <SegmentedControl
          className="w-fit"
          size="xs"
          aria-label="Trigger"
          value={trigger?.oneofKind ?? ""}
          data={[
            { value: "riskLevel", label: "Risk level" },
            { value: "signal", label: "Signals of Detections" },
          ]}
          onChange={(value) => setTriggerKind(value as "riskLevel" | "signal")}
        />
        {trigger?.oneofKind === "riskLevel" && (
          <>
            <p className="text-xs leading-5 text-slate-600">
              The Actions are created once when a User or a Session reaches
              the level, and again only after its risk drops and rises again.
            </p>
            <div className="flex flex-col gap-1.5">
              <span className="text-xs font-semibold text-slate-800">Risk of</span>
              <SegmentedControl
                className="w-fit"
                size="xs"
                aria-label="Risk of"
                value={`${trigger.riskLevel.entityKind}`}
                data={[
                  { value: `${EntityKind.USER}`, label: "Users" },
                  { value: `${EntityKind.SESSION}`, label: "Sessions" },
                ]}
                onChange={(value) => {
                  trigger.riskLevel.entityKind = Number(value);
                  updateReq();
                }}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <span className="text-xs font-semibold text-slate-800">Reaches at least</span>
              <SeverityPicker
                label="Minimum risk level"
                hideDescriptions
                value={trigger.riskLevel.minLevel || undefined}
                onChange={(value) => {
                  trigger.riskLevel.minLevel = value;
                  updateReq();
                }}
              />
            </div>
          </>
        )}
        {trigger?.oneofKind === "signal" && (
          <>
            <p className="text-xs leading-5 text-slate-600">
              The Actions are created once for every matching Signal, for its
              User or Session.
            </p>
            <SelectResourceMultiple
              api="risk"
              kind="Detection"
              label="Detections"
              description="Up to 32."
              required
              clearable
              defaultValue={trigger.signal.detections}
              onChange={(resources) => {
                trigger.signal.detections =
                  resources?.map((resource) => resource.metadata!.name) ?? [];
                updateReq();
              }}
            />
            <div className="flex flex-col gap-1.5">
              <span className="text-xs font-semibold text-slate-800">Signals of at least</span>
              <SeverityPicker
                label="Minimum severity"
                hideDescriptions
                value={trigger.signal.minSeverity || undefined}
                onChange={(value) => {
                  trigger.signal.minSeverity = value;
                  updateReq();
                }}
              />
            </div>
          </>
        )}
      </EditSection>

      <EditSection
        icon={Users}
        title="Scope"
        hint="Leave the Users and Groups empty to act on everyone."
      >
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
          <NamesPicker
            kind="User"
            label="Only these Users"
            description="Restrict the Response Policy to these Users."
            value={spec.users}
            onChange={(value) => {
              spec.users = value;
              updateReq();
            }}
          />
          <NamesPicker
            kind="Group"
            label="Only members of"
            description="Restrict the Response Policy to the members of these Groups."
            value={spec.groups}
            onChange={(value) => {
              spec.groups = value;
              updateReq();
            }}
          />
          <NamesPicker
            kind="User"
            label="Except these Users"
            description="Never acted upon, such as break-glass accounts."
            value={spec.excludedUsers}
            onChange={(value) => {
              spec.excludedUsers = value;
              updateReq();
            }}
          />
          <NamesPicker
            kind="Group"
            label="Except members of"
            description="Their members are never acted upon."
            value={spec.excludedGroups}
            onChange={(value) => {
              spec.excludedGroups = value;
              updateReq();
            }}
          />
        </div>
      </EditSection>

      <EditSection
        icon={Workflow}
        title="Actions"
        hint="Created together for every match. Actions that need a Session are skipped for Users without one."
      >
        {spec.actions.length === 0 && (
          <p className="text-xs text-slate-500">No Action yet.</p>
        )}
        <ul className="flex min-w-0 flex-col gap-2">
          {spec.actions.map((action, index) => (
            <ActionCard
              key={rows.keyAt("actions", index)}
              action={action}
              index={index}
              count={spec.actions.length}
              onUpdate={updateReq}
              onMove={(delta) => {
                const target = index + delta;
                if (target < 0 || target >= spec.actions.length) return;
                const [moved] = spec.actions.splice(index, 1);
                spec.actions.splice(target, 0, moved);
                rows.move("actions", index, target);
                updateReq();
              }}
              onRemove={() => {
                spec.actions.splice(index, 1);
                rows.removeAt("actions", index);
                updateReq();
              }}
            />
          ))}
        </ul>
        {spec.actions.length < MAX_POLICY_ACTIONS && (
          <Button
            variant="default"
            size="compact-sm"
            className="w-fit"
            leftSection={<Plus size={13} />}
            onClick={() => {
              spec.actions.push(restrictAction(1));
              updateReq();
            }}
          >
            Add Action
          </Button>
        )}
      </EditSection>

      <IssuesBox issues={issues} />
    </div>
  );
};

export default Edit;
