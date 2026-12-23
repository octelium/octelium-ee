import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { ObjectReference } from "@/apis/metav1/metav1";
import type { OverviewTone } from "@/components/ResourceLayout/overview";
import { getClientEnterprise } from "@/utils/client";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { match } from "ts-pattern";

export const State = EnterpriseP.Notification_Status_State;
export const DeliveryState = EnterpriseP.NotificationDelivery_State;
export const KeyState = EnterpriseP.NotificationSigningKey_State;
export const PayloadMode = EnterpriseP.Notification_Spec_Webhook_Payload_Mode;

export const DEFAULT_TIMEOUT_SECONDS = 15;
export const DEFAULT_MAX_ATTEMPTS = 10;
export const DEFAULT_MAX_CONCURRENT_REQUESTS = 4;

export const RETRY_SCHEDULE = [
  "5s",
  "5m",
  "30m",
  "2h",
  "5h",
  "10h",
  "14h",
  "20h",
  "24h",
];

export const SUMMARY_QUERY_KEY = "enterprise.notification.summary";
export const DELIVERIES_QUERY_KEY = "enterprise.notification.deliveries";

export type StateMeta = { label: string; tone: OverviewTone };

export const getStateMeta = (
  state?: EnterpriseP.Notification_Status_State,
): StateMeta =>
  match(state)
    .with(State.ACTIVE, () => ({ label: "Active", tone: "success" as const }))
    .with(State.FAILING, () => ({ label: "Failing", tone: "warning" as const }))
    .with(State.SUSPENDED, () => ({
      label: "Suspended",
      tone: "danger" as const,
    }))
    .with(State.DISABLED, () => ({
      label: "Disabled",
      tone: "neutral" as const,
    }))
    .with(State.ERROR, () => ({ label: "Error", tone: "danger" as const }))
    .otherwise(() => ({ label: "Unknown", tone: "neutral" as const }));

export const getDeliveryStateMeta = (
  state?: EnterpriseP.NotificationDelivery_State,
): StateMeta =>
  match(state)
    .with(DeliveryState.PENDING, () => ({
      label: "Pending",
      tone: "info" as const,
    }))
    .with(DeliveryState.SUCCEEDED, () => ({
      label: "Succeeded",
      tone: "success" as const,
    }))
    .with(DeliveryState.FAILED, () => ({
      label: "Failed",
      tone: "danger" as const,
    }))
    .with(DeliveryState.CANCELLED, () => ({
      label: "Cancelled",
      tone: "neutral" as const,
    }))
    .otherwise(() => ({ label: "Unknown", tone: "neutral" as const }));

export const getKeyStateMeta = (
  state?: EnterpriseP.NotificationSigningKey_State,
): StateMeta =>
  match(state)
    .with(KeyState.PRIMARY, () => ({
      label: "Primary",
      tone: "success" as const,
    }))
    .with(KeyState.NEXT, () => ({ label: "Next", tone: "info" as const }))
    .with(KeyState.PREVIOUS, () => ({
      label: "Previous",
      tone: "neutral" as const,
    }))
    .otherwise(() => ({ label: "Unknown", tone: "neutral" as const }));

export const getWebhook = (item: EnterpriseP.Notification) =>
  item.spec?.type.oneofKind === "webhook" ? item.spec.type.webhook : undefined;

export const getEndpointURL = (
  endpoint?: EnterpriseP.Notification_Spec_Webhook_Endpoint,
) =>
  endpoint?.type.oneofKind === "url"
    ? endpoint.type.url || undefined
    : undefined;

export const getEndpointSecret = (
  endpoint?: EnterpriseP.Notification_Spec_Webhook_Endpoint,
) =>
  endpoint?.type.oneofKind === "fromSecret"
    ? endpoint.type.fromSecret || undefined
    : undefined;

export const getHost = (url?: string) => {
  if (!url) return undefined;
  try {
    return new URL(url).host || undefined;
  } catch {
    return undefined;
  }
};

export const getAuthLabel = (
  auth?: EnterpriseP.Notification_Spec_Webhook_Auth,
) =>
  match(auth?.type.oneofKind)
    .with("bearer", () => "Bearer token")
    .with("basic", () => "Basic authentication")
    .with("custom", () => "Custom header")
    .otherwise(() => undefined);

export const getPayloadKind = (
  payload?: EnterpriseP.Notification_Spec_Webhook_Payload,
) =>
  match(payload?.type)
    .with({ oneofKind: "eval" }, () => "custom" as const)
    .with({ oneofKind: "mode", mode: PayloadMode.THIN }, () => "thin" as const)
    .otherwise(() => "full" as const);

export const getPayloadLabel = (
  payload?: EnterpriseP.Notification_Spec_Webhook_Payload,
) =>
  match(getPayloadKind(payload))
    .with("custom", () => "Custom")
    .with("thin", () => "Thin")
    .otherwise(() => "Full");

export const getNotificationPresentation = (item: EnterpriseP.Notification) => {
  const webhook = getWebhook(item);
  const url = getEndpointURL(webhook?.endpoint);
  const urlSecret = getEndpointSecret(webhook?.endpoint);
  return {
    webhook,
    url,
    urlSecret,
    destination:
      getHost(url) ?? (urlSecret ? `From Secret ${urlSecret}` : undefined),
    isInsecure: !!url?.startsWith("http://"),
    state: getStateMeta(item.status?.state),
    isDisabled: !!item.spec?.isDisabled,
    isSuspended: item.status?.state === State.SUSPENDED,
    endpointID: item.status?.endpointID,
    auth: getAuthLabel(webhook?.auth),
    hasHMAC: !!webhook?.signature?.hmac,
    payload: getPayloadLabel(webhook?.payload),
  };
};

export const useNotificationSummary = (
  item: EnterpriseP.Notification,
  opts?: { live?: boolean },
) => {
  const uid = item.metadata?.uid;
  const name = item.metadata?.name;
  return useQuery({
    queryKey: [SUMMARY_QUERY_KEY, uid, name],
    queryFn: async () =>
      (
        await getClientEnterprise().getNotificationSummary({
          notificationRef: ObjectReference.create({ uid, name }),
        })
      ).response,
    enabled: !!uid,
    staleTime: 10_000,
    refetchInterval: opts?.live === false ? false : 30_000,
    retry: false,
  });
};

export const useEventTypes = () =>
  useQuery({
    queryKey: ["enterprise.notification.eventTypes"],
    queryFn: async () =>
      (await getClientEnterprise().listNotificationEventType({})).response,
    staleTime: 300_000,
    refetchOnWindowFocus: false,
  });

export const useSigningKeys = () =>
  useQuery({
    queryKey: ["enterprise.notification.signingKeys"],
    queryFn: async () =>
      (await getClientEnterprise().listNotificationSigningKey({})).response,
    staleTime: 60_000,
    retry: false,
  });

export const useDeliveries = (
  item: EnterpriseP.Notification,
  states: EnterpriseP.NotificationDelivery_State[],
) => {
  const uid = item.metadata?.uid;
  const name = item.metadata?.name;
  return useInfiniteQuery({
    queryKey: [DELIVERIES_QUERY_KEY, uid, name, states],
    queryFn: async ({ pageParam }) =>
      (
        await getClientEnterprise().listNotificationDelivery({
          notificationRef: ObjectReference.create({ uid, name }),
          states,
          cursor: pageParam,
        })
      ).response,
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor || undefined,
    enabled: !!uid,
    refetchInterval: 15_000,
    retry: false,
  });
};
