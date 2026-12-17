import { Duration, ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { durationSeconds, formatSeconds } from "@/components/ResourceLayout/overview";
import { Effect, EffectKind, MAX_REASON, reasonTooLong, SEVERITY_META } from "../common";
import { refNames } from "../refs";
import {
  ConditionField,
  filterIssues,
  getFilterRef,
  parseFilter,
  TriggerFilter,
} from "./filter";

export const MAX_ACTIONS_PER_HOUR = 10000;
export const DEFAULT_MAX_ACTIONS_PER_HOUR = 20;
export const MAX_REFS = 64;
export const MAX_ACTION_DETECTIONS = 20;
export const DEFAULT_RESTRICT_DURATION = 3600;
export const MAX_RESTRICT_DURATION = 7 * 24 * 3600;
export const DEFAULT_OVERRIDE_DURATION = 24 * 3600;
export const MAX_OVERRIDE_DURATION = 7 * 24 * 3600;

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

export const effectIssues = (effect?: Effect): string[] => {
  const type = effect?.type;
  switch (type?.oneofKind) {
    case "restrictAccess": {
      const issues: string[] = [];
      const duration = durationRangeIssue(
        "restriction",
        type.restrictAccess.duration,
        60,
        MAX_RESTRICT_DURATION,
      );
      if (duration) issues.push(duration);
      if (
        !type.restrictAccess.allServices &&
        type.restrictAccess.serviceRefs.length === 0 &&
        type.restrictAccess.namespaceRefs.length === 0
      ) {
        issues.push("Choose the Services to restrict, or every Service");
      }
      if (type.restrictAccess.serviceRefs.length > MAX_REFS) {
        issues.push(`Restrict at most ${MAX_REFS} Services`);
      }
      if (type.restrictAccess.namespaceRefs.length > MAX_REFS) {
        issues.push(`Restrict at most ${MAX_REFS} Namespaces`);
      }
      return issues;
    }
    case "revokeSessions":
    case "requireReauthentication":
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
  issues.push(...effectIssues(spec.effect));
  if (spec.detectionRefs.length > MAX_ACTION_DETECTIONS) {
    issues.push(`Refer to at most ${MAX_ACTION_DETECTIONS} Detections`);
  }
  if (reasonTooLong(spec.reason)) {
    issues.push(`The reason must not exceed ${MAX_REASON} characters`);
  }
  return issues;
};

export const responsePolicyIssues = (spec?: RiskP.ResponsePolicy_Spec): string[] => {
  if (!spec) return ["Configure the Response Policy"];
  const issues: string[] = [];
  if (!spec.mode) issues.push("Choose a mode");

  const trigger = spec.trigger?.type;
  switch (trigger?.oneofKind) {
    case "riskLevel":
      if (!trigger.riskLevel.kind) issues.push("Choose whether Users or Sessions trigger it");
      if (!trigger.riskLevel.minLevel) issues.push("Choose the risk level that triggers it");
      if (
        trigger.riskLevel.kind === EntityKind.USER &&
        spec.target === EntityKind.SESSION
      ) {
        issues.push("The risk of a User can only act on the User");
      }
      issues.push(...filterIssues(trigger.riskLevel.filter, false));
      break;
    case "detection":
      issues.push(...filterIssues(trigger.detection.filter, true));
      break;
    default:
      issues.push("Choose what triggers it");
  }

  if (!spec.target) issues.push("Choose whether it acts on the User or only on the Session");

  if (spec.effects.length === 0) issues.push("Choose at least one effect");
  spec.effects.forEach((effect) => issues.push(...effectIssues(effect)));
  const kinds = spec.effects.map(getEffectKind);
  if (new Set(kinds).size !== kinds.length) issues.push("Use each effect only once");
  if (kinds.includes("revokeSessions") && kinds.includes("requireReauthentication")) {
    issues.push("Either revoke the Sessions or require a re-authentication, not both");
  }

  if (spec.maxActionsPerHour > MAX_ACTIONS_PER_HOUR) {
    issues.push(
      `Use at most ${MAX_ACTIONS_PER_HOUR.toLocaleString()} Response Actions per hour`,
    );
  }
  if (spec.maxActionsPerHour > 0 && spec.maxActionsPerHour < spec.effects.length) {
    issues.push("The hourly limit cannot be lower than the number of effects");
  }

  return [...new Set(issues)];
};

const namesText = (refs: ObjectReference[], many: string) =>
  refs.length <= 3 ? refNames(refs).join(", ") : `${refs.length} ${many}`;

const restrictScope = (restrict: RiskP.ResponseAction_Spec_Effect_RestrictAccess) => {
  if (restrict.allServices) return "every Service";
  const scope = [
    ...(restrict.serviceRefs.length > 0 ? [namesText(restrict.serviceRefs, "Services")] : []),
    ...(restrict.namespaceRefs.length > 0
      ? [
          `${restrict.namespaceRefs.length === 1 ? "the Namespace" : "the Namespaces"} ${namesText(restrict.namespaceRefs, "Namespaces")}`,
        ]
      : []),
  ];
  return scope.length > 0 ? scope.join(" and ") : "the chosen Services";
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
      return `Restrict access to ${restrictScope(type.restrictAccess)} for ${formatSeconds(seconds)}`;
    }
    case "revokeSessions":
      return `Revoke ${sessions}`;
    case "requireReauthentication":
      return `Require ${sessions} to authenticate again`;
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

const describeDetections = (filter?: TriggerFilter) => {
  if (!filter) return "When a chosen Detection is raised";
  const root = parseFilter(filter);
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
  const rest = root.op !== "all" || conditions.length > 0 ? " that matches its filter" : "";
  return `When ${who} raises a ${level}Detection${rest}`;
};

export const describeTrigger = (spec?: RiskP.ResponsePolicy_Spec) => {
  const trigger = spec?.trigger?.type;
  switch (trigger?.oneofKind) {
    case "riskLevel": {
      const who = trigger.riskLevel.kind === EntityKind.SESSION ? "a Session" : "a User";
      const level = SEVERITY_META[trigger.riskLevel.minLevel]?.label.toLowerCase() ?? "…";
      const filter = trigger.riskLevel.filter ? " that matches its filter" : "";
      return `When the risk of ${who}${filter} reaches ${level}`;
    }
    case "detection":
      return describeDetections(trigger.detection.filter);
    default:
      return "No trigger";
  }
};
