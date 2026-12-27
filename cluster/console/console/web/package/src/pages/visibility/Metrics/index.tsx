import { Service_Spec_Mode } from "@/apis/corev1/corev1";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import { Duration, GetOptions } from "@/apis/metav1/metav1";
import {
  AttributeFilter,
  ComponentSelector,
  CounterOperation_Function,
  GaugeOperation_Function,
  HistogramOperation_Function,
  MetricDescriptor_Kind,
  MetricSelector,
  QueryMetricsRequest,
  QueryMetricsRequest_LimitBehavior,
  QueryMetricsRequest_SeriesAggregation,
  QueryOperation,
  TimeRange,
} from "@/apis/visibilityv1/metrics/vmetricsv1";
import MetricChart, {
  POINTS_PER_SERIES_LIMIT,
  TOTAL_POINTS_LIMIT,
  counterOp,
  eqBoolFilter,
  eqFilter,
  gaugeOp,
  histogramOp,
  latestMetricValue,
  retryMetricQuery,
} from "@/components/Charts/MetricChart";
import { useInView } from "@/hooks/use-in-view";
import { usePeriodRange } from "@/hooks/use-period-range";
import PeriodSelector from "@/components/LogWidget/PeriodSelector";
import Meta from "@/components/Meta";
import RefreshButton from "@/components/RefreshButton";
import {
  PageActions,
  usePageDetails,
} from "@/components/PageHeader/context";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import {
  getClientCore,
  getClientVisibilityMetrics,
  refetchIntervalChart,
} from "@/utils/client";
import { periodLabel } from "@/utils/visibility";
import {
  SegmentedControl,
  Select,
  Switch,
} from "@mantine/core";
import {
  keepPreviousData,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  Activity,
  ChevronDown,
  Clock3,
  Cpu,
  Gauge,
  ServerCog,
  ShieldCheck,
  ShieldX,
  TriangleAlert,
  Waypoints,
} from "lucide-react";
import * as React from "react";
import { useSearchParams } from "react-router";

type View =
  | "overview"
  | "traffic"
  | "octovigil"
  | "rscserver"
  | "ingress"
  | "components";
type Resolution = "auto" | "1m" | "5m" | "15m";
type TrafficDetail = "decisions" | "streams" | "http" | "dns";
type ResourceOperation =
  | "all"
  | "get"
  | "list"
  | "create"
  | "update"
  | "delete";

const VIEWS: View[] = [
  "overview",
  "traffic",
  "octovigil",
  "rscserver",
  "ingress",
  "components",
];
const RESOLUTIONS: Resolution[] = ["auto", "1m", "5m", "15m"];
const TRAFFIC_DETAILS: TrafficDetail[] = [
  "decisions",
  "streams",
  "http",
  "dns",
];
const RESOURCE_OPERATIONS: ResourceOperation[] = [
  "all",
  "get",
  "list",
  "create",
  "update",
  "delete",
];

const fromParam = <T extends string>(
  value: string | null,
  values: readonly T[],
  fallback: T,
): T => (value && values.includes(value as T) ? (value as T) : fallback);

const componentsByNamespace: Record<string, string[]> = {
  octelium: [
    "apiserver",
    "authserver",
    "dnsserver",
    "genesis",
    "gwagent",
    "ingress",
    "nocturne",
    "nodeinit",
    "octovigil",
    "portal",
    "rscserver",
    "vigil",
    "wrdpgw",
  ],
  octeliumee: [
    "accessportal",
    "apiserver",
    "clusterman",
    "cloudman",
    "collector",
    "console",
    "dirsync",
    "genesis",
    "logstore",
    "metricstore",
    "nocturne",
    "policyportal",
    "publicserver",
    "rscserver",
    "rscstore",
    "secretman",
  ],
  cordium: ["apiserver", "genesis", "nocturne", "portal", "rscserver", "vigil"],
};

const duration = (value: Resolution, periodMinutes: number): Duration => {
  let resolved =
    value === "auto"
      ? periodMinutes <= 60
        ? "1m"
        : periodMinutes <= 360
          ? "5m"
          : "15m"
      : value;
  if (periodMinutes <= 15 && resolved === "15m") resolved = "1m";
  if (resolved === "1m")
    return Duration.create({ type: { oneofKind: "minutes", minutes: 1 } });
  if (resolved === "5m")
    return Duration.create({ type: { oneofKind: "minutes", minutes: 5 } });
  return Duration.create({ type: { oneofKind: "minutes", minutes: 15 } });
};

const aggregation = (operation: QueryOperation) => {
  if (operation.type.oneofKind === "gauge") {
    switch (operation.type.gauge.function) {
      case GaugeOperation_Function.AVG:
        return QueryMetricsRequest_SeriesAggregation.AVG;
      case GaugeOperation_Function.MAX:
        return QueryMetricsRequest_SeriesAggregation.MAX;
      default:
        return QueryMetricsRequest_SeriesAggregation.SUM;
    }
  }
  return operation.type.oneofKind === "histogram"
    ? QueryMetricsRequest_SeriesAggregation.MERGE
    : QueryMetricsRequest_SeriesAggregation.SUM;
};

