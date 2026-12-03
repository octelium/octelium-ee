import {
  DirectoryProvider,
  DirectoryProvider_Status_Synchronization,
  DirectoryProvider_Status_Synchronization_State,
} from "@/apis/enterprisev1/enterprisev1";
import { GetDirectoryProviderSummaryResponse, ListDirectoryProviderGroupOptions, ListDirectoryProviderUserOptions } from "@/apis/visibilityv1/enterprise/venterprisev1";
import { CommonListOptions } from "@/apis/visibilityv1/meta/vmetav1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import TimeAgo from "@/components/TimeAgo";
import { SummaryItemCount, SummaryItemCountWrap, SummaryNoItems } from "@/components/Summary";
import { getClientVisibilityEnterprise } from "@/utils/client";
import { getResourceRef } from "@/utils/pb";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Ban, CheckCircle2, Loader2, RefreshCw, Users, UsersRound } from "lucide-react";
import { match } from "ts-pattern";
import { BrandMark, SourceKind } from "./sources";

export const getType = (item: DirectoryProvider): string =>
  match(item.spec?.type?.oneofKind)
    .with("scim", () => "SCIM")
    .with("googleWorkspace", () => "Google Workspace")
    .with("keycloak", () => "Keycloak")
    .otherwise(() => "Not configured");

export const isSyncable = (item: DirectoryProvider): boolean =>
  item.spec?.type?.oneofKind === "googleWorkspace" ||
  item.spec?.type?.oneofKind === "keycloak";

export const getSyncStateMeta = (
  state?: DirectoryProvider_Status_Synchronization_State,
) =>
  match(state)
    .with(
      DirectoryProvider_Status_Synchronization_State.SYNC_REQUESTED,
      () => ({ label: "Sync requested", tone: "warning" as const }),
    )
    .with(DirectoryProvider_Status_Synchronization_State.SYNCING, () => ({
      label: "Synchronizing",
      tone: "info" as const,
    }))
    .with(DirectoryProvider_Status_Synchronization_State.SUCCESS, () => ({
      label: "Successful",
      tone: "success" as const,
    }))
    .with(DirectoryProvider_Status_Synchronization_State.FAILED, () => ({
      label: "Failed",
      tone: "danger" as const,
    }))
    .otherwise(() => ({ label: "Unknown", tone: "neutral" as const }));

const syncTime = (item: DirectoryProvider_Status_Synchronization) => {
  const time = item.completedAt ?? item.createdAt;
  return time ? Number(time.seconds) : 0;
};

export const getDirectoryProviderPresentation = (item: DirectoryProvider) => {
  const currentSync = item.status?.synchronization;
  const previousSyncs = item.status?.lastSynchronizations ?? [];
  const allSynchronizations = [
    ...(currentSync ? [currentSync] : []),
    ...previousSyncs,
  ];
  const lastSuccessfulSync = allSynchronizations
    .filter(
      (entry) =>
        entry.state ===
        DirectoryProvider_Status_Synchronization_State.SUCCESS,
    )
    .sort((a, b) => syncTime(b) - syncTime(a))[0];

  return {
    type: getType(item),
    isScim: item.spec?.type?.oneofKind === "scim",
    isSyncable: isSyncable(item),
    currentSync,
    previousSyncs,
    allSynchronizations,
    lastSuccessfulSync,
    syncMeta: getSyncStateMeta(currentSync?.state),
  };
};

export const useDirectoryProviderInventory = (item: DirectoryProvider) => {
  const common = CommonListOptions.create({ itemsPerPage: 1 });
  const identity = item.metadata?.uid || item.metadata?.name;
  const isSynchronizing =
    item.status?.synchronization?.state ===
      DirectoryProvider_Status_Synchronization_State.SYNC_REQUESTED ||
    item.status?.synchronization?.state ===
      DirectoryProvider_Status_Synchronization_State.SYNCING;
  const users = useQuery({
    queryKey: ["enterprise.directoryProviderUser.count", identity],
    queryFn: async () =>
      (
        await getClientVisibilityEnterprise().listDirectoryProviderUser(
          ListDirectoryProviderUserOptions.create({
            common,
            directoryProviderRef: getResourceRef(item),
          }),
        )
      ).response,
    enabled: !!identity,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    refetchInterval: isSynchronizing ? 5_000 : false,
  });
  const groups = useQuery({
    queryKey: ["enterprise.directoryProviderGroup.count", identity],
    queryFn: async () =>
      (
        await getClientVisibilityEnterprise().listDirectoryProviderGroup(
          ListDirectoryProviderGroupOptions.create({
            common,
            directoryProviderRef: getResourceRef(item),
          }),
        )
      ).response,
    enabled: !!identity,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    refetchInterval: isSynchronizing ? 5_000 : false,
  });

  return { users, groups };
};

