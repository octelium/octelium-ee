import { Duration } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import {
  durationSeconds,
  formatSeconds,
} from "@/components/ResourceLayout/overview";
import {
  EVENT_KINDS,
  FIELD_META,
  getScoreBand,
  MAX_REASON,
  MEASURE_META,
  measureText,
  reasonTooLong,
  RuleKind,
  SEVERITY_META,
  Tone,
} from "../common";
import { mitreTechniqueIssues } from "../mitre";
import {
  ACCESS,
  ALL_KINDS,
  countNodes,
  filterIssues,
  getFieldKinds,
  getFilterKinds,
  getMatches,
  MAX_FILTER_NODES,
  MAX_MATCHES,
  newLeaf,
} from "./filter";

export const DEFAULT_THRESHOLD_WINDOW = 5 * 60;
export const DEFAULT_SEQUENCE_WINDOW = 3600;
export const MIN_WINDOW = 60;
export const MAX_WINDOW = 24 * 3600;
export const DEFAULT_MERGE_PERIOD = 24 * 3600;
export const MAX_MERGE_PERIOD = 24 * 3600;
export const DEFAULT_LEARNING_PERIOD = 14 * 24 * 3600;
export const MIN_LEARNING_PERIOD = 24 * 3600;
export const MAX_LEARNING_PERIOD = 30 * 24 * 3600;
export const DEFAULT_MIN_ACTIVE_DAYS = 3;
export const MIN_RISK_DURATION = 15 * 60;
export const MAX_RISK_DURATION = 30 * 24 * 3600;
export const MIN_DECAY_INTERVAL = 5 * 60;
export const MAX_CONFIDENCE = 100;
export const MAX_BEHAVIOR_LENGTH = 64;
export const DEFAULT_MAX_SPEED = 1000;
export const MIN_MAX_SPEED = 100;
export const MAX_MAX_SPEED = 20000;
export const DEFAULT_MIN_DISTANCE = 500;
export const MAX_MIN_DISTANCE = 20000;
export const MAX_GROUP_BY = 3;
export const MAX_NEW_VALUE_FIELDS = 3;
export const MAX_DISTINCT_COUNTS = 4;
export const MAX_THRESHOLD_MIN = 1_000_000_000;
export const MAX_SUM_MIN = Number.MAX_SAFE_INTEGER;
export const MAX_FIRST_COUNT = 10000;

const RISK_DURATIONS: Record<number, number> = {
  [RiskP.Severity.LOW]: 4 * 3600,
  [RiskP.Severity.CRITICAL]: 72 * 3600,
};

export const findRuleState = (
  status: RiskP.GetStatusResponse | undefined,
  item: RiskP.DetectionRule,
) =>
  status?.detectionRules.find((state) =>
    state.detectionRuleRef?.uid
      ? state.detectionRuleRef.uid === item.metadata?.uid
      : state.detectionRuleRef?.name === item.metadata?.name,
  );

export const getRuleHealth = (
  spec?: RiskP.DetectionRule_Spec,
  state?: RiskP.GetStatusResponse_DetectionRuleState,
): { label: string; tone: Tone } | undefined => {
  if (spec?.isDisabled) return { label: "Disabled", tone: "neutral" };
  if (state?.lastError) return { label: "Failing", tone: "danger" };
  if (state?.matchErrors.length) {
    return { label: "Expression errors", tone: "warning" };
  }
  if (state?.learningEndsAt) return { label: "Learning", tone: "info" };
  return undefined;
};

export const getRuleKind = (
  spec?: RiskP.DetectionRule_Spec,
): RuleKind | undefined => spec?.type.oneofKind;

const authentication = (outcome: RiskP.Event_Outcome) =>
  newLeaf({
    oneofKind: "all",
    all: {
      of: [
        newLeaf({ oneofKind: "kind", kind: RiskP.Event_Kind.AUTHENTICATION }),
        newLeaf({ oneofKind: "outcome", outcome }),
      ],
    },
  });

