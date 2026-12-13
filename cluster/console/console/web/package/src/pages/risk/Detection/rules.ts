import * as CoreP from "@/apis/corev1/corev1";
import { Duration } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { durationSeconds, formatSeconds } from "@/components/ResourceLayout/overview";
import { printServiceMode } from "@/utils/pb";
import {
  EVENT_KINDS,
  EVENT_KIND_META,
  FIELD_META,
  FLAG_META,
  OUTCOME_META,
  RuleKind,
} from "../common";

export const DEFAULT_INTERVAL = 5 * 60;
export const MIN_INTERVAL = 60;
export const MAX_INTERVAL = 24 * 3600;
export const DEFAULT_SUPPRESSION = 3600;
export const MAX_SUPPRESSION = 7 * 24 * 3600;
export const DEFAULT_LEARNING_PERIOD = 14 * 24 * 3600;
export const MIN_LEARNING_PERIOD = 24 * 3600;
export const MAX_LEARNING_PERIOD = 30 * 24 * 3600;
export const DEFAULT_MIN_ACTIVE_DAYS = 3;
export const DEFAULT_MAX_SPAN = 3600;
export const MAX_MAX_SPAN = 24 * 3600;
export const DEFAULT_MAX_SPEED = 1000;
export const MIN_MAX_SPEED = 100;
export const MAX_MAX_SPEED = 20000;
export const DEFAULT_MIN_DISTANCE = 500;
export const MAX_MIN_DISTANCE = 20000;
export const MAX_GROUP_BY = 3;
export const MAX_NEW_VALUE_FIELDS = 3;
export const MAX_CONDITIONS = 4;
export const MAX_EXCEPTIONS = 16;
export const MAX_FILTER_ITEMS = 32;
export const MAX_FILTER_STRING = 256;
export const MAX_THRESHOLD_MIN = 1_000_000_000;
export const MAX_STEP_MIN_COUNT = 10000;

export type FilterKey = keyof RiskP.EventFilter;

export const FILTER_KEYS: FilterKey[] = [
  "kinds",
  "outcomes",
  "modes",
  "flags",
  "actions",
  "targets",
  "reasons",
  "users",
  "groups",
  "userTypes",
  "services",
  "namespaces",
  "countries",
  "sourceNetworks",
];

export const FILTER_META: Record<FilterKey, { label: string; hint: string }> = {
  kinds: { label: "Log kinds", hint: "Access, authentication or audit logs" },
  outcomes: { label: "Outcomes", hint: "Allowed, denied, succeeded or failed" },
  modes: { label: "Service modes", hint: "The Service mode of access logs" },
  flags: { label: "Flags", hint: "LLM guardrails, rate limits and MCP errors" },
  actions: {
    label: "Actions",
    hint: "HTTP methods, Kubernetes verbs, authentication types, API methods",
  },
  targets: {
    label: "Targets",
    hint: "HTTP paths, MCP tools, LLM models, resources",
  },
  reasons: { label: "Reasons", hint: "The exact reason of the outcome" },
  users: { label: "Users", hint: "Specific Users" },
  groups: { label: "Groups", hint: "Members of these Groups" },
  userTypes: { label: "User types", hint: "Humans or workloads" },
  services: { label: "Services", hint: "Specific Services" },
  namespaces: { label: "Namespaces", hint: "Services of these Namespaces" },
  countries: { label: "Countries", hint: "The country of the source IP" },
  sourceNetworks: {
    label: "Source networks",
    hint: "The source IP is within these CIDRs",
  },
};

export const USER_TYPE_LABEL: Record<number, string> = {
  [CoreP.User_Spec_Type.HUMAN]: "Human",
  [CoreP.User_Spec_Type.WORKLOAD]: "Workload",
};

export const getRuleKind = (spec?: RiskP.Detection_Spec): RuleKind | undefined =>
  spec?.type.oneofKind;

