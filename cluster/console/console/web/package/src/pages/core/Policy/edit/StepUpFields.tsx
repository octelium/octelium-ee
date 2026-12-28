import * as CoreP from "@/apis/corev1/corev1";
import DurationPicker from "@/components/DurationPicker";
import {
  STEP_UP_AUTHENTICATORS,
  stepUpTypes,
  type StepUp,
} from "@/components/StepUp/utils";
import { ChipField } from "@/pages/core/Service/edit/fields";
import {
  Callout,
  ToggleList,
  ToggleRow,
} from "@/pages/enterprise/CollectorExporter/fields";

const StepUpFields = (props: {
  value?: StepUp;
  agePlaceholder: string;
  onChange: (value: StepUp) => void;
}) => {
  const { value } = props;
  const types = stepUpTypes(value);
  const update = (change: Partial<StepUp>) =>
    props.onChange(
      CoreP.Policy_Spec_Rule_Requirement_StepUp.create({ ...value, ...change }),
    );

  return (
    <>
      <div className="grid grid-cols-1 gap-3 @2xl:grid-cols-2">
        <ChipField
          label="Authenticator types"
          description="Any one of them is enough."
          options={STEP_UP_AUTHENTICATORS}
          selected={types}
          onChange={(authenticatorTypes) => update({ authenticatorTypes })}
        />
        <DurationPicker
          title="Maximum age"
          description="How long a verification is valid, from 1 minute to 7 days."
          placeholder={props.agePlaceholder}
          value={value?.maxAge}
          onChange={(maxAge) => update({ maxAge })}
        />
      </div>
      <ToggleList>
        <ToggleRow
          label="Require a PIN or biometrics"
          description="Only accept FIDO Authenticators that verified the User, not only their presence."
          checked={!!value?.requireUserVerification}
          onChange={(requireUserVerification) =>
            update({
              requireUserVerification,
              ...(requireUserVerification
                ? { authenticatorTypes: [CoreP.Authenticator_Status_Type.FIDO] }
                : {}),
            })
          }
        />
      </ToggleList>
      {!types.includes(CoreP.Authenticator_Status_Type.TOTP) && (
        <Callout title="The octelium CLI cannot use FIDO">
          Client Sessions are always denied, including any access to private
          Services. Add TOTP to let them verify the User.
        </Callout>
      )}
    </>
  );
};

export default StepUpFields;