const formatValue = (value: number | undefined, unit: string): string => {
  if (value === undefined || !Number.isFinite(value)) return "—";
  if (unit === "bytes") {
    const units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let current = value;
    let index = 0;
    while (current >= 1024 && index < units.length - 1) {
      current /= 1024;
      index++;
    }
    return `${current.toFixed(current < 10 && index > 0 ? 1 : 0)} ${units[index]}`;
  }
  if (unit === "bytes/s") {
    const formatted = formatValue(value, "bytes");
    return formatted === "—" ? formatted : `${formatted}/s`;
  }
  if (unit === "us")
    return value >= 1000
      ? `${(value / 1000).toFixed(1)} ms`
      : `${value.toFixed(value < 10 ? 1 : 0)} µs`;
  if (unit === "seconds") return `${Math.round(value).toLocaleString()} s`;
  if (unit === "cores") return `${value.toFixed(2)} cores`;
  if (unit.endsWith("/s")) return `${value.toFixed(value < 10 ? 2 : 1)}/s`;
  return Math.round(value).toLocaleString();
};

const MetricStat = ({
  title,
  metric,
  operation,
  unit,
  icon,
  lookbackSeconds,
  step,
  component,
  filters,
  autoRefresh,
}: {
  title: string;
  metric: string;
  operation: QueryOperation;
  unit: string;
  icon: React.ReactNode;
  lookbackSeconds: number;
  step: Duration;
  component?: ComponentSelector;
  filters?: AttributeFilter[];
  autoRefresh: boolean;
}) => {
  const { ref, inView } = useInView<HTMLDivElement>(false);
  const query = useQuery({
    enabled: inView,
    queryKey: [
      "visibility",
      "metricStat",
      metric,
      JSON.stringify(operation),
      JSON.stringify(component),
      JSON.stringify(filters),
      lookbackSeconds,
      JSON.stringify(step),
    ],
    queryFn: async ({ signal }) => {
      const now = new Date();
      const request = QueryMetricsRequest.create({
        metric: MetricSelector.create({
          selector: { oneofKind: "name", name: metric },
        }),
        timeRange: TimeRange.create({
          from: Timestamp.fromDate(
            new Date(now.getTime() - lookbackSeconds * 1000),
          ),
          to: Timestamp.fromDate(now),
        }),
        step,
        component,
        filters,
        operation,
        seriesAggregation: aggregation(operation),
        limitSeries: 1,
        limitPointsPerSeries: POINTS_PER_SERIES_LIMIT,
        limitTotalPoints: TOTAL_POINTS_LIMIT,
        limitBehavior: QueryMetricsRequest_LimitBehavior.TRUNCATE,
      });
      return (await getClientVisibilityMetrics().queryMetrics(request, { abort: signal }))
        .response;
    },
    refetchOnWindowFocus: false,
    refetchInterval: autoRefresh && inView ? refetchIntervalChart : false,
    refetchIntervalInBackground: false,
    retry: retryMetricQuery,
    placeholderData: keepPreviousData,
  });
  const value = React.useMemo(
    () => latestMetricValue(query.data, operation, step),
    [query.data, operation, step],
  );

  return (
    <div ref={ref} className="rounded-xl border border-slate-200/80 bg-white p-3.5 shadow-card">
      <div className="flex items-start justify-between gap-3">
        <div>
          <div className="text-micro font-semibold uppercase tracking-[0.07em] text-slate-500">
            {title}
          </div>
          <div className="mt-1.5 text-xl font-bold tabular-nums tracking-tight text-slate-800">
            {query.isLoading ? (
              <span className="inline-block h-5 w-20 motion-safe:animate-pulse rounded bg-slate-100" />
            ) : (
              formatValue(value, unit)
            )}
          </div>
        </div>
        <span className="rounded-lg bg-slate-100 p-2 text-slate-500">
          {icon}
        </span>
      </div>
      {query.isError && (
        <div
          className="mt-2 line-clamp-2 text-micro font-semibold text-red-500"
          title={query.error instanceof Error ? query.error.message : undefined}
        >
          {query.data ? "Refresh failed · showing previous value" : "Metric unavailable"}
        </div>
      )}
    </div>
  );
};

