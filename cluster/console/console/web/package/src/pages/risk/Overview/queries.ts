import * as RiskP from "@/apis/riskv1/riskv1";
import { CommonListOptions_OrderBy_Mode } from "@/apis/visibilityv1/meta/vmetav1";
import {
  GetDetectionDataPointRequest,
  GetDetectionDataPointRequest_GroupBy,
  GetDetectionDataPointRequest_TimeBasis,
  GetResponseActionDataPointRequest,
  GetResponseActionDataPointRequest_GroupBy,
  ListDetectionOptions,
  ListDetectionOptions_OrderBy_Type,
  ListDetectionTopRequest,
  ListDetectionTopRequest_Dimension,
  ListEntityRiskOptions,
  ListResponseActionOptions,
  ListResponseActionOptions_OrderBy_Type,
  ListResponseActionTopRequest,
  ListResponseActionTopRequest_Dimension,
} from "@/apis/visibilityv1/risk/vriskv1";
import { GetClusterSummaryRequest_Kind } from "@/apis/visibilityv1/visibilityv1";
import {
  ClusterScope,
  useClusterSummary,
} from "@/components/Dashboard/queries";
import {
  dashboardKeys,
  POINT_REFETCH,
  useDashboardQuery,
} from "@/components/Dashboard/utils";
import { getClientRisk, getClientVisibilityRisk } from "@/utils/client";
import { buildTimestamps, getAutoInterval, toTs } from "@/utils/visibility";
import { QUERY_PRIORITY } from "@/utils/visibility/queue";
import { OPEN_STATUSES } from "../Detection/filters";

export const DEFAULT_RANGE_MINUTES = 1440;

export const LIST_ITEMS = 6;

export const RISK_SCOPE: ClusterScope = {
  name: "Risk",
  kinds: [
    GetClusterSummaryRequest_Kind.RISK_DETECTION_RULE,
    GetClusterSummaryRequest_Kind.RISK_DETECTION,
    GetClusterSummaryRequest_Kind.RISK_RESPONSE_POLICY,
    GetClusterSummaryRequest_Kind.RISK_RESPONSE_ACTION,
  ],
};

export const useRiskTotals = (periodMinutes: number, priority: number) =>
  useClusterSummary("total", periodMinutes, priority, RISK_SCOPE);

export const useRiskCreated = (periodMinutes: number, priority: number) =>
  useClusterSummary("range", periodMinutes, priority, RISK_SCOPE);

export const useRiskEntities = (priority: number = QUERY_PRIORITY.high) =>
  useDashboardQuery({
    queryKey: ["visibility", "risk", "summary", "EntityRisk"],
    priority,
    fetch: async (signal) =>
      (
        await getClientVisibilityRisk().getEntityRiskSummary(
          {},
          { abort: signal },
        )
      ).response,
  });

export const useEngineStatus = (priority: number = QUERY_PRIORITY.high) =>
  useDashboardQuery({
    queryKey: [...dashboardKeys.queue("risk", "status")],
    priority,
    refetchMillis: POINT_REFETCH,
    fetch: async (signal) =>
      (await getClientRisk().getStatus({}, { abort: signal })).response,
  });

export const useDetectionDataPoint = (
  periodMinutes: number,
  groupBy: GetDetectionDataPointRequest_GroupBy,
  basis: GetDetectionDataPointRequest_TimeBasis = GetDetectionDataPointRequest_TimeBasis.FIRST_MATCH_AT,
  priority: number = QUERY_PRIORITY.high,
) =>
  useDashboardQuery({
    queryKey: [
      ...dashboardKeys.queue("risk", "detectionDataPoint"),
      periodMinutes,
      groupBy,
      basis,
    ],
    priority,
    refetchMillis: POINT_REFETCH,
    fetch: async (signal) => {
      const { curFrom, curTo } = buildTimestamps(periodMinutes);
      return (
        await getClientVisibilityRisk().getDetectionDataPoint(
          GetDetectionDataPointRequest.create({
            from: toTs(curFrom),
            to: toTs(curTo),
            interval: getAutoInterval(periodMinutes),
            groupBy,
            basis,
          }),
          { abort: signal },
        )
      ).response;
    },
  });

