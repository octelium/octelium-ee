import { Timestamp } from "@/apis/google/protobuf/timestamp";
import { ObjectReference } from "@/apis/metav1/metav1";
import * as RiskP from "@/apis/riskv1/riskv1";
import { hasRef } from "@/components/ResourceLayout/overviewItems";
import { getClientRisk } from "@/utils/client";
import {
  invalidateKey,
  invalidateResource,
  invalidateResourceList,
  Resource,
} from "@/utils/pb";
import { keepPreviousData, useQuery } from "@tanstack/react-query";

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
  options: RiskP.ListDetectionOptions,
  extra: { enabled?: boolean; live?: boolean; seconds?: number } = {},
) =>
  useQuery({
    queryKey: ["risk", "detections", RiskP.ListDetectionOptions.toJsonString(options), extra.seconds],
    enabled: extra.enabled,
    staleTime: 10_000,
    refetchInterval: extra.live ? 30_000 : false,
    refetchOnWindowFocus: false,
    placeholderData: extra.live ? keepPreviousData : undefined,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().listDetection(
          extra.seconds
            ? { ...options, from: Timestamp.fromDate(new Date(Date.now() - extra.seconds * 1000)) }
            : options,
          { abort: signal },
        )
      ).response,
  });

export const useDetectionSummary = (
  seconds: number,
  triageStatuses: RiskP.Detection_Status_Triage_Status[] = [],
) =>
  useQuery({
    queryKey: ["risk", "detectionSummary", seconds, triageStatuses],
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().getDetectionSummary(
          RiskP.GetDetectionSummaryRequest.create({
            from: Timestamp.fromDate(new Date(Date.now() - seconds * 1000)),
            triageStatuses,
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

export const useResponseActions = (options: RiskP.ListResponseActionOptions) =>
  useQuery({
    queryKey: [
      "risk",
      "responseActions",
      RiskP.ListResponseActionOptions.toJsonString(options),
    ],
    staleTime: 15_000,
    refetchInterval: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await getClientRisk().listResponseAction(options, { abort: signal })).response,
  });

export const useEntityRisks = (options: RiskP.ListEntityRiskOptions) =>
  useQuery({
    queryKey: ["risk", "entityRisks", RiskP.ListEntityRiskOptions.toJsonString(options)],
    staleTime: 10_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await getClientRisk().listEntityRisk(options, { abort: signal })).response,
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
  if (item) {
    invalidateResource(item);
    invalidateResourceList(item);
  }
};
