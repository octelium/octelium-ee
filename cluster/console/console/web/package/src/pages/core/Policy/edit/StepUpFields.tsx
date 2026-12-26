import * as CoreP from "@/apis/corev1/corev1";
import DurationPicker from "@/components/DurationPicker";
import {
  newStepUp,
  STEP_UP_AUTHENTICATORS,
  STEP_UP_USER_TYPES,
  stepUpUserTypes,
  type StepUp,
} from "@/components/StepUp/utils";
import { ChipField } from "@/pages/core/Service/edit/fields";
import {
  Callout,
  ToggleList,
  ToggleRow,
} from "@/pages/enterprise/CollectorExporter/fields";

const AuthenticatorType = CoreP.Authenticator_Status_Type;
const UserType = CoreP.User_Spec_Type;

const StepUpFields = (props: {
  value?: StepUp;
  onChange: (value?: StepUp) => void;
}) => {
  const { value } = props;
  const update = (change: Partial<StepUp>) =>
    props.onChange(
      CoreP.Policy_Spec_Rule_Action_StepUp.create({ ...value, ...change }),
    );
  const has = (type: CoreP.Authenticator_Status_Type) =>
    !!value?.authenticatorTypes.includes(type);
  const userTypes = value ? stepUpUserTypes(value) : [];
  const humans = userTypes.includes(UserType.HUMAN);

  return (
    <>
      <ToggleList>
        <ToggleRow
          label="Ask for a recent authentication"
          description="Otherwise, the rule always denies the matching requests."
          checked={!!value}
          onChange={(checked) =>
            props.onChange(checked ? newStepUp() : undefined)
          }
        />
      </ToggleList>
      {value && (
        <>
          <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
            <ChipField
              label="Authenticator types"
              description="An authentication via any one of them is enough."
              options={STEP_UP_AUTHENTICATORS}
              selected={value.authenticatorTypes}
              onChange={(authenticatorTypes) => update({ authenticatorTypes })}
            />
            <ChipField
              label="User types"
              description="The rule is ignored for the Users of any other type."
              options={STEP_UP_USER_TYPES}
              selected={userTypes}
              onChange={(next) => update({ userTypes: next })}
            />
          </div>
          <DurationPicker
            title="Maximum age"
            description="How recent the authentication must be, 1 minute at least."
            placeholder="Any recorded authentication"
            value={value.maxAge}
            onChange={(maxAge) => update({ maxAge })}
          />
          {humans &&
            has(AuthenticatorType.FIDO) &&
            !has(AuthenticatorType.TOTP) &&
            !has(AuthenticatorType.TPM) && (
              <Callout title="The octelium CLI cannot use FIDO">
                The matching requests of client Sessions are always denied. Add
                TOTP or TPM to let them authenticate.
              </Callout>
            )}
          {humans &&
            has(AuthenticatorType.TPM) &&
            !has(AuthenticatorType.FIDO) &&
            !has(AuthenticatorType.TOTP) && (
              <Callout title="Browsers cannot use TPM">
                The matching requests of browser Sessions are always denied. Add
                FIDO or TOTP to let them authenticate.
              </Callout>
            )}
          {userTypes.includes(UserType.WORKLOAD) &&
            !has(AuthenticatorType.TPM) && (
              <Callout title="Workload Users can only use TPM">
                All of their matching requests are denied. Add TPM or remove
                Workload from the User types.
              </Callout>
            )}
        </>
      )}
    </>
  );
};

export default StepUpFields;
