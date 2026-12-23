import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { ListNotificationOptions } from "@/apis/enterprisev1/enterprisev1";
import {
  ResourceListLabel,
  ResourceListLabelWrap,
} from "@/components/ResourceList";
import {
  SummaryItemCount,
  SummaryItemCountWrap,
  SummaryNoItems,
} from "@/components/Summary";
import TimeAgo from "@/components/TimeAgo";
import { listAllNotifications } from "@/utils/pb/notification";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  Ban,
  Bell,
  CheckCircle2,
  CircleX,
  PauseCircle,
  Webhook,
} from "lucide-react";
import { describeFilter } from "./filter";
import {
  getNotificationPresentation,
  State,
  useNotificationSummary,
} from "./state";

const StateIcon = (props: { state?: EnterpriseP.Notification_Status_State }) =>
  props.state === State.ACTIVE ? (
    <CheckCircle2 size={11} className="text-emerald-500" />
  ) : props.state === State.FAILING ? (
    <AlertTriangle size={11} className="text-amber-500" />
  ) : props.state === State.SUSPENDED ? (
    <PauseCircle size={11} className="text-red-500" />
  ) : props.state === State.ERROR ? (
    <CircleX size={11} className="text-red-500" />
  ) : props.state === State.DISABLED ? (
    <Ban size={11} className="text-slate-400" />
  ) : null;

const LastDelivery = (props: { item: EnterpriseP.Notification }) => {
  const summary = useNotificationSummary(props.item, { live: false });
  const data = summary.data;
  if (!data) return null;
  return (
    <>
      {data.lastSuccessAt && (
        <ResourceListLabel label="Last success">
          <TimeAgo rfc3339={data.lastSuccessAt} />
        </ResourceListLabel>
      )}
      {data.lastFailureAt && (
        <ResourceListLabel label="Last failure">
          <AlertTriangle size={11} className="text-amber-500" />
          <TimeAgo rfc3339={data.lastFailureAt} />
        </ResourceListLabel>
      )}
      {data.totalPending > 0 && (
        <ResourceListLabel label="Pending">
          {data.totalPending.toLocaleString()}
        </ResourceListLabel>
      )}
    </>
  );
};

export const LabelComponent = (props: { item: EnterpriseP.Notification }) => {
  const p = getNotificationPresentation(props.item);
  const filter = describeFilter(props.item.spec?.filter);

  return (
    <ResourceListLabelWrap>
      <ResourceListLabel label="Webhook">
        <Webhook size={11} className="text-slate-500" />
        {p.destination ?? "Not configured"}
      </ResourceListLabel>
      <ResourceListLabel label="State">
        <StateIcon state={props.item.status?.state} />
        {p.state.label}
      </ResourceListLabel>
      <ResourceListLabel label="Events">
        <span className="max-w-72 truncate" title={filter}>
          {filter}
        </span>
      </ResourceListLabel>
      {p.payload !== "Full" && (
        <ResourceListLabel label="Payload">{p.payload}</ResourceListLabel>
      )}
      {!p.isDisabled && <LastDelivery item={props.item} />}
    </ResourceListLabelWrap>
  );
};

const count = (
  items: EnterpriseP.Notification[],
  state: EnterpriseP.Notification_Status_State,
) => items.filter((item) => item.status?.state === state).length;

const DoSummary = (props: { items: EnterpriseP.Notification[] }) => (
  <SummaryItemCountWrap>
    <SummaryItemCount
      count={props.items.length}
      to="/enterprise/notifications"
      icon={Bell}
    >
      Total
    </SummaryItemCount>
    <SummaryItemCount
      count={count(props.items, State.ACTIVE)}
      icon={CheckCircle2}
    >
      Active
    </SummaryItemCount>
    <SummaryItemCount
      count={count(props.items, State.FAILING)}
      icon={AlertTriangle}
    >
      Failing
    </SummaryItemCount>
    <SummaryItemCount
      count={count(props.items, State.SUSPENDED)}
      icon={PauseCircle}
    >
      Suspended
    </SummaryItemCount>
    <SummaryItemCount count={count(props.items, State.ERROR)} icon={CircleX}>
      Error
    </SummaryItemCount>
    <SummaryItemCount count={count(props.items, State.DISABLED)} icon={Ban}>
      Disabled
    </SummaryItemCount>
  </SummaryItemCountWrap>
);

export const Summary = ({ showNoItems }: { showNoItems?: boolean }) => {
  const query = useQuery({
    queryKey: ["visibility", "enterprise", "summary", "Notification"],
    queryFn: async () =>
      listAllNotifications(ListNotificationOptions.create({})),
  });
  if (!query.data) return null;
  return query.data.length > 0 ? (
    <DoSummary items={query.data} />
  ) : showNoItems ? (
    <SummaryNoItems />
  ) : null;
};
