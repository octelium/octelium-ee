import * as CoreP from "@/apis/corev1/corev1";
import { Duration } from "@/apis/metav1/metav1";
import {
  durationSeconds,
  formatDuration,
} from "@/components/ResourceLayout/overview";

export type StepUp = CoreP.Policy_Spec_Rule_Requirement_StepUp;

const AuthenticatorType = CoreP.Authenticator_Status_Type;

const MIN_MAX_AGE = 60;
const MAX_MAX_AGE = 7 * 24 * 3600;

export const STEP_UP_AUTHENTICATORS = [
  { value: AuthenticatorType.FIDO, label: "FIDO" },
  { value: AuthenticatorType.TOTP, label: "TOTP" },
];

export const newStepUp = (): StepUp =>
  CoreP.Policy_Spec_Rule_Requirement_StepUp.create({
    maxAge: Duration.create({ type: { oneofKind: "minutes", minutes: 15 } }),
  });

export const stepUpRequirement = (stepUp: StepUp) =>
  CoreP.Policy_Spec_Rule_Requirement.create({
    type: { oneofKind: "stepUp", stepUp },
  });

export const ruleStepUp = (rule?: CoreP.Policy_Spec_Rule) =>
  rule?.requirement?.type.oneofKind === "stepUp"
    ? rule.requirement.type.stepUp
    : undefined;

export const stepUpTypes = (stepUp?: StepUp) =>
  stepUp?.authenticatorTypes.length
    ? stepUp.authenticatorTypes
    : stepUp?.requireUserVerification
      ? [AuthenticatorType.FIDO]
      : [AuthenticatorType.FIDO, AuthenticatorType.TOTP];

export const stepUpMethod = (stepUp?: StepUp) => {
  const names = stepUpTypes(stepUp)
    .map((type) => AuthenticatorType[type] ?? "Unknown")
    .join(" or ");
  return stepUp?.requireUserVerification
    ? `${names} with a PIN or biometrics`
    : names;
};

export const stepUpSummary = (stepUp: StepUp) =>
  stepUp.maxAge || !stepUp.notBefore
    ? `${stepUpMethod(stepUp)} within the last ${formatDuration(stepUp.maxAge, "1h")}`
    : stepUpMethod(stepUp);

export const stepUpIssues = (stepUp?: StepUp) => {
  const ret: string[] = [];
  if (!stepUp) return ret;
  if (stepUp.maxAge) {
    const seconds = durationSeconds(stepUp.maxAge);
    if (seconds < MIN_MAX_AGE || seconds > MAX_MAX_AGE) {
      ret.push(
        "The maximum age of the step-up must be between 1 minute and 7 days",
      );
    }
  }
  if (
    stepUp.requireUserVerification &&
    stepUpTypes(stepUp).includes(AuthenticatorType.TOTP)
  ) {
    ret.push("TOTP cannot check a PIN or biometrics. Only use FIDO");
  }
  return ret;
};
