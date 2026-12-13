import * as RiskP from "@/apis/riskv1/riskv1";
import DurationPicker from "@/components/DurationPicker";
import { useFormIssues, useListKeys } from "@/utils/forms";
import { ActionIcon, Button, Select, Tooltip } from "@mantine/core";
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
import {
  CATEGORIES,
  CATEGORY_META,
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
  DEFAULT_INTERVAL,
  DEFAULT_SUPPRESSION,
  MAX_EXCEPTIONS,
  describeRule,
  getKinds,
  getRuleKind,
  hasSessionSubject,
  hasUserSubject,
  newRule,
  specIssues,
} from "./rules";
import { sortTemplates, TemplateCard, useDetectionTemplates } from "./Templates";

type Stash = Partial<Record<RuleKind, RiskP.Detection_Spec["type"]>>;

const TemplatePicker = (props: {
  onPick: (template: RiskP.DetectionTemplate) => void;
  onBlank: (kind: RuleKind) => void;
}) => {
  const templates = useDetectionTemplates();
  return (
    <section className="flex flex-col gap-3 rounded-xl border border-dashed border-slate-300 bg-slate-50/50 px-4 py-4">
      <span className="flex items-start gap-2.5">
        <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-slate-200 bg-white text-slate-500">
          <LayoutTemplate size={12} strokeWidth={2.3} />
        </span>
        <span className="flex min-w-0 flex-col">
          <span className="text-body font-semibold text-slate-800">
            Start from a built-in Detection
          </span>
          <span className="text-xs leading-5 text-slate-500">
            Each one is tuned for a known attack. Every field can be changed afterwards.
          </span>
        </span>
      </span>
      {templates.isLoading && (
        <div className="grid grid-cols-1 gap-2 @2xl:grid-cols-2 @5xl:grid-cols-3">
          {[0, 1, 2].map((key) => (
            <div key={key} className="h-28 animate-pulse rounded-xl border border-slate-200 bg-white" />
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

const Edit = (props: {
  item: RiskP.Detection;
  onUpdate: (item: RiskP.Detection) => void;
}) => {
  const { item, onUpdate } = props;
  const [req, setReq] = React.useState(() => RiskP.Detection.clone(item));
  const stash = React.useRef<Stash>({});
  const rows = useListKeys();

  const updateReq = () => {
    const next = RiskP.Detection.clone(req);
    setReq(next);
    onUpdate(RiskP.Detection.clone(next));
  };

  if (!req.spec) req.spec = RiskP.Detection_Spec.create();
  const spec = req.spec;
  if (!spec.filter) spec.filter = RiskP.EventFilter.create();
  const ruleKind = getRuleKind(spec);
  const issues = specIssues(spec);
  const kinds = getKinds(spec);
  useFormIssues(issues);

  const setRuleKind = (kind: RuleKind) => {
    if (ruleKind) stash.current[ruleKind] = spec.type;
    spec.type = stash.current[kind] ?? newRule(kind);
    if (!spec.severity) spec.severity = RiskP.Severity.MEDIUM;
    if (spec.riskTarget === RiskP.Detection_Spec_RiskTarget.SESSION && !hasSessionSubject(spec)) {
      spec.riskTarget = hasUserSubject(spec)
        ? RiskP.Detection_Spec_RiskTarget.USER
        : RiskP.Detection_Spec_RiskTarget.RISK_TARGET_UNSET;
    }
    updateReq();
  };

  if (!ruleKind && !item.metadata?.uid) {
    return (
      <div className="@container flex w-full flex-col gap-4">
        <TemplatePicker
          onPick={(template) => {
            req.spec = RiskP.Detection_Spec.clone(
              template.spec ?? RiskP.Detection_Spec.create(),
            );
            updateReq();
          }}
          onBlank={(kind) => {
            spec.type = newRule(kind);
            spec.severity = RiskP.Severity.MEDIUM;
            spec.riskTarget = RiskP.Detection_Spec_RiskTarget.USER;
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
      <EnabledCard
        label="Detection enabled"
        disabled={spec.isDisabled}
        enabledText="The Events are evaluated continuously and matching groups raise Signals."
        disabledText="Nothing is evaluated and no Signal is raised. The existing Signals are kept."
        onChange={(disabled) => {
          spec.isDisabled = disabled;
          updateReq();
        }}
      />

      <InfoCallout>
        A Detection reads the access, authentication and audit logs of the
        Cluster as Events. When its rule matches, it raises a <b>Signal</b>{" "}
        that can raise the risk of a User or a Session, open a Case and
        trigger Response Policies.
      </InfoCallout>

      <EditSection
        icon={Crosshair}
        title="What it detects"
        hint={ruleKind ? describeRule(spec) : "Choose a rule."}
      >
        <Select
          className="max-w-xs"
          label="Category"
          description="The kind of threat. Used to group and filter the Signals."
          placeholder="Uncategorized"
          clearable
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
        {ruleKind && <RuleEdit spec={spec} kinds={kinds} onUpdate={updateReq} />}
      </EditSection>

      <EditSection
        icon={Filter}
        title="Which Events"
        hint={
          ruleKind === "impossibleTravel"
            ? "Impossible travel only reads successful sign-ins. Narrow them down, for instance to human Users."
            : "Narrow down the Events that the rule reads. Every condition must match."
        }
      >
        <FilterEdit
          filter={spec.filter}
          emptyLabel="Every Event of the Cluster is read."
          onUpdate={updateReq}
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
                filter={exception}
                emptyLabel="Add at least one condition."
                onUpdate={updateReq}
              />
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
              spec.exceptions.push(RiskP.EventFilter.create());
              updateReq();
            }}
          >
            Add exception
          </Button>
        )}
      </EditSection>

      <EditSection
        icon={BellRing}
        title="Signals"
        hint="How the Signals are rated, which risk they raise and how often."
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
          <span className="text-xs font-semibold text-slate-800">Raises the risk of</span>
          <RadioCards
            label="Raises the risk of"
            className="@3xl:grid-cols-3"
            value={spec.riskTarget}
            options={[
              RiskP.Detection_Spec_RiskTarget.USER,
              RiskP.Detection_Spec_RiskTarget.SESSION,
              RiskP.Detection_Spec_RiskTarget.RISK_TARGET_UNSET,
            ].map((target) => ({
              value: target,
              label: RISK_TARGET_META[target].label,
              description:
                target === RiskP.Detection_Spec_RiskTarget.USER && !userTarget
                  ? "Group by User or Session first."
                  : target === RiskP.Detection_Spec_RiskTarget.SESSION && !sessionTarget
                    ? "Group by Session first."
                    : RISK_TARGET_META[target].description,
            }))}
            onChange={(value) => {
              spec.riskTarget = value;
              updateReq();
            }}
          />
        </div>
        <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
          <DurationPicker
            title="Interval"
            description={
              ruleKind === "threshold"
                ? "The window the Events are counted in. Between 1 minute and 24 hours."
                : "How often the Events are evaluated. Between 1 minute and 24 hours."
            }
            placeholder={`Default: ${DEFAULT_INTERVAL / 60} minutes`}
            value={spec.interval}
            onChange={(value) => {
              spec.interval = value;
              updateReq();
            }}
          />
          <DurationPicker
            title="Suppression"
            description="Matches of the same group that follow within this time are merged into one Signal. Up to 7 days."
            placeholder={`Default: ${DEFAULT_SUPPRESSION / 3600} hour`}
            value={spec.suppression}
            onChange={(value) => {
              spec.suppression = value;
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
