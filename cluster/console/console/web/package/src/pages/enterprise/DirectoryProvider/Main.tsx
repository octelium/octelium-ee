import * as EnterpriseC from "@/apis/enterprisev1/enterprisev1";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import { ObjectReference } from "@/apis/metav1/metav1";
import CopyText from "@/components/CopyText";
import { ResourceListLabel } from "@/components/ResourceList";
import EditItemWrap from "@/components/ResourceLayout/EditItemWrap";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { getDomain, onError } from "@/utils";
import { getClientEnterprise } from "@/utils/client";
import {
  getResourceRef,
  invalidateResource,
  invalidateResourceList,
} from "@/utils/pb";
import {
  Alert,
  Button,
  CopyButton,
  Modal,
  PasswordInput,
  Switch,
} from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Ban,
  BookOpen,
  CalendarClock,
  Check,
  Copy,
  Cpu,
  History,
  KeyRound,
  Loader2,
  Network,
  Plug,
  RefreshCw,
  Timer,
  Users,
  X,
} from "lucide-react";
import {
  durationSeconds,
  formatSeconds,
  HeroStat,
  HistoryList,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  ResourceActionButton,
  TonePill,
} from "@/components/ResourceLayout/overview";
import * as React from "react";
import { notifications } from "@mantine/notifications";
import {
  DirectoryProviderInventoryLabels,
  getDirectoryProviderPresentation,
  getSyncStateMeta,
} from "./List";
import { BrandMark, BrandTile, getScimEndpoint } from "./sources";
import { SCIM_SESSION_QUERY_KEY, useScimTokenState } from "./state";

const DirectoryProviderGuide = React.lazy(() => import("./Guide"));

const SynchronizeButton = (props: { item: EnterpriseC.DirectoryProvider }) => {
  const p = getDirectoryProviderPresentation(props.item);
  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientEnterprise().synchronizeDirectoryProvider({
          directoryProviderRef: getResourceRef(props.item),
        })
      ).response,
    onSuccess: () => {
      notifications.show({
        color: "green",
        message: "Synchronization requested",
      });
      invalidateResource(props.item);
      invalidateResourceList(props.item);
    },
    onError,
  });
  const isRunning =
    p.currentSync?.state ===
      EnterpriseC.DirectoryProvider_Status_Synchronization_State.SYNCING ||
    p.currentSync?.state ===
      EnterpriseC.DirectoryProvider_Status_Synchronization_State.SYNC_REQUESTED;

  return (
    <ResourceActionButton
      tone="primary"
      icon={RefreshCw}
      disabled={props.item.spec?.isDisabled || !p.isSyncable}
      loading={mutation.isPending || isRunning}
      title={
        props.item.spec?.isDisabled
          ? "Enable the provider before synchronizing"
          : undefined
      }
      onClick={() => mutation.mutate()}
    >
      Synchronize now
    </ResourceActionButton>
  );
};

