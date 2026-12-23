import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import { ObjectReference } from "@/apis/metav1/metav1";
import CopyText from "@/components/CopyText";
import Label from "@/components/Label";
import {
  formatDuration,
  HeroStat,
  MutedValue,
  OverviewHero,
  OverviewNotice,
  ResourceActionButton,
  TonePill,
} from "@/components/ResourceLayout/overview";
import { ResourceListLabel } from "@/components/ResourceList";
import TimeAgo from "@/components/TimeAgo";
import { ResourceMainInfo } from "@/pages/utils/types";
import { onError } from "@/utils";
import { getClientEnterprise } from "@/utils/client";
import {
  getResourceRef,
  invalidateResource,
  invalidateResourceList,
} from "@/utils/pb";
import { notifications } from "@mantine/notifications";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Ban,
  BookOpen,
  CheckCircle2,
  CircleX,
  Clock3,
  Filter,
  Fingerprint,
  Hourglass,
  Play,
  Send,
  Settings2,
  ShieldCheck,
  Trash2,
  Webhook,
} from "lucide-react";
import * as React from "react";
import { describeFilter } from "./filter";
import {
  DEFAULT_MAX_ATTEMPTS,
  DEFAULT_MAX_CONCURRENT_REQUESTS,
  DEFAULT_TIMEOUT_SECONDS,
  DELIVERIES_QUERY_KEY,
  DeliveryState,
  getKeyStateMeta,
  getNotificationPresentation,
  KeyState,
  State,
  SUMMARY_QUERY_KEY,
  useNotificationSummary,
  useSigningKeys,
} from "./state";

const Deliveries = React.lazy(() => import("./Deliveries"));
const Guide = React.lazy(() => import("./Guide"));

export default (_props: { item: EnterpriseP.Notification }) => <></>;

type Summary = EnterpriseP.GetNotificationSummaryResponse;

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

const secretRefName = (ref?: {
  type:
    { oneofKind: "fromSecret"; fromSecret: string } | { oneofKind: undefined };
}) => (ref?.type.oneofKind === "fromSecret" ? ref.type.fromSecret : undefined);

const count = (value?: number) =>
  value === undefined ? (
    <MutedValue>…</MutedValue>
  ) : (
    <span className="font-semibold tabular-nums">{value.toLocaleString()}</span>
  );

const SendTestButton = (props: { item: EnterpriseP.Notification }) => {
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientEnterprise().testNotification({
          notificationRef: getResourceRef(props.item),
        })
      ).response,
    onSuccess: (delivery) => {
      const attempt = delivery.lastAttempt;
      if (delivery.state === DeliveryState.SUCCEEDED) {
        notifications.show({
          color: "green",
          title: "Test event delivered",
          message: `Your endpoint answered HTTP ${attempt?.statusCode}.`,
        });
      } else {
        notifications.show({
          color: "red",
          title: "The test delivery failed",
          message:
            delivery.error ||
            attempt?.error ||
            (attempt?.statusCode
              ? `Your endpoint answered HTTP ${attempt.statusCode}.`
              : "Your endpoint could not be reached."),
        });
      }
      queryClient.invalidateQueries({ queryKey: [SUMMARY_QUERY_KEY] });
      queryClient.invalidateQueries({ queryKey: [DELIVERIES_QUERY_KEY] });
    },
    onError,
  });

  return (
    <ResourceActionButton
      tone="primary"
      icon={Send}
      loading={mutation.isPending}
      onClick={() => mutation.mutate()}
    >
      Send test event
    </ResourceActionButton>
  );
};

const ResumeButton = (props: { item: EnterpriseP.Notification }) => {
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: async () =>
      (
        await getClientEnterprise().resumeNotification({
          notificationRef: getResourceRef(props.item),
        })
      ).response,
    onSuccess: () => {
      notifications.show({
        color: "green",
        message: "Deliveries resumed",
      });
      invalidateResource(props.item);
      invalidateResourceList(props.item);
      queryClient.invalidateQueries({ queryKey: [SUMMARY_QUERY_KEY] });
    },
    onError,
  });

  return (
    <ResourceActionButton
      icon={Play}
      loading={mutation.isPending}
      onClick={() => mutation.mutate()}
    >
      Resume
    </ResourceActionButton>
  );
};