export const DirectoryProviderInventoryLabels = (props: {
  item: DirectoryProvider;
}) => {
  const { users, groups } = useDirectoryProviderInventory(props.item);

  return (
    <>
      <ResourceListLabel label="Synced users">
        {users.isError
          ? "Unavailable"
          : users.data?.listResponseMeta?.totalCount?.toLocaleString() ?? "…"}
      </ResourceListLabel>
      <ResourceListLabel label="Synced groups">
        {groups.isError
          ? "Unavailable"
          : groups.data?.listResponseMeta?.totalCount?.toLocaleString() ?? "…"}
      </ResourceListLabel>
    </>
  );
};

export const LabelComponent = (props: { item: DirectoryProvider }) => {
  const p = getDirectoryProviderPresentation(props.item);
  return (
    <ResourceListLabelWrap>
      <ResourceListLabel label="Type">
        <BrandMark kind={props.item.spec?.type.oneofKind} />
        <span className="truncate">{p.type}</span>
      </ResourceListLabel>
      {props.item.spec?.isDisabled && (
        <ResourceListLabel>Disabled</ResourceListLabel>
      )}
      {p.isScim ? (
        <ResourceListLabel>SCIM endpoint</ResourceListLabel>
      ) : p.currentSync ? (
        <ResourceListLabel label="Synchronization">
          {p.currentSync.state ===
          DirectoryProvider_Status_Synchronization_State.SYNCING ||
          p.currentSync.state ===
            DirectoryProvider_Status_Synchronization_State.SYNC_REQUESTED ? (
            <Loader2 size={11} className="motion-safe:animate-spin text-blue-500" />
          ) : p.currentSync.state ===
            DirectoryProvider_Status_Synchronization_State.FAILED ? (
            <AlertTriangle size={11} className="text-red-500" />
          ) : p.currentSync.state ===
            DirectoryProvider_Status_Synchronization_State.SUCCESS ? (
            <CheckCircle2 size={11} className="text-emerald-500" />
          ) : null}
          {p.syncMeta.label}
        </ResourceListLabel>
      ) : null}
      {p.lastSuccessfulSync?.completedAt && (
        <ResourceListLabel label="Last synchronized">
          <TimeAgo rfc3339={p.lastSuccessfulSync.completedAt} />
        </ResourceListLabel>
      )}
      <DirectoryProviderInventoryLabels item={props.item} />
    </ResourceListLabelWrap>
  );
};

const markIcon = (kind: SourceKind) => {
  const Icon = (props: { size?: number | string }) => (
    <BrandMark
      kind={kind}
      size={Number(props.size ?? 16)}
      className="opacity-[0.18]"
    />
  );
  return Icon;
};

const SCIMIcon = markIcon("scim");
const GoogleWorkspaceIcon = markIcon("googleWorkspace");
const KeycloakIcon = markIcon("keycloak");

const DoSummary = ({ resp }: { resp: GetDirectoryProviderSummaryResponse }) => <SummaryItemCountWrap>
  <SummaryItemCount count={resp.totalNumber} to="/enterprise/directoryproviders">Total</SummaryItemCount>
  <SummaryItemCount count={resp.totalDisabled} to="/enterprise/directoryproviders?isDisabled=true" icon={Ban}>Disabled</SummaryItemCount>
  <SummaryItemCount count={resp.totalSCIM} to="/enterprise/directoryproviders?type=SCIM" icon={SCIMIcon}>SCIM</SummaryItemCount>
  <SummaryItemCount count={resp.totalGoogleWorkspace} to="/enterprise/directoryproviders?type=GOOGLE_WORKSPACE" icon={GoogleWorkspaceIcon}>Google Workspace</SummaryItemCount>
  <SummaryItemCount count={resp.totalKeycloak} to="/enterprise/directoryproviders?type=KEYCLOAK" icon={KeycloakIcon}>Keycloak</SummaryItemCount>
  <SummaryItemCount count={resp.totalSynchronizing} to="/enterprise/directoryproviders?synchronizationState=SYNCING" icon={RefreshCw}>Synchronizing</SummaryItemCount>
  <SummaryItemCount count={resp.totalSynchronizationSuccess} to="/enterprise/directoryproviders?synchronizationState=SUCCESS" icon={CheckCircle2}>Synchronized</SummaryItemCount>
  <SummaryItemCount count={resp.totalSynchronizationFailed} to="/enterprise/directoryproviders?synchronizationState=FAILED" icon={AlertTriangle}>Failed synchronization</SummaryItemCount>
  <SummaryItemCount count={resp.totalUser} icon={Users}>Synced users</SummaryItemCount>
  <SummaryItemCount count={resp.totalGroup} icon={UsersRound}>Synced groups</SummaryItemCount>
</SummaryItemCountWrap>;

export const Summary = ({ showNoItems }: { showNoItems?: boolean }) => {
  const query = useQuery({ queryKey: ["visibility", "enterprise", "summary", "DirectoryProvider"], queryFn: async () => (await getClientVisibilityEnterprise().getDirectoryProviderSummary({})).response });
  if (!query.data) return null;
  return query.data.totalNumber > 0 ? <DoSummary resp={query.data} /> : showNoItems ? <SummaryNoItems /> : null;
};