export const newRule = (kind: RuleKind): RiskP.DetectionRule_Spec["type"] => {
  switch (kind) {
    case "newValue":
      return {
        oneofKind: "newValue",
        newValue: RiskP.DetectionRule_Spec_NewValue.create({
          groupBy: [RiskP.Event_Field.USER],
          fields: [RiskP.Event_Field.COUNTRY],
        }),
      };
    case "sequence":
      return {
        oneofKind: "sequence",
        sequence: RiskP.DetectionRule_Spec_Sequence.create({
          groupBy: [RiskP.Event_Field.USER],
          first: authentication(RiskP.Event_Outcome.FAILURE),
          minFirstCount: 5,
          last: authentication(RiskP.Event_Outcome.SUCCESS),
        }),
      };
    case "impossibleTravel":
      return {
        oneofKind: "impossibleTravel",
        impossibleTravel: RiskP.DetectionRule_Spec_ImpossibleTravel.create(),
      };
    default:
      return {
        oneofKind: "threshold",
        threshold: RiskP.DetectionRule_Spec_Threshold.create({
          groupBy: [RiskP.Event_Field.USER],
          minCount: 20,
        }),
      };
  }
};

export const getGroupBy = (
  spec?: RiskP.DetectionRule_Spec,
): RiskP.Event_Field[] => {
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

export const hasUserSubject = (spec?: RiskP.DetectionRule_Spec) => {
  const groupBy = getGroupBy(spec);
  return (
    groupBy.includes(RiskP.Event_Field.USER) ||
    groupBy.includes(RiskP.Event_Field.SESSION)
  );
};

export const hasSessionSubject = (spec?: RiskP.DetectionRule_Spec) =>
  getGroupBy(spec).includes(RiskP.Event_Field.SESSION);

export const getWindow = (spec?: RiskP.DetectionRule_Spec) => {
  const type = spec?.type;
  switch (type?.oneofKind) {
    case "threshold":
      return type.threshold.window
        ? durationSeconds(type.threshold.window)
        : DEFAULT_THRESHOLD_WINDOW;
    case "sequence":
      return type.sequence.window
        ? durationSeconds(type.sequence.window)
        : DEFAULT_SEQUENCE_WINDOW;
    default:
      return 0;
  }
};

export const getDefaultRiskDuration = (severity?: RiskP.Severity) =>
  RISK_DURATIONS[severity ?? 0] ?? 24 * 3600;

export const getRiskDuration = (spec?: RiskP.DetectionRule_Spec) =>
  spec?.risk?.duration
    ? durationSeconds(spec.risk.duration)
    : getDefaultRiskDuration(spec?.severity);

export const baseScoreIssue = (severity: RiskP.Severity, baseScore: number) => {
  const [low, high] = getScoreBand(severity);
  if (!baseScore || !low || (baseScore >= low && baseScore <= high)) {
    return undefined;
  }
  return `The base score of a ${SEVERITY_META[severity].label.toLowerCase()} Detection must be between ${low} and ${high}`;
};

export const behaviorIssue = (behavior?: string) =>
  !behavior ||
  (behavior.length <= MAX_BEHAVIOR_LENGTH &&
    /^[a-z0-9]+(-[a-z0-9]+)*$/.test(behavior))
    ? undefined
    : `The behavior must be lowercase letters, digits and hyphens such as denied-access, up to ${MAX_BEHAVIOR_LENGTH} characters`;

export const getBehaviors = (specs: (RiskP.DetectionRule_Spec | undefined)[]) =>
  [...new Set(specs.map((spec) => spec?.risk?.behavior ?? ""))]
    .filter(Boolean)
    .sort();

const getRuleKinds = (spec?: RiskP.DetectionRule_Spec) => {
  const type = spec?.type;
  const fields = [
    ...getGroupBy(spec),
    ...(type?.oneofKind === "newValue" ? type.newValue.fields : []),
  ];
  return fields.reduce(
    (kinds, field) => kinds & getFieldKinds(field),
    getFilterKinds(spec?.condition) &
      (type?.oneofKind === "impossibleTravel"
        ? 1 << RiskP.Event_Kind.AUTHENTICATION
        : ALL_KINDS) &
      (type?.oneofKind === "threshold" && type.threshold.sums.length > 0
        ? ACCESS
        : ALL_KINDS),
  );
};

export const getKinds = (
  spec?: RiskP.DetectionRule_Spec,
): RiskP.Event_Kind[] => {
  const type = spec?.type;
  let kinds = getRuleKinds(spec);
  if (type?.oneofKind === "sequence") {
    kinds &=
      getFilterKinds(type.sequence.first) | getFilterKinds(type.sequence.last);
  }
  return EVENT_KINDS.filter((kind) => kinds & (1 << kind));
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
  if (seconds < min || seconds > max) {
    return `The ${label} must be between ${formatSeconds(min)} and ${formatSeconds(max)}`;
  }
  return undefined;
};

const fieldsIssues = (
  label: string,
  fields: RiskP.Event_Field[],
  max: number,
) => {
  const issues: string[] = [];
  if (fields.length === 0) issues.push(`Choose at least one ${label}`);
  if (fields.length > max) issues.push(`Choose at most ${max} ${label}s`);
  if (fields.some((field) => !FIELD_META[field])) {
    issues.push(`Every ${label} must be a known field`);
  }
  if (new Set(fields).size !== fields.length) {
    issues.push(`Do not repeat a ${label}`);
  }
  return issues;
};

const thresholdIssues = (spec: RiskP.DetectionRule_Spec_Threshold) => {
  const issues = fieldsIssues("grouping field", spec.groupBy, MAX_GROUP_BY);
  if (
    spec.minCount === 0 &&
    spec.distinctCounts.length === 0 &&
    spec.sums.length === 0
  ) {
    issues.push(
      "Set how many Events, distinct values, data or LLM tokens are needed",
    );
  }
  if (spec.distinctCounts.length > MAX_DISTINCT_COUNTS) {
    issues.push(
      `Count the distinct values of at most ${MAX_DISTINCT_COUNTS} fields`,
    );
  }
  spec.distinctCounts.forEach((item, index) => {
    const label = `Distinct count ${index + 1}`;
    if (!item.field) {
      issues.push(`${label} needs the field whose values are counted`);
    } else if (spec.groupBy.includes(item.field)) {
      issues.push(
        `${label} cannot count a field that the Events are grouped by`,
      );
    } else if (
      spec.distinctCounts
        .slice(0, index)
        .some((other) => other.field === item.field)
    ) {
      issues.push(`${label} repeats another field`);
    }
    if (item.min < 1) issues.push(`${label} needs a minimum of at least 1`);
  });
  spec.sums.forEach((item, index) => {
    const label = `Total ${index + 1}`;
    if (!MEASURE_META[item.measure]) {
      issues.push(`${label} needs what is added up`);
    } else if (
      spec.sums.slice(0, index).some((other) => other.measure === item.measure)
    ) {
      issues.push(`${label} repeats another total`);
    }
    if (item.min < 1) issues.push(`${label} needs a minimum of at least 1`);
    if (item.min > MAX_SUM_MIN) issues.push(`${label} has a too large minimum`);
  });
  const window = durationIssue("window", spec.window, MIN_WINDOW, MAX_WINDOW);
  if (window) issues.push(window);
  return issues;
};

const newValueIssues = (spec: RiskP.DetectionRule_Spec_NewValue) => {
  const issues = [
    ...fieldsIssues("grouping field", spec.groupBy, MAX_GROUP_BY),
    ...fieldsIssues("learned field", spec.fields, MAX_NEW_VALUE_FIELDS),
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
    issues.push(
      "The active days cannot exceed the days of the learning period",
    );
  }
  return issues;
};

const sequenceIssues = (
  spec: RiskP.DetectionRule_Spec_Sequence,
  rule: RiskP.DetectionRule_Spec,
) => {
  const issues = fieldsIssues("grouping field", spec.groupBy, MAX_GROUP_BY);
  for (const [label, filter] of [
    ["The first step", spec.first],
    ["The last step", spec.last],
  ] as const) {
    if (!filter) {
      issues.push(`${label} needs at least one condition`);
      continue;
    }
    const invalid = filterIssues(filter, label);
    issues.push(...invalid);
    if (
      invalid.length === 0 &&
      (getRuleKinds(rule) & getFilterKinds(filter)) === 0
    ) {
      issues.push(`${label} cannot match any Event`);
    }
  }
  if (spec.minFirstCount > MAX_FIRST_COUNT) {
    issues.push(
      `The first step can count at most ${MAX_FIRST_COUNT.toLocaleString()} Events`,
    );
  }
  const window = durationIssue("window", spec.window, MIN_WINDOW, MAX_WINDOW);
  if (window) issues.push(window);
  return issues;
};

const travelIssues = (spec: RiskP.DetectionRule_Spec_ImpossibleTravel) => {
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

const riskIssues = (spec: RiskP.DetectionRule_Spec) => {
  if (!spec.risk) return [];
  const issues: string[] = [];
  if (spec.type.oneofKind) {
    if (
      spec.risk.target === RiskP.EntityRisk_Kind.USER &&
      !hasUserSubject(spec)
    ) {
      issues.push("Group by User or Session to raise the risk of Users");
    }
    if (
      spec.risk.target === RiskP.EntityRisk_Kind.SESSION &&
      !hasSessionSubject(spec)
    ) {
      issues.push(
        spec.type.oneofKind === "impossibleTravel"
          ? "Impossible travel can only raise the risk of Users"
          : "Group by Session to raise the risk of Sessions",
      );
    }
  }
  const baseScore = baseScoreIssue(spec.severity, spec.risk.baseScore);
  if (baseScore) issues.push(baseScore);
  const duration = durationIssue(
    "risk duration",
    spec.risk.duration,
    MIN_RISK_DURATION,
    MAX_RISK_DURATION,
  );
  if (duration) issues.push(duration);
  const decay = durationIssue(
    "decay interval",
    spec.risk.decayInterval,
    MIN_DECAY_INTERVAL,
    MAX_RISK_DURATION,
  );
  if (decay) issues.push(decay);
  if (
    !decay &&
    !duration &&
    spec.risk.decayInterval &&
    durationSeconds(spec.risk.decayInterval) >= getRiskDuration(spec)
  ) {
    issues.push("The decay interval must be shorter than the risk duration");
  }
  const behavior = behaviorIssue(spec.risk.behavior);
  if (behavior) issues.push(behavior);
  return issues;
};

const getSpecFilters = (spec: RiskP.DetectionRule_Spec) => [
  spec.condition,
  ...(spec.type.oneofKind === "sequence"
    ? [spec.type.sequence.first, spec.type.sequence.last]
    : []),
  ...spec.exceptions.map((exception) => exception.condition),
];

const exceptionIssues = (
  exception: RiskP.DetectionRule_Spec_Exception,
  index: number,
) => {
  const label = `Exception ${index + 1}`;
  const issues = filterIssues(exception.condition, label);
  if (!exception.condition) issues.push(`${label} needs a condition`);
  if (getMatches(exception.condition).length > 0) {
    issues.push(`${label} cannot use a log expression`);
  }
  if (!exception.reason.trim()) {
    issues.push(`${label} needs a reason`);
  } else if (reasonTooLong(exception.reason)) {
    issues.push(
      `The reason of exception ${index + 1} must not exceed ${MAX_REASON} characters`,
    );
  }
  return issues;
};

const countSpecNodes = (spec: RiskP.DetectionRule_Spec) =>
  getSpecFilters(spec).reduce((total, filter) => total + countNodes(filter), 0);

export const specIssues = (spec?: RiskP.DetectionRule_Spec): string[] => {
  if (!spec) return ["Configure the Detection Rule"];
  const issues: string[] = [];
  if (!spec.severity) issues.push("Choose the severity of the Detections");
  issues.push(...mitreTechniqueIssues(spec.mitreTechniqueIDs));
  if (spec.confidence > MAX_CONFIDENCE) {
    issues.push(`The confidence must be between 1 and ${MAX_CONFIDENCE}`);
  }

  issues.push(...filterIssues(spec.condition, "The filter"));
  issues.push(...spec.exceptions.flatMap(exceptionIssues));
  if (new Set(getSpecFilters(spec).flatMap(getMatches)).size > MAX_MATCHES) {
    issues.push(`Use at most ${MAX_MATCHES} different log expressions`);
  }
  if (countSpecNodes(spec) > MAX_FILTER_NODES) {
    issues.push(
      `Use at most ${MAX_FILTER_NODES} conditions in the whole Detection Rule`,
    );
  }

  const type = spec.type;
  switch (type.oneofKind) {
    case "threshold":
      issues.push(...thresholdIssues(type.threshold));
      break;
    case "newValue":
      issues.push(...newValueIssues(type.newValue));
      break;
    case "sequence":
      issues.push(...sequenceIssues(type.sequence, spec));
      break;
    case "impossibleTravel":
      issues.push(...travelIssues(type.impossibleTravel));
      break;
    default:
      issues.push("Choose what the Detection Rule detects");
  }

  const merge = durationIssue(
    "merge period",
    spec.mergePeriod,
    Math.min(Math.max(MIN_WINDOW, getWindow(spec)), MAX_MERGE_PERIOD),
    MAX_MERGE_PERIOD,
  );
  if (merge) issues.push(merge);
  issues.push(...riskIssues(spec));

  if (type.oneofKind && issues.length === 0 && getKinds(spec).length === 0) {
    issues.push("The Detection Rule can never match any Event");
  }

  return [...new Set(issues)];
};

const fieldsText = (fields: RiskP.Event_Field[], key: "label" | "plural") =>
  fields.map((field) => FIELD_META[field]?.[key] ?? "unknown").join(" and ");

const groupText = (groupBy: RiskP.Event_Field[]) =>
  groupBy.length > 0 ? ` for the same ${fieldsText(groupBy, "label")}` : "";

const eventsText = (count: number) =>
  `${count.toLocaleString()} ${count === 1 ? "Event" : "Events"}`;

const thresholdText = (spec: RiskP.DetectionRule_Spec_Threshold) =>
  [
    ...(spec.minCount > 0 ? [eventsText(spec.minCount)] : []),
    ...spec.distinctCounts.map(
      (item) =>
        `${item.min.toLocaleString()} distinct ${FIELD_META[item.field]?.plural ?? "values"}`,
    ),
    ...spec.sums.map((item) => measureText(item.measure, item.min)),
  ].join(" and ") || "… Events";

const learningText = (spec: RiskP.DetectionRule_Spec_NewValue) =>
  formatSeconds(
    spec.learningPeriod
      ? durationSeconds(spec.learningPeriod)
      : DEFAULT_LEARNING_PERIOD,
  );

export const describeRule = (spec?: RiskP.DetectionRule_Spec): string => {
  const type = spec?.type;
  switch (type?.oneofKind) {
    case "threshold":
      return `At least ${thresholdText(type.threshold)}${groupText(type.threshold.groupBy)} within ${formatSeconds(getWindow(spec))}`;
    case "newValue": {
      const what = type.newValue.fields.length
        ? fieldsText(type.newValue.fields, "label")
        : "value";
      const days = type.newValue.minActiveDays || DEFAULT_MIN_ACTIVE_DAYS;
      return `A ${what} not seen${groupText(type.newValue.groupBy)} within the last ${learningText(type.newValue)}, once active on ${days} ${days === 1 ? "day" : "days"}`;
    }
    case "sequence":
      return `${eventsText(type.sequence.minFirstCount || 1)} of the first step, then an Event of the last step${groupText(type.sequence.groupBy)} within ${formatSeconds(getWindow(spec))}`;
    case "impossibleTravel":
      return `Two successful sign-ins of a User more than ${(type.impossibleTravel.minDistanceKm || DEFAULT_MIN_DISTANCE).toLocaleString()} km apart, faster than ${(type.impossibleTravel.maxSpeedKmh || DEFAULT_MAX_SPEED).toLocaleString()} km/h`;
    default:
      return "No rule is configured";
  }
};

export const ruleDetails = (
  spec?: RiskP.DetectionRule_Spec,
): { label: string; value: string }[] => {
  const type = spec?.type;
  switch (type?.oneofKind) {
    case "threshold":
      return [
        { label: "At least", value: thresholdText(type.threshold) },
        { label: "Within", value: formatSeconds(getWindow(spec)) },
      ];
    case "newValue":
      return [
        {
          label: "New values of",
          value: type.newValue.fields.length
            ? fieldsText(type.newValue.fields, "label")
            : "None",
        },
        { label: "Learning period", value: learningText(type.newValue) },
        {
          label: "Active for at least",
          value: `${type.newValue.minActiveDays || DEFAULT_MIN_ACTIVE_DAYS} days`,
        },
      ];
    case "sequence":
      return [{ label: "Within", value: formatSeconds(getWindow(spec)) }];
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
