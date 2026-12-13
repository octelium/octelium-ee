import * as RiskP from "@/apis/riskv1/riskv1";
import RpcError from "@/components/RpcError";
import { ResourceEdit } from "@/components/ResourceLayout/ResourceEdit";
import SelectResourceMultiple from "@/components/ResourceLayout/SelectResourceMultiple";
import { twMerge } from "@/lib/utils";
import { getClientRisk } from "@/utils/client";
import { useFormIssues } from "@/utils/forms";
import { invalidateKey } from "@/utils/pb";
import { Alert, Button, Code, Loader, Switch } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Megaphone, ShieldCheck, Workflow } from "lucide-react";
import * as React from "react";
import { namesIssue } from "../ResponsePolicy/rules";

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
    namesIssue("protected Users", spec?.protectedUsers ?? []),
    namesIssue("protected Groups", spec?.protectedGroups ?? []),
  ].filter((issue): issue is string => !!issue);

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
  const published = spec?.publication?.isEnabled ?? false;
  const responsesOff = spec?.responses?.isDisabled ?? false;
  useFormIssues(clusterConfigIssues(spec));

  return (
    <div className="w-full space-y-4 py-2">
      <ConfigSection
        icon={<Megaphone size={15} strokeWidth={2.2} />}
        title="Publish the risk to Policies"
        description={
          <>
            Copies the risk level of every User and Session to their{" "}
            <Code>status.risk</Code> field, where Policies can use it, for
            instance <Code>ctx.session.status.risk.level in ["HIGH", "CRITICAL"]</Code>.
            A published level expires within 5 minutes unless it is renewed.
          </>
        }
      >
        <ToggleRow
          label="Publish risk levels"
          checked={published}
          tone="success"
          on="Policies can deny or step up the access of risky Users and Sessions."
          off="The risk is only visible in the console and to Response Policies."
          onChange={(checked) =>
            update((value) => {
              value.publication = checked
                ? RiskP.ClusterConfig_Spec_Publication.create({ isEnabled: true })
                : undefined;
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
          label="Create Actions"
          checked={!responsesOff}
          tone={responsesOff ? "warning" : "success"}
          on="Response Policies create Actions according to their mode."
          off="No Response Policy creates any Action. The existing Actions are kept until they expire."
          onChange={(checked) =>
            update((value) => {
              value.responses = checked
                ? undefined
                : RiskP.ClusterConfig_Spec_Responses.create({ isDisabled: true });
            })
          }
        />
      </ConfigSection>

      <ConfigSection
        icon={<ShieldCheck size={15} strokeWidth={2.2} />}
        title="Protected Users and Groups"
        description="No Action is ever applied to them, such as break-glass and administrator accounts. Their risk is still computed and their Signals still raised."
      >
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <SelectResourceMultiple
            api="core"
            kind="User"
            label="Protected Users"
            description="Up to 32."
            clearable
            defaultValue={spec?.protectedUsers ?? []}
            onChange={(resources) =>
              update((value) => {
                value.protectedUsers = resources?.map((resource) => resource.metadata!.name) ?? [];
              })
            }
          />
          <SelectResourceMultiple
            api="core"
            kind="Group"
            label="Protected Groups"
            description="Their members are protected. Up to 32."
            clearable
            defaultValue={spec?.protectedGroups ?? []}
            onChange={(resources) =>
              update((value) => {
                value.protectedGroups = resources?.map((resource) => resource.metadata!.name) ?? [];
              })
            }
          />
        </div>
      </ConfigSection>
    </div>
  );
};

export default () => {
  const query = useQuery({
    queryKey: ["risk", "clusterconfig"],
    queryFn: async () => getClientRisk().getClusterConfig({}),
  });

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
        invalidateKey(["risk", "clusterconfig"]);
        notifications.show({
          color: "green",
          message: "Risk ClusterConfig successfully updated",
        });
      }}
    />
  );
};
