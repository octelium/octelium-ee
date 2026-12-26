import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import {
  CommonListOptions,
  CommonSummaryOptions,
} from "@/apis/visibilityv1/meta/vmetav1";
import {
  GetDetectionDataPointRequest,
  GetDetectionDataPointRequest_GroupBy,
  GetDetectionSummaryRequest,
  GetResponseActionSummaryRequest,
  ListDetectionOptions,
  ListDetectionTopRequest,
  ListDetectionTopRequest_Dimension,
  ListEntityRiskOptions,
} from "@/apis/visibilityv1/risk/vriskv1";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import { getClientRisk, getClientVisibilityRisk } from "@/utils/client";
import {
  invalidateKey,
  invalidateResource,
  invalidateResourceList,
  Resource,
} from "@/utils/pb";
import { buildTimestamps, toTs } from "@/utils/visibility";
import {
  keepPreviousData,
  useInfiniteQuery,
  useQuery,
} from "@tanstack/react-query";
import { RULE_MODES } from "./common";

export const getWindow = (minutes: number) => {
  const { curFrom, curTo, prevFrom, prevTo } = buildTimestamps(minutes);
  return CommonSummaryOptions.create({
    from: toTs(curFrom),
    to: toTs(curTo),
    compareFrom: toTs(prevFrom),
    compareTo: toTs(prevTo),
  });
};

export const useRiskStatus = () =>
  useQuery({
    queryKey: ["risk", "status"],
    staleTime: 15_000,
    refetchInterval: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await getClientRisk().getStatus({}, { abort: signal })).response,
  });

export const useClusterConfig = () =>
  useQuery({
    queryKey: ["risk", "clusterconfig"],
    queryFn: async () => getClientRisk().getClusterConfig({}),
  });

export const useDetections = (
  options: ListDetectionOptions,
  extra: { enabled?: boolean; live?: boolean; minutes?: number } = {},
) =>
  useQuery({
    queryKey: ["risk", "detections", ListDetectionOptions.toJsonString(options), extra.minutes],
    enabled: extra.enabled,
    staleTime: 10_000,
    refetchInterval: extra.live ? 30_000 : false,
    refetchOnWindowFocus: false,
    placeholderData: extra.live ? keepPreviousData : undefined,
    queryFn: async ({ signal }) => {
      const common = CommonListOptions.create(options.common);
      if (extra.minutes) common.from = toTs(buildTimestamps(extra.minutes).curFrom);
      return (
        await getClientVisibilityRisk().listDetection(
          { ...options, common },
          { abort: signal },
        )
      ).response;
    },
  });

export const useDetectionTop = (
  dimension: ListDetectionTopRequest_Dimension,
  minutes: number,
  triageStatuses: RiskP.Detection_Status_Triage_Status[] = [],
  modes: RiskP.DetectionRule_Spec_Mode[] = [],
) =>
  useQuery({
    queryKey: ["risk", "detectionTop", dimension, minutes, triageStatuses, modes],
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientVisibilityRisk().listDetectionTop(
          ListDetectionTopRequest.create({
            dimension,
            from: toTs(buildTimestamps(minutes).curFrom),
            triageStatuses,
            modes,
            limit: 5,
          }),
          { abort: signal },
        )
      ).response,
  });

export const useDetectionRuleSummary = (
  minutes: number,
  detectionRuleRef?: ObjectReference,
) =>
  useQuery({
    queryKey: ["risk", "detectionSummary", detectionRuleRef, minutes],
    enabled: hasRef(detectionRuleRef),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientVisibilityRisk().getDetectionSummary(
          GetDetectionSummaryRequest.create({
            common: getWindow(minutes),
            detectionRuleRef,
            modes: RULE_MODES,
          }),
          { abort: signal },
        )
      ).response,
  });

export const useDetectionDataPoint = (
  minutes: number,
  groupBy: GetDetectionDataPointRequest_GroupBy,
  detectionRuleRef?: ObjectReference,
) =>
  useQuery({
    queryKey: ["risk", "detectionDataPoint", detectionRuleRef, minutes, groupBy],
    enabled: hasRef(detectionRuleRef),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) => {
      const { curFrom, curTo } = buildTimestamps(minutes);
      return (
        await getClientVisibilityRisk().getDetectionDataPoint(
          GetDetectionDataPointRequest.create({
            from: toTs(curFrom),
            to: toTs(curTo),
            groupBy,
            detectionRuleRef,
            modes: RULE_MODES,
          }),
          { abort: signal },
        )
      ).response;
    },
  });

export const useResponsePolicyActionSummary = (
  minutes: number,
  responsePolicyRef?: ObjectReference,
) =>
  useQuery({
    queryKey: ["risk", "responseActionSummary", responsePolicyRef, minutes],
    enabled: hasRef(responsePolicyRef),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientVisibilityRisk().getResponseActionSummary(
          GetResponseActionSummaryRequest.create({
            common: getWindow(minutes),
            responsePolicyRef,
          }),
          { abort: signal },
        )
      ).response,
  });

export const useDetectionEvents = (detectionRef?: ObjectReference) =>
  useQuery({
    queryKey: ["risk", "detectionEvents", detectionRef],
    enabled: hasRef(detectionRef),
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().listDetectionEvent(
          RiskP.ListDetectionEventOptions.create({ detectionRef }),
          { abort: signal },
        )
      ).response,
  });

export const useDetectionActivity = (detectionRef?: ObjectReference) =>
  useInfiniteQuery({
    queryKey: ["risk", "detectionActivity", detectionRef?.uid],
    enabled: hasRef(detectionRef),
    staleTime: 10_000,
    refetchInterval: 30_000,
    refetchOnWindowFocus: false,
    initialPageParam: 0,
    getNextPageParam: (last: RiskP.DetectionActivityList) =>
      last.listResponseMeta?.hasMore ? last.listResponseMeta.page + 1 : undefined,
    queryFn: async ({ signal, pageParam }) =>
      (
        await getClientRisk().listDetectionActivity(
          RiskP.ListDetectionActivityOptions.create({
            detectionRef,
            common: { page: pageParam, itemsPerPage: 50 },
          }),
          { abort: signal },
        )
      ).response,
  });

export const invalidateDetectionActivity = () =>
  invalidateKey(["risk", "detectionActivity"]);

export const useEntityRisks = (options: ListEntityRiskOptions) =>
  useQuery({
    queryKey: ["risk", "entityRisks", ListEntityRiskOptions.toJsonString(options)],
    staleTime: 10_000,
    refetchOnWindowFocus: false,
    placeholderData: keepPreviousData,
    queryFn: async ({ signal }) =>
      (await getClientVisibilityRisk().listEntityRisk(options, { abort: signal })).response,
  });

export const useEntityRiskSummary = () =>
  useQuery({
    queryKey: ["risk", "entityRiskSummary"],
    staleTime: 10_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await getClientVisibilityRisk().getEntityRiskSummary({}, { abort: signal })).response,
  });

export const useEntityRisk = (entityRef?: ObjectReference) =>
  useQuery({
    queryKey: ["risk", "entityRisk", entityRef],
    enabled: hasRef(entityRef),
    staleTime: 15_000,
    refetchOnWindowFocus: false,
    retry: false,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().getEntityRisk(
          RiskP.GetEntityRiskRequest.create({ entityRef }),
          { abort: signal },
        )
      ).response,
  });

export const invalidateRisk = (item?: Resource) => {
  invalidateKey(["risk"]);
  invalidateKey(["visibility", "risk"]);
  invalidateKey(["visibility", "cluster", "summary"]);
  if (item) {
    invalidateResource(item);
    invalidateResourceList(item);
  }
};