export const newRule = (kind: RuleKind): RiskP.Detection_Spec["type"] => {
  switch (kind) {
    case "newValue":
      return {
        oneofKind: "newValue",
        newValue: RiskP.Detection_Spec_NewValue.create({
          groupBy: [RiskP.Event_Field.USER],
          fields: [RiskP.Event_Field.COUNTRY],
        }),
      };
    case "sequence":
      return {
        oneofKind: "sequence",
        sequence: RiskP.Detection_Spec_Sequence.create({
          groupBy: [RiskP.Event_Field.USER],
          steps: [
            RiskP.Detection_Spec_Sequence_Step.create({
              filter: RiskP.EventFilter.create({
                kinds: [RiskP.Event_Kind.AUTHENTICATION],
                outcomes: [RiskP.Event_Outcome.FAILURE],
              }),
              minCount: 5,
            }),
            RiskP.Detection_Spec_Sequence_Step.create({
              filter: RiskP.EventFilter.create({
                kinds: [RiskP.Event_Kind.AUTHENTICATION],
                outcomes: [RiskP.Event_Outcome.SUCCESS],
              }),
            }),
          ],
        }),
      };
    case "impossibleTravel":
      return {
        oneofKind: "impossibleTravel",
        impossibleTravel: RiskP.Detection_Spec_ImpossibleTravel.create(),
      };
    default:
      return {
        oneofKind: "threshold",
        threshold: RiskP.Detection_Spec_Threshold.create({
          groupBy: [RiskP.Event_Field.USER],
          conditions: [
            RiskP.Detection_Spec_Threshold_Condition.create({
              aggregation: RiskP.Detection_Spec_Threshold_Condition_Aggregation.COUNT,
              min: 20,
            }),
          ],
        }),
      };
  }
};

export const getGroupBy = (spec?: RiskP.Detection_Spec): RiskP.Event_Field[] => {
  const type = spec?.type;
  switch (type?.oneofKind) {
    case "threshold":
      return type.threshold.groupBy;
    case "newValue":
      return type.newValue.groupBy;
    case "sequence":
      return type.sequence.groupBy;
    case "impossibleTravel":
      return [RiskP.Event_Field.USER];
    default:
      return [];
  }
};

export const hasUserSubject = (spec?: RiskP.Detection_Spec) => {
  const groupBy = getGroupBy(spec);
  return (
    groupBy.includes(RiskP.Event_Field.USER) ||
    groupBy.includes(RiskP.Event_Field.SESSION)
  );
};

export const hasSessionSubject = (spec?: RiskP.Detection_Spec) =>
  getGroupBy(spec).includes(RiskP.Event_Field.SESSION);

export const isEmptyFilter = (filter?: RiskP.EventFilter) =>
  !filter ||
  FILTER_KEYS.every((key) => (filter[key] as unknown[]).length === 0);

const intersectKinds = (kinds: RiskP.Event_Kind[], filter?: RiskP.EventFilter) =>
  !filter || filter.kinds.length === 0
    ? kinds
    : kinds.filter((kind) => filter.kinds.includes(kind));

export const getKinds = (spec?: RiskP.Detection_Spec): RiskP.Event_Kind[] => {
  const kinds = intersectKinds(EVENT_KINDS, spec?.filter);
  const type = spec?.type;
  switch (type?.oneofKind) {
    case "impossibleTravel":
      return kinds.filter((kind) => kind === RiskP.Event_Kind.AUTHENTICATION);
    case "sequence":
      return kinds.filter((kind) =>
        type.sequence.steps.some((step) =>
          intersectKinds(kinds, step.filter).includes(kind),
        ),
      );
    default:
      return kinds;
  }
};

const isIPv4 = (value: string) => {
  const parts = value.split(".");
  return (
    parts.length === 4 &&
    parts.every(
      (part) => /^(0|[1-9][0-9]{0,2})$/.test(part) && Number(part) <= 255,
    )
  );
};

const isIPv6 = (value: string) => {
  if (!value.includes(":") || !/^[0-9a-fA-F:.]+$/.test(value)) return false;
  try {
    return new URL(`http://[${value}]/`).hostname.length > 2;
  } catch {
    return false;
  }
};

export const isValidNetwork = (value: string) => {
  const [addr, bits, ...rest] = value.split("/");
  if (rest.length > 0) return false;
  const v4 = isIPv4(addr);
  if (!v4 && !isIPv6(addr)) return false;
  if (bits === undefined) return true;
  if (!/^(0|[1-9][0-9]{0,2})$/.test(bits)) return false;
  return Number(bits) <= (v4 ? 32 : 128);
};

export const isValidCountry = (value: string) => /^[A-Z]{2}$/.test(value);

export const filterIssues = (filter?: RiskP.EventFilter, label = "The filter") => {
  if (!filter) return [];
  const issues: string[] = [];
  for (const key of FILTER_KEYS) {
    const values = filter[key] as unknown[];
    if (values.length > MAX_FILTER_ITEMS) {
      issues.push(
        `${label} has more than ${MAX_FILTER_ITEMS} ${FILTER_META[key].label.toLowerCase()}`,
      );
    }
    if (
      values.some(
        (value) =>
          (typeof value === "string" &&
            (value === "" || value.length > MAX_FILTER_STRING)) ||
          value === 0,
      )
    ) {
      issues.push(
        `${label} has an empty or too long value in ${FILTER_META[key].label.toLowerCase()}`,
      );
    }
  }
  const countries = filter.countries.filter((value) => !isValidCountry(value));
  if (countries.length > 0) {
    issues.push(
      `Use two-letter country codes such as US or DE (${countries.join(", ")})`,
    );
  }
  const networks = filter.sourceNetworks.filter(
    (value) => !isValidNetwork(value),
  );
  if (networks.length > 0) {
    issues.push(`Use IP addresses or CIDRs (${networks.join(", ")})`);
  }
  return issues;
};

