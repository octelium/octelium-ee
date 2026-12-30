import { Duration, ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import {
  durationSeconds,
  formatDuration,
  formatSeconds,
} from "@/components/ResourceLayout/overview";
import { stepUpIssues, stepUpMethod } from "@/components/StepUp/utils";
import {
  Effect,
  EffectKind,
  effectScope,
  MAX_REASON,
  reasonTooLong,
  SEVERITY_META,
} from "../common";
import { refNames } from "../refs";
import {
  ConditionField,
  filterIssues,
  getFilterRef,
  isConditionBound,
  parseFilter,
  PolicyCondition,
} from "./filter";

export const MAX_ACTIONS_PER_HOUR = 10000;
export const DEFAULT_MAX_ACTIONS_PER_HOUR = 20;
export const MAX_REFS = 64;
export const DEFAULT_RESTRICT_DURATION = 3600;
export const DEFAULT_STEP_UP_DURATION = 24 * 3600;
export const MAX_EFFECT_DURATION = 7 * 24 * 3600;

const EntityKind = RiskP.EntityRisk_Kind;

export const getEffectKind = (effect?: Effect): EffectKind | undefined =>
  effect?.type.oneofKind;

export const durationRangeIssue = (
  label: string,
  duration: Duration | undefined,
  min: number,
  max: number,
) => {
  if (!duration) return undefined;
  if (!duration.type.oneofKind) return `Choose a unit for the ${label}`;
  const seconds = durationSeconds(duration);
  if (seconds < min || seconds > max) {
    return `The ${label} must be between ${formatSeconds(min)} and ${formatSeconds(max)}`;
  }
  return undefined;
};

const scopeIssues = (
  scope: NonNullable<ReturnType<typeof effectScope>>,
  label: string,
  verb: string,
) => {
  const issues: string[] = [];
  const duration = durationRangeIssue(label, scope.duration, 60, MAX_EFFECT_DURATION);
  if (duration) issues.push(duration);
  if (
    !scope.allServices &&
    scope.serviceRefs.length === 0 &&
    scope.namespaceRefs.length === 0
  ) {
    issues.push(`Choose the Services to ${verb.toLowerCase()}, or every Service`);
  }
  if (scope.allServices && (scope.serviceRefs.length || scope.namespaceRefs.length)) {
    issues.push("Choose either every Service or specific Services and Namespaces");
  }
  if (scope.serviceRefs.length > MAX_REFS) {
    issues.push(`${verb} at most ${MAX_REFS} Services`);
  }
  if (scope.namespaceRefs.length > MAX_REFS) {
    issues.push(`${verb} at most ${MAX_REFS} Namespaces`);
  }
  return issues;
};

export const effectIssues = (
  effect?: Effect,
  target?: RiskP.EntityRisk_Kind,
): string[] => {
  const type = effect?.type;
  switch (type?.oneofKind) {
    case "restrictAccess":
      return scopeIssues(type.restrictAccess, "restriction", "Restrict");
    case "requireStepUp":
      return [
        ...(target === EntityKind.SESSION
          ? ["A step-up can only be required from a User, not from a single Session"]
          : []),
        ...scopeIssues(type.requireStepUp, "step-up", "Protect"),
        ...stepUpIssues(type.requireStepUp.stepUp),
      ];
    case "revokeSessions":
      return [];
    default:
      return ["Choose what is done"];
  }
};

const hasTarget = (ref?: ObjectReference) =>
  !!ref && (!!ref.name || !!ref.uid) && (ref.kind === "User" || ref.kind === "Session");

export const responseActionIssues = (spec?: RiskP.ResponseAction_Spec): string[] => {
  if (!spec) return ["Configure the Response Action"];
  const issues: string[] = [];
  if (!hasTarget(spec.entityRef)) issues.push("Choose a User or a Session");
  issues.push(...effectIssues(spec.effect, getEntityKind(spec.entityRef)));
  if (reasonTooLong(spec.reason)) {
    issues.push(`The reason must not exceed ${MAX_REASON} characters`);
  }
  return issues;
};

export const responsePolicyIssues = (spec?: RiskP.ResponsePolicy_Spec): string[] => {
  if (!spec) return ["Configure the Response Policy"];
  const issues: string[] = [];
  if (!spec.mode) issues.push("Choose a mode");

  issues.push(...filterIssues(spec.condition));
  if (spec.mode === RiskP.ResponsePolicy_Spec_Mode.AUTOMATIC && !isConditionBound(spec.condition)) {
    issues.push("Limit an automatic Response Policy to chosen Detection Rules");
  }

  if (!spec.target) issues.push("Choose whether it acts on the User or only on the Session");

  if (spec.effects.length === 0) issues.push("Choose at least one effect");
  spec.effects.forEach((effect) => issues.push(...effectIssues(effect, spec.target)));
  const kinds = spec.effects.map(getEffectKind);
  if (new Set(kinds).size !== kinds.length) issues.push("Use each effect only once");

  if (spec.maxActionsPerHour > MAX_ACTIONS_PER_HOUR) {
    issues.push(
      `Use at most ${MAX_ACTIONS_PER_HOUR.toLocaleString()} Response Actions per hour`,
    );
  }
  if ((spec.maxActionsPerHour || DEFAULT_MAX_ACTIONS_PER_HOUR) < spec.effects.length) {
    issues.push("The hourly limit cannot be lower than the number of effects");
  }

  return [...new Set(issues)];
};

const namesText = (refs: ObjectReference[], many: string) =>
  refs.length <= 3 ? refNames(refs).join(", ") : `${refs.length} ${many}`;

const scopeText = (scope: NonNullable<ReturnType<typeof effectScope>>) => {
  if (scope.allServices) return "every Service";
  const names = [
    ...(scope.serviceRefs.length > 0 ? [namesText(scope.serviceRefs, "Services")] : []),
    ...(scope.namespaceRefs.length > 0
      ? [
          `${scope.namespaceRefs.length === 1 ? "the Namespace" : "the Namespaces"} ${namesText(scope.namespaceRefs, "Namespaces")}`,
        ]
      : []),
  ];
  return names.length > 0 ? names.join(" and ") : "the chosen Services";
};

export const describeEffect = (effect?: Effect, target?: RiskP.EntityRisk_Kind) => {
  const type = effect?.type;
  const sessions =
    target === EntityKind.SESSION
      ? "the Session"
      : target === EntityKind.USER
        ? "every Session of the User"
        : "the Sessions";
  switch (type?.oneofKind) {
    case "restrictAccess": {
      const seconds = type.restrictAccess.duration
        ? durationSeconds(type.restrictAccess.duration)
        : DEFAULT_RESTRICT_DURATION;
      return `Restrict access to ${scopeText(type.restrictAccess)} for ${formatSeconds(seconds)}`;
    }
    case "requireStepUp": {
      const seconds = type.requireStepUp.duration
        ? durationSeconds(type.requireStepUp.duration)
        : DEFAULT_STEP_UP_DURATION;
      const maxAge = type.requireStepUp.stepUp?.maxAge;
      const within = maxAge ? ` within the last ${formatDuration(maxAge)}` : "";
      return `Require a step-up via ${stepUpMethod(type.requireStepUp.stepUp)}${within} to access ${scopeText(type.requireStepUp)} for ${formatSeconds(seconds)}`;
    }
    case "revokeSessions":
      return `Revoke ${sessions}`;
    default:
      return "No effect";
  }
};

export const getEntityKind = (ref?: ObjectReference) =>
  ref?.kind === "Session"
    ? EntityKind.SESSION
    : ref?.kind === "User"
      ? EntityKind.USER
      : EntityKind.KIND_UNSET;

export const describeAction = (spec?: RiskP.ResponseAction_Spec) =>
  describeEffect(spec?.effect, getEntityKind(spec?.entityRef));

export const describeCondition = (spec?: RiskP.ResponsePolicy_Spec) => {
  const condition: PolicyCondition | undefined = spec?.condition;
  if (!condition) return "When any Detection becomes active";
  const root = parseFilter(condition);
  const conditions = root.op === "all" ? [...root.children] : [];
  const take = (field: ConditionField) => {
    const index = conditions.findIndex(
      (node) => node.kind === "condition" && node.field === field && !node.negate,
    );
    const [node] = index >= 0 ? conditions.splice(index, 1) : [];
    return node?.kind === "condition" ? node.values : undefined;
  };

  const refs = take("detectionRuleRef")?.map((value) => getFilterRef(value)!);
  const severity = take("minSeverity")?.[0].type;
  const who = !refs
    ? "any Detection Rule"
    : refs.length === 0
      ? "a chosen Detection Rule"
      : refs.length === 1
        ? refNames(refs)[0]
        : `one of ${refs.length} Detection Rules`;
  const level =
    severity?.oneofKind === "minSeverity" && severity.minSeverity > RiskP.Severity.LOW
      ? `${SEVERITY_META[severity.minSeverity]?.label.toLowerCase()} or more severe `
      : "";
  const rest = root.op !== "all" || conditions.length > 0 ? " that matches its condition" : "";
  return `When ${who} raises a ${level}Detection${rest}`;
};
