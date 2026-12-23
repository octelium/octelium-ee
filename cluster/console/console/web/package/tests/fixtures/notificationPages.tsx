import "@/index.css";
import "@mantine/core/styles.layer.css";
import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import ResourceCreatePage from "@/components/ResourceLayout/ResourceCreate";
import ResourceEditPage from "@/components/ResourceLayout/ResourceEdit";
import ResourceItemDrawer from "@/components/ResourceLayout/ResourceItemDrawer";
import ResourceItemMainPage from "@/components/ResourceLayout/ResourceItemMainPage";
import NotificationEdit from "@/pages/enterprise/Notification/Edit";
import FilterBuilder from "@/pages/enterprise/Notification/FilterBuilder";
import { LabelComponent, Summary } from "@/pages/enterprise/Notification/List";
import notificationInfo from "@/pages/enterprise/Notification/router";
import store from "@/store";
import * as clients from "@/utils/client";
import cssVariablesResolver from "@/utils/theme/cssVariables";
import themeMantine from "@/utils/theme/mantine";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import "@mantine/notifications/styles.layer.css";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import React from "react";
import { createRoot } from "react-dom/client";
import { Provider } from "react-redux";
import { createMemoryRouter, Outlet } from "react-router";
import { RouterProvider } from "react-router/dom";

declare global {
  interface Window {
    notification: {
      calls: { method: string; request: any }[];
      value?: any;
      filter?: any;
    };
  }
}

const params = new URLSearchParams(window.location.search);
const calls: { method: string; request: any }[] = [];
window.notification = { calls };

const Filter = EnterpriseP.Notification_Spec_Filter;
const State = EnterpriseP.Notification_Status_State;
const DeliveryState = EnterpriseP.NotificationDelivery_State;

const secret = (fromSecret: string) => ({
  type: { oneofKind: "fromSecret" as const, fromSecret },
});

const endpoint = (url: string) => ({
  type: { oneofKind: "url" as const, url },
});

const ago = (seconds: number) =>
  Timestamp.fromDate(new Date(Date.now() - seconds * 1000));

const notification = (
  name: string,
  spec: Partial<EnterpriseP.Notification_Spec>,
  status: Partial<EnterpriseP.Notification_Status>,
) =>
  EnterpriseP.Notification.create({
    apiVersion: "enterprise/v1",
    kind: "Notification",
    metadata: {
      name,
      uid: `0193f6a2-8000-7000-8000-${name.length.toString().padStart(12, "0")}`,
      resourceVersion: "1",
    },
    spec,
    status: {
      type: EnterpriseP.Notification_Status_Type.WEBHOOK,
      endpointID: `ep_${name}`,
      stateUpdatedAt: ago(3600),
      ...status,
    },
  });

const notifications: Record<string, EnterpriseP.Notification> = {
  "ops-webhook": notification(
    "ops-webhook",
    {
      filter: Filter.fromJson({
        all: {
          of: [
            {
              resource: {
                apiVersion: "core/v1",
                kind: "Service",
                namespace: "production",
                operations: ["UPDATE"],
              },
            },
            { changed: { paths: ["spec.config.upstream"] } },
          ],
        },
      }),
      delivery: {
        timeout: { type: { oneofKind: "seconds", seconds: 10 } },
        maxConcurrentRequests: 2,
      },
      type: {
        oneofKind: "webhook",
        webhook: EnterpriseP.Notification_Spec_Webhook.create({
          endpoint: endpoint("https://hooks.example.com/octelium"),
          auth: {
            type: { oneofKind: "bearer", bearer: secret("ops-token") },
          },
          signature: { hmac: { secret: secret("ops-hmac") } },
          headers: [{ key: "X-Team", value: "platform" }],
        }),
      },
    },
    { state: State.ACTIVE },
  ),
  "audit-sink": notification(
    "audit-sink",
    {
      filter: Filter.fromJson({
        eventType: { types: ["com.octelium.core.v1.*.deleted"] },
      }),
      type: {
        oneofKind: "webhook",
        webhook: EnterpriseP.Notification_Spec_Webhook.create({
          endpoint: endpoint("https://audit.example.net/events"),
          payload: {
            type: {
              oneofKind: "mode",
              mode: EnterpriseP.Notification_Spec_Webhook_Payload_Mode.THIN,
            },
          },
        }),
      },
    },
    {
      state: State.SUSPENDED,
      message: "The receiver returned 410 Gone",
    },
  ),
  siem: notification(
    "siem",
    {
      filter: Filter.fromJson({ matchAny: true }),
      type: {
        oneofKind: "webhook",
        webhook: EnterpriseP.Notification_Spec_Webhook.create({
          endpoint: endpoint("http://10.0.0.5:8080/hook"),
        }),
      },
    },
    { state: State.FAILING, message: "HTTP 503" },
  ),
  "chat-custom": notification(
    "chat-custom",
    {
      filter: Filter.fromJson({ matchAny: true }),
      type: {
        oneofKind: "webhook",
        webhook: EnterpriseP.Notification_Spec_Webhook.create({
          endpoint: secret("chat-url"),
          payload: {
            type: {
              oneofKind: "eval",
              eval: '{"text": ctx.event.data.object.metadata.name}',
            },
          },
        }),
      },
    },
    { state: State.ACTIVE },
  ),
  paused: notification(
    "paused",
    {
      isDisabled: true,
      filter: Filter.fromJson({
        resource: { apiVersion: "core/v1", kind: "User" },
      }),
      type: {
        oneofKind: "webhook",
        webhook: EnterpriseP.Notification_Spec_Webhook.create({
          endpoint: endpoint("https://paused.example.com/hook"),
        }),
      },
    },
    { state: State.DISABLED },
  ),
};