const durationIssue = (
  label: string,
  duration: Duration | undefined,
  min: number,
  max: number,
) => {
  if (!duration) return undefined;
  if (!duration.type.oneofKind) return `Choose a unit for the ${label}`;
  const seconds = durationSeconds(duration);
  if (seconds <= 0 && min > 0) return `Set a ${label}`;
  if (seconds < min || seconds > max) {
    return `The ${label} must be between ${formatSeconds(min) === "0s" ? "0" : formatSeconds(min)} and ${formatSeconds(max)}`;
  }
  return undefined;
};

const fieldsIssues = (
  label: string,
  fields: RiskP.Event_Field[],
  min: number,
  max: number,
) => {
  const issues: string[] = [];
  if (fields.length < min) {
    issues.push(
      min === 1 ? `Choose at least one ${label}` : `Choose at least ${min} ${label}`,
    );
  }
  if (fields.length > max) issues.push(`Choose at most ${max} ${label}`);
  if (fields.some((field) => !FIELD_META[field])) {
    issues.push(`Every ${label} must be a known field`);
  }
  if (new Set(fields).size !== fields.length) {
    issues.push(`Do not repeat a ${label}`);
  }
  return issues;
};

const thresholdIssues = (spec: RiskP.Detection_Spec_Threshold) => {
  const issues = fieldsIssues("grouping field", spec.groupBy, 0, MAX_GROUP_BY);
  if (spec.conditions.length === 0) issues.push("Add a condition");
  if (spec.conditions.length > MAX_CONDITIONS) {
    issues.push(`Use at most ${MAX_CONDITIONS} conditions`);
  }
  spec.conditions.forEach((condition, index) => {
    const label = `Condition ${index + 1}`;
    if (
      spec.conditions
        .slice(0, index)
        .some(
          (other) =>
            other.aggregation === condition.aggregation &&
            other.field === condition.field,
        )
    ) {
      issues.push(`${label} repeats another condition`);
    }
    if (condition.min < 1 || condition.min > MAX_THRESHOLD_MIN) {
      issues.push(`${label} needs a minimum of at least 1`);
    }
    switch (condition.aggregation) {
      case RiskP.Detection_Spec_Threshold_Condition_Aggregation.COUNT:
        if (condition.field) {
          issues.push(`${label} counts Events and cannot set a field`);
        }
        break;
      case RiskP.Detection_Spec_Threshold_Condition_Aggregation.DISTINCT_COUNT:
        if (!condition.field) {
          issues.push(`${label} needs the field whose distinct values are counted`);
        } else if (spec.groupBy.includes(condition.field)) {
          issues.push(`${label} cannot count a field that the Events are grouped by`);
        }
        break;
      default:
        issues.push(`${label} needs an aggregation`);
    }
  });
  return issues;
};

const newValueIssues = (spec: RiskP.Detection_Spec_NewValue) => {
  const issues = [
    ...fieldsIssues("grouping field", spec.groupBy, 0, MAX_GROUP_BY),
    ...fieldsIssues("learned field", spec.fields, 1, MAX_NEW_VALUE_FIELDS),
  ];
  if (spec.fields.some((field) => spec.groupBy.includes(field))) {
    issues.push("A learned field cannot also be a grouping field");
  }
  const period = durationIssue(
    "learning period",
    spec.learningPeriod,
    MIN_LEARNING_PERIOD,
    MAX_LEARNING_PERIOD,
  );
  if (period) issues.push(period);
  const days = Math.floor(
    (spec.learningPeriod
      ? durationSeconds(spec.learningPeriod)
      : DEFAULT_LEARNING_PERIOD) / 86400,
  );
  if ((spec.minActiveDays || DEFAULT_MIN_ACTIVE_DAYS) > days) {
    issues.push("The active days cannot exceed the days of the learning period");
  }
  return issues;
};

