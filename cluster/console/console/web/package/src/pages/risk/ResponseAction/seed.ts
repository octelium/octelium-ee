import { Metadata, ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { resourceToYAML } from "@/utils/pb";

export const responseActionName = (target: string, now = Date.now()) =>
  `${
    target
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .slice(0, 40)
      .replace(/^-+|-+$/g, "") || "response"
  }-${Math.floor(now / 1000).toString(36)}`;

export const responseActionYAML = (arg: {
  entityRef?: ObjectReference;
  reason?: string;
  detectionRefs?: ObjectReference[];
}) =>
  resourceToYAML(
    RiskP.ResponseAction.create({
      apiVersion: "risk/v1",
      kind: "ResponseAction",
      metadata: Metadata.create({
        name: responseActionName(arg.entityRef?.name || "response"),
      }),
      spec: RiskP.ResponseAction_Spec.create({
        entityRef: arg.entityRef,
        reason: arg.reason ?? "",
        detectionRefs: arg.detectionRefs ?? [],
        effect: {
          type: {
            oneofKind: "restrictAccess",
            restrictAccess:
              RiskP.ResponseAction_Spec_Effect_RestrictAccess.create(),
          },
        },
      }),
    }),
  );