const KINDS: [string, string][] = [
  ["core/v1", "Service"],
  ["core/v1", "User"],
  ["core/v1", "Group"],
  ["core/v1", "Session"],
  ["core/v1", "Device"],
  ["core/v1", "Policy"],
  ["core/v1", "Secret"],
  ["core/v1", "Namespace"],
  ["risk/v1", "Detection"],
  ["risk/v1", "ResponseAction"],
  ["enterprise/v1", "Secret"],
  ["enterprise/v1", "Notification"],
  ["enterprise/v1", "DirectoryProviderUser"],
  ["access/v1", "Policy"],
  ["access/v1", "Request"],
  ["cordium/v1", "Workspace"],
];

const eventTypes = EnterpriseP.NotificationEventTypeList.create({
  items: [
    ...KINDS.flatMap(([apiVersion, kind]) =>
      ["created", "updated", "deleted"].map((action) => ({
        type: `com.octelium.${apiVersion.replace("/", ".")}.${kind}.${action}`,
        apiVersion,
        kind,
        action,
      })),
    ),
    {
      type: "com.octelium.enterprise.v1.Notification.test",
      apiVersion: "enterprise/v1",
      kind: "Notification",
      action: "test",
    },
    {
      type: "com.octelium.enterprise.v1.Notification.events_dropped",
      apiVersion: "enterprise/v1",
      kind: "Notification",
      action: "events_dropped",
    },
  ],
});

const summaries: Record<string, EnterpriseP.GetNotificationSummaryResponse> = {
  "ops-webhook": EnterpriseP.GetNotificationSummaryResponse.create({
    totalPending: 3,
    totalSucceeded: 1280,
    totalFailed: 4,
    totalDropped: 0,
    lastSuccessAt: ago(120),
    lastFailureAt: ago(86400),
    verification: {
      endpointID: "ep_ops-webhook",
      jwksURL:
        "https://public.octelium.example.com/.well-known/notifications/jwks",
    },
  }),
  "audit-sink": EnterpriseP.GetNotificationSummaryResponse.create({
    totalFailed: 12,
    totalDropped: 37,
    lastFailureAt: ago(7200),
    lastError: "The receiver returned 410 Gone",
    verification: {
      endpointID: "ep_audit-sink",
      jwksURL:
        "https://public.octelium.example.com/.well-known/notifications/jwks",
    },
  }),
};

const signingKeys = EnterpriseP.NotificationSigningKeyList.create({
  jwksURL: "https://public.octelium.example.com/.well-known/notifications/jwks",
  items: [
    {
      kid: "drTV5yrWLj4DAwaPIXxSFeWJigGqkjzRzJHbH5j7wdw",
      state: EnterpriseP.NotificationSigningKey_State.PRIMARY,
      publicKey: "whpk_EnZIIaBQMaow+LBseW5t0VPnZkbM/JO9e3vvC2SylDE=",
      createdAt: ago(86400 * 40),
      primaryAt: ago(86400 * 10),
    },
    {
      kid: "Q2F0Y2hNZUlmWW91Q2FuX19fX19fX19fX19fX19fX18",
      state: EnterpriseP.NotificationSigningKey_State.NEXT,
      publicKey: "whpk_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
      createdAt: ago(86400),
      primaryAt: Timestamp.fromDate(new Date(Date.now() + 86400 * 29 * 1000)),
    },
  ],
});

const PAYLOAD =
  '{"specversion":"1.0","id":"6f1d6a1e-3c2b-5d4e-9f8a-7b6c5d4e3f2a","source":"https://example.com","type":"com.octelium.core.v1.Service.updated","subject":"core/v1/Service/my-api.production","time":"2026-12-15T10:21:33.123Z","datacontenttype":"application/json","data":{"changedPaths":["spec.config.upstream.url"]}}';

