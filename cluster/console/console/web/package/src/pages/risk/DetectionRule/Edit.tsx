import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import { formatSeconds } from "@/components/ResourceLayout/overview";
import TimestampPicker from "@/components/TimestampPicker";
import { useFormIssues, useListKeys } from "@/utils/forms";
import { ActionIcon, Button, Select, TextInput, Tooltip } from "@mantine/core";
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
  CATEGORIES,
  CATEGORY_META,
  EVENT_KINDS,
  EVENT_KIND_META,
  RISK_TARGET_META,
  RULE_META,
  RuleKind,
} from "../common";
import {
  EditSection,
  EnabledCard,
  InfoCallout,
  IssuesBox,
  RadioCards,
  SeverityPicker,
} from "../edit";
import { FilterEdit } from "./edit/Filter";
import { Preview } from "./edit/Preview";
import { RuleEdit, RuleKindPicker } from "./edit/Rule";
import {
  MAX_EXCEPTIONS,
  describeRule,
  getDefaultMergePeriod,
  getDefaultRiskDuration,
  getKinds,
  getRuleKind,
  hasSessionSubject,
  hasUserSubject,
  newRule,
  specIssues,
} from "./rules";
import {
  sortTemplates,
  TemplateCard,
  useDetectionRuleTemplates,
} from "./Templates";

type Stash = Partial<Record<RuleKind, RiskP.DetectionRule_Spec["type"]>>;