const sequenceIssues = (
  spec: RiskP.Detection_Spec_Sequence,
  filter?: RiskP.EventFilter,
) => {
  const issues = fieldsIssues("grouping field", spec.groupBy, 1, MAX_GROUP_BY);
  if (spec.steps.length !== 2) issues.push("A sequence needs exactly 2 steps");
  spec.steps.forEach((step, index) => {
    const label = index === 0 ? "The first step" : "The last step";
    if (isEmptyFilter(step.filter)) {
      issues.push(`${label} needs at least one condition`);
    } else {
      issues.push(...filterIssues(step.filter, label));
      if (intersectKinds(intersectKinds(EVENT_KINDS, filter), step.filter).length === 0) {
        issues.push(`${label} cannot match any log kind of the Detection`);
      }
    }
    if (step.minCount > MAX_STEP_MIN_COUNT) {
      issues.push(`${label} can count at most ${MAX_STEP_MIN_COUNT.toLocaleString()} Events`);
    }
  });
  if ((spec.steps[1]?.minCount ?? 0) > 1) {
    issues.push("The last step must match a single Event");
  }
  const span = durationIssue("time span", spec.maxSpan, MIN_INTERVAL, MAX_MAX_SPAN);
  if (span) issues.push(span);
  return issues;
};

const travelIssues = (spec: RiskP.Detection_Spec_ImpossibleTravel) => {
  const issues: string[] = [];
  if (
    spec.maxSpeedKmh !== 0 &&
    (spec.maxSpeedKmh < MIN_MAX_SPEED || spec.maxSpeedKmh > MAX_MAX_SPEED)
  ) {
    issues.push(
      `The speed must be between ${MIN_MAX_SPEED} and ${MAX_MAX_SPEED.toLocaleString()} km/h`,
    );
  }
  if (spec.minDistanceKm > MAX_MIN_DISTANCE) {
    issues.push(
      `The distance must be at most ${MAX_MIN_DISTANCE.toLocaleString()} km`,
    );
  }
  return issues;
};

export const specIssues = (spec?: RiskP.Detection_Spec): string[] => {
  if (!spec) return ["Configure the Detection"];
  const issues: string[] = [];
  if (!spec.severity) issues.push("Choose the severity of the Signals");

  const interval = durationIssue("interval", spec.interval, MIN_INTERVAL, MAX_INTERVAL);
  if (interval) issues.push(interval);
  const suppression = durationIssue(
    "suppression",
    spec.suppression,
    0,
    MAX_SUPPRESSION,
  );
  if (suppression) issues.push(suppression);

  issues.push(...filterIssues(spec.filter, "The filter"));
  if (spec.exceptions.length > MAX_EXCEPTIONS) {
    issues.push(`Use at most ${MAX_EXCEPTIONS} exceptions`);
  }
  spec.exceptions.forEach((exception, index) => {
    const label = `Exception ${index + 1}`;
    if (isEmptyFilter(exception)) {
      issues.push(`${label} needs at least one condition`);
    } else {
      issues.push(...filterIssues(exception, label));
    }
  });

  const type = spec.type;
  switch (type.oneofKind) {
    case "threshold":
      issues.push(...thresholdIssues(type.threshold));
      break;
    case "newValue":
      issues.push(...newValueIssues(type.newValue));
      break;
    case "sequence":
      issues.push(...sequenceIssues(type.sequence, spec.filter));
      break;
    case "impossibleTravel":
      issues.push(...travelIssues(type.impossibleTravel));
      break;
    default:
      issues.push("Choose what the Detection detects");
  }

  if (type.oneofKind && getKinds(spec).length === 0) {
    issues.push("The Detection cannot match any log kind");
  }

  if (
    spec.riskTarget === RiskP.Detection_Spec_RiskTarget.USER &&
    type.oneofKind &&
    !hasUserSubject(spec)
  ) {
    issues.push("Group by User or Session to raise the risk of Users");
  }
  if (
    spec.riskTarget === RiskP.Detection_Spec_RiskTarget.SESSION &&
    type.oneofKind &&
    !hasSessionSubject(spec)
  ) {
    issues.push("Group by Session to raise the risk of Sessions");
  }

  return [...new Set(issues)];
};

const fieldsText = (fields: RiskP.Event_Field[], key: "label" | "plural") =>
  fields.map((field) => FIELD_META[field]?.[key] ?? "unknown").join(" and ");

const groupText = (groupBy: RiskP.Event_Field[]) =>
  groupBy.length > 0 ? ` for the same ${fieldsText(groupBy, "label")}` : "";

const seconds = (duration: Duration | undefined, fallback: number) =>
  formatSeconds(duration ? durationSeconds(duration) : fallback);

