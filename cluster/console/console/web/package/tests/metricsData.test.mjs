import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const NOW = Date.parse("2026-12-28T12:03:20Z");
const MINUTE = 60_000;

describe("Metrics data", () => {
  let modules;
  let api;
  let query;
  let format;
  let chart;
  let metrics;
  let modes;
  let core;
  let timestamp;

  before(async () => {
    modules = await createConsoleModules();
    [api, query, format, chart, metrics, modes, core, timestamp] =
      await Promise.all(
        [
          "apis/visibilityv1/metrics/vmetricsv1.ts",
          "components/Metrics/query.ts",
          "components/Metrics/format.ts",
          "components/Metrics/MetricChart.tsx",
          "components/Metrics/metrics.ts",
          "components/Metrics/modes.tsx",
          "apis/corev1/corev1.ts",
          "apis/google/protobuf/timestamp.ts",
        ].map((path) => modules.load(path)),
      );
  });
  after(async () => modules?.close());

  const request = (options, periodMinutes = 360) =>
    query.toMetricRequest(
      {
        metric: metrics.METRICS.accessDecisions,
        operation: "increase",
        ...options,
      },
      periodMinutes,
      NOW,
    );
  const ago = (value) =>
    (NOW - timestamp.Timestamp.toDate(value).getTime()) / MINUTE;
  const data = (series, extra = {}) => ({
    series: series.map((item) => ({
      labels: {},
      ...item,
      points: item.points.map(([at, value, isLowerBound = false]) => ({
        at: at * MINUTE,
        value,
        isLowerBound,
      })),
    })),
    from: 0,
    to: 10 * MINUTE,
    stepMillis: MINUTE,
    isRecorded: true,
    isTruncated: false,
    isOverflowed: false,
    ...extra,
  });
  const toSeries = (value, options = {}) =>
    chart.toChartSeries(value, {
      title: "Example",
      isAdditive: false,
      ...options,
    });

  for (const [window, operation, period, from, to, step] of [
    ["series", "increase", 360, 360, 0, 5],
    [undefined, "increase", 1440, 1440, 0, 15],
    ["total", "increase", 360, 360, 0, undefined],
    ["previous", "increase", 360, 720, 360, undefined],
    ["previous", "increase", 1440, 2879, 1440, undefined],
    ["now", "last", 1440, 5, 0, 1],
    ["now", "rate", 1440, 5, 0, undefined],
  ]) {
    it(`requests the ${window ?? "default"} window for ${operation} over ${period} minutes`, () => {
      const result = request({ window, operation }, period);
      assert.equal(ago(result.timeRange.from), from);
      assert.equal(ago(result.timeRange.to), to);
      assert.equal(result.step?.type.minutes, step);
    });
  }

  it("maps every operation to one function and aggregation", () => {
    const Aggregation = api.QueryMetricsRequest_SeriesAggregation;
    for (const [operation, kind, name, aggregation] of [
      ["increase", "counter", api.CounterOperation_Function.INCREASE, "SUM"],
      ["rate", "counter", api.CounterOperation_Function.RATE, "SUM"],
      ["last", "gauge", api.GaugeOperation_Function.LAST, "SUM"],
      ["average", "gauge", api.GaugeOperation_Function.AVG, "AVG"],
      ["minimum", "gauge", api.GaugeOperation_Function.MIN, "MIN"],
      ["maximum", "gauge", api.GaugeOperation_Function.MAX, "MAX"],
      [
        "observations",
        "histogram",
        api.HistogramOperation_Function.COUNT,
        "MERGE",
      ],
      [
        { quantiles: [0.5, 0.99] },
        "histogram",
        api.HistogramOperation_Function.QUANTILE,
        "MERGE",
      ],
    ]) {
      const result = request({ operation });
      assert.equal(result.operation.type.oneofKind, kind);
      assert.equal(result.operation.type[kind].function, name);
      assert.equal(result.seriesAggregation, Aggregation[aggregation]);
    }
    assert.deepEqual(
      request({ operation: { quantiles: [0.5, 0.99] } }).operation.type
        .histogram.quantiles,
      [0.5, 0.99],
    );
  });

  it("selects one definition and keeps series without the grouped attribute", () => {
    const plain = request({});
    assert.equal(
      plain.metric.selector.name,
      metrics.METRICS.accessDecisions.name,
    );
    assert.equal(plain.metric.kind, api.MetricDescriptor_Kind.COUNTER);
    assert.equal(plain.metric.latest, true);
    assert.equal(plain.metric.unit, "");
    assert.equal(plain.keepMissingGroupBy, false);
    assert.equal(
      plain.seriesOrder,
      api.QueryMetricsRequest_SeriesOrder.SERIES_ORDER_UNSET,
    );
    const grouped = request({
      groupBy: [metrics.ATTR.service],
      isLargestFirst: true,
      limit: 10,
    });
    assert.equal(grouped.keepMissingGroupBy, true);
    assert.equal(grouped.limitSeries, 10);
    assert.equal(
      grouped.seriesOrder,
      api.QueryMetricsRequest_SeriesOrder.LARGEST_FIRST,
    );
  });

  it("reads labels, quantiles and points from the response", () => {
    const at = (minutes) =>
      timestamp.Timestamp.fromDate(new Date(minutes * MINUTE));
    const response = api.QueryMetricsResponse.create({
      truncation: { seriesTruncated: true },
      sourceDescriptor: { attributes: [{ key: "otel.metric.overflow" }] },
      series: [
        {
          quantile: 0.95,
          labels: [
            {
              key: "a",
              value: { value: { oneofKind: "stringValue", stringValue: "x" } },
            },
            {
              key: "b",
              value: { value: { oneofKind: "boolValue", boolValue: true } },
            },
            {
              key: "c",
              value: { value: { oneofKind: "intValue", intValue: 200n } },
            },
          ],
          points: {
            oneofKind: "number",
            number: {
              points: [
                { timestamp: at(2), value: { oneofKind: "asInt", asInt: 7n } },
                {
                  timestamp: at(1),
                  value: { oneofKind: "asDouble", asDouble: 1.5 },
                  isLowerBound: true,
                },
                {
                  timestamp: at(3),
                  value: { oneofKind: "asDouble", asDouble: NaN },
                },
              ],
            },
          },
        },
        { labels: [], points: { oneofKind: "number", number: { points: [] } } },
      ],
    });
    const result = query.toMetricData(response, request({}));
    assert.deepEqual(result.series, [
      {
        labels: { a: "x", b: "true", c: "200" },
        quantile: 0.95,
        points: [
          { at: MINUTE, value: 1.5, isLowerBound: true },
          { at: 2 * MINUTE, value: 7, isLowerBound: false },
        ],
      },
    ]);
    assert.equal(result.stepMillis, 5 * MINUTE);
    assert.equal(result.to, Date.parse("2026-12-28T12:00:00Z"));
    assert.equal(result.from, Date.parse("2026-12-28T06:00:00Z"));
    assert.equal(result.isTruncated, true);
    assert.equal(result.isOverflowed, true);
  });

  it("does not show a stale value as the current one", () => {
    const value = data([
      {
        labels: { a: "old" },
        points: [
          [1, 5],
          [8, 6],
        ],
      },
      { labels: { a: "new" }, points: [[9, 2]] },
      {
        labels: { a: "newest" },
        points: [
          [1, 9],
          [10, 3],
        ],
      },
    ]);
    assert.equal(query.latestValue(value), 5);
    assert.equal(
      query.latestValue(value, (labels) => labels.a === "old"),
      undefined,
    );
    assert.equal(query.latestValue(undefined), undefined);
    assert.equal(query.seriesLatest(value.series[2], value).value, 3);
  });

  it("adds up series by time and by label", () => {
    const value = data([
      {
        labels: { a: "x" },
        points: [
          [1, 5],
          [2, 6],
        ],
      },
      { labels: { a: "y" }, points: [[2, 20]] },
      { labels: { a: "x" }, points: [[1, 1]] },
      { labels: {}, points: [[1, 2]] },
      { labels: { a: "z" }, points: [[1, 0]] },
    ]);
    assert.equal(query.sumBy(value), 34);
    assert.equal(
      query.sumBy(value, (labels) => labels.a === "x"),
      12,
    );
    assert.equal(query.sumBy(undefined), 0);
    assert.deepEqual(query.totalsBy(value, "a"), [
      { key: "y", value: 20 },
      { key: "x", value: 12 },
      { key: "", value: 2 },
    ]);
    assert.deepEqual(
      query.mergeSeries(value).map((point) => point.value),
      [8, 26],
    );
  });

  it("never adds up quantiles of different groups", () => {
    const value = data([
      { labels: { a: "x" }, quantile: 0.95, points: [[1, 5]] },
      { labels: { a: "y" }, quantile: 0.95, points: [[1, 7]] },
    ]);
    assert.deepEqual(
      toSeries(value, { groupBy: "a" }).series.map((item) => [
        item.key,
        item.points,
      ]),
      [
        ["y", [[MINUTE, 7]]],
        ["x", [[MINUTE, 5]]],
      ],
    );
    const quantiles = data([
      { quantile: 0.5, points: [[1, 5]] },
      { quantile: 0.99, points: [[1, 7, true]] },
    ]);
    assert.deepEqual(
      toSeries(quantiles).series.map((item) => [item.name, item.isLowerBound]),
      [
        ["p99", true],
        ["p50", false],
      ],
    );
  });

  it("folds additional bar series into Other and reports hidden lines", () => {
    const value = data(
      Array.from({ length: 11 }, (_, index) => ({
        labels: { a: `model-${index}` },
        points: [[1, index + 1]],
      })),
    );
    const bars = toSeries(value, { groupBy: "a", isAdditive: true });
    assert.equal(bars.series.length, 8);
    assert.equal(bars.hidden, 0);
    assert.equal(bars.series.at(-1).name, "Other");
    assert.deepEqual(bars.series.at(-1).points, [[MINUTE, 1 + 2 + 3 + 4]]);
    const lines = toSeries(value, { groupBy: "a" });
    assert.equal(lines.series.length, 8);
    assert.equal(lines.hidden, 3);
    assert.ok(lines.series.every((item) => item.name !== "Other"));
  });

  it("leaves a gap for missing points and drops empty bar series", () => {
    const value = data([
      {
        labels: { a: "x" },
        points: [
          [1, 5],
          [2, 6],
          [5, 7],
        ],
      },
      { labels: { a: "y" }, points: [[1, 0]] },
    ]);
    const bars = toSeries(value, { groupBy: "a", isAdditive: true });
    assert.deepEqual(
      bars.series.map((item) => item.key),
      ["x"],
    );
    assert.deepEqual(bars.series[0].points, [
      [MINUTE, 5],
      [2 * MINUTE, 6],
      [3 * MINUTE, null],
      [5 * MINUTE, 7],
    ]);
    assert.equal(toSeries(value, { groupBy: "a" }).series.length, 2);
  });

  it("keeps the color of a series when the ranking changes", () => {
    const colors = (x, y) =>
      Object.fromEntries(
        toSeries(
          data([
            { labels: { a: "x" }, points: [[1, x]] },
            { labels: { a: "y" }, points: [[1, y]] },
            { labels: { a: "FAILURE" }, points: [[1, 3]] },
          ]),
          { groupBy: "a" },
        ).series.map((item) => [item.key, item.color]),
      );
    assert.deepEqual(colors(1, 9), colors(9, 1));
    assert.equal(new Set(Object.values(colors(1, 9))).size, 3);
  });

  it("formats durations, sizes and shares", () => {
    for (const [value, expected] of [
      [0, "0 s"],
      [0.00025, "250 µs"],
      [0.0123, "12.3 ms"],
      [1.5, "1.5 s"],
      [600, "10 min"],
      [7_200, "2 h"],
      [9 * 86_400, "9 d"],
      [NaN, "—"],
    ]) {
      assert.equal(format.formatSeconds(value), expected);
    }
    for (const [value, expected] of [
      [512, "512 B"],
      [1_536, "1.5 KiB"],
      [200 * 1024 ** 2, "200 MiB"],
    ]) {
      assert.equal(format.formatBytes(value), expected);
    }
    for (const [value, total, expected] of [
      [0, 0, "0%"],
      [0, 10, "0%"],
      [1, 1_000_000, "<0.01%"],
      [999_999, 1_000_000, ">99.99%"],
      [1, 4, "25%"],
      [10, 10, "100%"],
    ]) {
      assert.equal(format.formatShare(value, total), expected);
    }
  });

  it("uses round axis steps for sizes and long durations", () => {
    assert.equal(format.axisInterval(500, "count"), undefined);
    assert.equal(format.axisInterval(0, "bytes"), undefined);
    assert.equal(format.axisInterval(1.5, "seconds"), undefined);
    assert.equal(format.axisInterval(40 * 60, "seconds"), 10 * 60);
    assert.equal(format.axisInterval(6 * 3_600, "seconds"), 2 * 3_600);
    assert.equal(
      format.axisInterval(300 * 1024 ** 2, "bytes"),
      100 * 1024 ** 2,
    );
  });

  it("labels known values and keeps unknown ones readable", () => {
    for (const [value, expected] of [
      ["", "Not set"],
      ["NO_POLICY_MATCH", "No Policy allowed it"],
      ["QUICV0", "QUIC"],
      ["TOTP", "TOTP"],
      ["SOME_NEW_REASON", "Some new reason"],
      ["pods", "pods"],
    ]) {
      assert.equal(format.humanizeValue(value), expected);
    }
  });

  it("knows which tiles fit every Service mode", () => {
    const Mode = core.Service_Spec_Mode;
    const kinds = Object.fromEntries(
      Object.keys(Mode)
        .filter((key) => Number.isNaN(Number(key)))
        .map((key) => [key, modes.getAccessKind(Mode[key])]),
    );
    for (const key of ["HTTP", "WEB", "GRPC", "KUBERNETES", "MCP", "LLM"]) {
      assert.equal(kinds[key], "requests", key);
    }
    for (const key of ["TCP", "UDP", "SSH", "POSTGRES", "MYSQL"]) {
      assert.equal(kinds[key], "sessions", key);
    }
    assert.equal(kinds.DNS, "queries");
  });

  it("defines every metric once", () => {
    const names = Object.values(metrics.METRICS).map((metric) => metric.name);
    assert.equal(new Set(names).size, names.length);
  });
});
