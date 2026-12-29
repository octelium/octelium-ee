import { AttributeFilter } from "@/apis/visibilityv1/metrics/vmetricsv1";
import * as React from "react";

export type MetricsScope = {
  periodMinutes: number;
  filters: AttributeFilter[];
};

const MetricsScopeContext = React.createContext<MetricsScope>({
  periodMinutes: 360,
  filters: [],
});

export const MetricsScopeProvider = MetricsScopeContext.Provider;

export const useMetricsScope = () => React.useContext(MetricsScopeContext);
