import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import EmptyState from "@/components/EmptyState";
import TimestampPicker from "@/components/TimestampPicker";
import { formatSeconds } from "@/components/ResourceLayout/overview";
import { useFormIssues, useListKeys } from "@/utils/forms";
import {
  ActionIcon,
  Autocomplete,
  Button,
  NumberInput,
  TextInput,
  Tooltip,
} from "@mantine/core";
import {
  Ban,
  BellRing,
  Crosshair,
  Filter,
  FlaskConical,
  LayoutTemplate,
  Plus,
  Trash2,
} from "lucide-react";
import * as React from "react";
import { useLocation } from "react-router";
import {
  EVENT_KINDS,
  EVENT_KIND_META,
  getDefaultBaseScore,
  getRuleMode,
  getScoreBand,
  RISK_TARGET_META,
  RULE_META,
  RULE_MODE_META,
  RULE_MODES,
  RuleKind,
  RuleMode,
} from "../common";
import {
  EditSection,
  EnabledCard,
  InfoCallout,
  IssuesBox,
  RadioCards,
  SeverityPicker,
} from "../edit";
import { MitreTechniquesInput } from "../MitreTechniques";
import { FilterEdit } from "./edit/Filter";
import { Preview } from "./edit/Preview";
import { RuleEdit, RuleKindPicker } from "./edit/Rule";
import {
  behaviorIssue,
  describeRule,
  DEFAULT_MERGE_PERIOD,
  getBehaviors,
  getDefaultRiskDuration,
  getKinds,
  getRuleKind,
  hasSessionSubject,
  hasUserSubject,
  MAX_BEHAVIOR_LENGTH,
  MAX_CONFIDENCE,
  newRule,
  specIssues,
} from "./rules";
import {
  EMPTY_TEMPLATE_FILTER,
  filterTemplates,
  TemplateCard,
  TemplateFilter,
  useAllDetectionRules,
  useDetectionRuleTemplates,
} from "./Templates";

type Stash = Partial<Record<RuleKind, RiskP.DetectionRule_Spec["type"]>>;

const TemplatePicker = (props: {
  onPick: (template: RiskP.DetectionRuleTemplate) => void;
  onBlank: (kind: RuleKind) => void;
}) => {
  const templates = useDetectionRuleTemplates();
  const [filter, setFilter] = React.useState(EMPTY_TEMPLATE_FILTER);
  const items = filterTemplates(templates.data ?? [], filter);
  return (
    <section className="flex flex-col gap-3 rounded-xl border border-dashed border-slate-300 bg-slate-50/50 px-4 py-4">
      <div className="flex flex-col gap-2 border-b border-slate-200 pb-3">
        <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          Start from a blank rule
        </span>
        <div className="flex flex-wrap gap-2">
          {(Object.keys(RULE_META) as RuleKind[]).map((kind) => {
            const Icon = RULE_META[kind].icon;
            return (
              <Button
                key={kind}
                variant="default"
                size="compact-sm"
                leftSection={<Icon size={13} strokeWidth={2.3} />}
                onClick={() => props.onBlank(kind)}
              >
                {RULE_META[kind].label}
              </Button>
            );
          })}
        </div>
      </div>
      <span className="flex items-start gap-2.5">
        <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-slate-200 bg-white text-slate-500">
          <LayoutTemplate size={12} strokeWidth={2.3} />
        </span>
        <span className="flex min-w-0 flex-col">
          <span className="text-body font-semibold text-slate-800">
            Or start from a built-in Detection Rule
          </span>
          <span className="text-xs leading-5 text-slate-500">
            Each one is tuned for a known attack. Every field can be changed
            afterwards.
          </span>
        </span>
      </span>
      {templates.isLoading && (
        <div className="grid grid-cols-1 gap-2 @2xl:grid-cols-2 @5xl:grid-cols-3">
          {[0, 1, 2].map((key) => (
            <div
              key={key}
              className="h-28 animate-pulse rounded-xl border border-slate-200 bg-white"
            />
          ))}
        </div>
      )}
      {templates.data && (
        <TemplateFilter
          templates={templates.data}
          value={filter}
          onChange={setFilter}
        />
      )}
      {templates.data && items.length === 0 && (
        <EmptyState title="No template matches" />
      )}
      {items.length > 0 && (
        <div className="grid grid-cols-1 gap-2 @2xl:grid-cols-2 @5xl:grid-cols-3">
          {items.map((template) => (
            <TemplateCard
              key={template.name}
              compact
              template={template}
              actionLabel="Use"
              onPick={props.onPick}
            />
          ))}
        </div>
      )}
    </section>
  );
};

