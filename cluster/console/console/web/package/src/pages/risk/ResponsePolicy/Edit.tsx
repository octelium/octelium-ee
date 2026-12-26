import { Duration } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { twMerge } from "@/lib/utils";
import { useFormIssues } from "@/utils/forms";
import { Checkbox, NumberInput } from "@mantine/core";
import {
  Eye,
  FilePlus2,
  Gauge,
  KeyRound,
  LogOut,
  ShieldBan,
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
} from "../common";
import {
  EditSection,
  EnabledCard,
  InfoCallout,
  IssuesBox,
  RadioCards,
} from "../edit";
import { RestrictEdit } from "../ResponseAction/EffectEdit";
import { isConditionBound, newLeaf } from "./filter";
import { FilterEdit } from "./FilterEdit";
import {
  DEFAULT_MAX_ACTIONS_PER_HOUR,
  MAX_ACTIONS_PER_HOUR,
  describeCondition,
  responsePolicyIssues,
} from "./rules";

const EntityKind = RiskP.EntityRisk_Kind;
const Mode = RiskP.ResponsePolicy_Spec_Mode;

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

const severityCondition = (minSeverity: RiskP.Severity) =>
  newLeaf({ oneofKind: "minSeverity", minSeverity });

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
    label: "Observe severe Detections",
    description: "Record what high Detections would restrict",
    icon: Eye,
    build: () => ({
      mode: Mode.REPORT_ONLY,
      condition: severityCondition(RiskP.Severity.HIGH),
      target: EntityKind.USER,
      effects: [restrictEffect(1)],
    }),
  },
  {
    id: "restrict",
    label: "Restrict on approval",
    description: "High Detections restrict the User once approved",
    icon: ShieldBan,
    build: () => ({
      mode: Mode.REQUIRE_APPROVAL,
      condition: severityCondition(RiskP.Severity.HIGH),
      target: EntityKind.USER,
      effects: [restrictEffect(4)],
    }),
  },
  {
    id: "revoke",
    label: "Revoke critical Sessions",
    description: "Sign out the Session of a critical Detection",
    icon: LogOut,
    build: () => ({
      mode: Mode.AUTOMATIC,
      condition: severityCondition(RiskP.Severity.CRITICAL),
      target: EntityKind.SESSION,
      effects: [newEffect("revokeSessions")],
    }),
  },
  {
    id: "confident",
    label: "Re-authenticate on confident Detections",
    description: "Ask again for credentials once approved",
    icon: KeyRound,
    build: () => ({
      mode: Mode.REQUIRE_APPROVAL,
      condition: newLeaf({
        oneofKind: "all",
        all: {
          of: [
            severityCondition(RiskP.Severity.MEDIUM),
            newLeaf({ oneofKind: "minConfidence", minConfidence: 80 }),
          ],
        },
      }),
      target: EntityKind.USER,
      effects: [newEffect("requireReauthentication")],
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

const FilterField = (props: { label: string; children: React.ReactNode }) => (
  <div className="flex min-w-0 flex-col gap-1.5">
    <span className="text-xs font-semibold text-slate-800">{props.label}</span>
    {props.children}
  </div>
);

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
  const isUnbound =
    spec.mode === Mode.AUTOMATIC && !isConditionBound(spec.condition);

  if (!spec.condition && !spec.mode && !item.metadata?.uid) {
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
        disabledText="No new Response Actions are created. Actions that have not started are cancelled."
        onChange={(disabled) => {
          spec.isDisabled = disabled;
          updateReq();
        }}
      />

      <InfoCallout>
        {describeCondition(spec)}, this Response Policy creates a Response
        Action for each of its effects. It responds again to a Detection that
        is still being matched once its previous actions are over, at most every
        hour. The Users and Groups protected in the risk ClusterConfig are never
        acted upon.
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
        <NumberInput
          className="max-w-xs"
          label="Response Actions per hour"
          description="A hard limit in every mode, which limits the damage of a false positive. A Detection whose Response Actions do not all fit gets none."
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
      </EditSection>

      <EditSection icon={Zap} title="Which Detections" hint={describeCondition(spec)}>
        <p className="text-xs leading-5 text-slate-600">
          It is evaluated when a Detection becomes active and whenever it is
          matched again. The manual Detections and the ones of the Detection
          Rules in the signal or test mode never match.
        </p>
        {isUnbound && (
          <InfoCallout>
            An automatic Response Policy must only respond to chosen Detection Rules. Add a Detection Rule
            condition, or one of several within an Any group.
          </InfoCallout>
        )}
        <FilterField label="Only the Detections where">
          <FilterEdit
            value={spec.condition}
            emptyLabel="Optional. Every Detection matches."
            onChange={(value) => {
              spec.condition = value;
              updateReq();
            }}
          />
        </FilterField>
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
            {
              value: EntityKind.SESSION,
              label: "Only the Session",
              description:
                "Only Detection Rules that group by Session identify a Session. Other Detections are skipped.",
            },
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
