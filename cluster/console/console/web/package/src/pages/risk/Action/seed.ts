import { Metadata } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { resourceToYAML } from "@/utils/pb";

export const manualActionName = (target: string, now = Date.now()) =>
  `${
    target
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .slice(0, 40)
      .replace(/^-+|-+$/g, "") || "action"
  }-${Math.floor(now / 1000).toString(36)}`;

export const manualActionYAML = (arg: { user?: string; session?: string; reason?: string }) =>
  resourceToYAML(
    RiskP.Action.create({
      apiVersion: "risk/v1",
      kind: "Action",
      metadata: Metadata.create({
        name: manualActionName(arg.session || arg.user || "action"),
      }),
      spec: RiskP.Action_Spec.create({
        user: arg.user ?? "",
        session: arg.session ?? "",
        reason: arg.reason ?? "",
        type: {
          oneofKind: "restrictAccess",
          restrictAccess: RiskP.Action_Spec_RestrictAccess.create(),
        },
      }),
    }),
  );