const delivery = (
  id: string,
  state: EnterpriseP.NotificationDelivery_State,
  attempts: Partial<EnterpriseP.NotificationDelivery_Attempt>[],
  extra: Partial<EnterpriseP.NotificationDelivery> = {},
) => {
  const items = attempts.map((attempt, index) =>
    EnterpriseP.NotificationDelivery_Attempt.create({
      attempt: index + 1,
      startedAt: ago(600 - index * 60),
      duration: {
        type: { oneofKind: "milliseconds", milliseconds: 120 + index * 40 },
      },
      ...attempt,
    }),
  );
  return EnterpriseP.NotificationDelivery.create({
    id,
    state,
    events: [
      {
        id: `event-${id}`,
        type: "com.octelium.core.v1.Service.updated",
        subject: "core/v1/Service/my-api.production",
        time: ago(620),
      },
    ],
    createdAt: ago(620),
    attemptCount: items.length,
    attempts: items,
    lastAttempt: items.at(-1),
    payload: PAYLOAD,
    ...extra,
  });
};

const deliveries = [
  delivery("msg_0193f6b1-0003", DeliveryState.FAILED, [
    { statusCode: 500, responseBody: '{"error":"upstream unavailable"}' },
    { statusCode: 500, responseBody: '{"error":"upstream unavailable"}' },
  ]),
  delivery("msg_0193f6b1-0002", DeliveryState.SUCCEEDED, [{ statusCode: 204 }]),
  delivery(
    "msg_0193f6b1-0001",
    DeliveryState.SUCCEEDED,
    [{ statusCode: 200 }],
    {
      isTest: true,
      events: [
        {
          id: "event-test",
          type: "com.octelium.enterprise.v1.Notification.test",
          subject: "enterprise/v1/Notification/ops-webhook",
          time: ago(3000),
        },
      ],
    },
  ),
];

const PAYLOAD_ERROR =
  "Could not evaluate the payload: no such key: object";

const customDeliveries = [
  delivery("msg_0193f6b1-0011", DeliveryState.FAILED, [], {
    error: PAYLOAD_ERROR,
    payload: "",
  }),
  delivery(
    "msg_0193f6b1-0010",
    DeliveryState.SUCCEEDED,
    [{ statusCode: 200 }],
    { payload: '{"text":"my-api.production"}' },
  ),
];

const allDeliveries = [...deliveries, ...customDeliveries];

const secrets = ["ops-token", "ops-hmac", "siem-token", "chat-url"].map((name) =>
  EnterpriseP.Secret.create({
    apiVersion: "enterprise/v1",
    kind: "Secret",
    metadata: { name, uid: `uid-${name}` },
    spec: {},
    status: {},
  }),
);

const brief = (item: EnterpriseP.NotificationDelivery) =>
  EnterpriseP.NotificationDelivery.create({
    ...item,
    attempts: [],
    payload: "",
  });

const handlers: Record<string, (request: any) => unknown> = {
  getNotification: (request) => notifications[request?.name],
  listNotification: () =>
    EnterpriseP.NotificationList.create({
      items: Object.values(notifications),
    }),
  createNotification: (request) => request,
  updateNotification: (request) => request,
  listNotificationEventType: () => eventTypes,
  listNotificationSigningKey: () => signingKeys,
  getNotificationSummary: (request) =>
    summaries[request?.notificationRef?.name] ??
    EnterpriseP.GetNotificationSummaryResponse.create(),
  listNotificationDelivery: (request) => {
    const states: number[] = request?.states ?? [];
    const items = (
      request?.notificationRef?.name === "chat-custom"
        ? customDeliveries
        : deliveries
    ).filter(
      (item) => states.length === 0 || states.includes(item.state),
    );
    const start = request?.cursor
      ? items.findIndex((item) => item.id === request.cursor) + 1
      : 0;
    const page = items.slice(start, start + 2);
    return EnterpriseP.NotificationDeliveryList.create({
      items: page.map(brief),
      nextCursor: start + 2 < items.length ? (page.at(-1)?.id ?? "") : "",
    });
  },
  getNotificationDelivery: (request) =>
    allDeliveries.find((item) => item.id === request?.id),
  redeliverNotificationDelivery: (request) => {
    const item = allDeliveries.find((entry) => entry.id === request?.id);
    if (item?.error && !params.get("fixed")) return item;
    return item
      ? EnterpriseP.NotificationDelivery.create({
          ...item,
          state: DeliveryState.PENDING,
          nextAttemptAt: Timestamp.now(),
          error: "",
        })
      : undefined;
  },
  testNotification: (request) =>
    request?.notificationRef?.name === "chat-custom"
      ? delivery("msg_test-payload", DeliveryState.FAILED, [], {
          isTest: true,
          error: PAYLOAD_ERROR,
          payload: "",
        })
      : request?.notificationRef?.name === "siem"
      ? delivery("msg_test-failed", DeliveryState.FAILED, [
          {
            statusCode: 0,
            error: "dial tcp 10.0.0.5:8080: connection refused",
          },
        ])
      : delivery(
          "msg_test-ok",
          DeliveryState.SUCCEEDED,
          [{ statusCode: 204 }],
          {
            isTest: true,
          },
        ),
  resumeNotification: () => ({}),
  getClusterConfig: () =>
    EnterpriseP.ClusterConfig.create({
      apiVersion: "enterprise/v1",
      kind: "ClusterConfig",
      metadata: { name: "default" },
      spec: {
        notification: {
          isDisabled: params.get("disabled") === "true",
          allowedPrivateNetworks:
            params.get("networks") === "none" ? [] : ["10.0.0.0/8"],
        },
      },
    }),
  listSecret: () => EnterpriseP.SecretList.create({ items: secrets }),
  getSecret: (request) =>
    secrets.find((item) => item.metadata?.name === request?.name),
  createSecret: (request) => request,
};

