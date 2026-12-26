import * as RiskP from "@/apis/riskv1/riskv1";
import { ResourceActionButton } from "@/components/ResourceLayout/overview";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import { getResourceRef } from "@/utils/pb";
import {
  Ban,
  ClipboardCheck,
  Eye,
  RotateCcw,
  ShieldBan,
  ShieldCheck,
} from "lucide-react";
import * as React from "react";
import { useNavigate } from "react-router";
import { TriageStatus, Verdict } from "../common";
import { getException } from "../DetectionRule/filter";
import { responseActionYAML } from "../ResponseAction/seed";
import { isConfirmed, isTriageOpen } from "./result";
import {
  detectionRuleRef,
  detectionSessionRef,
  detectionUserRef,
} from "./shared";
import { TriageModal, useTriageDetections } from "./TriageModal";

const Triage = (props: { item: RiskP.Detection }) => {
  const { item } = props;
  const navigate = useNavigate();
  const [triaging, setTriaging] = React.useState(false);
  const [resolving, setResolving] = React.useState(false);
  const mutation = useTriageDetections();
  const triage = item.status?.triage;
  const status = triage?.status || TriageStatus.OPEN;
  const isOpen = isTriageOpen(item.status);
  const confirmed = isConfirmed(item.status);
  const ruleRef = detectionRuleRef(item);
  const userRef = detectionUserRef(item);
  const entityRef = hasRef(item.status?.entityRef)
    ? item.status.entityRef
    : hasRef(userRef)
      ? userRef
      : detectionSessionRef(item);
  const isWrong =
    triage?.verdict === Verdict.BENIGN_POSITIVE ||
    triage?.verdict === Verdict.FALSE_POSITIVE;
  const exception = getException(item);

  return (
    <>
      {status === TriageStatus.OPEN && (
        <ResourceActionButton
          icon={Eye}
          loading={mutation.isPending}
          onClick={() =>
            mutation.mutate({
              items: [item],
              change: { status: TriageStatus.INVESTIGATING },
            })
          }
        >
          Investigate
        </ResourceActionButton>
      )}
      {confirmed && (
        <ResourceActionButton
          tone="primary"
          icon={ShieldCheck}
          title="Close it once the threat is handled"
          onClick={() => setResolving(true)}
        >
          Resolve
        </ResourceActionButton>
      )}
      <ResourceActionButton
        tone={isOpen && !confirmed ? "primary" : undefined}
        icon={ClipboardCheck}
        onClick={() => setTriaging(true)}
      >
        Triage
      </ResourceActionButton>
      {!isOpen && (
        <ResourceActionButton
          icon={RotateCcw}
          title={
            triage?.verdict === Verdict.TRUE_POSITIVE
              ? "It raises the risk until it is closed again"
              : undefined
          }
          loading={mutation.isPending}
          onClick={() =>
            mutation.mutate({
              items: [item],
              change: { status: TriageStatus.OPEN },
            })
          }
        >
          Reopen
        </ResourceActionButton>
      )}
      {isWrong && ruleRef?.name && exception && (
        <ResourceActionButton
          icon={Ban}
          title="Ignore the next Events of this group. The other Detections of the rule are kept"
          onClick={() =>
            navigate(`/risk/rules/${ruleRef.name}/edit`, {
              state: {
                detectionRuleUID: ruleRef.uid,
                exceptionJSON:
                  RiskP.DetectionRule_Spec_Exception.toJsonString(exception),
              },
            })
          }
        >
          Add exception
        </ResourceActionButton>
      )}
      {hasRef(entityRef) && isOpen && (
        <ResourceActionButton
          tone="danger"
          icon={ShieldBan}
          onClick={() =>
            navigate("/risk/responses/create", {
              state: {
                seedYAML: responseActionYAML({
                  entityRef,
                  reason: `Detection ${item.metadata?.name}`,
                  detectionRef: getResourceRef(item),
                }),
                returnTo: `/risk/detections/${item.metadata?.name}`,
              },
            })
          }
        >
          Respond
        </ResourceActionButton>
      )}
      {triaging && (
        <TriageModal items={[item]} onClose={() => setTriaging(false)} />
      )}
      {resolving && (
        <TriageModal
          items={[item]}
          status={TriageStatus.CLOSED}
          onClose={() => setResolving(false)}
        />
      )}
    </>
  );
};

export default Triage;