const successRate = (summary?: Summary) => {
  if (!summary) return undefined;
  const total = summary.totalSucceeded + summary.totalFailed;
  return total > 0 ? (summary.totalSucceeded / total) * 100 : undefined;
};

const NotificationHero = (props: {
  item: EnterpriseP.Notification;
  summary?: Summary;
}) => {
  const { item, summary } = props;
  const p = getNotificationPresentation(item);
  const state = item.status?.state;
  const rate = successRate(summary);

  const notices = [
    state === State.SUSPENDED && (
      <OverviewNotice
        key="suspended"
        tone="danger"
        icon={Ban}
        title="Deliveries are suspended."
      >
        {item.status?.message || "The endpoint kept failing."} New events are
        dropped and counted until you resume the Notification.
      </OverviewNotice>
    ),
    state === State.FAILING && (
      <OverviewNotice
        key="failing"
        tone="warning"
        icon={AlertTriangle}
        title="Deliveries are failing."
      >
        {summary?.lastError ||
          item.status?.message ||
          "The endpoint does not answer with a 2xx status."}{" "}
        They are retried, and the Notification is suspended if the failures
        continue.
      </OverviewNotice>
    ),
    state === State.ERROR && (
      <OverviewNotice
        key="error"
        tone="danger"
        icon={CircleX}
        title="The Notification cannot deliver."
      >
        {item.status?.message || "Check its configuration and its Secrets."}
      </OverviewNotice>
    ),
    p.isDisabled && (
      <OverviewNotice
        key="disabled"
        tone="neutral"
        icon={Ban}
        title="Delivery is disabled."
      >
        New events are ignored until the Notification is enabled again.
      </OverviewNotice>
    ),
    !!summary?.totalDropped && (
      <OverviewNotice
        key="dropped"
        tone="warning"
        icon={Trash2}
        title={`${summary.totalDropped.toLocaleString()} ${summary.totalDropped === 1 ? "event was" : "events were"} dropped.`}
      >
        The backlog was full or the Notification was suspended. Your endpoint
        receives an events_dropped notice with the counts.
      </OverviewNotice>
    ),
    !!summary?.filterErrors && (
      <OverviewNotice
        key="filter"
        tone="warning"
        icon={Filter}
        title={`The filter failed ${summary.filterErrors.toLocaleString()} ${summary.filterErrors === 1 ? "time" : "times"}.`}
      >
        Events whose CEL condition fails to evaluate are not delivered. Check
        the conditions of the filter.
      </OverviewNotice>
    ),
  ].filter(Boolean);

  return (
    <OverviewHero
      tone={p.state.tone}
      icon={<Webhook size={20} strokeWidth={2.1} />}
      title={p.host ?? "Webhook"}
      detail={
        <>
          {p.state.label}
          {summary?.lastSuccessAt && (
            <>
              {" · last delivered "}
              <TimeAgo rfc3339={summary.lastSuccessAt} />
            </>
          )}
          {summary?.lastFailureAt && (
            <>
              {" · last failed "}
              <TimeAgo rfc3339={summary.lastFailureAt} />
            </>
          )}
        </>
      }
      meta={
        <>
          <TonePill tone="neutral">{p.payload} payload</TonePill>
          {p.auth && <TonePill tone="neutral">{p.auth}</TonePill>}
          {p.hasHMAC && <TonePill tone="neutral">HMAC</TonePill>}
          {p.isInsecure && <TonePill tone="warning">Unencrypted http</TonePill>}
        </>
      }
      aside={
        rate !== undefined ? (
          <HeroStat
            label="Success · 7 days"
            tone={rate >= 99 ? "success" : rate >= 90 ? "warning" : "danger"}
            value={`${rate >= 99.95 || rate < 0.05 ? rate.toFixed(0) : rate.toFixed(1)}%`}
          />
        ) : undefined
      }
    >
      {notices.length > 0 ? notices : undefined}
    </OverviewHero>
  );
};

const formatDate = (value?: Timestamp) =>
  value
    ? new Date(Number(value.seconds) * 1000).toLocaleDateString(undefined, {
        year: "numeric",
        month: "short",
        day: "numeric",
      })
    : undefined;