const BehaviorInput = (props: {
  value: string;
  onChange: (value: string) => void;
}) => {
  const templates = useDetectionRuleTemplates();
  const rules = useAllDetectionRules();
  const data = React.useMemo(
    () =>
      getBehaviors(
        [...(templates.data ?? []), ...(rules.data ?? [])].map(
          (item) => item.spec,
        ),
      ),
    [templates.data, rules.data],
  );
  return (
    <Autocomplete
      label="Behavior"
      description="Optional. Detections of all the rules with the same behavior count once in the risk score. Share it between rules that usually have the same cause. A change also applies to existing Detections."
      placeholder="Counts on its own"
      data={data}
      maxLength={MAX_BEHAVIOR_LENGTH}
      value={props.value}
      error={behaviorIssue(props.value)}
      onChange={props.onChange}
    />
  );
};

const useExceptionSeed = (item: RiskP.DetectionRule) => {
  const location = useLocation();
  const [seed] = React.useState(() => {
    const state = location.state as {
      exceptionJSON?: unknown;
      detectionRuleUID?: unknown;
    } | null;
    if (typeof state?.exceptionJSON !== "string") return {};
    if (state.detectionRuleUID !== item.metadata?.uid)
      return { isReplaced: true };
    try {
      return {
        exception: RiskP.DetectionRule_Spec_Exception.fromJsonString(
          state.exceptionJSON,
        ),
      };
    } catch {
      return {};
    }
  });
  return seed;
};

const ExceptionsEdit = (props: {
  spec: RiskP.DetectionRule_Spec;
  onUpdate: () => void;
}) => {
  const { spec, onUpdate } = props;
  const rows = useListKeys();
  return (
    <EditSection
      icon={Ban}
      title="Exceptions"
      hint="Known harmless Events that the rule ignores, for instance the ones of your vulnerability scanner. Changing them keeps the current Detections and only affects the Events that are evaluated afterwards."
    >
      {spec.exceptions.length > 0 && (
        <ul className="flex min-w-0 flex-col gap-2">
          {spec.exceptions.map((exception, index) => (
            <li
              key={rows.keyAt("exceptions", index)}
              aria-label={`Exception ${index + 1}`}
              className="flex min-w-0 flex-col gap-3 rounded-lg border border-slate-200 bg-slate-50/40 px-3 py-2.5"
            >
              <span className="flex items-center gap-2">
                <span className="text-xs font-bold text-slate-800">
                  Exception {index + 1}
                </span>
                <Tooltip label="Remove exception" withArrow>
                  <ActionIcon
                    variant="subtle"
                    color="red"
                    size="sm"
                    className="ml-auto"
                    aria-label={`Remove exception ${index + 1}`}
                    onClick={() => {
                      spec.exceptions.splice(index, 1);
                      rows.removeAt("exceptions", index);
                      onUpdate();
                    }}
                  >
                    <Trash2 size={13} />
                  </ActionIcon>
                </Tooltip>
              </span>
              <FilterEdit
                isException
                value={exception.condition}
                emptyLabel="Choose the Events to ignore."
                onChange={(value) => {
                  exception.condition = value;
                  onUpdate();
                }}
              />
              <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
                <TextInput
                  label="Reason"
                  description="Why the Events are harmless."
                  placeholder="The nightly vulnerability scanner"
                  value={exception.reason}
                  onChange={(event) => {
                    exception.reason = event.currentTarget.value;
                    onUpdate();
                  }}
                />
                <TimestampPicker
                  isFuture
                  label="Until"
                  description="Optional. Later Events are no longer ignored."
                  placeholder="Never expires"
                  value={exception.expiresAt}
                  onChange={(value) => {
                    exception.expiresAt = value;
                    onUpdate();
                  }}
                />
              </div>
            </li>
          ))}
        </ul>
      )}
      <Button
        variant="default"
        size="compact-sm"
        className="w-fit"
        leftSection={<Plus size={13} />}
        onClick={() => {
          spec.exceptions.push(RiskP.DetectionRule_Spec_Exception.create());
          onUpdate();
        }}
      >
        Add exception
      </Button>
    </EditSection>
  );
};

