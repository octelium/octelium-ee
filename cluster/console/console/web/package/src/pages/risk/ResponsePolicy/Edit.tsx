import { Condition } from "@/apis/corev1/corev1";
import { Duration } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import Cond from "@/components/Condition";
import { twMerge } from "@/lib/utils";
import { useFormIssues } from "@/utils/forms";
import { Button, Checkbox, NumberInput, SegmentedControl, Select } from "@mantine/core";
import {
  Code2,
  Eye,
  FilePlus2,
  Gauge,
  LogOut,
  Plus,
  ShieldBan,
  Siren,
  Trash2,
  UserRound,
  Workflow,
  Zap,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import * as React from "react";
import {
  EFFECT_KINDS,
  EFFECT_META,
  Effect,
  EffectKind,
  MODE_META,
  newEffect,
  RiskLevel,
  SEVERITIES,
  SEVERITY_META,
} from "../common";
import {
  EditSection,
  EnabledCard,
  InfoCallout,
  IssuesBox,
  RadioCards,
  RefsPicker,
  SeverityPicker,
} from "../edit";
import { RestrictEdit } from "../ResponseAction/EffectEdit";
import {
  DEFAULT_MAX_ACTIONS_PER_HOUR,
  MAX_ACTIONS_PER_HOUR,
  describeTrigger,
  responsePolicyIssues,
} from "./rules";

const EntityKind = RiskP.EntityRisk_Kind;
const Mode = RiskP.ResponsePolicy_Spec_Mode;

type TriggerKind = NonNullable<RiskP.ResponsePolicy_Spec_Trigger["type"]["oneofKind"]>;

const EXCLUSIVE: Partial<Record<EffectKind, EffectKind>> = {
  revokeSessions: "requireReauthentication",
  requireReauthentication: "revokeSessions",
};

const restrictEffect = (hours: number) =>
  RiskP.ResponseAction_Spec_Effect.create({
    type: {
      oneofKind: "restrictAccess",
      restrictAccess: RiskP.ResponseAction_Spec_Effect_RestrictAccess.create({
        duration: Duration.create({ type: { oneofKind: "hours", hours } }),
        allServices: true,
      }),
    },
  });

const riskLevelTrigger = (kind: RiskP.EntityRisk_Kind, minLevel: number) =>
  RiskP.ResponsePolicy_Spec_Trigger.create({
    type: { oneofKind: "riskLevel", riskLevel: { kind, minLevel } },
  });

const detectionTrigger = (minSeverity: RiskP.Severity) =>
  RiskP.ResponsePolicy_Spec_Trigger.create({
    type: {
      oneofKind: "detection",
      detection: { detectionRuleRefs: [], allDetectionRules: false, minSeverity },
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
      trigger: riskLevelTrigger(EntityKind.USER, RiskLevel.HIGH),
      target: EntityKind.USER,
      effects: [restrictEffect(1)],
    }),
  },
  {
    id: "restrict",
    label: "Restrict on approval",
    description: "High-risk Users lose access once approved",
    icon: ShieldBan,
    build: () => ({
      mode: Mode.REQUIRE_APPROVAL,
      trigger: riskLevelTrigger(EntityKind.USER, RiskLevel.HIGH),
      target: EntityKind.USER,
      effects: [restrictEffect(4)],
    }),
  },
  {
    id: "revoke",
    label: "Revoke critical Sessions",
    description: "Sign out a Session at critical risk",
    icon: LogOut,
    build: () => ({
      mode: Mode.AUTOMATIC,
      trigger: riskLevelTrigger(EntityKind.SESSION, RiskLevel.CRITICAL),
      target: EntityKind.SESSION,
      effects: [newEffect("revokeSessions")],
    }),
  },
  {
    id: "detection",
    label: "React to Detections",
    description: "Act on the Detections of chosen rules",
    icon: Siren,
    build: () => ({
      mode: Mode.REQUIRE_APPROVAL,
      trigger: detectionTrigger(RiskP.Severity.HIGH),
      target: EntityKind.USER,
      effects: [restrictEffect(1)],
    }),
  },
  {
    id: "blank",
    label: "Blank",
    description: "Start from scratch",
    icon: FilePlus2,
    build: () => ({ mode: Mode.REPORT_ONLY, target: EntityKind.USER }),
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

const EffectCard = (props: {
  kind: EffectKind;
  effect?: Effect;
  onToggle: () => void;
  onUpdate: () => void;
}) => {
  const { effect } = props;
  const meta = EFFECT_META[props.kind];
  return (
    <li
      className={twMerge(
        "flex min-w-0 flex-col gap-3 rounded-xl border px-3.5 py-3",
        effect ? "border-slate-300 bg-white shadow-card" : "border-slate-200 bg-slate-50/40",
      )}
    >
      <Checkbox
        size="sm"
        checked={!!effect}
        label={meta.label}
        description={meta.description}
        onChange={props.onToggle}
      />
      {effect?.type.oneofKind === "restrictAccess" && (
        <RestrictEdit restrict={effect.type.restrictAccess} onUpdate={props.onUpdate} />
      )}
    </li>
  );
};

const Edit = (props: {
  item: RiskP.ResponsePolicy;
  onUpdate: (item: RiskP.ResponsePolicy) => void;
}) => {
  const { item, onUpdate } = props;
  const [req, setReq] = React.useState(() => RiskP.ResponsePolicy.clone(item));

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
  const isUserRisk =
    trigger?.oneofKind === "riskLevel" && trigger.riskLevel.kind === EntityKind.USER;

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

  const toggleEffect = (kind: EffectKind) => {
    const exists = spec.effects.some((effect) => effect.type.oneofKind === kind);
    spec.effects = exists
      ? spec.effects.filter((effect) => effect.type.oneofKind !== kind)
      : [
          ...spec.effects.filter((effect) => effect.type.oneofKind !== EXCLUSIVE[kind]),
          newEffect(kind),
        ];
    updateReq();
  };

  return (
    <div className="@container flex w-full min-w-0 flex-col gap-4">
      <EnabledCard
        label="Response Policy enabled"
        disabled={spec.isDisabled}
        enabledText="Matching Users and Sessions get its Response Actions."
        disabledText="No Response Action is created. The existing ones are kept."
        onChange={(disabled) => {
          spec.isDisabled = disabled;
          updateReq();
        }}
      />

      <InfoCallout>
        {describeTrigger(spec)}, this Response Policy creates a Response Action
        for each of its effects. The Users and Groups protected in the risk
        ClusterConfig are never acted upon.
      </InfoCallout>

      <EditSection
        icon={Gauge}
        title="Mode"
        hint="Whether the Response Actions are applied, approved first or only recorded."
      >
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
            label="Automatic Response Actions per hour"
            description="Beyond it, they wait for an approval instead, which limits the damage of a false positive."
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
            { value: "detection", label: "Detections" },
          ]}
          onChange={(value) => {
            spec.trigger =
              (value as TriggerKind) === "riskLevel"
                ? riskLevelTrigger(spec.target || EntityKind.USER, RiskLevel.HIGH)
                : detectionTrigger(RiskP.Severity.HIGH);
            updateReq();
          }}
        />
        {trigger?.oneofKind === "riskLevel" && (
          <>
            <p className="text-xs leading-5 text-slate-600">
              It matches once when a User or a Session reaches the level, and
              again only after its risk drops and rises again.
            </p>
            <div className="flex flex-col gap-1.5">
              <span className="text-xs font-semibold text-slate-800">Risk of</span>
              <SegmentedControl
                className="w-fit"
                size="xs"
                aria-label="Risk of"
                value={`${trigger.riskLevel.kind}`}
                data={[
                  { value: `${EntityKind.USER}`, label: "Users" },
                  { value: `${EntityKind.SESSION}`, label: "Sessions" },
                ]}
                onChange={(value) => {
                  trigger.riskLevel.kind = Number(value);
                  if (trigger.riskLevel.kind === EntityKind.USER) spec.target = EntityKind.USER;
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
        {trigger?.oneofKind === "detection" && (
          <>
            <p className="text-xs leading-5 text-slate-600">
              It matches once for every new Detection.
            </p>
            <div className="flex flex-col gap-1.5">
              <span className="text-xs font-semibold text-slate-800">Raised by</span>
              <SegmentedControl
                className="w-fit"
                size="xs"
                aria-label="Raised by"
                value={trigger.detection.allDetectionRules ? "all" : "chosen"}
                data={[
                  { value: "chosen", label: "Chosen Detection Rules" },
                  { value: "all", label: "Every Detection Rule" },
                ]}
                onChange={(value) => {
                  trigger.detection.allDetectionRules = value === "all";
                  if (trigger.detection.allDetectionRules) {
                    trigger.detection.detectionRuleRefs = [];
                  }
                  updateReq();
                }}
              />
            </div>
            <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
              {!trigger.detection.allDetectionRules && (
                <RefsPicker
                  api="risk"
                  kind="DetectionRule"
                  label="Detection Rules"
                  description="Only the Detections of these Detection Rules match."
                  value={trigger.detection.detectionRuleRefs}
                  onChange={(refs) => {
                    trigger.detection.detectionRuleRefs = refs;
                    updateReq();
                  }}
                />
              )}
              <Select
                label="Lowest severity"
                description="Less severe Detections are ignored."
                placeholder="Any severity"
                clearable
                data={SEVERITIES.map((severity) => ({
                  value: `${severity}`,
                  label: SEVERITY_META[severity].label,
                }))}
                value={
                  trigger.detection.minSeverity ? `${trigger.detection.minSeverity}` : null
                }
                onChange={(value) => {
                  trigger.detection.minSeverity = Number(value ?? 0);
                  updateReq();
                }}
              />
            </div>
          </>
        )}
      </EditSection>

      <EditSection
        icon={Code2}
        title="Condition"
        hint="Optional. Restrict it further, for instance to the members of a Group or to some hours."
        aside={
          spec.condition && (
            <Button
              variant="subtle"
              color="gray"
              size="compact-xs"
              leftSection={<Trash2 size={12} />}
              onClick={() => {
                spec.condition = undefined;
                updateReq();
              }}
            >
              Remove
            </Button>
          )
        }
      >
        {spec.condition ? (
          <Cond
            item={spec.condition}
            context="responsePolicy"
            onChange={(condition) => {
              spec.condition = condition;
              updateReq();
            }}
          />
        ) : (
          <Button
            variant="default"
            size="compact-sm"
            className="w-fit"
            leftSection={<Plus size={13} />}
            onClick={() => {
              spec.condition = Condition.create({ type: { oneofKind: "match", match: "" } });
              updateReq();
            }}
          >
            Add condition
          </Button>
        )}
      </EditSection>

      <EditSection icon={UserRound} title="Acts on" hint="Who the effects are applied to.">
        <RadioCards
          label="Acts on"
          value={spec.target || undefined}
          options={[
            {
              value: EntityKind.USER,
              label: "The User",
              description: "Every Session of the User is affected.",
            },
            ...(isUserRisk
              ? []
              : [
                  {
                    value: EntityKind.SESSION,
                    label: "Only the Session",
                    description:
                      "The other Sessions of the User are kept. Ignored when there is no Session.",
                  },
                ]),
          ]}
          onChange={(value) => {
            spec.target = value;
            updateReq();
          }}
        />
      </EditSection>

      <EditSection
        icon={Workflow}
        title="Effects"
        hint="A Response Action is created for each of them."
      >
        <ul className="flex min-w-0 flex-col gap-2">
          {EFFECT_KINDS.map((kind) => (
            <EffectCard
              key={kind}
              kind={kind}
              effect={spec.effects.find((effect) => effect.type.oneofKind === kind)}
              onToggle={() => toggleEffect(kind)}
              onUpdate={updateReq}
            />
          ))}
        </ul>
      </EditSection>

      <IssuesBox issues={issues} />
    </div>
  );
};

export default Edit;