const Metrics = () => {
  const [searchParams, setSearchParams] = useSearchParams();
  const view = fromParam(searchParams.get("metrics.view"), VIEWS, "overview");
  const { periodMinutes, setPeriodMinutes } = usePeriodRange({
    defaultMinutes: 360,
    legacyParam: "metrics.range",
    maxMinutes: 1440,
  });
  const resolution = fromParam(
    searchParams.get("metrics.resolution"),
    RESOLUTIONS,
    "auto",
  );
  const componentType = searchParams.get("metrics.componentType") || null;
  const componentNamespace =
    searchParams.get("metrics.componentNamespace") || null;
  const serviceName = searchParams.get("metrics.service") || undefined;
  const serviceQuery = useQuery({
    queryKey: ["visibility", "metrics", "service", serviceName],
    enabled: !!serviceName,
    staleTime: 60_000,
    queryFn: async ({ signal }) =>
      (
        await getClientCore().getService(
          GetOptions.create({ name: serviceName }),
          { abort: signal },
        )
      ).response,
  });
  const serviceMode = serviceName ? serviceQuery.data?.spec?.mode : undefined;
  const trafficDetail = fromParam(
    searchParams.get("metrics.trafficDetail"),
    TRAFFIC_DETAILS,
    "decisions",
  );
  const resourceOperation = fromParam(
    searchParams.get("metrics.operation"),
    RESOURCE_OPERATIONS,
    "all",
  );
  const [autoRefresh, setAutoRefresh] = React.useState(true);
  const [runtimeExpanded, setRuntimeExpanded] = React.useState(false);
  const [visible, setVisible] = React.useState(
    () => document.visibilityState === "visible",
  );
  const queryClient = useQueryClient();
  const showComponentFilters = view === "components";
  const showServiceFilter = view === "traffic";

  const patchParams = React.useCallback(
    (patch: Record<string, string | null>) => {
      const next = new URLSearchParams(searchParams);
      Object.entries(patch).forEach(([key, value]) => {
        if (value === null) next.delete(key);
        else next.set(key, value);
      });
      setSearchParams(next, { replace: true, preventScrollReset: true });
    },
    [searchParams, setSearchParams],
  );

  React.useEffect(() => {
    const update = () => setVisible(document.visibilityState === "visible");
    document.addEventListener("visibilitychange", update);
    return () => document.removeEventListener("visibilitychange", update);
  }, []);

  React.useEffect(() => {
    if (periodMinutes <= 15 && resolution === "15m")
      patchParams({ "metrics.resolution": null });
  }, [periodMinutes, resolution, patchParams]);

  usePageDetails({ "Time range": `last ${periodLabel(periodMinutes)}` });

  const lookbackSeconds = periodMinutes * 60;
  const step = React.useMemo(
    () => duration(resolution, periodMinutes),
    [resolution, periodMinutes],
  );
  const refresh = autoRefresh && visible;
  const selectedComponent =
    componentType || componentNamespace
      ? ComponentSelector.create({
          type: componentType ?? "",
          namespace: componentNamespace ?? "",
        })
      : undefined;
  const activeComponent = showComponentFilters ? selectedComponent : undefined;
  const vigil = ComponentSelector.create({
    type: "vigil",
    namespace: "octelium",
  });
  const octovigil = ComponentSelector.create({
    type: "octovigil",
    namespace: "octelium",
  });
  const rscserver = ComponentSelector.create({
    type: "rscserver",
  });
  const ingress = ComponentSelector.create({
    type: "ingress",
    namespace: "octelium",
  });
  const serviceFilters = showServiceFilter && serviceName
    ? [eqFilter("octelium.vigil.svc.name", serviceName)]
    : undefined;
  const allowedFilters = [
    ...(serviceFilters ?? []),
    eqFilter("state", "ALLOWED"),
  ];
  const deniedFilters = [
    ...(serviceFilters ?? []),
    eqFilter("state", "DENIED"),
  ];
  const isHTTPService =
    serviceMode !== undefined &&
    [
      Service_Spec_Mode.HTTP,
      Service_Spec_Mode.WEB,
      Service_Spec_Mode.GRPC,
      Service_Spec_Mode.KUBERNETES,
      Service_Spec_Mode.RDP_WEB,
    ].includes(serviceMode);
  const isStreamService =
    serviceMode !== undefined &&
    [
      Service_Spec_Mode.TCP,
      Service_Spec_Mode.UDP,
      Service_Spec_Mode.SSH,
      Service_Spec_Mode.POSTGRES,
      Service_Spec_Mode.MYSQL,
      Service_Spec_Mode.SOCKS5,
      Service_Spec_Mode.RDP,
    ].includes(serviceMode);
  const effectiveTrafficDetail =
    serviceMode === Service_Spec_Mode.DNS
      ? "dns"
      : isHTTPService
        ? "http"
        : isStreamService
          ? "streams"
          : serviceName
            ? "decisions"
            : trafficDetail;
  const resourceFilters =
    resourceOperation === "all"
      ? undefined
      : [eqFilter("op", resourceOperation)];
  const componentOptions = componentNamespace
    ? (componentsByNamespace[componentNamespace] ?? [])
    : [...new Set(Object.values(componentsByNamespace).flat())].sort();
  const shared = {
    lookbackSeconds,
    step,
    autoRefresh: refresh,
    hideResolution: true,
    limitPointsPerSeries: POINTS_PER_SERIES_LIMIT,
    height: 250,
  };

  return (
    <div className="space-y-4 pb-8">
      <Meta title="Metrics" />
      <PageActions>
        <Switch
          size="xs"
          label="Auto-refresh"
          checked={autoRefresh}
          onChange={(event) => setAutoRefresh(event.currentTarget.checked)}
        />
        <RefreshButton
          label="Refresh metrics"
          onClick={() => {
            queryClient.invalidateQueries({
              queryKey: ["visibility", "queryMetrics"],
            });
            queryClient.invalidateQueries({
              queryKey: ["visibility", "metricStat"],
            });
          }}
        />
      </PageActions>
      <header className="rounded-xl border border-slate-200/80 bg-white p-3.5 sm:p-4">
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-[auto_auto_minmax(180px,1fr)_minmax(180px,1fr)]">
          <div>
            <div className="mb-1 text-micro font-semibold uppercase tracking-wide text-slate-500">
              Time range
            </div>
            <PeriodSelector
              value={periodMinutes}
              onChange={setPeriodMinutes}
              maxMinutes={1440}
            />
          </div>
          <div>
            <div className="mb-1 text-micro font-semibold uppercase tracking-wide text-slate-500">
              Resolution
            </div>
            <Select
              value={resolution}
              onChange={(value) =>
                patchParams({
                  "metrics.resolution":
                    !value || value === "auto" ? null : value,
                })
              }
              data={[
                { value: "auto", label: "Auto" },
                { value: "1m", label: "1 minute" },
                { value: "5m", label: "5 minutes" },
                {
                  value: "15m",
                  label: "15 minutes",
                  disabled: periodMinutes <= 15,
                },
              ]}
            />
          </div>
          {showComponentFilters && (
            <>
              <Select
                label="Component namespace"
                placeholder="All component namespaces"
                clearable
                value={componentNamespace}
                onChange={(value) => {
                  const availableTypes = value
                    ? (componentsByNamespace[value] ?? [])
                    : [...new Set(Object.values(componentsByNamespace).flat())];
                  patchParams({
                    "metrics.componentNamespace": value,
                    "metrics.componentType":
                      componentType && availableTypes.includes(componentType)
                        ? componentType
                        : null,
                  });
                }}
                data={[
                  { value: "octelium", label: "Core" },
                  { value: "octeliumee", label: "Octelium Enterprise" },
                  { value: "cordium", label: "Cordium" },
                ]}
              />
              <Select
                label="Component type"
                placeholder={
                  componentNamespace
                    ? "All types in this namespace"
                    : "All component types"
                }
                clearable
                searchable
                value={componentType}
                onChange={(value) =>
                  patchParams({ "metrics.componentType": value })
                }
                data={componentOptions}
              />
            </>
          )}
          {showServiceFilter && (
            <SelectResource
              api="core"
              kind="Service"
              label="Vigil service"
              clearable
              defaultValue={serviceName}
              onChange={(item) =>
                patchParams({
                  "metrics.service": item?.metadata?.name ?? null,
                })
              }
            />
          )}
        </div>
      </header>

      <div className="overflow-x-auto pb-1">
        <SegmentedControl
          value={view}
          onChange={(value) =>
            patchParams({
              "metrics.view": value === "overview" ? null : value,
            })
          }
          data={[
            { value: "overview", label: "Overview" },
            { value: "traffic", label: "Services" },
            { value: "octovigil", label: "Octovigil" },
            { value: "rscserver", label: "Resource Server" },
            { value: "ingress", label: "Ingress" },
            { value: "components", label: "Components" },
          ]}
        />
      </div>

      {view === "overview" && (
        <>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <MetricStat
              title="Request rate"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="requests/s"
              icon={<Activity size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={activeComponent}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Active requests"
              metric="req.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              unit="requests"
              icon={<Gauge size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={activeComponent}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Authorization p95"
              metric="authorization.req.duration"
              operation={histogramOp(
                HistogramOperation_Function.QUANTILE,
                [0.95],
              )}
              unit="us"
              icon={<ShieldCheck size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={octovigil}
              autoRefresh={refresh}
            />
            <MetricStat
              title="CPU usage"
              metric="process.cpu.seconds"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="cores"
              icon={<Cpu size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={activeComponent}
              autoRefresh={refresh}
            />
          </div>
          <div className="grid gap-4 xl:grid-cols-2">
            <MetricChart
              title="Request rate by component"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              groupBy={[
                "octelium.component.namespace",
                "octelium.component.type",
              ]}
              limitSeries={20}
              {...shared}
            />
            <MetricChart
              title="Active requests by component"
              unit="requests"
              metric="req.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              groupBy={[
                "octelium.component.namespace",
                "octelium.component.type",
              ]}
              limitSeries={20}
              {...shared}
            />
            <MetricChart
              title="CPU usage by component"
              unit="cores"
              metric="process.cpu.seconds"
              operation={counterOp(CounterOperation_Function.RATE)}
              groupBy={[
                "octelium.component.namespace",
                "octelium.component.type",
              ]}
              limitSeries={20}
              {...shared}
            />
            <MetricChart
              title="Heap allocation by component"
              unit="bytes"
              metric="process.mem.heap_alloc"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              groupBy={[
                "octelium.component.namespace",
                "octelium.component.type",
              ]}
              limitSeries={20}
              {...shared}
            />
          </div>
        </>
      )}

      {view === "traffic" && (
        <>
          <div className="flex items-center gap-2 rounded-xl border border-blue-100 bg-blue-50/60 px-3.5 py-3 text-xs font-semibold text-blue-800">
            <Waypoints size={15} />
            Vigil traffic
            {serviceName ? ` for ${serviceName}` : " across all services"}
          </div>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <MetricStat
              title="Request rate"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="requests/s"
              icon={<Activity size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={vigil}
              filters={serviceFilters}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Active requests"
              metric="req.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              unit="requests"
              icon={<Gauge size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={vigil}
              filters={serviceFilters}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Allowed rate"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="requests/s"
              icon={<ShieldCheck size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={vigil}
              filters={allowedFilters}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Denied rate"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="requests/s"
              icon={<ShieldX size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={vigil}
              filters={deniedFilters}
              autoRefresh={refresh}
            />
          </div>
          <div className="grid gap-4 xl:grid-cols-2">
            <MetricChart
              title="Request rate"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={vigil}
              filters={serviceFilters}
              {...shared}
            />
            <MetricChart
              title="Active requests"
              unit="requests"
              metric="req.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              component={vigil}
              filters={serviceFilters}
              {...shared}
            />
            <MetricChart
              title="Request latency"
              unit="ms"
              metric="req.duration"
              operation={histogramOp(
                HistogramOperation_Function.QUANTILE,
                [0.5, 0.95, 0.99],
              )}
              component={vigil}
              filters={serviceFilters}
              limitSeries={6}
              {...shared}
            />
            <MetricChart
              title="Allowed and denied requests"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={vigil}
              filters={serviceFilters}
              groupBy={["state"]}
              limitSeries={3}
              {...shared}
            />
            <MetricChart
              title="Denied requests by reason"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={vigil}
              filters={deniedFilters}
              groupBy={["reason"]}
              limitSeries={10}
              {...shared}
            />
            {!serviceName && (
              <MetricChart
                title="Request rate by service"
                unit="requests/s"
                metric="req.total"
                operation={counterOp(CounterOperation_Function.RATE)}
                component={vigil}
                groupBy={["octelium.vigil.svc.name"]}
                limitSeries={10}
                {...shared}
              />
            )}
            <MetricChart
              title="Request rate by region"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={vigil}
              filters={serviceFilters}
              groupBy={["octelium.vigil.svc.region.name"]}
              limitSeries={10}
              {...shared}
            />
            <MetricChart
              title="Request rate by service mode"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={vigil}
              filters={serviceFilters}
              groupBy={["octelium.vigil.svc.mode"]}
              limitSeries={10}
              {...shared}
            />
          </div>
          {!serviceName && (
            <div className="flex justify-center">
              <SegmentedControl
                value={trafficDetail}
                onChange={(value) =>
                  patchParams({
                    "metrics.trafficDetail":
                      value === "decisions" ? null : value,
                  })
                }
                data={[
                  { value: "decisions", label: "Decisions" },
                  { value: "streams", label: "Connections" },
                  { value: "http", label: "HTTP" },
                  { value: "dns", label: "DNS" },
                ]}
              />
            </div>
          )}
          {effectiveTrafficDetail === "streams" && (
            <section>
              <div className="mb-1 text-sm font-bold text-slate-800">
                Connection throughput
              </div>
              <p className="mb-2 text-xs font-medium text-slate-500">
                Downstream traffic emitted by TCP, UDP, SSH, PostgreSQL, MySQL,
                and SOCKS5 Services.
              </p>
              <div className="grid gap-4 xl:grid-cols-2">
                <MetricChart
                  title="Bytes received from clients"
                  unit="bytes/s"
                  metric="req.bytes_received"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={vigil}
                  filters={serviceFilters}
                  groupBy={
                    serviceName ? undefined : ["octelium.vigil.svc.name"]
                  }
                  limitSeries={10}
                  {...shared}
                />
                <MetricChart
                  title="Bytes sent to clients"
                  unit="bytes/s"
                  metric="req.bytes_sent"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={vigil}
                  filters={serviceFilters}
                  groupBy={
                    serviceName ? undefined : ["octelium.vigil.svc.name"]
                  }
                  limitSeries={10}
                  {...shared}
                />
              </div>
            </section>
          )}
          {effectiveTrafficDetail === "http" && (
            <section>
              <div className="mb-1 text-sm font-bold text-slate-800">
                HTTP details
              </div>
              <p className="mb-2 text-xs font-medium text-slate-500">
                Available for HTTP, Web, gRPC, Kubernetes, and RDP Web traffic
                handled by the HTTP gateway.
              </p>
              <div className="grid gap-4 xl:grid-cols-2">
                <MetricChart
                  title="HTTP requests by method"
                  unit="requests/s"
                  metric="req.total"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={vigil}
                  filters={serviceFilters}
                  groupBy={["req.http.method"]}
                  limitSeries={10}
                  {...shared}
                />
                <MetricChart
                  title="HTTP requests by status class"
                  unit="requests/s"
                  metric="req.total"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={vigil}
                  filters={serviceFilters}
                  groupBy={["req.http.status"]}
                  limitSeries={6}
                  {...shared}
                />
              </div>
            </section>
          )}
          {effectiveTrafficDetail === "dns" && (
            <section>
              <div className="mb-1 text-sm font-bold text-slate-800">
                DNS details
              </div>
              <p className="mb-2 text-xs font-medium text-slate-500">
                Query and response characteristics emitted by DNS-mode Vigil
                instances.
              </p>
              <div className="grid gap-4 xl:grid-cols-2">
                <MetricChart
                  title="DNS requests by query type"
                  unit="requests/s"
                  metric="req.total"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={vigil}
                  filters={serviceFilters}
                  groupBy={["qtype"]}
                  limitSeries={12}
                  {...shared}
                />
                <MetricChart
                  title="DNS requests by response class"
                  unit="requests/s"
                  metric="req.total"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={vigil}
                  filters={serviceFilters}
                  groupBy={["rcode_class"]}
                  limitSeries={10}
                  {...shared}
                />
              </div>
            </section>
          )}
        </>
      )}

      {view === "octovigil" && (
        <>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <MetricStat
              title="Authorization rate"
              metric="authorization.req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="requests/s"
              icon={<ShieldCheck size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={octovigil}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Active authorizations"
              metric="authorization.req.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              unit="requests"
              icon={<Activity size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={octovigil}
              autoRefresh={refresh}
            />
            <MetricStat
              title="p95 latency"
              metric="authorization.req.duration"
              operation={histogramOp(
                HistogramOperation_Function.QUANTILE,
                [0.95],
              )}
              unit="us"
              icon={<Clock3 size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={octovigil}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Decisions in range"
              metric="authorization.req.total"
              operation={counterOp(CounterOperation_Function.INCREASE)}
              unit="requests"
              icon={<ServerCog size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={octovigil}
              autoRefresh={refresh}
            />
          </div>
          <div className="grid gap-4 xl:grid-cols-2">
            <MetricChart
              title="Authorization rate"
              unit="requests/s"
              metric="authorization.req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={octovigil}
              {...shared}
            />
            <MetricChart
              title="Active authorization requests"
              unit="requests"
              metric="authorization.req.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              component={octovigil}
              {...shared}
            />
            <MetricChart
              title="Authorization latency"
              unit="us"
              metric="authorization.req.duration"
              operation={histogramOp(
                HistogramOperation_Function.QUANTILE,
                [0.5, 0.75, 0.95, 0.99],
              )}
              component={octovigil}
              limitSeries={6}
              {...shared}
            />
            <MetricChart
              title="Authorization rate by replica"
              unit="requests/s"
              metric="authorization.req.total"
              kind={MetricDescriptor_Kind.COUNTER}
              operation={counterOp(CounterOperation_Function.RATE)}
              component={octovigil}
              groupBy={["octelium.component.name"]}
              limitSeries={10}
              {...shared}
            />
            <MetricChart
              title="Authorization decisions"
              unit="requests/s"
              metric="authorization.req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={octovigil}
              groupBy={["req.authorized"]}
              limitSeries={3}
              {...shared}
            />
            <MetricChart
              title="Authorization rate by service"
              unit="requests/s"
              metric="authorization.req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={octovigil}
              groupBy={["service"]}
              limitSeries={10}
              {...shared}
            />
            <MetricChart
              title="Authorization rate by namespace"
              unit="requests/s"
              metric="authorization.req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={octovigil}
              groupBy={["namespace"]}
              limitSeries={10}
              {...shared}
            />
            <MetricChart
              title="Authorization errors"
              unit="requests/s"
              metric="authorization.req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={octovigil}
              filters={[eqBoolFilter("req.error", true)]}
              {...shared}
            />
          </div>
        </>
      )}

      {view === "rscserver" && (
        <>
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-slate-200/80 bg-white p-3.5">
            <div>
              <div className="text-sm font-bold text-slate-800">
                Resource Server requests
              </div>
              <div className="mt-1 text-xs font-medium text-slate-500">
                Cluster resource API operations across all component namespaces
              </div>
            </div>
            <SegmentedControl
              value={resourceOperation}
              onChange={(value) =>
                patchParams({
                  "metrics.operation": value === "all" ? null : value,
                })
              }
              data={[
                { value: "all", label: "All" },
                { value: "get", label: "Get" },
                { value: "list", label: "List" },
                { value: "create", label: "Create" },
                { value: "update", label: "Update" },
                { value: "delete", label: "Delete" },
              ]}
            />
          </div>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <MetricStat
              title="Request rate"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="requests/s"
              icon={<Activity size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={rscserver}
              filters={resourceFilters}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Active requests"
              metric="req.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              unit="requests"
              icon={<Gauge size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={rscserver}
              autoRefresh={refresh}
            />
            <MetricStat
              title="p95 latency"
              metric="req.duration"
              operation={histogramOp(
                HistogramOperation_Function.QUANTILE,
                [0.95],
              )}
              unit="us"
              icon={<Clock3 size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={rscserver}
              filters={resourceFilters}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Error rate"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              unit="requests/s"
              icon={<TriangleAlert size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={rscserver}
              filters={[
                ...(resourceFilters ?? []),
                eqBoolFilter("error", true),
              ]}
              autoRefresh={refresh}
            />
          </div>
          <div className="grid gap-4 xl:grid-cols-2">
            <MetricChart
              title="Resource API request rate"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={rscserver}
              filters={resourceFilters}
              groupBy={[
                "octelium.component.namespace",
                "octelium.component.name",
              ]}
              limitSeries={12}
              {...shared}
            />
            <MetricChart
              title="Resource API latency"
              unit="us"
              metric="req.duration"
              operation={histogramOp(
                HistogramOperation_Function.QUANTILE,
                [0.5, 0.95, 0.99],
              )}
              component={rscserver}
              filters={resourceFilters}
              limitSeries={6}
              {...shared}
            />
            <MetricChart
              title="Operations"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={rscserver}
              groupBy={["op"]}
              limitSeries={8}
              {...shared}
            />
            <MetricChart
              title="Requests by resource kind"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={rscserver}
              filters={resourceFilters}
              groupBy={["api", "kind"]}
              limitSeries={16}
              {...shared}
            />
            <MetricChart
              title="Errors by operation"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={rscserver}
              filters={[eqBoolFilter("error", true)]}
              groupBy={["op"]}
              limitSeries={8}
              {...shared}
            />
            <MetricChart
              title="Requests by API version"
              unit="requests/s"
              metric="req.total"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={rscserver}
              filters={resourceFilters}
              groupBy={["api", "version"]}
              limitSeries={12}
              {...shared}
            />
          </div>
        </>
      )}

      {view === "ingress" && (
        <>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <MetricStat
              title="Active xDS streams"
              metric="xds.stream.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              unit="streams"
              icon={<Waypoints size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={ingress}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Snapshot age"
              metric="snapshot.age"
              operation={gaugeOp(GaugeOperation_Function.MAX)}
              unit="seconds"
              icon={<Clock3 size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={ingress}
              autoRefresh={refresh}
            />
            <MetricStat
              title="Unusable certificates"
              metric="cert.unusable"
              operation={gaugeOp(GaugeOperation_Function.MAX)}
              unit="certificates"
              icon={<ShieldX size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={ingress}
              autoRefresh={refresh}
            />
            <MetricStat
              title="xDS rejections in range"
              metric="xds.response.total"
              operation={counterOp(CounterOperation_Function.INCREASE)}
              unit="responses"
              icon={<TriangleAlert size={16} />}
              lookbackSeconds={lookbackSeconds}
              step={step}
              component={ingress}
              filters={[eqBoolFilter("error", true)]}
              autoRefresh={refresh}
            />
          </div>
          <div className="grid gap-4 xl:grid-cols-2">
            <MetricChart
              title="Envoy snapshots"
              unit="snapshots"
              metric="snapshot.total"
              operation={counterOp(CounterOperation_Function.INCREASE)}
              component={ingress}
              groupBy={["error"]}
              limitSeries={3}
              {...shared}
            />
            <MetricChart
              title="Snapshot duration"
              unit="ms"
              metric="snapshot.duration"
              operation={histogramOp(
                HistogramOperation_Function.QUANTILE,
                [0.5, 0.95, 0.99],
              )}
              component={ingress}
              limitSeries={6}
              {...shared}
            />
            <MetricChart
              title="Snapshot age by replica"
              unit="seconds"
              metric="snapshot.age"
              operation={gaugeOp(GaugeOperation_Function.MAX)}
              component={ingress}
              groupBy={["octelium.component.uid"]}
              limitSeries={10}
              {...shared}
            />
            <MetricChart
              title="Unusable TLS certificates"
              unit="certificates"
              metric="cert.unusable"
              operation={gaugeOp(GaugeOperation_Function.MAX)}
              component={ingress}
              {...shared}
            />
            <MetricChart
              title="Active xDS streams by type"
              unit="streams"
              metric="xds.stream.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              component={ingress}
              groupBy={["type"]}
              limitSeries={8}
              {...shared}
            />
            <MetricChart
              title="Active xDS streams by replica"
              unit="streams"
              metric="xds.stream.active"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              component={ingress}
              groupBy={["octelium.component.uid"]}
              limitSeries={10}
              {...shared}
            />
            <MetricChart
              title="xDS responses by type"
              unit="responses"
              metric="xds.response.total"
              operation={counterOp(CounterOperation_Function.INCREASE)}
              component={ingress}
              groupBy={["type"]}
              limitSeries={8}
              {...shared}
            />
            <MetricChart
              title="Rejected xDS responses by type"
              unit="responses"
              metric="xds.response.total"
              operation={counterOp(CounterOperation_Function.INCREASE)}
              component={ingress}
              filters={[eqBoolFilter("error", true)]}
              groupBy={["type"]}
              limitSeries={8}
              {...shared}
            />
          </div>
        </>
      )}

      {view === "components" && (
        <>
          <div className="grid gap-4 xl:grid-cols-2">
            <MetricChart
              title="CPU usage"
              unit="cores"
              metric="process.cpu.seconds"
              operation={counterOp(CounterOperation_Function.RATE)}
              component={activeComponent}
              groupBy={
                componentType
                  ? ["octelium.component.name"]
                  : ["octelium.component.namespace", "octelium.component.type"]
              }
              limitSeries={20}
              {...shared}
            />
            <MetricChart
              title="Heap allocated"
              unit="bytes"
              metric="process.mem.heap_alloc"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              component={activeComponent}
              groupBy={
                componentType
                  ? ["octelium.component.name"]
                  : ["octelium.component.namespace", "octelium.component.type"]
              }
              limitSeries={20}
              {...shared}
            />
            <MetricChart
              title="Total runtime memory"
              unit="bytes"
              metric="process.mem.total"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              component={activeComponent}
              groupBy={
                componentType
                  ? ["octelium.component.name"]
                  : ["octelium.component.namespace", "octelium.component.type"]
              }
              limitSeries={20}
              {...shared}
            />
            <MetricChart
              title="Goroutines"
              unit="goroutines"
              metric="process.goroutines"
              operation={gaugeOp(GaugeOperation_Function.LAST)}
              component={activeComponent}
              groupBy={
                componentType
                  ? ["octelium.component.name"]
                  : ["octelium.component.namespace", "octelium.component.type"]
              }
              limitSeries={20}
              {...shared}
            />
          </div>
          <section className="rounded-xl border border-slate-200/80 bg-white p-4">
            <button
              type="button"
              className="flex w-full items-center justify-between text-left text-sm font-bold text-slate-800"
              aria-expanded={runtimeExpanded}
              onClick={() => setRuntimeExpanded((value) => !value)}
            >
              Runtime details
              <ChevronDown
                size={16}
                className={`transition-transform duration-200 ${runtimeExpanded ? "rotate-180" : ""}`}
              />
            </button>
            {runtimeExpanded && (
              <div className="mt-3 grid gap-4 border-t border-slate-100 pt-3 xl:grid-cols-2">
                <MetricChart
                  title="Stack memory"
                  unit="bytes"
                  metric="process.mem.stacks"
                  operation={gaugeOp(GaugeOperation_Function.LAST)}
                  component={activeComponent}
                  groupBy={
                    componentType
                      ? ["octelium.component.name"]
                      : [
                          "octelium.component.namespace",
                          "octelium.component.type",
                        ]
                  }
                  limitSeries={20}
                  {...shared}
                />
                <MetricChart
                  title="GC cycles"
                  unit="gc-cycles/s"
                  metric="process.gc.cycles"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={activeComponent}
                  groupBy={
                    componentType
                      ? ["octelium.component.name"]
                      : [
                          "octelium.component.namespace",
                          "octelium.component.type",
                        ]
                  }
                  limitSeries={20}
                  {...shared}
                />
                <MetricChart
                  title="GC heap goal"
                  unit="bytes"
                  metric="process.gc.heap_goal"
                  operation={gaugeOp(GaugeOperation_Function.LAST)}
                  component={activeComponent}
                  groupBy={
                    componentType
                      ? ["octelium.component.name"]
                      : [
                          "octelium.component.namespace",
                          "octelium.component.type",
                        ]
                  }
                  limitSeries={20}
                  {...shared}
                />
                <MetricChart
                  title="GC CPU usage"
                  unit="cores"
                  metric="process.cpu.gc_seconds"
                  operation={counterOp(CounterOperation_Function.RATE)}
                  component={activeComponent}
                  groupBy={
                    componentType
                      ? ["octelium.component.name"]
                      : [
                          "octelium.component.namespace",
                          "octelium.component.type",
                        ]
                  }
                  limitSeries={20}
                  {...shared}
                />
              </div>
            )}
          </section>
        </>
      )}
    </div>
  );
};

export default Metrics;