const SigningKeys = () => {
  const query = useSigningKeys();
  if (query.isLoading) return <MutedValue>Loading…</MutedValue>;
  if (!query.data) return <MutedValue>Unavailable</MutedValue>;
  if (query.data.items.length === 0) {
    return <MutedValue>No signing key yet</MutedValue>;
  }
  return (
    <ul className="flex flex-col divide-y divide-slate-100 overflow-hidden rounded-lg border border-slate-200 bg-white">
      {query.data.items.map((key) => {
        const meta = getKeyStateMeta(key.state);
        const dates = [
          key.primaryAt &&
            `${key.state === KeyState.NEXT ? "primary from" : "primary since"} ${formatDate(key.primaryAt)}`,
          key.retireAt && `retires ${formatDate(key.retireAt)}`,
          !key.primaryAt &&
            key.createdAt &&
            `created ${formatDate(key.createdAt)}`,
        ].filter(Boolean);
        return (
          <li key={key.kid} className="flex min-w-0 flex-col gap-1 px-3 py-2">
            <span className="flex min-w-0 flex-wrap items-center gap-2">
              <TonePill tone={meta.tone}>{meta.label}</TonePill>
              <span className="truncate font-mono text-micro text-slate-500">
                kid {key.kid}
              </span>
              {dates.length > 0 && (
                <span className="ml-auto text-micro text-slate-500">
                  {dates.join(" · ")}
                </span>
              )}
            </span>
            <CopyText value={key.publicKey} />
          </li>
        );
      })}
    </ul>
  );
};