const Edit = (props: {
  item: RiskP.DetectionRule;
  onUpdate: (item: RiskP.DetectionRule) => void;
}) => {
  const { item, onUpdate } = props;
  const { exception, isReplaced } = useExceptionSeed(item);
  const [req, setReq] = React.useState(() => {
    const ret = RiskP.DetectionRule.clone(item);
    if (exception) ret.spec?.exceptions.push(exception);
    return ret;
  });
  const stash = React.useRef<Stash>({});

  React.useEffect(() => {
    if (exception) onUpdate(RiskP.DetectionRule.clone(req));
  }, []);

  const updateReq = () => {
    const next = RiskP.DetectionRule.clone(req);
    setReq(next);
    onUpdate(RiskP.DetectionRule.clone(next));
  };

  if (!req.spec) req.spec = RiskP.DetectionRule_Spec.create();
  const spec = req.spec;
  const ruleKind = getRuleKind(spec);
  const issues = specIssues(spec);
  const kinds = getKinds(spec);
  useFormIssues(issues);

  const setRisk = (patch: Partial<RiskP.DetectionRule_Spec_Risk>) => {
    const risk = RiskP.DetectionRule_Spec_Risk.create({ ...spec.risk, ...patch });
    spec.risk =
      risk.target ||
      risk.baseScore ||
      risk.duration ||
      risk.decayInterval ||
      risk.behavior
        ? risk
        : undefined;
  };

  const setRuleKind = (kind: RuleKind) => {
    if (ruleKind) stash.current[ruleKind] = spec.type;
    spec.type = stash.current[kind] ?? newRule(kind);
    if (!spec.severity) spec.severity = RiskP.Severity.MEDIUM;
    if (
      spec.risk?.target === RiskP.EntityRisk_Kind.SESSION &&
      !hasSessionSubject(spec)
    ) {
      setRisk({
        target: hasUserSubject(spec)
          ? RiskP.EntityRisk_Kind.USER
          : RiskP.EntityRisk_Kind.KIND_UNSET,
      });
    }
    updateReq();
  };

  if (!ruleKind && !item.metadata?.uid) {
    return (
      <div className="@container flex w-full flex-col gap-4">
        <TemplatePicker
          onPick={(template) => {
            req.spec = RiskP.DetectionRule_Spec.clone(
              template.spec ?? RiskP.DetectionRule_Spec.create(),
            );
            updateReq();
          }}
          onBlank={(kind) => {
            spec.type = newRule(kind);
            spec.severity = RiskP.Severity.MEDIUM;
            setRisk({ target: RiskP.EntityRisk_Kind.USER });
            updateReq();
          }}
        />
      </div>
    );
  }

  const userTarget = hasUserSubject(spec);
  const sessionTarget = hasSessionSubject(spec);
  const [lowScore, highScore] = getScoreBand(spec.severity);

  return (
    <div className="@container flex w-full min-w-0 flex-col gap-4">
      {isReplaced && (
        <InfoCallout>
          The Detection was raised by a deleted Detection Rule that had the same
          name. Its exception has not been added to this one.
        </InfoCallout>
      )}
      <EnabledCard
        label="Detection Rule enabled"
        disabled={spec.isDisabled}
        enabledText="The Events are evaluated continuously and matching groups raise Detections."
        disabledText="Evaluation stops. Detections that have not expired are retired and stop raising risk."
        onChange={(disabled) => {
          spec.isDisabled = disabled;
          updateReq();
        }}
      />

      <InfoCallout>
        A Detection Rule reads the access, authentication and audit logs of the
        Cluster as Events. When it matches, it raises a scored{" "}
        <b>Detection</b> to triage, which can also raise the risk of a User or a
        Session and trigger Response Policies.
        {item.metadata?.uid && (
          <> Changing the Events or the rule retires its unexpired Detections.
            Changing the exceptions does not.
            After a change of the mode, the severity, the confidence or the
            risk, except for its behavior, the next matches raise new
            Detections.</>
        )}
      </InfoCallout>

      <EditSection
        icon={Crosshair}
        title="What it detects"
        hint={ruleKind ? describeRule(spec) : "Choose a rule."}
      >
        <RuleKindPicker value={ruleKind} onChange={setRuleKind} />
        {ruleKind && <RuleEdit spec={spec} onUpdate={updateReq} />}
      </EditSection>

      <EditSection
        icon={Filter}
        title="Which Events"
        hint={
          ruleKind === "impossibleTravel"
            ? "Impossible travel only reads successful sign-ins. Narrow them down, for instance to human Users."
            : kinds.length > 0 && kinds.length < EVENT_KINDS.length
              ? `Reads the ${kinds.map((kind) => EVENT_KIND_META[kind].label.toLowerCase()).join(" and ")}.`
              : "Narrow down the Events that the rule reads. Use an exception to ignore known harmless Events."
        }
      >
        <FilterEdit
          value={spec.condition}
          emptyLabel="Every Event of the Cluster is read."
          onChange={(value) => {
            spec.condition = value;
            updateReq();
          }}
        />
      </EditSection>

      <ExceptionsEdit spec={spec} onUpdate={updateReq} />

      <EditSection
        icon={BellRing}
        title="Detections"
        hint="How the Detections are used, rated and scored, which risk they raise and how they are merged."
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-slate-800">Mode</span>
          <RadioCards
            label="Mode"
            className="@3xl:grid-cols-3"
            value={getRuleMode(spec.mode)}
            options={RULE_MODES.map((mode) => ({
              value: mode,
              label: RULE_MODE_META[mode].label,
              tone: RULE_MODE_META[mode].tone,
              description: RULE_MODE_META[mode].description,
            }))}
            onChange={(value) => {
              spec.mode = value;
              updateReq();
            }}
          />
        </div>
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-slate-800">Severity</span>
          <SeverityPicker
            value={spec.severity || undefined}
            onChange={(value) => {
              spec.severity = value;
              const [low, high] = getScoreBand(value);
              const baseScore = spec.risk?.baseScore ?? 0;
              if (baseScore && (baseScore < low || baseScore > high)) {
                setRisk({ baseScore: 0 });
              }
              updateReq();
            }}
          />
        </div>
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
          <NumberInput
            label="Base score"
            description={
              lowScore
                ? `The risk score of a new match, between ${lowScore} and ${highScore} for this severity.`
                : "The risk score of a new match. Choose a severity first."
            }
            placeholder={
              lowScore
                ? `Default: ${getDefaultBaseScore(spec.severity)}`
                : undefined
            }
            disabled={!lowScore}
            min={lowScore || undefined}
            max={highScore || undefined}
            allowDecimal={false}
            allowNegative={false}
            value={spec.risk?.baseScore || ""}
            onChange={(value) => {
              setRisk({ baseScore: Number(value) || 0 });
              updateReq();
            }}
          />
          <NumberInput
            label="Confidence"
            description="Optional. How likely, from 1 to 100, a Detection is a real threat. Response Policies can require a minimum."
            placeholder="Unknown"
            min={1}
            max={MAX_CONFIDENCE}
            allowDecimal={false}
            allowNegative={false}
            value={spec.confidence || ""}
            onChange={(value) => {
              spec.confidence = Number(value) || 0;
              updateReq();
            }}
          />
        </div>
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-slate-800">
            Raises the risk of
          </span>
          {spec.mode === RuleMode.TEST && (
            <span className="text-micro leading-4 text-slate-500">
              Ignored in the test mode.
            </span>
          )}
          <RadioCards
            label="Raises the risk of"
            className="@3xl:grid-cols-3"
            value={spec.risk?.target ?? RiskP.EntityRisk_Kind.KIND_UNSET}
            options={[
              RiskP.EntityRisk_Kind.USER,
              RiskP.EntityRisk_Kind.SESSION,
              RiskP.EntityRisk_Kind.KIND_UNSET,
            ].map((target) => ({
              value: target,
              label: RISK_TARGET_META[target].label,
              description:
                target === RiskP.EntityRisk_Kind.USER && !userTarget
                  ? "Group by User or Session first."
                  : target === RiskP.EntityRisk_Kind.SESSION && !sessionTarget
                    ? ruleKind === "impossibleTravel"
                      ? "Impossible travel only raises the risk of Users."
                      : "Group by Session first."
                    : RISK_TARGET_META[target].description,
            }))}
            onChange={(value) => {
              setRisk({ target: value });
              updateReq();
            }}
          />
        </div>
        <BehaviorInput
          value={spec.risk?.behavior ?? ""}
          onChange={(value) => {
            setRisk({ behavior: value });
            updateReq();
          }}
        />
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
          <DurationPicker
            title="Active for"
            description="Counted from the last match. Between 15 minutes and 30 days."
            placeholder={`Default: ${formatSeconds(getDefaultRiskDuration(spec.severity))}`}
            value={spec.risk?.duration}
            onChange={(value) => {
              setRisk({ duration: value });
              updateReq();
            }}
          />
          <DurationPicker
            title="Decay interval"
            description="Optional. The score drops by 25 after every interval since the last match, down to 1. At least 5 minutes, shorter than the duration."
            placeholder="No decay"
            value={spec.risk?.decayInterval}
            onChange={(value) => {
              setRisk({ decayInterval: value });
              updateReq();
            }}
          />
          <DurationPicker
            title="Merge period"
            description="Matches of the same group within this time since the first match update the same Detection instead of raising another one. Up to 24 hours."
            placeholder={`Default: ${formatSeconds(DEFAULT_MERGE_PERIOD)}`}
            value={spec.mergePeriod}
            onChange={(value) => {
              spec.mergePeriod = value;
              updateReq();
            }}
          />
        </div>
        <MitreTechniquesInput
          label="MITRE ATT&CK techniques"
          description="Optional. What the Detections are tagged with, to find and report them by technique."
          placeholder="T1110, T1110.003"
          value={spec.mitreTechniqueIDs}
          onChange={(value) => {
            spec.mitreTechniqueIDs = value;
            updateReq();
          }}
        />
      </EditSection>

      <EditSection
        icon={FlaskConical}
        title="Preview"
        hint="Run the rule against the stored Events to see what it would have raised. Nothing is saved and no risk changes."
      >
        <Preview spec={spec} blocked={issues.length > 0} />
      </EditSection>

      <IssuesBox issues={issues} />
    </div>
  );
};

export default Edit;
