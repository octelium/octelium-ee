import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import CopyText from "@/components/CopyText";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import {
  Activity,
  AlertTriangle,
  BookOpen,
  Fingerprint,
  History,
  KeyRound,
  Loader2,
  OctagonAlert,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
} from "lucide-react";
import {
  ActionConfirmModal,
  formatSeconds,
  HeroStat,
  HistoryList,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  ResourceActionButton,
  TonePill,
} from "@/components/ResourceLayout/overview";
import { onError } from "@/utils";
import { getClientEnterprise } from "@/utils/client";
import {
  getResourceRef,
  invalidateResource,
  invalidateResourceList,
} from "@/utils/pb";
import { useDisclosure } from "@mantine/hooks";
import { notifications } from "@mantine/notifications";
import { useMutation } from "@tanstack/react-query";
import * as React from "react";
import { BackendMark, BackendTile, Checklist } from "./backends";
import {
  getEndpoint,
  getKeyReference,
  getSecretStorePresentation,
  getSecretStoreSyncState,
  isSyncRunning,
  toMillis,
} from "./state";

const SecretStoreGuide = React.lazy(() => import("./Guide"));

const copied = (value?: string) =>
  value ? <CopyText value={value} /> : <MutedValue>Not configured</MutedValue>;

const plain = (value?: string) =>
  value ? (
    <span className="[overflow-wrap:anywhere]">{value}</span>
  ) : (
    <MutedValue>Not configured</MutedValue>
  );

export default (_props: { item: EnterpriseP.SecretStore }) => <></>;

const SynchronizeButton = (props: { item: EnterpriseP.SecretStore }) => {
  const [opened, { open, close }] = useDisclosure(false);
  const presentation = getSecretStorePresentation(props.item);
  const backend = presentation.backend;
  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientEnterprise().synchronizeSecretStore({
          secretStoreRef: getResourceRef(props.item),
        })
      ).response,
    onSuccess: () => {
      close();
      notifications.show({
        color: "green",
        message: "Synchronization requested",
      });
      invalidateResource(props.item);
      invalidateResourceList(props.item);
    },
    onError,
  });

  return (
    <>
      <ResourceActionButton
        tone={
          presentation.health.key === "required" ||
          presentation.health.key === "failed"
            ? "primary"
            : "default"
        }
        icon={RefreshCw}
        loading={mutation.isPending || isSyncRunning(presentation.currentSync?.state)}
        onClick={open}
      >
        Synchronize now
      </ResourceActionButton>
      <ActionConfirmModal
        opened={opened}
        onClose={close}
        icon={RefreshCw}
        title={`Synchronize with ${presentation.type}?`}
        subtitle={getKeyReference(props.item)}
        confirmLabel="Synchronize"
        loading={mutation.isPending}
        onConfirm={() => mutation.mutate()}
      >
        <p className="text-body leading-6 text-slate-700">
          secretman wraps every data encryption key with {presentation.type}{" "}
          again and unwraps the result to check it before it replaces the
          stored key. Secrets are not encrypted again and stay available.
        </p>
        {backend && (
          <Checklist
            title="Before you synchronize"
            items={[
              backend.ready,
              ...(backend.kind === "kubernetes"
                ? []
                : [
                    `Every Region's secretman can reach ${backend.label}. Only the default Region synchronizes: the other Regions use the key the next time their secretman starts.`,
                  ]),
            ]}
          />
        )}
        <OverviewNotice tone="info" icon={ShieldCheck} title="A key is replaced only after it checks out.">
          If {presentation.type} cannot unwrap a key, the synchronization
          fails and that key stays wrapped as before. Keep secretman running
          until the synchronization completes.
        </OverviewNotice>
      </ActionConfirmModal>
    </>
  );
};

