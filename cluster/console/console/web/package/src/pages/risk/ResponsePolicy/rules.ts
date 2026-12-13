import { Duration } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { durationSeconds, formatSeconds } from "@/components/ResourceLayout/overview";
import {
  ACTION_META,
  MAX_REASON,
  reasonTooLong,
  SEVERITY_META,
} from "../common";

export const MAX_POLICY_ACTIONS = 8;
export const MAX_ACTIONS_PER_HOUR = 10000;
export const DEFAULT_MAX_ACTIONS_PER_HOUR = 20;
export const MAX_POLICY_DETECTIONS = 32;
export const MAX_TARGET_NAME = 256;
export const MAX_NAMES = 32;
export const MAX_NAME = 256;
export const DEFAULT_RESTRICT_DURATION = 3600;
export const MAX_RESTRICT_DURATION = 7 * 24 * 3600;
export const DEFAULT_OVERRIDE_DURATION = 24 * 3600;
export const MAX_OVERRIDE_DURATION = 7 * 24 * 3600;

export const isSessionAction = (action?: RiskP.Action_Spec) =>
  action?.type.oneofKind === "revokeSession" ||
  action?.type.oneofKind === "requireReauthentication";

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

export const namesIssue = (label: string, names: string[]) => {
  if (names.length > MAX_NAMES) return `Use at most ${MAX_NAMES} ${label}`;
  if (names.some((name) => name === "" || name.length > MAX_NAME)) {
    return `The ${label} have an empty or too long name`;
  }
  return undefined;
};

export const actionIssues = (
  action: RiskP.Action_Spec | undefined,
  isPolicy: boolean,
  label = "The Action",
): string[] => {
  if (!action) return [`${label} is not configured`];
  const issues: string[] = [];
  if (isPolicy) {
    if (action.user || action.session) {
      issues.push(`${label} must not set a User or a Session: they come from the match`);
    }
  } else {
    if (!action.user && !action.session) issues.push("Choose a User or a Session");
    if (action.user.length > MAX_TARGET_NAME || action.session.length > MAX_TARGET_NAME) {
      issues.push("The target name is too long");
    }
  }
  if (reasonTooLong(action.reason)) {
    issues.push(`The reason of ${label.toLowerCase()} must not exceed ${MAX_REASON} characters`);
  }
  const type = action.type;
  switch (type.oneofKind) {
    case "restrictAccess": {
      const duration = durationRangeIssue(
        "restriction",
        type.restrictAccess.duration,
        60,
        MAX_RESTRICT_DURATION,
      );
      if (duration) issues.push(duration);
      const services = namesIssue("Services", type.restrictAccess.services);
      if (services) issues.push(services);
      break;
    }
    case "revokeSession":
    case "requireReauthentication":
      if (!isPolicy && !action.session) {
        issues.push(`${ACTION_META[type.oneofKind].label} needs a Session`);
      }
      break;
    default:
      issues.push(`Choose what ${label.toLowerCase()} does`);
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
      if (!trigger.riskLevel.entityKind) issues.push("Choose whether Users or Sessions trigger it");
      if (!trigger.riskLevel.minLevel) issues.push("Choose the risk level that triggers it");
      break;
    case "signal":
      if (trigger.signal.detections.length === 0) {
        issues.push("Choose at least one Detection");
      } else if (trigger.signal.detections.length > MAX_POLICY_DETECTIONS) {
        issues.push(`Choose at most ${MAX_POLICY_DETECTIONS} Detections`);
      }
      if (trigger.signal.detections.some((name) => name === "" || name.length > MAX_NAME)) {
        issues.push("A Detection has an empty or too long name");
      }
      if (!trigger.signal.minSeverity) issues.push("Choose the lowest severity of the Signals");
      break;
    default:
      issues.push("Choose what triggers it");
  }

  for (const [label, names] of [
    ["Users", spec.users],
    ["Groups", spec.groups],
    ["excluded Users", spec.excludedUsers],
    ["excluded Groups", spec.excludedGroups],
  ] as const) {
    const issue = namesIssue(label, names);
    if (issue) issues.push(issue);
  }

  if (spec.actions.length === 0) issues.push("Add at least one Action");
  if (spec.actions.length > MAX_POLICY_ACTIONS) {
    issues.push(`Use at most ${MAX_POLICY_ACTIONS} Actions`);
  }
  spec.actions.forEach((action, index) =>
    issues.push(...actionIssues(action, true, `Action ${index + 1}`)),
  );

  if (
    trigger?.oneofKind === "riskLevel" &&
    trigger.riskLevel.entityKind === RiskP.ResponsePolicy_Spec_Trigger_RiskLevel_EntityKind.USER &&
    spec.actions.length > 0 &&
    spec.actions.every((action) => isSessionAction(action))
  ) {
    issues.push(
      "A User trigger needs an Action that applies to a User, such as restricting the access",
    );
  }

  if (spec.maxActionsPerHour > MAX_ACTIONS_PER_HOUR) {
    issues.push(`Use at most ${MAX_ACTIONS_PER_HOUR.toLocaleString()} Actions per hour`);
  }

  return [...new Set(issues)];
};

export const describeAction = (action?: RiskP.Action_Spec) => {
  const type = action?.type;
  switch (type?.oneofKind) {
    case "restrictAccess": {
      const seconds = type.restrictAccess.duration
        ? durationSeconds(type.restrictAccess.duration)
        : DEFAULT_RESTRICT_DURATION;
      const services = type.restrictAccess.services;
      return `Restrict access to ${services.length > 0 ? services.join(", ") : "every Service"} for ${formatSeconds(seconds)}`;
    }
    case "revokeSession":
      return "Revoke the Session";
    case "requireReauthentication":
      return "Require the Session to authenticate again";
    default:
      return "No Action";
  }
};

export const describeTrigger = (spec?: RiskP.ResponsePolicy_Spec) => {
  const trigger = spec?.trigger?.type;
  switch (trigger?.oneofKind) {
    case "riskLevel": {
      const who =
        trigger.riskLevel.entityKind === RiskP.ResponsePolicy_Spec_Trigger_RiskLevel_EntityKind.SESSION
          ? "a Session"
          : "a User";
      const level = SEVERITY_META[trigger.riskLevel.minLevel]?.label.toLowerCase() ?? "…";
      return `When the risk of ${who} reaches ${level}`;
    }
    case "signal": {
      const count = trigger.signal.detections.length;
      const severity = SEVERITY_META[trigger.signal.minSeverity]?.label.toLowerCase() ?? "…";
      return `When ${count === 1 ? trigger.signal.detections[0] : `one of ${count} Detections`} raises a ${severity} or more severe Signal`;
    }
    default:
      return "No trigger";
  }
};
