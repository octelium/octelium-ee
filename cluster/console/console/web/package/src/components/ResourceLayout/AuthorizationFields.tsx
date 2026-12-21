import * as CoreP from "@/apis/corev1/corev1";
import {
  ToggleList,
  ToggleRow,
} from "@/pages/enterprise/CollectorExporter/fields";
import * as React from "react";
import SelectInlinePolicies from "./SelectInlinePolicies";
import SelectPolicies from "./SelectPolicies";

export type Authorization = {
  policies: string[];
  inlinePolicies: CoreP.InlinePolicy[];
  enableAnonymous?: boolean;
};

const AuthorizationFields = (props: {
  value?: Authorization;
  anonymous?: boolean;
  onChange: (value?: Authorization) => void;
}) => {
  const memory = React.useRef<Authorization | undefined>(undefined);
  const auth = props.value ?? { policies: [], inlinePolicies: [] };
  const update = (next: Authorization) => {
    props.onChange(
      next.policies.length || next.inlinePolicies.length || next.enableAnonymous
        ? next
        : undefined,
    );
  };

  return (
    <>
      {props.anonymous && (
        <ToggleList>
          <ToggleRow
            label="Evaluate Policies for anonymous requests"
            description="Requests that match no rule are denied, even without an identity."
            checked={!!auth.enableAnonymous}
            onChange={(checked) => {
              if (checked) {
                update({ ...(memory.current ?? auth), enableAnonymous: true });
              } else {
                memory.current = auth;
                props.onChange(undefined);
              }
            }}
          />
        </ToggleList>
      )}
      {(!props.anonymous || auth.enableAnonymous) && (
        <>
          <SelectPolicies
            policies={auth.policies}
            onUpdate={(policies) => update({ ...auth, policies: policies ?? [] })}
          />
          <SelectInlinePolicies
            inlinePolicies={auth.inlinePolicies}
            onUpdate={(inlinePolicies) => update({ ...auth, inlinePolicies })}
          />
        </>
      )}
    </>
  );
};

export default AuthorizationFields;
