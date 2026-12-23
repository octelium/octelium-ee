import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import CopyText from "@/components/CopyText";
import {
  durationSeconds,
  HistoryList,
  MutedValue,
  ResourceActionButton,
  TONE_DOT,
  TonePill,
  type OverviewTone,
} from "@/components/ResourceLayout/overview";
import TimeAgo from "@/components/TimeAgo";
import { twMerge } from "@/lib/utils";
import { onError } from "@/utils";
import { getClientEnterprise } from "@/utils/client";
import {
  Button,
  CopyButton,
  Drawer,
  Loader,
  SegmentedControl,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Check,
  Copy,
  FlaskConical,
  Inbox,
  RefreshCw,
  RotateCcw,
  Send,
} from "lucide-react";
import * as React from "react";
import { describeEventType } from "./filter";
import {
  DELIVERIES_QUERY_KEY,
  DeliveryState,
  getDeliveryStateMeta,
  SUMMARY_QUERY_KEY,
  useDeliveries,
} from "./state";

type Delivery = EnterpriseP.NotificationDelivery;
type Attempt = EnterpriseP.NotificationDelivery_Attempt;

type StateFilter = "all" | "pending" | "succeeded" | "failed" | "cancelled";

const STATE_FILTERS: Record<
  StateFilter,
  EnterpriseP.NotificationDelivery_State[]
> = {
  all: [],
  pending: [DeliveryState.PENDING],
  succeeded: [DeliveryState.SUCCEEDED],
  failed: [DeliveryState.FAILED],
  cancelled: [DeliveryState.CANCELLED],
};

export const getAttemptTone = (attempt?: Attempt): OverviewTone =>
  !attempt
    ? "neutral"
    : attempt.statusCode >= 200 && attempt.statusCode < 300
      ? "success"
      : attempt.statusCode === 429 || attempt.statusCode >= 500 || attempt.error
        ? "warning"
        : "danger";

export const getAttemptLabel = (attempt?: Attempt) =>
  !attempt
    ? "No response"
    : attempt.statusCode
      ? `HTTP ${attempt.statusCode}`
      : "No response";

export const formatMilliseconds = (attempt?: Attempt) => {
  const seconds = durationSeconds(attempt?.duration);
  if (!seconds) return "0 ms";
  return seconds < 1
    ? `${Math.round(seconds * 1000)} ms`
    : `${seconds.toFixed(seconds < 10 ? 2 : 1)} s`;
};

export const getPayloadTitle = (payload: string) => {
  try {
    return JSON.parse(payload)?.specversion ? "CloudEvent" : "JSON body";
  } catch {
    return "Body";
  }
};

export const prettyPayload = (payload: string) => {
  try {
    return JSON.stringify(JSON.parse(payload), null, 2);
  } catch {
    return payload;
  }
};

const Code = (props: { value: string; label: string; maxHeight?: string }) => (
  <div className="flex min-w-0 flex-col overflow-hidden rounded-lg border border-code-border bg-terminal">
    <div className="flex items-center justify-between gap-2 border-b border-terminal-line px-3 py-1.5">
      <span className="text-micro font-semibold uppercase tracking-[0.06em] text-terminal-muted">
        {props.label}
      </span>
      <CopyButton value={props.value}>
        {({ copied, copy }) => (
          <button
            type="button"
            onClick={copy}
            aria-label={`Copy ${props.label.toLowerCase()}`}
            className="inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-micro font-semibold text-terminal-muted outline-none transition-colors duration-150 hover:text-terminal-text focus-visible:ring-2 focus-visible:ring-slate-400"
          >
            {copied ? (
              <Check size={12} strokeWidth={2.5} />
            ) : (
              <Copy size={12} strokeWidth={2.2} />
            )}
            {copied ? "Copied" : "Copy"}
          </button>
        )}
      </CopyButton>
    </div>
    <pre
      className="overflow-auto px-3 py-2.5 font-mono text-xs leading-5 text-terminal-text"
      style={{ maxHeight: props.maxHeight ?? "28rem" }}
    >
      <code>{props.value}</code>
    </pre>
  </div>
);

const Field = (props: { label: string; children: React.ReactNode }) => (
  <div className="flex min-w-0 flex-col gap-0.5">
    <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
      {props.label}
    </span>
    <span className="min-w-0 text-xs font-medium text-slate-800 [overflow-wrap:anywhere]">
      {props.children}
    </span>
  </div>
);