const ScimCredential = (props: { item: EnterpriseC.DirectoryProvider }) => {
  const queryClient = useQueryClient();
  const [opened, { open, close }] = useDisclosure(false);
  const [confirmed, setConfirmed] = React.useState(false);
  const [token, setToken] = React.useState("");
  const handleClose = () => {
    setConfirmed(false);
    setToken("");
    close();
  };
  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientEnterprise().generateDirectoryProviderCredential({
          directoryProviderRef: getResourceRef(props.item),
          mode: EnterpriseC.GenerateDirectoryProviderCredentialRequest_Mode
            .BEARER,
        })
      ).response,
    onSuccess: (response) => {
      if (response.type.oneofKind === "bearer") {
        setToken(response.type.bearer.accessToken);
      }
      queryClient.invalidateQueries({ queryKey: [SCIM_SESSION_QUERY_KEY] });
      invalidateResource(props.item);
      invalidateResourceList(props.item);
    },
    onError,
  });

  return (
    <>
      <ResourceActionButton
        tone="primary"
        icon={KeyRound}
        disabled={props.item.spec?.isDisabled}
        onClick={open}
      >
        Generate token
      </ResourceActionButton>
      <Modal
        opened={opened}
        onClose={handleClose}
        centered
        size="lg"
        withCloseButton={false}
        padding={0}
        styles={{ content: { borderRadius: 14, overflow: "hidden" } }}
      >
        <div className="bg-white">
          <header className="flex items-center justify-between border-b border-slate-200 px-5 py-4">
            <div className="flex items-center gap-2.5">
              <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-slate-900 text-white">
                <KeyRound size={15} />
              </span>
              <div>
                <h2 className="text-sm font-bold text-slate-900">
                  SCIM bearer token
                </h2>
                <p className="text-xs font-normal text-slate-500">
                  {props.item.metadata?.displayName || props.item.metadata?.name}
                </p>
              </div>
            </div>
            <Button type="button" variant="subtle" color="gray" size="compact-xs" onClick={handleClose}>
              <X size={14} />
            </Button>
          </header>
          <div className="space-y-4 px-5 py-5">
            {token ? (
              <>
                <Alert color="green" title="Copy this token now">
                  This credential is shown only in this dialog. Store it in
                  your identity provider before closing.
                </Alert>
                <div className="flex items-end gap-2">
                  <PasswordInput
                    className="flex-1"
                    label="Access token"
                    value={token}
                    readOnly
                  />
                  <CopyButton value={token}>
                    {({ copied, copy }) => (
                      <Button
                        type="button"
                        variant="default"
                        leftSection={copied ? <Check size={13} /> : <Copy size={13} />}
                        onClick={copy}
                      >
                        {copied ? "Copied" : "Copy"}
                      </Button>
                    )}
                  </CopyButton>
                </div>
              </>
            ) : (
              <>
                <Alert color="amber" icon={<AlertTriangle size={15} />} title="The previous token will stop working">
                  Generating a new bearer token immediately invalidates the
                  current SCIM credential. While the current token is valid,
                  the new one keeps its expiry date.
                </Alert>
                <Switch
                  checked={confirmed}
                  label="I understand that the previous token will be invalidated"
                  onChange={(event) => setConfirmed(event.currentTarget.checked)}
                />
              </>
            )}
          </div>
          <footer className="flex justify-end gap-2 border-t border-slate-200 bg-slate-50/60 px-5 py-3.5">
            <Button type="button" variant="default" size="sm" disabled={mutation.isPending} onClick={handleClose}>
              {token ? "Done" : "Cancel"}
            </Button>
            {!token && (
              <Button
                type="button"
                color="ink"
                size="sm"
                disabled={!confirmed}
                loading={mutation.isPending}
                leftSection={<KeyRound size={13} />}
                onClick={() => mutation.mutate()}
              >
                Generate token
              </Button>
            )}
          </footer>
        </div>
      </Modal>
    </>
  );
};

export default (_props: { item: EnterpriseC.DirectoryProvider }) => <></>;

const Sync = EnterpriseC.DirectoryProvider_Status_Synchronization_State;

const MIN_POLLING_SECONDS = 300;

const pollingOf = (item: EnterpriseC.DirectoryProvider) => {
  const type = item.spec?.type;
  if (type?.oneofKind === "googleWorkspace") return type.googleWorkspace.polling?.interval;
  if (type?.oneofKind === "keycloak") return type.keycloak.polling?.interval;
  return undefined;
};

export const getPollingLabel = (item: EnterpriseC.DirectoryProvider) => {
  const seconds = durationSeconds(pollingOf(item));
  if (seconds <= 0) return undefined;
  return seconds < MIN_POLLING_SECONDS
    ? `${formatSeconds(MIN_POLLING_SECONDS)} (minimum)`
    : formatSeconds(seconds);
};

const ScimTokenValue = (props: { item: EnterpriseC.DirectoryProvider }) => {
  const token = useScimTokenState(props.item);
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <span className="font-semibold">Bearer token</span>
      {token.key !== "loading" && token.key !== "unknown" && (
        <TonePill tone={token.tone} icon={CalendarClock}>
          {token.expiresAt && token.key !== "expired" ? (
            <>
              Expires <TimeAgo rfc3339={Timestamp.fromDate(token.expiresAt)} />
            </>
          ) : (
            token.label
          )}
        </TonePill>
      )}
    </span>
  );
};

