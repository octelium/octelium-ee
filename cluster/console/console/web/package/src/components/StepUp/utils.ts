import * as CoreP from "@/apis/corev1/corev1";
import { Duration } from "@/apis/metav1/metav1";
import {
  durationSeconds,
  formatDuration,
} from "@/components/ResourceLayout/overview";

export type StepUp = CoreP.Policy_Spec_Rule_Action_StepUp;

const AuthenticatorType = CoreP.Authenticator_Status_Type;
const UserType = CoreP.User_Spec_Type;

export const STEP_UP_AUTHENTICATORS = [
  { value: AuthenticatorType.FIDO, label: "FIDO" },
  { value: AuthenticatorType.TOTP, label: "TOTP" },
  { value: AuthenticatorType.TPM, label: "TPM" },
];

export const STEP_UP_USER_TYPES = [
  { value: UserType.HUMAN, label: "Human" },
  { value: UserType.WORKLOAD, label: "Workload" },
];

export const newStepUp = (): StepUp =>
  CoreP.Policy_Spec_Rule_Action_StepUp.create({
    authenticatorTypes: [AuthenticatorType.FIDO, AuthenticatorType.TOTP],
    maxAge: Duration.create({ type: { oneofKind: "minutes", minutes: 15 } }),
  });

export const ruleStepUp = (rule?: CoreP.Policy_Spec_Rule) =>
  rule?.action?.type.oneofKind === "stepUp"
    ? rule.action.type.stepUp
    : undefined;

export const stepUpUserTypes = (stepUp: StepUp) =>
  stepUp.userTypes.length > 0 ? stepUp.userTypes : [UserType.HUMAN];

export const authenticatorNames = (stepUp: StepUp) => {
  const names = stepUp.authenticatorTypes.map(
    (type) => AuthenticatorType[type] ?? "Unknown",
  );
  return names.length > 1
    ? `${names.slice(0, -1).join(", ")} or ${names.at(-1)}`
    : (names[0] ?? "no Authenticator");
};

export const stepUpSummary = (stepUp: StepUp) => {
  const age = stepUp.maxAge
    ? ` within the last ${formatDuration(stepUp.maxAge, "0s")}`
    : "";
  const users = stepUpUserTypes(stepUp).includes(UserType.WORKLOAD)
    ? stepUpUserTypes(stepUp).includes(UserType.HUMAN)
      ? ", Workload Users included"
      : ", Workload Users only"
    : "";
  return `${authenticatorNames(stepUp)}${age}${users}`;
};

export const stepUpIssues = (stepUp?: StepUp) => {
  const ret: string[] = [];
  if (!stepUp) return ret;
  if (stepUp.authenticatorTypes.length === 0) {
    ret.push("Choose at least one Authenticator type for the step-up");
  }
  if (stepUp.maxAge && durationSeconds(stepUp.maxAge) < 60) {
    ret.push("The maximum age of the step-up must be at least 1 minute");
  }
  return ret;
};
