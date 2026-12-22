import { SummaryItemCount, SummaryItemCountWrap } from "@/components/Summary";
import { getClientVisibilityRisk } from "@/utils/client";
import { useQuery } from "@tanstack/react-query";
import {
  AlarmClock,
  CircleCheck,
  FileText,
  Hourglass,
  ShieldAlert,
  ShieldBan,
  UserRound,
} from "lucide-react";
import { useLocation } from "react-router";

export const Summary = () => {
  const { search } = useLocation();
  const state = new URLSearchParams(search).get("state");
  const qry = useQuery({
    queryKey: ["visibility", "risk", "summary", "ResponseAction"],
    staleTime: 15_000,
    refetchInterval: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async () =>
      (await getClientVisibilityRisk().getResponseActionSummary({})).response,
  });
  if (!qry.isSuccess || !qry.data) return null;
  const resp = qry.data;

  return (
    <SummaryItemCountWrap>
      <SummaryItemCount
        showZero
        count={resp.totalPendingApproval}
        icon={Hourglass}
        to="/risk/responses?state=PENDING_APPROVAL"
        active={state === "PENDING_APPROVAL"}
      >
        To approve
      </SummaryItemCount>
      <SummaryItemCount
        count={resp.totalApprovalExpiringSoon}
        icon={AlarmClock}
        to="/risk/responses?isApprovalExpiringSoon=true"
      >
        Expiring soon
      </SummaryItemCount>
      <SummaryItemCount
        showZero
        count={resp.totalApplied}
        icon={ShieldBan}
        to="/risk/responses?state=APPLIED"
        active={state === "APPLIED"}
      >
        In effect
      </SummaryItemCount>
      <SummaryItemCount
        showZero
        count={resp.totalFailed}
        icon={ShieldAlert}
        to="/risk/responses?state=FAILED"
        active={state === "FAILED"}
      >
        Failed
      </SummaryItemCount>
      <SummaryItemCount
        count={resp.totalWasApplied}
        icon={CircleCheck}
        to="/risk/responses?wasApplied=true"
      >
        Were applied
      </SummaryItemCount>
      <SummaryItemCount
        count={resp.totalSimulated}
        icon={FileText}
        to="/risk/responses?state=SIMULATED"
        active={state === "SIMULATED"}
      >
        Simulated
      </SummaryItemCount>
      <SummaryItemCount
        count={resp.totalFromUser}
        icon={UserRound}
        to="/risk/responses?origin=USER"
      >
        Manual
      </SummaryItemCount>
    </SummaryItemCountWrap>
  );
};
