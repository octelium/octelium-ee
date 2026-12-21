import * as CoreP from "@/apis/corev1/corev1";
import AuthorizationFields from "@/components/ResourceLayout/AuthorizationFields";
import { FormSection } from "@/pages/enterprise/CollectorExporter/fields";
import { ShieldCheck } from "lucide-react";
import { Spec } from "./model";

export const AccessForm = (props: {
  spec: Spec;
  update: (changes: Partial<Spec>) => void;
}) => (
  <FormSection
    icon={ShieldCheck}
    title="Authorization"
    description="The Policies that decide who is allowed. A request that matches no rule is denied."
  >
    <AuthorizationFields
      anonymous={props.spec.isAnonymous}
      value={props.spec.authorization}
      onChange={(value) =>
        props.update({
          authorization: value
            ? CoreP.Service_Spec_Authorization.create(value)
            : undefined,
        })
      }
    />
  </FormSection>
);
