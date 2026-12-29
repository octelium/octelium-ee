import { Namespace, Service, Service_Spec_Mode } from "@/apis/corev1/corev1";
import { DashboardControls, Deferred } from "@/components/Dashboard/components";
import { AutoRefreshContext } from "@/components/Dashboard/utils";
import AccessTiles from "@/components/Metrics/AccessTiles";
import { Decisions } from "@/components/Metrics/decisions";
import { ATTR, eq } from "@/components/Metrics/metrics";
import { getAccessKind, ModeMetrics } from "@/components/Metrics/modes";
import {
  DEFAULT_PERIOD_MINUTES,
  MAXIMUM_PERIOD_MINUTES,
} from "@/components/Metrics/query";
import { MetricsScopeProvider } from "@/components/Metrics/scope";
import ServicesTable from "@/components/Metrics/ServicesTable";
import { Traffic, Upstreams } from "@/components/Metrics/traffic";
import PageWrap from "@/components/PageWrap";
import { usePeriodRange } from "@/hooks/use-period-range";
import { getRefNameQueryArgStr, printServiceMode } from "@/utils/pb";
import * as React from "react";
import { useContextResource } from "./utils";

type MetricsResource = Service | Namespace;

const getMode = (service: Service): Service_Spec_Mode =>
  service.spec?.mode || Service_Spec_Mode.TCP;

const getFilters = (resource: MetricsResource) => {
  const name = resource.metadata?.name;
  if (!name) return [];
  if (resource.kind === "Namespace") return [eq(ATTR.namespace, name)];
  const namespace = (resource as Service).status?.namespaceRef?.name;
  return [
    eq(ATTR.service, name),
    ...(namespace ? [eq(ATTR.namespace, namespace)] : []),
  ];
};

export const ResourceMetrics = (props: { resource: MetricsResource }) => {
  const { resource } = props;
  const { periodMinutes, setPeriodMinutes } = usePeriodRange({
    defaultMinutes: DEFAULT_PERIOD_MINUTES,
    maxMinutes: MAXIMUM_PERIOD_MINUTES,
  });
  const [autoRefresh, setAutoRefresh] = React.useState(true);
  const scope = React.useMemo(
    () => ({ periodMinutes, filters: getFilters(resource) }),
    [periodMinutes, resource],
  );

  if (resource.apiVersion !== "core/v1" || scope.filters.length === 0) {
    return null;
  }

  const mode =
    resource.kind === "Service" ? getMode(resource as Service) : undefined;
  const kind = mode === undefined ? "mixed" : getAccessKind(mode);
  const logs = `/visibility/accesslogs?status=DENIED&${getRefNameQueryArgStr(resource)}`;

  return (
    <AutoRefreshContext.Provider value={autoRefresh}>
      <MetricsScopeProvider value={scope}>
        <div className="flex w-full flex-col gap-4 pb-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-xs font-normal text-slate-500">
              {mode === undefined
                ? "All Services of this Namespace"
                : `${printServiceMode(mode)} Service`}
            </p>
            <DashboardControls
              isInline
              periodMinutes={periodMinutes}
              onPeriodChange={setPeriodMinutes}
              maxMinutes={MAXIMUM_PERIOD_MINUTES}
              autoRefresh={autoRefresh}
              onAutoRefreshChange={setAutoRefresh}
            />
          </div>
          <Deferred eager>
            <AccessTiles kind={kind} logs={logs} />
          </Deferred>
          <Deferred eager>
            <Decisions
              description={
                mode === undefined
                  ? "What was allowed and denied in this Namespace"
                  : "What was allowed and denied for this Service"
              }
              logs={logs}
            />
          </Deferred>
          {mode === undefined ? (
            <Deferred height={420}>
              <ServicesTable />
            </Deferred>
          ) : (
            <Deferred height={360}>
              <div className="flex flex-col gap-4">
                <ModeMetrics mode={mode} />
              </div>
            </Deferred>
          )}
          <Deferred height={360}>
            <Traffic kind={kind} />
          </Deferred>
          <Deferred height={360}>
            <Upstreams serviceLinks={mode === undefined} />
          </Deferred>
        </div>
      </MetricsScopeProvider>
    </AutoRefreshContext.Provider>
  );
};

export const ServiceMetrics = (props: { resource: Service }) => (
  <ResourceMetrics resource={props.resource} />
);

export const NamespaceMetrics = (props: { resource: Namespace }) => (
  <ResourceMetrics resource={props.resource} />
);

const ServiceMetricsPage = () => {
  const ctx = useContextResource();

  if (!ctx) return null;

  return (
    <PageWrap qry={ctx}>
      {ctx.data &&
        (ctx.data.kind === "Service" || ctx.data.kind === "Namespace") && (
          <ResourceMetrics resource={ctx.data as MetricsResource} />
        )}
    </PageWrap>
  );
};

export default ServiceMetricsPage;
