import { SecretStore } from "@/apis/enterprisev1/enterprisev1";
import { GetSecretStoreSummaryResponse } from "@/apis/visibilityv1/enterprise/venterprisev1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import TimeAgo from "@/components/TimeAgo";
import { SummaryItemCount, SummaryItemCountWrap, SummaryNoItems } from "@/components/Summary";
import { getClientVisibilityEnterprise } from "@/utils/client";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  CheckCircle2,
  CircleX,
  Loader2,
  RefreshCw,
} from "lucide-react";
import { BackendMark, StoreKind } from "./backends";
import {
  getKeyLabel,
  getKeyReference,
  getSecretStorePresentation,
  getTypeFilter,
  SyncHealthKey,
} from "./state";

const HEALTH_ICON: Record<SyncHealthKey, React.ReactNode> = {
  initial: <CheckCircle2 className="text-slate-400" />,
  synced: <CheckCircle2 className="text-emerald-500" />,
  required: <AlertTriangle className="text-amber-500" />,
  running: <Loader2 className="motion-safe:animate-spin text-blue-500" />,
  failed: <CircleX className="text-red-500" />,
};

export const LabelComponent = (props: { item: SecretStore }) => {
  const p = getSecretStorePresentation(props.item);
  const reference = getKeyLabel(props.item);

  return (
    <ResourceListLabelWrap>
      <ResourceListLabel label="Backend">
        <BackendMark kind={p.kind} />
        <span className="truncate">{p.type}</span>
      </ResourceListLabel>
      <ResourceListLabel label="State">
        {p.runtimeState.tone === "success" ? (
          <CheckCircle2 className="text-emerald-500" />
        ) : p.runtimeState.tone === "info" ? (
          <Loader2 className="motion-safe:animate-spin text-blue-500" />
        ) : null}
        {p.runtimeState.label}
      </ResourceListLabel>
      <ResourceListLabel label="Synchronization">
        {HEALTH_ICON[p.health.key]}
        {p.health.short}
      </ResourceListLabel>
      {reference && (
        <ResourceListLabel label="Key">
          <span className="truncate" title={getKeyReference(props.item)}>
            {reference}
          </span>
        </ResourceListLabel>
      )}
      {p.lastSuccessfulSync?.completedAt && (
        <ResourceListLabel label="Last synchronized">
          <TimeAgo rfc3339={p.lastSuccessfulSync.completedAt} />
        </ResourceListLabel>
      )}
    </ResourceListLabelWrap>
  );
};

const markIcon = (kind: StoreKind) => {
  const Icon = (props: { size?: number | string }) => (
    <BackendMark
      kind={kind}
      size={Number(props.size ?? 16)}
      className="opacity-[0.18]"
    />
  );
  return Icon;
};

const BACKEND_COUNTS: {
  kind: StoreKind;
  field: keyof Omit<GetSecretStoreSummaryResponse, "previous">;
  label: string;
  icon: ReturnType<typeof markIcon>;
}[] = [
  { kind: "kubernetes", field: "totalKubernetes", label: "Kubernetes", icon: markIcon("kubernetes") },
  { kind: "hashicorpVault", field: "totalHashicorpVault", label: "HashiCorp Vault", icon: markIcon("hashicorpVault") },
  { kind: "awsKeyManagementService", field: "totalAWSKMS", label: "AWS KMS", icon: markIcon("awsKeyManagementService") },
  { kind: "googleCloudKeyManagementService", field: "totalGCPKMS", label: "Google Cloud KMS", icon: markIcon("googleCloudKeyManagementService") },
  { kind: "azureKeyVault", field: "totalAzureKeyVault", label: "Azure Key Vault", icon: markIcon("azureKeyVault") },
];

const DoSummary = ({ resp }: { resp: GetSecretStoreSummaryResponse }) => <SummaryItemCountWrap>
  <SummaryItemCount count={resp.totalNumber} to="/enterprise/secretstores">Total</SummaryItemCount>
  {BACKEND_COUNTS.map(({ kind, field, label, icon }) => <SummaryItemCount key={kind} count={Number(resp[field])} to={`/enterprise/secretstores?type=${getTypeFilter(kind)}`} icon={icon}>{label}</SummaryItemCount>)}
  <SummaryItemCount count={resp.totalOK} to="/enterprise/secretstores?state=OK" icon={CheckCircle2}>Ready</SummaryItemCount>
  <SummaryItemCount count={resp.totalLoading} to="/enterprise/secretstores?state=LOADING" icon={Loader2}>Loading</SummaryItemCount>
  <SummaryItemCount count={resp.totalSynchronizing} to="/enterprise/secretstores?synchronizationState=SYNCING" icon={RefreshCw}>Synchronizing</SummaryItemCount>
  <SummaryItemCount count={resp.totalSynchronizationSuccess} to="/enterprise/secretstores?synchronizationState=SUCCESS" icon={CheckCircle2}>Synchronized</SummaryItemCount>
  <SummaryItemCount count={resp.totalSynchronizationFailed} to="/enterprise/secretstores?synchronizationState=FAILED" icon={CircleX}>Failed synchronization</SummaryItemCount>
</SummaryItemCountWrap>;

export const Summary = ({ showNoItems }: { showNoItems?: boolean }) => {
  const query = useQuery({ queryKey: ["visibility", "enterprise", "summary", "SecretStore"], queryFn: async () => (await getClientVisibilityEnterprise().getSecretStoreSummary({})).response });
  if (!query.data) return null;
  return query.data.totalNumber > 0 ? <DoSummary resp={query.data} /> : showNoItems ? <SummaryNoItems /> : null;
};
