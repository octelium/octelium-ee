import * as RiskP from "@/apis/riskv1/riskv1";
import { SummaryItemCount, SummaryItemCountWrap } from "@/components/Summary";
import { Hourglass, ShieldAlert, ShieldBan } from "lucide-react";
import { useLocation } from "react-router";
import { useResponseActions } from "../queries";

const State = RiskP.ResponseAction_Status_State;

const ITEMS = [
  { state: State.PENDING_APPROVAL, label: "To approve", icon: Hourglass },
  { state: State.APPLIED, label: "In effect", icon: ShieldBan },
  { state: State.FAILED, label: "Failed", icon: ShieldAlert },
];

const StateCount = (props: (typeof ITEMS)[number]) => {
  const { search } = useLocation();
  const query = useResponseActions(
    RiskP.ListResponseActionOptions.create({
      state: props.state,
      common: { itemsPerPage: 1 },
    }),
  );
  const name = State[props.state];
  return (
    <SummaryItemCount
      showZero
      count={query.data?.listResponseMeta?.totalCount}
      icon={props.icon}
      to={`/risk/responses?state=${name}`}
      active={new URLSearchParams(search).get("state") === name}
    >
      {props.label}
    </SummaryItemCount>
  );
};

export const Summary = () => (
  <SummaryItemCountWrap>
    {ITEMS.map((item) => (
      <StateCount key={item.state} {...item} />
    ))}
  </SummaryItemCountWrap>
);