const TemplatePicker = (props: {
  onPick: (template: RiskP.DetectionRuleTemplate) => void;
  onBlank: (kind: RuleKind) => void;
}) => {
  const templates = useDetectionRuleTemplates();
  return (
    <section className="flex flex-col gap-3 rounded-xl border border-dashed border-slate-300 bg-slate-50/50 px-4 py-4">
      <span className="flex items-start gap-2.5">
        <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-slate-200 bg-white text-slate-500">
          <LayoutTemplate size={12} strokeWidth={2.3} />
        </span>
        <span className="flex min-w-0 flex-col">
          <span className="text-body font-semibold text-slate-800">
            Start from a built-in Detection Rule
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
        <div className="grid grid-cols-1 gap-2 @2xl:grid-cols-2 @5xl:grid-cols-3">
          {sortTemplates(templates.data).map((template) => (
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
      <div className="flex flex-col gap-2 border-t border-slate-200 pt-3">
        <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
          Or start from a blank rule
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
    </section>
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

const Edit = (props: {
  item: RiskP.DetectionRule;
  onUpdate: (item: RiskP.DetectionRule) => void;
}) => {
  const { item, onUpdate } = props;
  const { exception, isReplaced } = useExceptionSeed(item);
  const [req, setReq] = React.useState(() => {
    const ret = RiskP.DetectionRule.clone(item);
    if (exception && ret.spec) ret.spec.exceptions.push(exception);
    return ret;
  });
  const stash = React.useRef<Stash>({});
  const rows = useListKeys();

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

  const setRisk = (target: RiskP.EntityRisk_Kind) => {
    spec.risk = target
      ? RiskP.DetectionRule_Spec_Risk.create({ ...spec.risk, target })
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
      setRisk(
        hasUserSubject(spec)
          ? RiskP.EntityRisk_Kind.USER
          : RiskP.EntityRisk_Kind.KIND_UNSET,
      );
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
            spec.category =
              kind === "threshold"
                ? RiskP.DetectionRule_Spec_Category.ACCESS
                : RiskP.DetectionRule_Spec_Category.AUTHENTICATION;
            setRisk(RiskP.EntityRisk_Kind.USER);
            updateReq();
          }}
        />
      </div>
    );
  }

  const userTarget = hasUserSubject(spec);
  const sessionTarget = hasSessionSubject(spec);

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
        disabledText="Nothing is evaluated and no Detection is raised. The existing Detections are kept."
        onChange={(disabled) => {
          spec.isDisabled = disabled;
          updateReq();
        }}
      />

      <InfoCallout>
        A Detection Rule reads the access, authentication and audit logs of the
        Cluster as Events. When it matches, it raises a <b>Detection</b> to
        review, which can also raise the risk of a User or a Session and trigger
        Response Policies.
      </InfoCallout>

      <EditSection
        icon={Crosshair}
        title="What it detects"
        hint={ruleKind ? describeRule(spec) : "Choose a rule."}
      >
        <Select
          className="max-w-xs"
          label="Category"
          description="The kind of threat. Used to group and filter the Detections."
          placeholder="Choose a category"
          required
          allowDeselect={false}
          data={CATEGORIES.map((category) => ({
            value: `${category}`,
            label: CATEGORY_META[category].label,
          }))}
          value={spec.category ? `${spec.category}` : null}
          onChange={(value) => {
            spec.category = Number(value ?? 0);
            updateReq();
          }}
        />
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
              : "Narrow down the Events that the rule reads."
        }
      >
        <FilterEdit
          value={spec.filter}
          emptyLabel="Every Event of the Cluster is read."
          onChange={(value) => {
            spec.filter = value;
            updateReq();
          }}
        />
      </EditSection>

      <EditSection
        icon={Ban}
        title="Exceptions"
        hint="Events that match any exception are ignored, for instance a scanner or a break-glass User."
      >
        {spec.exceptions.length === 0 && (
          <p className="text-xs text-slate-500">No exception.</p>
        )}
        <ul className="flex min-w-0 flex-col gap-2">
          {spec.exceptions.map((exception, index) => (
            <li
              key={rows.keyAt("exceptions", index)}
              className="flex min-w-0 flex-col gap-2 rounded-lg border border-slate-200 bg-slate-50/40 px-3 py-2.5"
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
                      updateReq();
                    }}
                  >
                    <Trash2 size={13} />
                  </ActionIcon>
                </Tooltip>
              </span>
              <FilterEdit
                value={exception.filter}
                emptyLabel="Add at least one condition."
                onChange={(value) => {
                  exception.filter = value;
                  updateReq();
                }}
              />
              <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
                <TextInput
                  label="Why"
                  description="Shown to the other administrators."
                  placeholder="The nightly vulnerability scanner"
                  value={exception.description}
                  onChange={(event) => {
                    exception.description = event.currentTarget.value;
                    updateReq();
                  }}
                />
                <TimestampPicker
                  isFuture
                  label="Until"
                  description="The exception is ignored afterwards."
                  placeholder="Never expires"
                  value={exception.expiresAt}
                  onChange={(value) => {
                    exception.expiresAt = value;
                    updateReq();
                  }}
                />
              </div>
            </li>
          ))}
        </ul>
        {spec.exceptions.length < MAX_EXCEPTIONS && (
          <Button
            variant="default"
            size="compact-sm"
            className="w-fit"
            leftSection={<Plus size={13} />}
            onClick={() => {
              spec.exceptions.push(RiskP.DetectionRule_Spec_Exception.create());
              updateReq();
            }}
          >
            Add exception
          </Button>
        )}
      </EditSection>

      <EditSection
        icon={BellRing}
        title="Detections"
        hint="How the Detections are rated, which risk they raise and how they are merged."
      >
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-slate-800">Severity</span>
          <SeverityPicker
            value={spec.severity || undefined}
            onChange={(value) => {
              spec.severity = value;
              updateReq();
            }}
          />
        </div>
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-slate-800">
            Raises the risk of
          </span>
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
                    ? "Group by Session first."
                    : RISK_TARGET_META[target].description,
            }))}
            onChange={(value) => {
              setRisk(value);
              updateReq();
            }}
          />
        </div>
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
          {spec.risk && (
            <DurationPicker
              title="Raises the risk for"
              description="Counted from the last Event. Between 5 minutes and 30 days."
              placeholder={`Default: ${formatSeconds(getDefaultRiskDuration(spec.severity))}`}
              value={spec.risk.duration}
              onChange={(value) => {
                spec.risk!.duration = value;
                updateReq();
              }}
            />
          )}
          <DurationPicker
            title="Merge period"
            description="Matches of the same group within this time update the open Detection instead of raising another one. Up to 24 hours."
            placeholder={`Default: ${formatSeconds(getDefaultMergePeriod(spec))}`}
            value={spec.mergePeriod}
            onChange={(value) => {
              spec.mergePeriod = value;
              updateReq();
            }}
          />
        </div>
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
