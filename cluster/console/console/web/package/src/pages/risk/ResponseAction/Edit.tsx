import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import { useFormIssues } from "@/utils/forms";
import { SegmentedControl } from "@mantine/core";
import { Crosshair, MessageSquareText, Zap } from "lucide-react";
import * as React from "react";
import { ReasonField } from "../actions";
import { newEffect } from "../common";
import { EditSection, InfoCallout, IssuesBox } from "../edit";
import { toRef } from "../refs";
import { responseActionIssues } from "../ResponsePolicy/rules";
import { EffectEdit } from "./EffectEdit";

type TargetKind = "User" | "Session";

const Edit = (props: {
  item: RiskP.ResponseAction;
  onUpdate: (item: RiskP.ResponseAction) => void;
}) => {
  const { item, onUpdate } = props;
  const [req, setReq] = React.useState(() => RiskP.ResponseAction.clone(item));
  const kind: TargetKind =
    req.spec?.entityRef?.kind === "Session" ? "Session" : "User";

  const updateReq = () => {
    const next = RiskP.ResponseAction.clone(req);
    setReq(next);
    onUpdate(RiskP.ResponseAction.clone(next));
  };

  if (!req.spec) req.spec = RiskP.ResponseAction_Spec.create();
  const spec = req.spec;
  if (!spec.effect) spec.effect = newEffect("restrictAccess");
  const issues = responseActionIssues(spec);
  useFormIssues(issues);

  return (
    <div className="@container flex w-full min-w-0 flex-col gap-4">
      <InfoCallout>
        A manual Response Action is applied as soon as it is created. You can
        revert an access restriction while it is in effect. Revoking Sessions
        and requiring re-authentication are irreversible.
      </InfoCallout>

      <EditSection
        icon={Crosshair}
        title="Target"
        hint="Who the Response Action applies to."
      >
        <SegmentedControl
          className="w-fit"
          size="xs"
          aria-label="Target kind"
          value={kind}
          data={[
            { value: "User", label: "A User" },
            { value: "Session", label: "A Session" },
          ]}
          onChange={(value) => {
            spec.entityRef = ObjectReference.create({
              apiVersion: "core/v1",
              kind: value,
            });
            updateReq();
          }}
        />
        <SelectResource
          key={kind}
          api="core"
          kind={kind}
          label={kind}
          description={
            kind === "User"
              ? "Applies to all of the User's Sessions."
              : "Only this Session is affected."
          }
          required
          defaultValue={spec.entityRef?.name || undefined}
          onChange={(resource) => {
            spec.entityRef =
              toRef(resource, { apiVersion: "core/v1", kind }) ??
              ObjectReference.create({ apiVersion: "core/v1", kind });
            updateReq();
          }}
        />
      </EditSection>

      <EditSection icon={Zap} title="Effect" hint="What happens to the target.">
        <EffectEdit
          effect={spec.effect}
          onChange={(effect) => {
            spec.effect = effect;
            updateReq();
          }}
          onUpdate={updateReq}
        />
      </EditSection>

      <EditSection
        icon={MessageSquareText}
        title="Why"
        hint="Recorded with the Response Action and shown to other administrators."
      >
        <ReasonField
          value={spec.reason}
          description="Optional."
          onChange={(reason) => {
            spec.reason = reason;
            updateReq();
          }}
        />
        <SelectResource
          api="risk"
          kind="Detection"
          label="Detection"
          description="Optional. Closing this Detection does not cancel a manual Response Action."
          clearable
          defaultValue={spec.detectionRef?.name || undefined}
          onChange={(resource) => {
            spec.detectionRef = toRef(resource, {
              apiVersion: "risk/v1",
              kind: "Detection",
            });
            updateReq();
          }}
        />
      </EditSection>

      <IssuesBox issues={issues} />
    </div>
  );
};

export default Edit;
