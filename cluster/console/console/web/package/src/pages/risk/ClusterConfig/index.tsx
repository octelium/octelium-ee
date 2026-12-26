import * as RiskP from "@/apis/riskv1/riskv1";
import TimeAgo from "@/components/TimeAgo";
import RpcError from "@/components/RpcError";
import { ResourceEdit } from "@/components/ResourceLayout/ResourceEdit";
import { twMerge } from "@/lib/utils";
import { useFormIssues } from "@/utils/forms";
import { invalidateKey } from "@/utils/pb";
import { Alert, Button, Code, Loader, Switch } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import {
  AlertTriangle,
  Gauge,
  Megaphone,
  ShieldCheck,
  Workflow,
} from "lucide-react";
import * as React from "react";
import { RefsPicker } from "../edit";
import { useClusterConfig } from "../queries";

const MAX_PROTECTED_REFS = 64;

const ConfigSection = (props: {
  icon: React.ReactNode;
  title: string;
  description: React.ReactNode;
  children: React.ReactNode;
}) => (
  <section className="overflow-hidden rounded-xl border border-slate-200 bg-white">
    <header className="flex items-start gap-3 border-b border-slate-100 px-4 py-3.5">
      <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-slate-200 bg-slate-50 text-slate-500">
        {props.icon}
      </span>
      <div className="min-w-0">
        <h2 className="text-body font-semibold text-slate-900">{props.title}</h2>
        <p className="mt-0.5 max-w-3xl text-xs font-normal leading-5 text-slate-500">
          {props.description}
        </p>
      </div>
    </header>
    <div className="flex flex-col gap-4 px-4 py-4">{props.children}</div>
  </section>
);

const ToggleRow = (props: {
  label: string;
  checked: boolean;
  tone: "success" | "warning";
  on: React.ReactNode;
  off: React.ReactNode;
  onChange: (checked: boolean) => void;
}) => (
  <div
    className={twMerge(
      "flex items-start gap-3 rounded-lg border px-3 py-2.5",
      props.tone === "warning" ? "border-amber-200 bg-amber-50/60" : "border-slate-200 bg-white",
    )}
  >
    <Switch
      checked={props.checked}
      label={props.label}
      description={props.checked ? props.on : props.off}
      onChange={(event) => props.onChange(event.currentTarget.checked)}
    />
  </div>
);

export const clusterConfigIssues = (spec?: RiskP.ClusterConfig_Spec) =>
  [
    ["protected Users", spec?.response?.protectedUserRefs ?? []] as const,
    ["protected Groups", spec?.response?.protectedGroupRefs ?? []] as const,
  ]
    .filter(([, refs]) => refs.length > MAX_PROTECTED_REFS)
    .map(([label]) => `Use at most ${MAX_PROTECTED_REFS} ${label}`);

const getResponse = (spec: RiskP.ClusterConfig_Spec) => {
  if (!spec.response) spec.response = RiskP.ClusterConfig_Spec_Response.create();
  return spec.response;
};