const Panel = (props: {
  title: string;
  aside?: React.ReactNode;
  children: React.ReactNode;
}) => (
  <section className="flex min-w-0 flex-col gap-2.5 rounded-xl border border-slate-200 bg-white p-3 shadow-card sm:p-4">
    <header className="flex flex-wrap items-center justify-between gap-2">
      <h3 className="text-xs font-semibold uppercase tracking-[0.06em] text-slate-500">
        {props.title}
      </h3>
      {props.aside}
    </header>
    {props.children}
  </section>
);

const useRedeliver = (delivery?: Delivery) => {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async () =>
      (
        await getClientEnterprise().redeliverNotificationDelivery({
          id: delivery!.id,
        })
      ).response,
    onSuccess: (response) => {
      notifications.show(
        response.error
          ? {
              color: "red",
              title: "The delivery failed again",
              message: response.error,
            }
          : {
              color: "green",
              message: "The delivery is queued again",
            },
      );
      queryClient.setQueryData(
        ["enterprise.notification.delivery", response.id],
        response,
      );
      queryClient.invalidateQueries({ queryKey: [DELIVERIES_QUERY_KEY] });
      queryClient.invalidateQueries({ queryKey: [SUMMARY_QUERY_KEY] });
    },
    onError,
  });
};

const DeliveryDetails = (props: { delivery: Delivery }) => {
  const query = useQuery({
    queryKey: ["enterprise.notification.delivery", props.delivery.id],
    queryFn: async () =>
      (
        await getClientEnterprise().getNotificationDelivery({
          id: props.delivery.id,
        })
      ).response,
    refetchInterval: (query) =>
      query.state.data?.state === DeliveryState.PENDING ? 5_000 : false,
    retry: false,
  });
  const delivery = query.data ?? props.delivery;
  const [view, setView] = React.useState<"pretty" | "raw">("pretty");
  const redeliver = useRedeliver(delivery);
  const event = delivery.events[0];
  const state = getDeliveryStateMeta(delivery.state);
  const attempts = [...delivery.attempts].sort((a, b) => b.attempt - a.attempt);
  const payload = delivery.payload;
  const value = React.useMemo(
    () => (view === "pretty" ? prettyPayload(payload) : payload),
    [payload, view],
  );

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 bg-white p-2 shadow-sm sm:px-3">
        <TonePill tone={state.tone}>{state.label}</TonePill>
        {delivery.isTest && (
          <TonePill tone="info" icon={FlaskConical}>
            Test
          </TonePill>
        )}
        <span className="text-micro font-normal text-slate-500">
          {delivery.attemptCount.toLocaleString()}{" "}
          {delivery.attemptCount === 1 ? "attempt" : "attempts"}
        </span>
        <span className="ml-auto">
          <ResourceActionButton
            icon={RotateCcw}
            disabled={delivery.state === DeliveryState.PENDING}
            loading={redeliver.isPending}
            title={
              delivery.state === DeliveryState.PENDING
                ? "The delivery is still pending"
                : undefined
            }
            onClick={() => redeliver.mutate()}
          >
            Redeliver
          </ResourceActionButton>
        </span>
      </div>

      <Panel title="Event">
        <div className="grid grid-cols-1 gap-3 @lg:grid-cols-2">
          <Field label="Type">
            <span className="flex flex-col">
              <span className="font-semibold">
                {event ? describeEventType(event.type) : "Unknown"}
              </span>
              <span className="font-mono text-micro text-slate-500">
                {event?.type}
              </span>
            </span>
          </Field>
          <Field label="Subject">
            {event?.subject || <MutedValue>None</MutedValue>}
          </Field>
          <Field label="Delivery ID">
            <CopyText value={delivery.id} />
          </Field>
          <Field label="Event ID">
            {event?.id ? (
              <CopyText value={event.id} />
            ) : (
              <MutedValue>Unknown</MutedValue>
            )}
          </Field>
          <Field label="Event time">
            <TimeAgo rfc3339={event?.time} />
          </Field>
          <Field label={delivery.nextAttemptAt ? "Next attempt" : "Created"}>
            <TimeAgo rfc3339={delivery.nextAttemptAt ?? delivery.createdAt} />
          </Field>
        </div>
      </Panel>

      {delivery.error && (
        <div
          role="alert"
          className="flex min-w-0 flex-col gap-1 rounded-xl border border-red-200 bg-red-50 px-3 py-2.5 text-xs leading-5 text-red-700"
        >
          <span className="whitespace-pre-wrap [overflow-wrap:anywhere]">
            {delivery.error}
          </span>
          <span className="text-slate-700">
            Nothing was sent. Fix the payload expression of the Notification,
            then redeliver to evaluate it again.
          </span>
        </div>
      )}

      <Panel title="Attempts">
        {attempts.length > 0 ? (
          <HistoryList
            entries={attempts.map((attempt) => ({
              key: String(attempt.attempt),
              tone: getAttemptTone(attempt),
              label: `Attempt ${attempt.attempt} · ${getAttemptLabel(attempt)}`,
              meta: (
                <>
                  <span className="tabular-nums">
                    {formatMilliseconds(attempt)}
                  </span>
                  <TimeAgo rfc3339={attempt.startedAt} />
                </>
              ),
              detail:
                attempt.error || attempt.responseBody ? (
                  <span className="flex min-w-0 flex-col gap-1.5">
                    {attempt.error && (
                      <span className="text-red-700">{attempt.error}</span>
                    )}
                    {attempt.responseBody && (
                      <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-md border border-slate-200 bg-slate-50 px-2 py-1.5 font-mono text-micro leading-4 text-slate-700">
                        {attempt.responseBody}
                      </pre>
                    )}
                  </span>
                ) : undefined,
            }))}
          />
        ) : query.isLoading ? (
          <Loader size="sm" />
        ) : (
          <MutedValue>
            {delivery.state === DeliveryState.PENDING
              ? "Not attempted yet."
              : "No attempt was made."}
          </MutedValue>
        )}
      </Panel>

      <Panel
        title="Payload"
        aside={
          <SegmentedControl
            size="xs"
            aria-label="Payload view"
            value={view}
            onChange={(next) => setView(next as "pretty" | "raw")}
            data={[
              { value: "pretty", label: "Pretty" },
              { value: "raw", label: "Raw" },
            ]}
          />
        }
      >
        {payload ? (
          <>
            <Code
              value={value}
              label={
                view === "pretty" ? getPayloadTitle(payload) : "Signed body"
              }
            />
            <span className="text-micro leading-4 text-slate-500">
              {view === "raw"
                ? "The exact bytes that were signed and sent."
                : "Formatted for reading. Signatures are computed over the raw body."}
            </span>
          </>
        ) : query.isLoading ? (
          <Loader size="sm" />
        ) : (
          <MutedValue>
            {delivery.error
              ? "The payload could not be evaluated."
              : "The payload is no longer available."}
          </MutedValue>
        )}
      </Panel>
    </div>
  );
};

