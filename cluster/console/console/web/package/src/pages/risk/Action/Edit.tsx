import * as RiskP from "@/apis/riskv1/riskv1";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import { useFormIssues } from "@/utils/forms";
import { SegmentedControl } from "@mantine/core";
import { Crosshair, Zap } from "lucide-react";
import * as React from "react";
import { EditSection, InfoCallout, IssuesBox } from "../edit";
import { actionIssues } from "../ResponsePolicy/rules";
import { ActionSpecEdit } from "./SpecEdit";

type Target = "user" | "session";

const Edit = (props: {
  item: RiskP.Action;
  onUpdate: (item: RiskP.Action) => void;
}) => {
  const { item, onUpdate } = props;
  const [req, setReq] = React.useState(() => RiskP.Action.clone(item));
  const [target, setTarget] = React.useState<Target>(
    item.spec?.session ? "session" : "user",
  );

  const updateReq = () => {
    const next = RiskP.Action.clone(req);
    setReq(next);
    onUpdate(RiskP.Action.clone(next));
  };

  if (!req.spec) req.spec = RiskP.Action_Spec.create();
  const spec = req.spec;
  if (!spec.type.oneofKind) {
    spec.type = {
      oneofKind: "restrictAccess",
      restrictAccess: RiskP.Action_Spec_RestrictAccess.create(),
    };
  }
  const issues = actionIssues(spec, false);
  useFormIssues(issues);

  return (
    <div className="@container flex w-full min-w-0 flex-col gap-4">
      <InfoCallout>
        A manual Action is applied as soon as it is created. Restricting the
        access can be reverted while it is in effect; revoking a Session and
        requiring a re-authentication cannot.
      </InfoCallout>

      <EditSection icon={Crosshair} title="Target" hint="Who the Action applies to.">
        <SegmentedControl
          className="w-fit"
          size="xs"
          aria-label="Target kind"
          value={target}
          data={[
            { value: "user", label: "A User" },
            { value: "session", label: "A Session" },
          ]}
          onChange={(value) => {
            setTarget(value as Target);
            if (value === "user") spec.session = "";
            updateReq();
          }}
        />
        {target === "user" ? (
          <SelectResource
            api="core"
            kind="User"
            label="User"
            description="Restricting the access of a User applies to all of its Sessions."
            required
            defaultValue={spec.user || undefined}
            onChange={(resource) => {
              spec.user = resource?.metadata?.name ?? "";
              updateReq();
            }}
          />
        ) : (
          <SelectResource
            api="core"
            kind="Session"
            label="Session"
            description="Only this Session is affected. Its User is filled in automatically."
            required
            defaultValue={spec.session || undefined}
            onChange={(resource) => {
              spec.session = resource?.metadata?.name ?? "";
              spec.user = "";
              updateReq();
            }}
          />
        )}
      </EditSection>

      <EditSection icon={Zap} title="Action" hint="What happens to the target.">
        <ActionSpecEdit
          action={spec}
          isPolicy={false}
          disabledKinds={target === "user" ? ["revokeSession", "requireReauthentication"] : []}
          onUpdate={updateReq}
        />
      </EditSection>

      <IssuesBox issues={issues} />
    </div>
  );
};

export default Edit;