export const useDetectionTop = (
  dimension: ListDetectionTopRequest_Dimension,
  periodMinutes: number,
  priority: number = QUERY_PRIORITY.low,
) =>
  useDashboardQuery({
    queryKey: [
      ...dashboardKeys.queue("risk", "detectionTop"),
      dimension,
      periodMinutes,
    ],
    priority,
    fetch: async (signal) => {
      const { curFrom, curTo } = buildTimestamps(periodMinutes);
      return (
        await getClientVisibilityRisk().listDetectionTop(
          ListDetectionTopRequest.create({
            dimension,
            from: toTs(curFrom),
            to: toTs(curTo),
            limit: LIST_ITEMS,
          }),
          { abort: signal },
        )
      ).response;
    },
  });

export const useResponseActionDataPoint = (
  periodMinutes: number,
  groupBy: GetResponseActionDataPointRequest_GroupBy,
  priority: number = QUERY_PRIORITY.normal,
) =>
  useDashboardQuery({
    queryKey: [
      ...dashboardKeys.queue("risk", "responseActionDataPoint"),
      periodMinutes,
      groupBy,
    ],
    priority,
    refetchMillis: POINT_REFETCH,
    fetch: async (signal) => {
      const { curFrom, curTo } = buildTimestamps(periodMinutes);
      return (
        await getClientVisibilityRisk().getResponseActionDataPoint(
          GetResponseActionDataPointRequest.create({
            from: toTs(curFrom),
            to: toTs(curTo),
            interval: getAutoInterval(periodMinutes),
            groupBy,
          }),
          { abort: signal },
        )
      ).response;
    },
  });

export const useResponseActionTop = (
  dimension: ListResponseActionTopRequest_Dimension,
  periodMinutes: number,
  priority: number = QUERY_PRIORITY.low,
) =>
  useDashboardQuery({
    queryKey: [
      ...dashboardKeys.queue("risk", "responseActionTop"),
      dimension,
      periodMinutes,
    ],
    priority,
    fetch: async (signal) => {
      const { curFrom, curTo } = buildTimestamps(periodMinutes);
      return (
        await getClientVisibilityRisk().listResponseActionTop(
          ListResponseActionTopRequest.create({
            dimension,
            from: toTs(curFrom),
            to: toTs(curTo),
            limit: LIST_ITEMS,
          }),
          { abort: signal },
        )
      ).response;
    },
  });

export const useOpenDetections = (priority: number = QUERY_PRIORITY.critical) =>
  useDashboardQuery({
    queryKey: [...dashboardKeys.queue("risk", "openDetections")],
    priority,
    fetch: async (signal) =>
      (
        await getClientVisibilityRisk().listDetection(
          ListDetectionOptions.create({
            common: { itemsPerPage: LIST_ITEMS },
            triageStatuses: OPEN_STATUSES,
            orderBy: {
              type: ListDetectionOptions_OrderBy_Type.SEVERITY,
              mode: CommonListOptions_OrderBy_Mode.DESC,
            },
          }),
          { abort: signal },
        )
      ).response,
  });

export const usePendingActions = (priority: number = QUERY_PRIORITY.high) =>
  useDashboardQuery({
    queryKey: [...dashboardKeys.queue("risk", "pendingActions")],
    priority,
    fetch: async (signal) =>
      (
        await getClientVisibilityRisk().listResponseAction(
          ListResponseActionOptions.create({
            common: { itemsPerPage: LIST_ITEMS },
            state: RiskP.ResponseAction_Status_State.PENDING_APPROVAL,
            orderBy: {
              type: ListResponseActionOptions_OrderBy_Type.APPROVAL_EXPIRES_AT,
              mode: CommonListOptions_OrderBy_Mode.ASC,
            },
          }),
          { abort: signal },
        )
      ).response,
  });

export const useTopEntities = (priority: number = QUERY_PRIORITY.high) =>
  useDashboardQuery({
    queryKey: [...dashboardKeys.queue("risk", "topEntities")],
    priority,
    fetch: async (signal) =>
      (
        await getClientVisibilityRisk().listEntityRisk(
          ListEntityRiskOptions.create({
            common: { itemsPerPage: LIST_ITEMS },
          }),
          { abort: signal },
        )
      ).response,
  });