const ScimTokenNotice = (props: { item: EnterpriseC.DirectoryProvider }) => {
  const token = useScimTokenState(props.item);
  if (token.key === "expired") {
    return (
      <OverviewNotice tone="danger" icon={CalendarClock} title="The bearer token has expired.">
        The identity provider&apos;s requests are rejected. Generate a token
        and update the identity provider.
      </OverviewNotice>
    );
  }
  if (token.key === "expiring" && token.expiresAt) {
    return (
      <OverviewNotice tone="warning" icon={CalendarClock} title="The bearer token expires soon.">
        It stops working{" "}
        <TimeAgo rfc3339={Timestamp.fromDate(token.expiresAt)} />, and a token
        generated now keeps that date. To renew it, delete the Runtime Session
        of this DirectoryProvider, generate a token and update the identity
        provider right away.
      </OverviewNotice>
    );
  }
  if (token.key === "none") {
    return (
      <OverviewNotice tone="info" icon={KeyRound} title="No token yet.">
        Generate a token and configure your identity provider with the Setup
        guide.
      </OverviewNotice>
    );
  }
  return null;
};

const DirectoryHero = (props: { item: EnterpriseC.DirectoryProvider }) => {
  const { item } = props;
  const p = getDirectoryProviderPresentation(item);
  const syncing =
    p.currentSync?.state === Sync.SYNCING ||
    p.currentSync?.state === Sync.SYNC_REQUESTED;
  const failed = p.currentSync?.state === Sync.FAILED;
  const polling = getPollingLabel(item);
  const endpoint = getScimEndpoint(getDomain(), item.status?.id);

  return (
    <OverviewHero
      tone={
        item.spec?.isDisabled || failed ? "danger" : syncing ? "info" : "success"
      }
      icon={
        syncing ? (
          <Loader2 size={18} className="motion-safe:animate-spin" />
        ) : (
          <BrandMark kind={item.spec?.type.oneofKind} size={22} />
        )
      }
      title={`${p.type} directory`}
      detail={
        p.isScim ? (
          "Your identity provider pushes Users and Groups over SCIM 2.0."
        ) : (
          <>
            {polling
              ? `Synchronizes Users and Groups every ${polling}`
              : "Synchronizes Users and Groups on demand"}
            {p.lastSuccessfulSync?.completedAt && (
              <>
                {" · last synchronized "}
                <TimeAgo rfc3339={p.lastSuccessfulSync.completedAt} />
              </>
            )}
          </>
        )
      }
      meta={
        p.isScim && endpoint ? (
          <span className="inline-flex max-w-full items-center gap-1.5 rounded-md border border-slate-200 bg-slate-50 px-2 py-1 text-xs leading-4">
            <span className="shrink-0 font-semibold text-slate-500">
              SCIM endpoint
            </span>
            <span aria-hidden="true" className="h-3 w-px shrink-0 bg-slate-200" />
            <span className="min-w-0 font-medium text-slate-800 [overflow-wrap:anywhere]">
              <CopyText value={endpoint} />
            </span>
          </span>
        ) : undefined
      }
      aside={
        p.currentSync && (
          <HeroStat
            label="Synchronization"
            tone={p.syncMeta.tone}
            value={p.syncMeta.label}
          />
        )
      }
    >
      {p.isScim && !item.spec?.isDisabled && <ScimTokenNotice item={item} />}
      {item.spec?.isDisabled && (
        <OverviewNotice tone="danger" icon={Ban} title="Disabled.">
          {p.isScim
            ? "SCIM requests from the identity provider are rejected."
            : "The directory is not synchronized."}
        </OverviewNotice>
      )}
      {failed && (
        <OverviewNotice tone="danger" icon={AlertTriangle} title="The last synchronization failed.">
          The API does not expose a failure reason; inspect the component logs
          for details.
        </OverviewNotice>
      )}
    </OverviewHero>
  );
};