export const MainInfo = (props: {
  item: EnterpriseP.Notification;
}): ResourceMainInfo => {
  const { item } = props;
  const p = getNotificationPresentation(item);
  const summary = useNotificationSummary(item).data;
  const webhook = p.webhook;
  const delivery = item.spec?.delivery;
  const auth = webhook?.auth?.type;
  const hmac = webhook?.signature?.hmac;

  return {
    header: <NotificationHero item={item} summary={summary} />,
    actions: (
      <>
        {p.isSuspended && <ResumeButton item={item} />}
        <SendTestButton item={item} />
      </>
    ),
    groupOrder: [
      { title: "Destination", icon: Send },
      { title: "Events", icon: Filter },
      {
        title: "Verification",
        icon: ShieldCheck,
        description:
          "What your receiver needs to verify the Ed25519 signatures of the requests.",
      },
      { title: "Delivery", icon: Settings2 },
    ],
    items: [
      {
        label: "Pending",
        primary: true,
        icon: Hourglass,
        value: count(summary?.totalPending),
        hint: "Waiting for a first or a new attempt",
      },
      {
        label: "Succeeded",
        primary: true,
        icon: CheckCircle2,
        value: count(summary?.totalSucceeded),
        hint: "Last 7 days",
      },
      {
        label: "Failed",
        primary: true,
        icon: CircleX,
        value: count(summary?.totalFailed),
        hint: "Last 7 days",
      },
      {
        label: "Dropped",
        primary: true,
        icon: Trash2,
        value: count(summary?.totalDropped),
        hint: "Events that were never queued",
      },

      {
        label: "URL",
        group: "Destination",
        span: "full",
        value: p.url ? (
          <CopyText value={p.url} />
        ) : (
          <MutedValue>Not set</MutedValue>
        ),
      },
      {
        label: "Authentication",
        group: "Destination",
        value: p.auth ?? <MutedValue>None</MutedValue>,
      },
      ...(auth?.oneofKind === "bearer"
        ? [
            {
              label: "Token",
              group: "Destination",
              value: secret(secretRefName(auth.bearer)),
            },
          ]
        : auth?.oneofKind === "basic"
          ? [
              {
                label: "Username",
                group: "Destination",
                value: auth.basic.username,
              },
              {
                label: "Password",
                group: "Destination",
                value: secret(secretRefName(auth.basic.password)),
              },
            ]
          : auth?.oneofKind === "custom"
            ? [
                {
                  label: auth.custom.header || "Header",
                  group: "Destination",
                  value: secret(secretRefName(auth.custom.value)),
                },
              ]
            : []),
      {
        label: "Payload",
        group: "Destination",
        value:
          p.payload === "Custom"
            ? "Custom (CEL expression)"
            : p.payload === "Thin"
              ? "Thin (references only)"
              : "Full (with the resources)",
      },
      ...(webhook?.headers.length
        ? [
            {
              label: "Static headers",
              group: "Destination",
              value: (
                <div className="flex flex-wrap gap-1">
                  {webhook.headers.map((header) => (
                    <Label key={header.key}>{header.key}</Label>
                  ))}
                </div>
              ),
            },
          ]
        : []),
      {
        label: "TLS roots",
        group: "Destination",
        value: webhook?.tls?.caPEM ? "Custom CA" : "System roots",
      },

      {
        label: "Filter",
        group: "Events",
        span: "full",
        value: (
          <span className="text-xs leading-5 text-slate-700">
            {describeFilter(item.spec?.filter)}
          </span>
        ),
      },

      {
        label: "Endpoint ID",
        group: "Verification",
        hint: "Bound into every signature, never sent",
        value: p.endpointID ? (
          <CopyText value={p.endpointID} />
        ) : (
          <MutedValue>Assigned on creation</MutedValue>
        ),
      },
      {
        label: "JWKS URL",
        group: "Verification",
        value: summary?.verification?.jwksURL ? (
          <CopyText value={summary.verification.jwksURL} />
        ) : (
          <MutedValue>Unavailable</MutedValue>
        ),
      },
      {
        label: "HMAC secret",
        group: "Verification",
        value: hmac ? (
          <span className="flex flex-wrap items-center gap-1.5">
            {secret(secretRefName(hmac.secret))}
            {hmac.previousSecret && (
              <>
                <MutedValue>and the previous</MutedValue>
                {secret(secretRefName(hmac.previousSecret))}
              </>
            )}
          </span>
        ) : (
          <MutedValue>Not used</MutedValue>
        ),
      },
      {
        label: "Signing keys",
        group: "Verification",
        span: "full",
        layout: "stacked",
        icon: Fingerprint,
        value: <SigningKeys />,
      },

      {
        label: "Timeout",
        group: "Delivery",
        value: formatDuration(
          delivery?.timeout,
          `${DEFAULT_TIMEOUT_SECONDS}s (default)`,
        ),
      },
      {
        label: "Maximum attempts",
        group: "Delivery",
        value: delivery?.retry?.maxAttempts
          ? String(delivery.retry.maxAttempts)
          : `${DEFAULT_MAX_ATTEMPTS} (default)`,
      },
      {
        label: "Concurrent requests",
        group: "Delivery",
        value: delivery?.maxConcurrentRequests
          ? String(delivery.maxConcurrentRequests)
          : `${DEFAULT_MAX_CONCURRENT_REQUESTS} (default)`,
      },
      {
        label: "State changed",
        group: "Delivery",
        icon: Clock3,
        value: item.status?.stateUpdatedAt ? (
          <TimeAgo rfc3339={item.status.stateUpdatedAt} />
        ) : (
          <MutedValue>Never</MutedValue>
        ),
      },
      {
        label: "Last success",
        group: "Delivery",
        value: summary?.lastSuccessAt ? (
          <TimeAgo rfc3339={summary.lastSuccessAt} />
        ) : (
          <MutedValue>Never</MutedValue>
        ),
      },
      {
        label: "Last failure",
        group: "Delivery",
        value: summary?.lastFailureAt ? (
          <TimeAgo rfc3339={summary.lastFailureAt} />
        ) : (
          <MutedValue>Never</MutedValue>
        ),
      },
      ...(summary?.lastError
        ? [
            {
              label: "Last error",
              group: "Delivery",
              span: "full" as const,
              value: (
                <span className="text-xs text-red-700 [overflow-wrap:anywhere]">
                  {summary.lastError}
                </span>
              ),
            },
          ]
        : []),
    ],
    sections: [
      {
        value: "deliveries",
        label: "Deliveries",
        icon: Send,
        content: (
          <React.Suspense
            fallback={
              <div className="m-4 h-64 motion-safe:animate-pulse rounded-xl bg-slate-100" />
            }
          >
            <Deliveries item={item} />
          </React.Suspense>
        ),
      },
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
            <Guide item={item} summary={summary} />
          </React.Suspense>
        ),
      },
    ],
  };
};