export const DeliveryDrawer = (props: {
  delivery?: Delivery;
  onClose: () => void;
}) => (
  <Drawer
    opened={!!props.delivery}
    onClose={props.onClose}
    position="right"
    size="min(760px, 100vw)"
    padding="md"
    title={
      <span className="flex min-w-0 items-center gap-2">
        <Send
          size={15}
          className="shrink-0 text-slate-500"
          strokeWidth={2.25}
        />
        <span className="text-xs font-semibold uppercase tracking-[0.06em] text-slate-500">
          Delivery
        </span>
        <span className="truncate font-mono text-xs font-semibold text-slate-800">
          {props.delivery?.id}
        </span>
      </span>
    }
    overlayProps={{ backgroundOpacity: 0.2, blur: 1 }}
    styles={{
      header: {
        borderBottom: "1px solid var(--color-slate-200)",
        backgroundColor: "var(--color-white)",
        minHeight: "56px",
      },
      body: {
        padding: "16px",
        backgroundColor: "var(--color-slate-50)",
        flex: "1 0 auto",
      },
      content: {
        display: "flex",
        flexDirection: "column",
        borderLeft: "1px solid var(--color-slate-200)",
        backgroundColor: "var(--color-slate-50)",
      },
    }}
  >
    <div className="@container">
      {props.delivery && (
        <DeliveryDetails key={props.delivery.id} delivery={props.delivery} />
      )}
    </div>
  </Drawer>
);