export const MainInfo = (props: {
  item: EnterpriseC.DirectoryProvider;
}): ResourceMainInfo => {
  const { item } = props;
  const p = getDirectoryProviderPresentation(item);
  const type = item.spec?.type;
  const secret = (name?: string) =>
    name ? (
      <ResourceListLabel
        itemRef={ObjectReference.create({
          apiVersion: "enterprise/v1",
          kind: "Secret",
          name,
        })}
      />
    ) : (
      <MutedValue>Not set</MutedValue>
    );

  return {
    header: <DirectoryHero item={item} />,
    actions: p.isScim ? (
      <ScimCredential item={item} />
    ) : p.isSyncable ? (
      <SynchronizeButton item={item} />
    ) : undefined,
    groupOrder: [
      { title: "Connection", icon: Plug },
      { title: "Synchronization", icon: RefreshCw },
      { title: "Runtime", icon: Cpu },
    ],
    items: [
      {
        label: "Type",
        primary: true,
        icon: Network,
        value: (
          <span className="inline-flex items-center gap-1.5 font-semibold text-slate-800">
            <BrandTile kind={item.spec?.type.oneofKind} size="sm" />
            {p.type}
          </span>
        ),
      },
      {
        label: "Inventory",
        primary: true,
        icon: Users,
        value: (
          <div className="flex flex-wrap gap-1">
            <DirectoryProviderInventoryLabels item={item} />
          </div>
        ),
      },
      {
        label: p.isScim ? "Delivery" : "Polling",
        primary: true,
        icon: Timer,
        value: p.isScim ? (
          <span className="font-semibold">Pushed by the provider</span>
        ) : (
          <span className="font-semibold">
            {getPollingLabel(item) ?? "On demand only"}
          </span>
        ),
      },
      p.isScim
        ? {
            label: "Authentication",
            primary: true,
            icon: KeyRound,
            value: <ScimTokenValue item={item} />,
          }
        : {
            label: "Last synchronized",
            primary: true,
            icon: History,
            value: p.lastSuccessfulSync?.completedAt ? (
              <TimeAgo rfc3339={p.lastSuccessfulSync.completedAt} />
            ) : (
              <MutedValue>Never</MutedValue>
            ),
          },

      ...(type?.oneofKind === "googleWorkspace"
        ? [
            {
              label: "Customer ID",
              group: "Connection",
              value: <CopyText value={type.googleWorkspace.customer} />,
            },
            {
              label: "Administrator",
              group: "Connection",
              value: <CopyText value={type.googleWorkspace.impersonateSubject} />,
            },
            {
              label: "Service account",
              group: "Connection",
              value: secret(
                type.googleWorkspace.serviceAccount?.type.oneofKind === "fromSecret"
                  ? type.googleWorkspace.serviceAccount.type.fromSecret
                  : undefined,
              ),
            },
          ]
        : []),
      ...(type?.oneofKind === "keycloak"
        ? [
            {
              label: "Keycloak URL",
              group: "Connection",
              value: <CopyText value={type.keycloak.url} />,
              span: "full" as const,
            },
            { label: "Realm", group: "Connection", value: type.keycloak.realm },
            {
              label: "Client ID",
              group: "Connection",
              value: <CopyText value={type.keycloak.clientID} />,
            },
            {
              label: "Client secret",
              group: "Connection",
              value: secret(
                type.keycloak.clientSecret?.type.oneofKind === "fromSecret"
                  ? type.keycloak.clientSecret.type.fromSecret
                  : undefined,
              ),
            },
            ...(type.keycloak.insecureSkipVerify
              ? [
                  {
                    label: "TLS",
                    group: "Connection",
                    value: (
                      <TonePill tone="warning">
                        Certificate verification disabled
                      </TonePill>
                    ),
                  },
                ]
              : []),
          ]
        : []),
      ...(item.status?.id && !p.isScim
        ? [
            {
              label: "Provider ID",
              group: "Connection",
              value: <CopyText value={item.status.id} />,
            },
          ]
        : []),

      ...(!p.isScim
        ? [
            p.allSynchronizations.length
              ? {
                  label: "History",
                  group: "Synchronization",
                  layout: "stacked" as const,
                  value: (
                    <HistoryList
                      entries={p.allSynchronizations
                        .slice(0, 6)
                        .map((entry, index) => {
                          const meta = getSyncStateMeta(entry.state);
                          return {
                            key: `${entry.createdAt?.seconds ?? 0}-${index}`,
                            tone: meta.tone,
                            label: `${index === 0 && p.currentSync === entry ? "Current · " : ""}${meta.label}`,
                            meta: (
                              <>
                                {entry.createdAt && (
                                  <span>
                                    Started <TimeAgo rfc3339={entry.createdAt} />
                                  </span>
                                )}
                                {entry.completedAt && (
                                  <span>
                                    Completed{" "}
                                    <TimeAgo rfc3339={entry.completedAt} />
                                  </span>
                                )}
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
          ]
        : []),

      ...(item.status?.userRef?.name
        ? [
            {
              label: "Runtime User",
              group: "Runtime",
              value: <ResourceListLabel itemRef={item.status.userRef} />,
            },
          ]
        : []),
      ...(item.status?.sessionRef?.name
        ? [
            {
              label: "Runtime Session",
              group: "Runtime",
              value: <ResourceListLabel itemRef={item.status.sessionRef} />,
            },
          ]
        : []),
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
            <DirectoryProviderGuide item={item} />
          </React.Suspense>
        ),
      },
    ],
  };
};