const conditionText = (condition: RiskP.Detection_Spec_Threshold_Condition) =>
  condition.aggregation ===
  RiskP.Detection_Spec_Threshold_Condition_Aggregation.DISTINCT_COUNT
    ? `${condition.min.toLocaleString()} distinct ${FIELD_META[condition.field]?.plural ?? "values"}`
    : `${condition.min.toLocaleString()} ${condition.min === 1 ? "Event" : "Events"}`;

export const describeRule = (spec?: RiskP.Detection_Spec): string => {
  const type = spec?.type;
  switch (type?.oneofKind) {
    case "threshold": {
      const conditions = type.threshold.conditions.map(conditionText);
      return `At least ${conditions.length > 0 ? conditions.join(" and ") : "… Events"}${groupText(type.threshold.groupBy)} within ${seconds(spec?.interval, DEFAULT_INTERVAL)}`;
    }
    case "newValue": {
      const what = type.newValue.fields.length
        ? fieldsText(type.newValue.fields, "label")
        : "value";
      const days = type.newValue.minActiveDays || DEFAULT_MIN_ACTIVE_DAYS;
      return `A ${what} not seen${groupText(type.newValue.groupBy)} within the last ${seconds(type.newValue.learningPeriod, DEFAULT_LEARNING_PERIOD)}, once active on ${days} ${days === 1 ? "day" : "days"}`;
    }
    case "sequence": {
      const first = type.sequence.steps[0];
      const count = first?.minCount || 1;
      return `${count.toLocaleString()} ${count === 1 ? "Event" : "Events"} of the first step, then an Event of the last step${groupText(type.sequence.groupBy)} within ${seconds(type.sequence.maxSpan, DEFAULT_MAX_SPAN)}`;
    }
    case "impossibleTravel":
      return `Two successful sign-ins of a User more than ${(type.impossibleTravel.minDistanceKm || DEFAULT_MIN_DISTANCE).toLocaleString()} km apart, faster than ${(type.impossibleTravel.maxSpeedKmh || DEFAULT_MAX_SPEED).toLocaleString()} km/h`;
    default:
      return "No rule is configured";
  }
};

export const ruleDetails = (
  spec?: RiskP.Detection_Spec,
): { label: string; value: string }[] => {
  const type = spec?.type;
  switch (type?.oneofKind) {
    case "threshold":
      return [
        {
          label: "Conditions",
          value:
            type.threshold.conditions.length > 0
              ? `At least ${type.threshold.conditions.map(conditionText).join(" and ")}`
              : "None",
        },
      ];
    case "newValue":
      return [
        {
          label: "New values of",
          value: type.newValue.fields.length
            ? fieldsText(type.newValue.fields, "label")
            : "None",
        },
        {
          label: "Learning period",
          value: seconds(type.newValue.learningPeriod, DEFAULT_LEARNING_PERIOD),
        },
        {
          label: "Active for at least",
          value: `${type.newValue.minActiveDays || DEFAULT_MIN_ACTIVE_DAYS} days`,
        },
      ];
    case "sequence":
      return [
        {
          label: "Within",
          value: seconds(type.sequence.maxSpan, DEFAULT_MAX_SPAN),
        },
      ];
    case "impossibleTravel":
      return [
        {
          label: "Faster than",
          value: `${(type.impossibleTravel.maxSpeedKmh || DEFAULT_MAX_SPEED).toLocaleString()} km/h`,
        },
        {
          label: "Farther than",
          value: `${(type.impossibleTravel.minDistanceKm || DEFAULT_MIN_DISTANCE).toLocaleString()} km`,
        },
      ];
    default:
      return [];
  }
};

export const filterEntries = (filter?: RiskP.EventFilter) => {
  if (!filter) return [];
  const values: Record<FilterKey, string[]> = {
    kinds: filter.kinds.map((kind) => EVENT_KIND_META[kind]?.short ?? `${kind}`),
    outcomes: filter.outcomes.map((value) => OUTCOME_META[value]?.label ?? `${value}`),
    modes: filter.modes.map((mode) => printServiceMode(mode)),
    flags: filter.flags.map((flag) => FLAG_META[flag] ?? `${flag}`),
    actions: filter.actions,
    targets: filter.targets,
    reasons: filter.reasons,
    users: filter.users,
    groups: filter.groups,
    userTypes: filter.userTypes.map((type) => USER_TYPE_LABEL[type] ?? `${type}`),
    services: filter.services,
    namespaces: filter.namespaces,
    countries: filter.countries,
    sourceNetworks: filter.sourceNetworks,
  };
  return FILTER_KEYS.filter((key) => values[key].length > 0).map((key) => ({
    key,
    label: FILTER_META[key].label,
    values: values[key],
  }));
};
