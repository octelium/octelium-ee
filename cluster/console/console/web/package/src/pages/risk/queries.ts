import { Timestamp } from "@/apis/google/protobuf/timestamp";
import * as RiskP from "@/apis/riskv1/riskv1";
import { getClientRisk } from "@/utils/client";
import {
  invalidateKey,
  invalidateResource,
  invalidateResourceList,
  Resource,
} from "@/utils/pb";
import { useQuery } from "@tanstack/react-query";

export const useRiskStatus = () =>
  useQuery({
    queryKey: ["risk", "status"],
    staleTime: 15_000,
    refetchInterval: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await getClientRisk().getStatus({}, { abort: signal })).response,
  });

export const useSignals = (options: RiskP.ListSignalOptions, enabled = true) =>
  useQuery({
    queryKey: ["risk", "signals", RiskP.ListSignalOptions.toJsonString(options)],
    enabled,
    staleTime: 10_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await getClientRisk().listSignal(options, { abort: signal })).response,
  });

export const useSignalSummary = (seconds: number) =>
  useQuery({
    queryKey: ["risk", "signalSummary", seconds],
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (
        await getClientRisk().getSignalSummary(
          RiskP.GetSignalSummaryRequest.create({
            from: Timestamp.fromDate(new Date(Date.now() - seconds * 1000)),
          }),
          { abort: signal },
        )
      ).response,
  });

export const useEntityRisks = (options: RiskP.ListEntityRiskOptions) =>
  useQuery({
    queryKey: ["risk", "entityRisks", RiskP.ListEntityRiskOptions.toJsonString(options)],
    staleTime: 10_000,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) =>
      (await getClientRisk().listEntityRisk(options, { abort: signal })).response,
  });

export const invalidateRisk = (item?: Resource) => {
  invalidateKey(["risk"]);
  if (item) {
    invalidateResource(item);
    invalidateResourceList(item);
  }
};
