import "@/index.css";
import "@mantine/core/styles.layer.css";
import { Namespace, Service, Service_Spec_Mode } from "@/apis/corev1/corev1";
import { Timestamp } from "@/apis/google/protobuf/timestamp";
import {
  AttributeFilter,
  AttributeFilter_Operator,
  AttributeValue,
  HistogramOperation_Function,
  QueryMetricsRequest,
  QueryMetricsRequest_SeriesAggregation,
  QueryMetricsRequest_SeriesOrder,
  QueryMetricsResponse,
} from "@/apis/visibilityv1/metrics/vmetricsv1";
import {
  PageHeaderProvider,
  usePageHeaderSetters,
} from "@/components/PageHeader/context";
import { ResourceMetrics } from "@/components/ResourceLayout/ServiceMetricsPage";
import Metrics from "@/pages/visibility/Metrics";
import store from "@/store";
import { getClientVisibilityMetrics } from "@/utils/client";
import { MantineProvider } from "@mantine/core";
import { RpcError } from "@protobuf-ts/runtime-rpc";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import * as echarts from "echarts/core";
import { createRoot } from "react-dom/client";
import { Provider } from "react-redux";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

type Sample = {
  name: string;
  labels?: Record<string, string>;
  value?: number;
  quantiles?: Record<string, number>;
};

const params = new URLSearchParams(window.location.search);
const path = params.get("path") ?? "/visibility/metrics";
const samples: Sample[] = JSON.parse(params.get("samples") ?? "[]");
const failing: string[] = JSON.parse(params.get("failing") ?? "[]");
const requests: QueryMetricsRequest[] = [];
const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});
Object.assign(window, {
  metricsPages: {
    requests,
    queryClient,
    failing,
    options: () =>
      Array.from(document.querySelectorAll(".echarts-for-react")).map(
        (element) =>
          echarts.getInstanceByDom(element as HTMLElement)?.getOption(),
      ),
  },
});

const text = (value?: AttributeValue) =>
  value?.value.oneofKind === "stringValue" ? value.value.stringValue : "";

const matches = (sample: Sample, filter: AttributeFilter) => {
  const value = sample.labels?.[filter.key];
  switch (filter.operator) {
    case AttributeFilter_Operator.IN:
      return value !== undefined && filter.values.map(text).includes(value);
    case AttributeFilter_Operator.NOT_IN:
      return value === undefined || !filter.values.map(text).includes(value);
    default:
      return value === text(filter.value);
  }
};

const combine = (request: QueryMetricsRequest, values: number[]) => {
  switch (request.seriesAggregation) {
    case QueryMetricsRequest_SeriesAggregation.MIN:
      return Math.min(...values);
    case QueryMetricsRequest_SeriesAggregation.MAX:
      return Math.max(...values);
    default:
      return values.reduce((sum, value) => sum + value, 0);
  }
};

const query = (request: QueryMetricsRequest): QueryMetricsResponse => {
  const name =
    request.metric?.selector.oneofKind === "name"
      ? request.metric.selector.name
      : "";
  if (failing.includes(name)) throw new RpcError("Unavailable", "UNAVAILABLE");
  const known = samples.filter((sample) => sample.name === name);
  if (known.length === 0) throw new RpcError("Unknown metric", "NOT_FOUND");

  const from = Timestamp.toDate(request.timeRange!.from!).getTime();
  const to = Timestamp.toDate(request.timeRange!.to!).getTime();
  const step =
    request.step?.type.oneofKind === "minutes"
      ? request.step.type.minutes * 60_000
      : 0;
  const start = step > 0 ? Math.floor(from / step) * step : from;
  const end = step > 0 ? Math.floor(to / step) * step : to;
  const times =
    step > 0
      ? Array.from(
          { length: (end - start) / step },
          (_, index) => start + (index + 1) * step,
        )
      : [to];
  const isIncrease = request.operation?.type.oneofKind === "counter";
  const isObservations =
    request.operation?.type.oneofKind === "histogram" &&
    request.operation.type.histogram.function ===
      HistogramOperation_Function.COUNT;

  const groups = new Map<string, Sample[]>();
  for (const sample of known) {
    if (!request.filters.every((filter) => matches(sample, filter))) continue;
    const key = JSON.stringify(
      request.groupBy.map((label) => sample.labels?.[label] ?? null),
    );
    groups.set(key, [...(groups.get(key) ?? []), sample]);
  }

  const series = [...groups]
    .flatMap(([key, items]) => {
      const labels = (JSON.parse(key) as (string | null)[]).flatMap(
        (value, index) =>
          value === null ? [] : [{ key: request.groupBy[index], value }],
      );
      const quantiles =
        request.operation?.type.oneofKind === "histogram" && !isObservations
          ? request.operation.type.histogram.quantiles
          : [undefined];
      return quantiles.map((quantile) => ({
        labels,
        quantile,
        value: combine(
          request,
          items.map((item) =>
            quantile === undefined
              ? (item.value ?? 0)
              : (item.quantiles?.[String(quantile)] ?? 0),
          ),
        ),
      }));
    })
    .sort((a, b) =>
      request.seriesOrder === QueryMetricsRequest_SeriesOrder.LARGEST_FIRST
        ? b.value - a.value
        : 0,
    )
    .slice(0, request.limitSeries);

  return QueryMetricsResponse.create({
    series: series.map((item) => ({
      quantile: item.quantile,
      labels: item.labels.map((label) => ({
        key: label.key,
        value: {
          value: { oneofKind: "stringValue", stringValue: label.value },
        },
      })),
      points: {
        oneofKind: "number",
        number: {
          points: times.map((at) => ({
            timestamp: Timestamp.fromDate(new Date(at)),
            value: {
              oneofKind: "asDouble",
              asDouble: isIncrease ? item.value / times.length : item.value,
            },
          })),
        },
      },
    })),
  });
};

(Object.getPrototypeOf(getClientVisibilityMetrics()) as any).queryMetrics =
  async (request: QueryMetricsRequest) => {
    requests.push(request);
    return { response: query(request) };
  };

const mode = params.get("mode") as keyof typeof Service_Spec_Mode | null;
const service = Service.create({
  apiVersion: "core/v1",
  kind: "Service",
  metadata: { name: "web.production", uid: "service-uid" },
  spec: { mode: mode ? Service_Spec_Mode[mode] : 0 },
  status: { namespaceRef: { name: "production", uid: "namespace-uid" } },
});
const namespace = Namespace.create({
  apiVersion: "core/v1",
  kind: "Namespace",
  metadata: { name: "production", uid: "namespace-uid" },
});

const Header = () => {
  const { setActions } = usePageHeaderSetters();
  const { pathname, search } = useLocation();
  return (
    <header className="flex h-28 items-end justify-end gap-2">
      <output data-route>{`${pathname}${search}`}</output>
      <div ref={setActions} className="flex gap-2" />
    </header>
  );
};

createRoot(document.getElementById("root")!).render(
  <Provider store={store}>
    <MantineProvider>
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[path]}>
          <PageHeaderProvider>
            <Header />
            <Routes>
              <Route path="/visibility/metrics/:view?" element={<Metrics />} />
              <Route
                path="/core/services/:name/metrics"
                element={<ResourceMetrics resource={service} />}
              />
              <Route
                path="/core/namespaces/:name/metrics"
                element={<ResourceMetrics resource={namespace} />}
              />
              <Route path="*" element={null} />
            </Routes>
          </PageHeaderProvider>
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>
  </Provider>,
);