for (const client of [
  clients.getClientEnterprise(),
  clients.getClientVisibilityEnterprise(),
  clients.getClientCore(),
  clients.getClientVisibilityCore(),
]) {
  for (const method of client.methods) {
    Object.getPrototypeOf(client)[method.localName] = async (request: any) => {
      calls.push({
        method: method.localName,
        request: method.I.toJson(method.I.create(request)),
      });
      const handler = handlers[method.localName];
      if (handler) {
        const response = handler(request);
        if (!response) throw new RpcError("Not found", "NOT_FOUND");
        return { response };
      }
      return { response: method.O.create() };
    };
  }
}

const EditOnly = () => {
  const name = params.get("name");
  const item = React.useMemo(
    () =>
      name && notifications[name]
        ? notifications[name]
        : notificationInfo.Item.createResource!(),
    [name],
  );
  return (
    <div
      className="mx-auto p-6"
      style={{ maxWidth: Number(params.get("width") ?? 896) }}
    >
      <NotificationEdit
        item={item}
        onUpdate={(next: EnterpriseP.Notification) => {
          window.notification.value = EnterpriseP.Notification.toJson(next);
        }}
      />
    </div>
  );
};

const FilterOnly = () => {
  const [value] = React.useState(() => {
    const filter = params.get("filter");
    return filter ? Filter.fromJson(JSON.parse(filter)) : undefined;
  });
  return (
    <div className="mx-auto max-w-4xl p-6">
      <FilterBuilder
        value={value}
        eventTypes={eventTypes.items}
        onChange={(next) => {
          window.notification.filter = next ? Filter.toJson(next) : null;
        }}
      />
    </div>
  );
};

const ListOnly = () => (
  <div className="mx-auto flex max-w-5xl flex-col gap-4 p-6">
    <Summary />
    {Object.values(notifications).map((item) => (
      <div key={item.metadata?.name} data-testid={item.metadata?.name}>
        <LabelComponent item={item} />
      </div>
    ))}
  </div>
);

const router = createMemoryRouter(
  [
    {
      path: "/",
      element: <Outlet />,
      children: [
        { path: "edit-only", element: <EditOnly /> },
        { path: "filter-only", element: <FilterOnly /> },
        { path: "list-only", element: <ListOnly /> },
        {
          path: "enterprise/notifications",
          element: <Outlet />,
          children: [
            {
              path: "create",
              element: (
                <div className="mx-auto max-w-5xl p-6">
                  <ResourceCreatePage
                    specComponent={notificationInfo.Item.Edit!}
                    createResource={notificationInfo.Item.createResource}
                  />
                </div>
              ),
            },
            {
              path: ":name",
              element: <ResourceItemDrawer />,
              children: [
                {
                  path: "",
                  element: (
                    <ResourceItemMainPage
                      infoComponent={notificationInfo.infoItemsGetter}
                    />
                  ),
                },
                {
                  path: "edit",
                  element: (
                    <ResourceEditPage
                      specComponent={notificationInfo.Item.Edit!}
                    />
                  ),
                },
              ],
            },
          ],
        },
      ],
    },
  ],
  { initialEntries: [params.get("path") ?? "/edit-only"] },
);

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <Provider store={store}>
      <MantineProvider
        theme={themeMantine}
        cssVariablesResolver={cssVariablesResolver}
        forceColorScheme={params.get("theme") === "dark" ? "dark" : "light"}
      >
        <Notifications />
        <QueryClientProvider client={queryClient}>
          <React.Suspense fallback={null}>
            <RouterProvider router={router} />
          </React.Suspense>
        </QueryClientProvider>
      </MantineProvider>
    </Provider>
  </React.StrictMode>,
);