const DeliveryRow = (props: { delivery: Delivery; onOpen: () => void }) => {
  const { delivery } = props;
  const event = delivery.events[0];
  const state = getDeliveryStateMeta(delivery.state);
  const attempt = delivery.lastAttempt;

  return (
    <li>
      <button
        type="button"
        onClick={props.onOpen}
        aria-label={`Delivery ${delivery.id}`}
        className="flex w-full min-w-0 cursor-pointer flex-col gap-1 px-3 py-2.5 text-left outline-none transition-colors duration-150 hover:bg-slate-50 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-slate-400 @xl:flex-row @xl:items-center @xl:gap-3"
      >
        <span className="flex min-w-0 flex-1 items-center gap-2">
          <span
            aria-hidden="true"
            className={twMerge(
              "h-2 w-2 shrink-0 rounded-full",
              TONE_DOT[state.tone],
            )}
          />
          <span className="flex min-w-0 flex-col">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="truncate text-xs font-semibold text-slate-800">
                {event ? describeEventType(event.type) : "Event"}
              </span>
              {delivery.isTest && (
                <TonePill tone="info" className="px-1 py-0 text-micro">
                  Test
                </TonePill>
              )}
            </span>
            <span className="truncate text-micro text-slate-500">
              {event?.subject || event?.type}
            </span>
          </span>
        </span>
        <span className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-0.5 pl-4 text-micro text-slate-500 @xl:pl-0">
          <span className="font-semibold text-slate-700">{state.label}</span>
          {attempt && (
            <span className="tabular-nums">{getAttemptLabel(attempt)}</span>
          )}
          {delivery.error && <span>Payload error</span>}
          <span className="tabular-nums">
            {delivery.attemptCount}{" "}
            {delivery.attemptCount === 1 ? "attempt" : "attempts"}
          </span>
          <TimeAgo rfc3339={delivery.createdAt} />
        </span>
      </button>
    </li>
  );
};

const Deliveries = (props: { item: EnterpriseP.Notification }) => {
  const [filter, setFilter] = React.useState<StateFilter>("all");
  const [selected, setSelected] = React.useState<Delivery>();
  const query = useDeliveries(props.item, STATE_FILTERS[filter]);
  const items = query.data?.pages.flatMap((page) => page.items) ?? [];

  return (
    <div className="@container flex min-w-0 flex-col gap-3 bg-slate-50/40 px-3 py-4 sm:px-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <SegmentedControl
          size="xs"
          aria-label="Delivery state"
          value={filter}
          onChange={(next) => setFilter(next as StateFilter)}
          data={[
            { value: "all", label: "All" },
            { value: "pending", label: "Pending" },
            { value: "succeeded", label: "Succeeded" },
            { value: "failed", label: "Failed" },
            { value: "cancelled", label: "Cancelled" },
          ]}
        />
        <Button
          type="button"
          variant="default"
          size="compact-sm"
          leftSection={
            <RefreshCw
              size={12}
              className={
                query.isFetching ? "motion-safe:animate-spin" : undefined
              }
            />
          }
          onClick={() => query.refetch()}
        >
          Refresh
        </Button>
      </div>

      {query.isLoading ? (
        <div className="flex justify-center py-10">
          <Loader size="sm" />
        </div>
      ) : query.isError ? (
        <div className="rounded-xl border border-red-200 bg-red-50 px-3 py-3 text-xs text-red-700">
          The deliveries could not be loaded. {query.error?.message}
        </div>
      ) : items.length === 0 ? (
        <div className="flex flex-col items-center gap-2 rounded-xl border border-dashed border-slate-300 bg-white px-4 py-10 text-center">
          <span className="flex h-9 w-9 items-center justify-center rounded-lg border border-slate-200 bg-slate-50 text-slate-500">
            <Inbox size={16} />
          </span>
          <span className="text-body font-semibold text-slate-800">
            No deliveries
          </span>
          <span className="max-w-sm text-xs leading-5 text-slate-500">
            {filter === "all"
              ? "Matching events appear here for 7 days. Send a test event from the overview to try your endpoint."
              : "No delivery is in this state."}
          </span>
        </div>
      ) : (
        <ol
          aria-label="Deliveries"
          className="flex flex-col divide-y divide-slate-100 overflow-hidden rounded-xl border border-slate-200 bg-white shadow-card"
        >
          {items.map((delivery) => (
            <DeliveryRow
              key={delivery.id}
              delivery={delivery}
              onOpen={() => setSelected(delivery)}
            />
          ))}
        </ol>
      )}

      {query.hasNextPage && (
        <Button
          type="button"
          variant="default"
          size="compact-sm"
          className="self-center"
          loading={query.isFetchingNextPage}
          onClick={() => query.fetchNextPage()}
        >
          Load more
        </Button>
      )}

      <DeliveryDrawer
        delivery={selected}
        onClose={() => setSelected(undefined)}
      />
    </div>
  );
};

export default Deliveries;