const Edit = (props: {
  item: RiskP.ClusterConfig;
  onUpdate: (item: RiskP.ClusterConfig) => void;
}) => {
  const [req, setReq] = React.useState(() => RiskP.ClusterConfig.clone(props.item));
  const itemKey = props.item.metadata?.uid || props.item.apiVersion || props.item.kind;

  React.useEffect(() => {
    setReq(RiskP.ClusterConfig.clone(props.item));
  }, [itemKey]);

  const update = (mutate: (spec: RiskP.ClusterConfig_Spec) => void) => {
    const next = RiskP.ClusterConfig.clone(req);
    if (!next.spec) next.spec = RiskP.ClusterConfig_Spec.create();
    mutate(next.spec);
    setReq(next);
    props.onUpdate(RiskP.ClusterConfig.clone(next));
  };

  const spec = req.spec;
  const published = !spec?.publication?.isDisabled;
  const responsesOff = spec?.response?.isDisabled ?? false;
  const combined = !spec?.scoring?.isHighestOnly;
  useFormIssues(clusterConfigIssues(spec));

  return (
    <div className="w-full space-y-4 py-2">
      <ConfigSection
        icon={<Gauge size={15} strokeWidth={2.2} />}
        title="Risk score"
        description="The risk score of a User or a Session starts from the highest score of its active Detections. Repeated Detections of the same behavior never raise it further."
      >
        <ToggleRow
          label="Combine different behaviors"
          checked={combined}
          tone="success"
          on="Every other behavior adds 15% of its highest score, up to 25 in total, which raises the risk by one level at most."
          off="The risk score is only the highest score, no matter how many behaviors are detected."
          onChange={(checked) =>
            update((value) => {
              value.scoring = checked
                ? undefined
                : RiskP.ClusterConfig_Spec_Scoring.create({ isHighestOnly: true });
            })
          }
        />
      </ConfigSection>

      <ConfigSection
        icon={<Megaphone size={15} strokeWidth={2.2} />}
        title="Publish the risk to Policies"
        description={
          <>
            Publishes the score and level of each User and Session in{" "}
            <Code>status.risk</Code>. Policies can check{" "}
            <Code>ctx.user.status.risk.score &gt;= 70</Code> or{" "}
            <Code>ctx.session.status.risk.level in ["HIGH", "CRITICAL"]</Code>.
            If the publication stops, the published score expires 10 minutes
            after the highest score changes or when the risk ends, whichever
            comes first.
          </>
        }
      >
        <ToggleRow
          label="Publish risk scores and levels"
          checked={published}
          tone={published ? "success" : "warning"}
          on="Policies can deny or step up the access of risky Users and Sessions."
          off="The published risk is removed. Detections and Response Policies still work."
          onChange={(checked) =>
            update((value) => {
              value.publication = checked
                ? undefined
                : RiskP.ClusterConfig_Spec_Publication.create({ isDisabled: true });
            })
          }
        />
      </ConfigSection>

      <ConfigSection
        icon={<Workflow size={15} strokeWidth={2.2} />}
        title="Response Policies"
        description="An emergency switch for every Response Policy of the Cluster."
      >
        <ToggleRow
          label="Create Response Actions"
          checked={!responsesOff}
          tone={responsesOff ? "warning" : "success"}
          on="Response Policies create Response Actions according to their mode."
          off="Pending policy actions are cancelled. Existing effects and manual actions are unaffected. Re-enabling policies only applies to newly active Detections."
          onChange={(checked) =>
            update((value) => {
              getResponse(value).isDisabled = !checked;
            })
          }
        />
        {!responsesOff && req.status?.responseEnabledAt && (
          <p className="text-xs text-slate-500">
            Last enabled <TimeAgo rfc3339={req.status.responseEnabledAt} />.
            Detections already active at that time are skipped.
          </p>
        )}
      </ConfigSection>

      <ConfigSection
        icon={<ShieldCheck size={15} strokeWidth={2.2} />}
        title="Protected Users and Groups"
        description="No Response Action is ever applied to them, such as break-glass and administrator accounts. Their risk is still computed and their Detections are still raised."
      >
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <RefsPicker
            kind="User"
            label="Protected Users"
            description="Up to 64."
            value={spec?.response?.protectedUserRefs ?? []}
            onChange={(refs) =>
              update((value) => {
                getResponse(value).protectedUserRefs = refs;
              })
            }
          />
          <RefsPicker
            kind="Group"
            label="Protected Groups"
            description="Their members are protected. Up to 64."
            value={spec?.response?.protectedGroupRefs ?? []}
            onChange={(refs) =>
              update((value) => {
                getResponse(value).protectedGroupRefs = refs;
              })
            }
          />
        </div>
      </ConfigSection>
    </div>
  );
};

export default () => {
  const query = useClusterConfig();

  if (query.isLoading)
    return (
      <div className="flex min-h-64 items-center justify-center">
        <Loader size="sm" color="gray" />
      </div>
    );

  if (query.isError)
    return (
      <div className="mx-auto mt-10 max-w-xl">
        <Alert
          color="red"
          title="Could not load the risk cluster configuration"
          icon={<AlertTriangle size={16} />}
        >
          <div className="space-y-3">
            <RpcError error={query.error} />
            <Button type="button" size="compact-sm" variant="outline" onClick={() => query.refetch()}>
              Retry
            </Button>
          </div>
        </Alert>
      </div>
    );

  if (!query.data?.response)
    return (
      <div className="py-16 text-center text-sm font-semibold text-slate-500">
        The risk cluster configuration is unavailable.
      </div>
    );

  return (
    <ResourceEdit
      item={query.data.response}
      specComponent={({ item, onUpdate }) => (
        <Edit item={item as RiskP.ClusterConfig} onUpdate={(next) => onUpdate(next)} />
      )}
      noPostUpdateNavigation
      noPostUpdateToast
      noMetadata
      onUpdateDone={() => {
        invalidateKey(["risk"]);
        notifications.show({
          color: "green",
          message: "Risk ClusterConfig successfully updated",
        });
      }}
    />
  );
};