const SecretStoreHero = (props: { item: EnterpriseP.SecretStore }) => {
  const { item } = props;
  const p = getSecretStorePresentation(item);
  const health = p.health;
  const loading =
    health.key === "running" ||
    item.status?.state === EnterpriseP.SecretStore_Status_State.LOADING;
  const reference = getKeyReference(item);

  return (
    <OverviewHero
      tone={
        health.tone === "neutral" && p.kind === "kubernetes"
          ? "warning"
          : health.tone === "neutral"
            ? p.runtimeState.tone
            : health.tone
      }
      icon={
        loading ? (
          <Loader2 size={18} className="motion-safe:animate-spin" />
        ) : (
          <BackendMark kind={p.kind} size={22} />
        )
      }
      title={p.type}
      detail={
        reference ?? "The key is not fully configured."
      }
      meta={
        <>
          <TonePill tone={p.runtimeState.tone} icon={Activity}>
            {p.runtimeState.label}
          </TonePill>
          <TonePill tone={health.tone} icon={health.key === "running" ? Loader2 : RefreshCw}>
            {health.label}
          </TonePill>
          {p.backend && !p.backend.production && (
            <TonePill tone="warning" icon={ShieldAlert}>
              Not for production
            </TonePill>
          )}
        </>
      }
      aside={
        <HeroStat
          label="Last synchronized"
          tone={p.lastSuccessfulSync ? "success" : "neutral"}
          value={
            p.lastSuccessfulSync?.completedAt ? (
              <TimeAgo rfc3339={p.lastSuccessfulSync.completedAt} />
            ) : (
              "Never"
            )
          }
        />
      }
    >
      {(health.key === "required" ||
        health.key === "failed" ||
        health.key === "running") && (
        <OverviewNotice
          tone={health.tone}
          icon={health.key === "running" ? Loader2 : health.key === "failed" ? OctagonAlert : AlertTriangle}
          title={health.title}
        >
          {health.detail}
        </OverviewNotice>
      )}
      {p.kind === "kubernetes" && health.key !== "failed" && (
        <OverviewNotice tone="warning" icon={ShieldAlert} title="The key is kept inside the Cluster.">
          Anyone who can read the sys-init-kek Kubernetes Secret and the
          database can decrypt every Secret. The Setup guide shows how to move
          to Vault or a cloud KMS.
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

const duration = (entry: EnterpriseP.SecretStore_Status_Synchronization) => {
  const start = toMillis(entry.createdAt);
  const end = toMillis(entry.completedAt);
  return start && end && end >= start
    ? formatSeconds(Math.max(1, (end - start) / 1000))
    : undefined;
};

const backendItems = (item: EnterpriseP.SecretStore) => {
  const type = item.spec?.type;
  switch (type?.oneofKind) {
    case "kubernetes":
      return [
        { label: "Kubernetes Secret", value: <CopyText value="octelium/sys-init-kek" /> },
        { label: "Key", value: "256-bit AES, created at installation" },
      ];
    case "hashicorpVault":
      return [
        { label: "Vault address", value: copied(type.hashicorpVault.address), span: "full" as const },
        { label: "Transit key", value: plain(type.hashicorpVault.key) },
        { label: "Kubernetes auth role", value: plain(type.hashicorpVault.role) },
      ];
    case "awsKeyManagementService":
      return [
        { label: "Key ID", value: copied(type.awsKeyManagementService.keyID), span: "full" as const },
        { label: "Region", value: plain(type.awsKeyManagementService.region) },
        { label: "Endpoint", value: plain(getEndpoint(item)) },
      ];
    case "googleCloudKeyManagementService":
      return [
        { label: "Key name", value: copied(getKeyReference(item)), span: "full" as const },
        { label: "Project", value: plain(type.googleCloudKeyManagementService.project) },
        { label: "Location", value: plain(type.googleCloudKeyManagementService.location) },
        { label: "Key ring", value: plain(type.googleCloudKeyManagementService.keyRing) },
        { label: "Key", value: plain(type.googleCloudKeyManagementService.key) },
      ];
    case "azureKeyVault":
      return [
        { label: "Vault URL", value: copied(type.azureKeyVault.vaultURL), span: "full" as const },
        { label: "Key", value: plain(type.azureKeyVault.key) },
        { label: "Algorithm", value: "RSA-OAEP-256" },
      ];
    default:
      return [];
  }
};

const identityItems = (item: EnterpriseP.SecretStore) => {
  const type = item.spec?.type;
  const workload = {
    label: "Workload",
    value: <CopyText value="octelium/octeliumee-secretman" />,
  };
  switch (type?.oneofKind) {
    case "hashicorpVault":
      return [workload, { label: "Signs in with", value: "Vault Kubernetes auth" }];
    case "awsKeyManagementService":
      return [
        workload,
        {
          label: "Role ARN",
          value: type.awsKeyManagementService.roleARN ? (
            <CopyText value={type.awsKeyManagementService.roleARN} />
          ) : (
            <MutedValue>Not set · EKS Pod Identity or IRSA</MutedValue>
          ),
          span: "full" as const,
        },
      ];
    case "googleCloudKeyManagementService":
      return [workload, { label: "Signs in with", value: "Workload Identity Federation for GKE" }];
    case "azureKeyVault":
      return [
        workload,
        { label: "Client ID", value: copied(type.azureKeyVault.clientID) },
        { label: "Tenant ID", value: copied(type.azureKeyVault.tenantID) },
      ];
    default:
      return [];
  }
};

export const MainInfo = (props: {
  item: EnterpriseP.SecretStore;
}): ResourceMainInfo => {
  const { item } = props;
  const p = getSecretStorePresentation(item);

  return {
    header: <SecretStoreHero item={item} />,
    actions: <SynchronizeButton item={item} />,
    groupOrder: [
      {
        title: "Key",
        icon: KeyRound,
        description: "The key encryption key that wraps every data encryption key.",
      },
      {
        title: "Identity",
        icon: Fingerprint,
        description: "secretman signs in on its own. No credential is stored here.",
      },
      { title: "Synchronization", icon: History },
    ],
    items: [
      {
        label: "Backend",
        primary: true,
        icon: KeyRound,
        value: (
          <span className="inline-flex items-center gap-1.5 font-semibold text-slate-800">
            <BackendTile kind={p.kind} size="sm" />
            {p.type}
          </span>
        ),
      },
      {
        label: "State",
        primary: true,
        icon: Activity,
        value: <TonePill tone={p.runtimeState.tone}>{p.runtimeState.label}</TonePill>,
        hint:
          p.runtimeKind && p.kind && p.runtimeKind !== p.kind
            ? "The status reports another backend"
            : undefined,
      },
      {
        label: "Synchronization",
        primary: true,
        icon: RefreshCw,
        value: <TonePill tone={p.health.tone}>{p.health.label}</TonePill>,
      },
      {
        label: "Runs",
        primary: true,
        icon: ShieldCheck,
        value: p.history.length ? (
          <span className="font-semibold tabular-nums">{p.history.length}</span>
        ) : (
          <MutedValue>None</MutedValue>
        ),
        hint: p.failures ? `${p.failures} failed` : undefined,
      },
      ...backendItems(item).map((entry) => ({ ...entry, group: "Key" })),
      ...identityItems(item).map((entry) => ({ ...entry, group: "Identity" })),
      p.history.length
        ? {
            label: "History",
            group: "Synchronization",
            layout: "stacked" as const,
            value: (
              <HistoryList
                entries={p.history.slice(0, 8).map((entry, index) => {
                  const state = getSecretStoreSyncState(entry.state);
                  const took = duration(entry);
                  return {
                    key: `${toMillis(entry.createdAt) ?? 0}-${toMillis(entry.completedAt) ?? 0}-${index}`,
                    tone: state.tone,
                    label: state.label,
                    meta: (
                      <>
                        {entry.createdAt && (
                          <span>
                            Requested <TimeAgo rfc3339={entry.createdAt} />
                          </span>
                        )}
                        {took && <span>Took {took}</span>}
                      </>
                    ),
                  };
                })}
              />
            ),
          }
        : {
            label: "History",
            group: "Synchronization",
            value: <MutedValue>Never synchronized</MutedValue>,
          },
    ],
    sections: [
      {
        value: "guide",
        label: "Setup guide",
        icon: BookOpen,
        content: (
          <React.Suspense
            fallback={
              <div className="m-4 h-64 motion-safe:animate-pulse rounded-xl bg-slate-100" />
            }
          >
            <SecretStoreGuide item={item} />
          </React.Suspense>
        ),
      },
    ],
  };
};
