import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));

const decision = (service, mode, value, decision, reason) => ({
  name: "octelium.access.decisions",
  value,
  labels: {
    "octelium.service.name": service,
    "octelium.namespace.name": service.split(".")[1],
    "octelium.service.mode": mode,
    "octelium.decision": decision,
    ...(reason ? { "octelium.reason": reason } : {}),
  },
});

const DECISIONS = [
  decision("web.production", "WEB", 900, "ALLOWED"),
  decision("web.production", "WEB", 60, "DENIED", "NO_POLICY_MATCH"),
  decision("web.production", "WEB", 500, "DENIED", "UNAUTHENTICATED"),
  decision("ssh.production", "SSH", 1000, "ALLOWED"),
  decision("ssh.production", "SSH", 40, "DENIED", "POLICY_MATCH"),
  decision("ssh.production", "SSH", 7, "DENIED", "AUTHORIZATION_UNAVAILABLE"),
  decision("db.staging", "POSTGRES", 10, "ALLOWED"),
  decision("db.staging", "POSTGRES", 90, "DENIED", "POLICY_MATCH"),
];

const inProduction = { "octelium.namespace.name": "production" };
const web = { "octelium.service.name": "web.production", ...inProduction };

describe("Metrics pages", () => {
  let cacheDir;
  let server;
  let browser;
  let context;
  let page;
  let origin;
  let errors;

  before(async () => {
    cacheDir = await mkdtemp(join(root, "node_modules/.vite-metrics-"));
    server = await createServer({
      root,
      cacheDir,
      server: { host: "127.0.0.1", port: 0, watch: null },
    });
    await server.listen();
    origin = server.resolvedUrls.local[0];
    browser = await chromium.launch();
  });

  after(async () => {
    await browser?.close();
    await server?.close();
    if (cacheDir) await rm(cacheDir, { recursive: true, force: true });
  });

  beforeEach(async () => {
    context = await browser.newContext({
      timezoneId: "UTC",
      viewport: { width: 1440, height: 900 },
    });
    page = await context.newPage();
    page.setDefaultTimeout(30_000);
    errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
  });

  afterEach(async () => {
    await context?.close();
    assert.deepEqual(errors, []);
  });

  const settled = () =>
    page.waitForFunction(
      () => window.metricsPages.queryClient.isFetching() === 0,
    );
  const load = async (path, samples = [], extra = {}) => {
    await page.goto(
      `${origin}tests/fixtures/metricsPages.html?${new URLSearchParams({ path, samples: JSON.stringify(samples), ...extra })}`,
    );
    await page.waitForFunction(() => window.metricsPages?.requests.length > 0);
    await settled();
  };
  const tall = () => page.setViewportSize({ width: 1440, height: 5000 });
  const value = (label) =>
    page
      .locator(`[data-agent-label="${label}"]`)
      .first()
      .getAttribute("data-agent-value");
  const tile = (label) =>
    page
      .locator("[data-agent-label]")
      .filter({
        has: page.getByText(label, { exact: true }),
      })
      .first();
  const waitForRoute = (route) =>
    page.waitForFunction(
      (route) => document.querySelector("[data-route]").textContent === route,
      route,
    );
  const requestsFor = (name) =>
    page.evaluate(
      (name) =>
        window.metricsPages.requests
          .filter((request) => request.metric.selector.name === name)
          .map((request) => ({
            groupBy: request.groupBy,
            limit: request.limitSeries,
            order: request.seriesOrder,
            hasStep: !!request.step,
          })),
      name,
    );
  const rows = () =>
    page
      .locator("tbody tr")
      .evaluateAll((elements) =>
        elements.map((element) =>
          [...element.cells].map((cell) => cell.textContent),
        ),
      );

  it("shows the access decisions first and above the fold", async () => {
    await load("/visibility/metrics", DECISIONS);
    assert.equal(await value("Decisions"), "2,100");
    assert.equal(await value("Denied"), "190");
    assert.equal(await value("Undecided"), "7");
    for (const label of ["Decisions", "Denied", "Undecided", "Latency p95"]) {
      const box = await tile(label).boundingBox();
      assert.ok(box.y + box.height < 450, label);
    }
    const chart = await page
      .getByRole("figure", { name: "Denied, by reason" })
      .boundingBox();
    assert.ok(chart.y + chart.height < 900);

    await tall();
    await page.getByRole("heading", { name: "Upstreams" }).waitFor();
    await settled();
    assert.deepEqual(await page.locator("h2").allTextContents(), [
      "Access decisions",
      "Needs attention",
      "Services",
      "Traffic",
      "Upstreams",
    ]);
  });

  it("separates denied access from access that was refused without a decision", async () => {
    await load("/visibility/metrics", [
      ...DECISIONS,
      decision("web.production", "WEB", 2, "DENIED", "SOME_NEW_REASON"),
      {
        name: "octelium.access.rejections",
        value: 3,
        labels: { ...web, "octelium.reason": "BODY_BUDGET" },
      },
    ]);
    const list = (title) =>
      page
        .getByRole("heading", { name: title, exact: true })
        .locator("xpath=..")
        .locator("li")
        .evaluateAll((elements) =>
          elements.map((element) => [
            element.dataset.agentLabel,
            element.dataset.agentValue,
          ]),
        );
    assert.deepEqual(await list("Why access was denied"), [
      ["Denied by a Policy", "130"],
      ["No Policy allowed it", "60"],
      ["Some new reason", "2"],
    ]);
    assert.deepEqual(await list("Refused without a decision"), [
      ["Not signed in", "500"],
      ["Authorization unavailable", "7"],
      ["Too many large requests", "3"],
    ]);
    const legend = page
      .getByRole("figure", { name: "Denied, by reason" })
      .locator("li");
    assert.deepEqual(await legend.allTextContents(), [
      "Denied by a Policy130",
      "No Policy allowed it60",
      "Other reasons2",
    ]);
  });

  it("orders the Services by the number that is shown", async () => {
    await tall();
    await load("/visibility/metrics?range=60", [
      ...DECISIONS,
      {
        name: "http.server.request.duration",
        labels: { ...web, "octelium.service.mode": "WEB" },
        quantiles: { 0.5: 0.1, 0.95: 0.25, 0.99: 0.5 },
      },
      {
        name: "octelium.access.session.active",
        labels: {
          "octelium.service.name": "ssh.production",
          ...inProduction,
        },
        value: 4,
      },
    ]);
    const table = await rows();
    assert.deepEqual(table, [
      ["ssh.production", "SSH", "1,040", "40", "3.8%", "—", "0", "4"],
      ["web.production", "Web", "960", "60", "6.3%", "250 ms", "0", "—"],
      ["db.staging", "PostgreSQL", "100", "90", "90%", "—", "0", "—"],
    ]);
    await page
      .getByRole("radio", { name: "Most denied" })
      .locator("..")
      .click();
    await page.waitForFunction(() =>
      document.querySelector("tbody tr")?.textContent.startsWith("db.staging"),
    );
    await settled();
    assert.deepEqual(
      (await rows()).map(([name]) => name),
      ["db.staging", "web.production", "ssh.production"],
    );
    await page.getByRole("radio", { name: "Slowest" }).locator("..").click();
    await page.waitForFunction(
      () => document.querySelectorAll("tbody tr").length === 1,
    );
    assert.equal((await rows())[0][0], "web.production");
    await page.getByRole("link", { name: "web.production" }).click();
    await waitForRoute("/core/services/web.production/metrics?range=60");
  });

  it("reports no problems for a healthy Cluster and for one without data", async () => {
    await load("/visibility/metrics", [
      ...DECISIONS.filter((item) => item.value !== 7),
      { name: "octelium.watch.lag", value: 5 },
      { name: "octelium.tunnel.running", value: 1 },
      { name: "octelium.tunnel.key.age", value: 3600 },
      {
        name: "octelium.resolver.queries",
        value: 96,
        labels: {
          "octelium.resolver.source": "UPSTREAM",
          "octelium.dns.response_code": "NOERROR",
        },
      },
      {
        name: "octelium.resolver.queries",
        value: 4,
        labels: {
          "octelium.resolver.source": "UPSTREAM",
          "octelium.dns.response_code": "SERVFAIL",
        },
      },
      {
        name: "octelium.certificate.validity.remaining",
        value: 60 * 86_400,
        labels: { "octelium.certificate.name": "cluster" },
      },
      {
        name: "octelium.telemetry.log.records",
        value: 100,
        labels: { "octelium.outcome": "SUCCESS" },
      },
    ]);
    await page.getByText("No problems found.").waitFor();
    await load("/visibility/metrics", []);
    await page.getByText("There is no data to check yet.").waitFor();
    assert.equal(await page.getByText("No problems found.").count(), 0);
    assert.equal(await page.getByRole("alert").count(), 0);
  });

  it("lists the problems with the critical ones first", async () => {
    await load("/visibility/metrics", [
      ...DECISIONS,
      {
        name: "octelium.certificate.validity.remaining",
        value: 3 * 86_400,
        labels: { "octelium.certificate.name": "ns-default" },
      },
      {
        name: "octelium.tunnel.running",
        value: 0,
        labels: {
          "service.instance.id": "a",
          "octelium.tunnel.type": "WIREGUARD",
        },
      },
      {
        name: "octelium.tunnel.running",
        value: 1,
        labels: {
          "service.instance.id": "b",
          "octelium.tunnel.type": "WIREGUARD",
        },
      },
      {
        name: "octelium.tunnel.operations",
        value: 2,
        labels: {
          "octelium.operation": "RESTORE_FIREWALL",
          "octelium.outcome": "SUCCESS",
        },
      },
      {
        name: "octelium.tunnel.operations",
        value: 90,
        labels: {
          "octelium.operation": "CHECK_FIREWALL",
          "octelium.outcome": "SUCCESS",
        },
      },
      {
        name: "octelium.resolver.queries",
        value: 30,
        labels: {
          "octelium.resolver.source": "UPSTREAM",
          "octelium.dns.response_code": "NOERROR",
        },
      },
      {
        name: "octelium.resolver.queries",
        value: 10,
        labels: {
          "octelium.resolver.source": "UPSTREAM",
          "octelium.dns.response_code": "SERVFAIL",
        },
      },
      {
        name: "octelium.telemetry.log.records",
        value: 12,
        labels: { "octelium.outcome": "FAILURE" },
      },
    ]);
    await page.getByRole("heading", { name: "Needs attention" }).waitFor();
    const items = page
      .getByRole("heading", { name: "Needs attention" })
      .locator("xpath=ancestor::section")
      .locator("[data-agent-label]");
    assert.deepEqual(
      await items.evaluateAll((elements) =>
        elements.map((element) => [
          element.dataset.agentLabel,
          element.dataset.agentValue,
        ]),
      ),
      [
        ["Requests refused without a decision", "7"],
        ["Gateways that accept no tunnels", "1"],
        ["Lost firewall rules on Gateways", "2"],
        ["Lost log records", "12"],
        ["Names that other DNS servers could not resolve", "10"],
        ["Certificates that expire within 14 days", "1"],
      ],
    );
    await page.getByText("ns-default: 3 d left").waitFor();
    await page.getByRole("link", { name: /Gateways that accept/ }).click();
    await waitForRoute("/visibility/metrics/connectivity");
  });

  it("does not claim that everything is fine when checks fail", async () => {
    await load("/visibility/metrics", DECISIONS.slice(0, 2), {
      failing: JSON.stringify(["octelium.watch.lag"]),
    });
    await page.getByText("Some checks could not be made").waitFor();
    assert.match(
      await page.getByRole("alert").textContent(),
      /1 check could not be made/,
    );
    assert.equal(await page.getByText("No problems found.").count(), 0);
  });

  it("explains missing data and recovers from an error", async () => {
    await load("/visibility/metrics", DECISIONS, {
      failing: JSON.stringify(["octelium.access.decisions"]),
    });
    const chart = page.getByRole("figure", { name: "Denied, by reason" });
    await chart.getByText("This chart could not be loaded").waitFor();
    await page.evaluate(() => {
      window.metricsPages.failing.length = 0;
    });
    await chart.getByRole("button", { name: "Try again" }).click();
    await chart.locator("canvas").waitFor();
    await load("/visibility/metrics", []);
    await page
      .getByRole("figure", { name: "Allowed", exact: true })
      .getByText("Not recorded yet")
      .waitFor();
    assert.equal(await value("Decisions"), "—");
  });

  it("shows a chart as a table with the same values", async () => {
    await load("/visibility/metrics?range=30", DECISIONS);
    const chart = page.getByRole("figure", { name: "Denied, by reason" });
    await chart.locator("canvas").waitFor();
    const [option] = await page.evaluate(() =>
      window.metricsPages.options().map((option) => ({
        types: option.series.map((series) => series.type),
        lengths: option.series.map((series) => series.data.length),
        hour: option.xAxis[0].axisLabel.formatter.hour,
      })),
    );
    assert.deepEqual(option, {
      types: ["bar", "bar"],
      lengths: [30, 30],
      hour: "{HH}:{mm}",
    });
    await chart.getByRole("button", { name: /show the table/ }).click();
    const table = chart.getByRole("region", {
      name: "Denied, by reason table",
    });
    assert.deepEqual(await table.locator("th").allTextContents(), [
      "Time",
      "Denied by a Policy",
      "No Policy allowed it",
    ]);
    assert.equal(await table.locator("tbody tr").count(), 30);
    assert.equal(await chart.locator("canvas").count(), 0);
    await chart.getByRole("button", { name: /show the chart/ }).click();
    await chart.locator("canvas").waitFor();
  });

  for (const [mode, headings, tiles] of [
    ["WEB", ["HTTP"], ["Latency p95", "In progress", "Failures"]],
    ["GRPC", ["gRPC"], ["Latency p95", "In progress", "Failures"]],
    ["KUBERNETES", ["Kubernetes API"], ["Latency p95", "In progress"]],
    ["MCP", ["Model Context Protocol"], ["Latency p95", "In progress"]],
    ["LLM", ["Language models"], ["Latency p95", "In progress"]],
    ["SSH", ["SSH"], ["Duration", "Open sessions", "Failures"]],
    ["POSTGRES", ["Database commands"], ["Duration", "Open sessions"]],
    ["MYSQL", ["Database commands"], ["Duration", "Open sessions"]],
    ["DNS", ["DNS"], ["Latency p95", "DNS queries", "Failures"]],
    ["UDP", ["UDP packets"], ["Duration", "Open sessions", "Failures"]],
    ["TCP", [], ["Duration", "Open sessions", "Failures"]],
  ]) {
    it(`shows what matters for a ${mode} Service`, async () => {
      await tall();
      await load("/core/services/web.production/metrics", DECISIONS, { mode });
      await page.getByRole("heading", { name: "Upstreams" }).waitFor();
      await settled();
      assert.deepEqual(await page.locator("h2").allTextContents(), [
        "Access decisions",
        ...headings,
        "Traffic",
        "Upstreams",
      ]);
      assert.equal(await value("Decisions"), "960");
      for (const label of tiles) await tile(label).waitFor();
    });
  }

  it("keeps the HTTP methods as they are sent", async () => {
    await tall();
    await load(
      "/core/services/web.production/metrics",
      ["GET", "POST", "_OTHER"].map((method, index) => ({
        name: "http.server.request.duration",
        value: 30 - index,
        labels: { ...web, "http.request.method": method },
        quantiles: {},
      })),
      { mode: "HTTP" },
    );
    await page.getByRole("heading", { name: "Requests, by method" }).waitFor();
    await settled();
    assert.equal(await value("GET"), "30");
    assert.equal(await value("POST"), "29");
    assert.equal(await value("Other"), "28");
  });

  it("limits a Namespace to its own Services", async () => {
    await tall();
    await load("/core/namespaces/production/metrics", DECISIONS);
    await page.getByRole("heading", { name: "Services" }).waitFor();
    await settled();
    assert.equal(await value("Decisions"), "2,000");
    assert.deepEqual(
      (await rows()).map(([name]) => name),
      ["ssh.production", "web.production"],
    );
  });

  it("groups Services in one query instead of one query per Service", async () => {
    await tall();
    const samples = Array.from({ length: 40 }, (_, index) =>
      decision(`svc${index}.production`, "HTTP", 100 + index, "ALLOWED"),
    );
    await load("/visibility/metrics", samples);
    await page.getByRole("cell", { name: "svc39.production" }).waitFor();
    await settled();
    assert.equal((await rows()).length, 10);
    const requests = await requestsFor("octelium.access.decisions");
    assert.ok(requests.length <= 6);
    const ranking = requests.find((request) => request.limit === 10);
    assert.equal(ranking.hasStep, false);
    assert.equal(ranking.groupBy.length, 3);
  });

  for (const [path, headings] of [
    [
      "identity",
      ["Sign-in attempts", "Identity providers, Sessions and Devices"],
    ],
    [
      "connectivity",
      ["Gateways", "Client connections", "Tunnels", "Private DNS"],
    ],
    ["enforcement", ["Policy decisions", "Freshness"]],
    [
      "platform",
      [
        "Resource server and database",
        "Certificates, License and signing keys",
        "Ingress",
        "Deployment",
        "Secrets, Notifications and Integrations",
      ],
    ],
    [
      "risk",
      [
        "Detections and responses",
        "Risk engine",
        "Access Requests and Devices",
      ],
    ],
    ["logs", ["The way to LogStore", "Storage"]],
  ]) {
    it(`renders the ${path} page without data`, async () => {
      await tall();
      await load(`/visibility/metrics/${path}`);
      const titles = await page.locator("h2").allTextContents();
      for (const heading of headings) assert.ok(titles.includes(heading));
      assert.equal(await page.locator("canvas").count(), 0);
      assert.equal(await page.getByRole("alert").count(), 0);
    });
  }

  it("counts sign-ins without token refreshes", async () => {
    const attempt = (type, outcome, value, reason) => ({
      name: "octelium.authentication.attempts",
      value,
      labels: {
        "octelium.authentication.type": type,
        "octelium.outcome": outcome,
        ...(reason ? { "octelium.reason": reason } : {}),
      },
    });
    await load("/visibility/metrics/identity", [
      attempt("IDENTITY_PROVIDER", "SUCCESS", 50),
      attempt("IDENTITY_PROVIDER", "REJECTED", 8, "USER_NOT_FOUND"),
      attempt("CREDENTIAL", "FAILURE", 2, "INTERNAL_ERROR"),
      attempt("REFRESH_TOKEN", "SUCCESS", 4000),
    ]);
    assert.equal(await value("Sign-ins"), "50");
    assert.equal(await value("Rejected"), "8");
    assert.equal(await value("Failed"), "2");
  });

  it("shows the Detections and how the Cluster responded", async () => {
    const detection = (severity, value) => ({
      name: "octelium.risk.detections",
      value,
      labels: { "octelium.risk.severity": severity },
    });
    const action = (state, value) => ({
      name: "octelium.risk.action.transitions",
      value,
      labels: { "octelium.risk.action.state": state },
    });
    const binding = (validity, value) => ({
      name: "octelium.device.binding.count",
      value,
      labels: { "octelium.device.binding.validity": validity },
    });
    await tall();
    await load("/visibility/metrics/risk", [
      detection("LOW", 12),
      detection("HIGH", 3),
      detection("CRITICAL", 2),
      action("APPLIED", 4),
      action("COMPLETED", 1),
      {
        name: "octelium.risk.action.overdue.count",
        value: 2,
        labels: { "octelium.risk.action.phase": "REVERT" },
      },
      {
        name: "octelium.risk.action.overdue.count",
        value: 0,
        labels: { "octelium.risk.action.phase": "APPLY" },
      },
      {
        name: "octelium.risk.source.lag",
        value: 70,
        labels: { "octelium.log.type": "AUDIT" },
      },
      {
        name: "octelium.risk.source.lag",
        value: 1200,
        labels: { "octelium.log.type": "ACCESS" },
      },
      {
        name: "octelium.risk.response.decisions",
        value: 5,
        labels: { "octelium.reason": "PROTECTED" },
      },
      { name: "octelium.access_request.pending.count", value: 6 },
      {
        name: "octelium.access_request.grant.overdue.count",
        value: 1,
        labels: { "octelium.access_request.phase": "REMOVE" },
      },
      {
        name: "octelium.access_request.grant.overdue.count",
        value: 3,
        labels: { "octelium.access_request.phase": "ACTIVATE" },
      },
      binding("VALID", 90),
      binding("SUSPENDED", 7),
      binding("LOST", 1),
      {
        name: "octelium.device_manager.inventory.age",
        value: 3 * 86_400,
        labels: { "octelium.device_manager.type": "FLEETDM" },
      },
    ]);
    assert.equal(await value("Detections"), "17");
    await page.getByText("5 high or critical").waitFor();
    assert.equal(await value("Applied responses"), "4");
    assert.equal(await value("Late responses"), "2");
    assert.equal(await value("Log delay"), "20 min");
    assert.equal(await value("Pending Requests"), "6");
    assert.equal(await value("Suspended Devices"), "7");
    assert.equal(await value("Protected User"), "5");
    assert.equal(await value("Fleet"), "3 d");
    for (const [label, count] of [
      ["Risk responses that are late", "2"],
      ["Temporary accesses that were not removed", "1"],
      ["Approved access Requests that are not active yet", "3"],
      ["Log types that the risk engine reads late", "1"],
      ["DeviceManagers with an old inventory", "1"],
    ]) {
      assert.equal(await value(label), count, label);
    }
    const legend = page
      .getByRole("figure", { name: "Detections, by severity" })
      .locator("li");
    assert.deepEqual(await legend.allTextContents(), [
      "Low12",
      "High3",
      "Critical2",
    ]);
  });

  it("shows where log records are lost", async () => {
    const records = (name, outcome, value, labels = {}) => ({
      name,
      value,
      labels: { "octelium.outcome": outcome, ...labels },
    });
    await tall();
    await load("/visibility/metrics/logs", [
      records("octelium.log_store.records", "SUCCESS", 990),
      records("octelium.log_store.records", "REJECTED", 7, {
        "octelium.reason": "TOO_LARGE",
      }),
      records("octelium.log_store.records", "FAILURE", 3, {
        "octelium.reason": "STORAGE",
      }),
      records("octelium.telemetry.log.records", "SUCCESS", 1000),
      records("octelium.telemetry.log.records", "FAILURE", 4, {
        "octelium.log.type": "ACCESS",
      }),
      records("octelium.telemetry.pipeline.records", "SUCCESS", 1000),
      records("octelium.telemetry.pipeline.records", "FAILURE", 6, {
        "octelium.telemetry.destination": "SPLUNK",
        "octelium.reason": "QUEUE_FULL",
      }),
      { name: "octelium.audit.pending.count", value: 15 },
      { name: "octelium.log_store.storage.usage", value: 3 * 1024 ** 3 },
      { name: "octelium.log_store.storage.limit", value: 12 * 1024 ** 3 },
      {
        name: "octelium.log_store.trimmed_records",
        value: 11,
        labels: { "octelium.reason": "STORAGE_PRESSURE" },
      },
      {
        name: "octelium.telemetry.pipeline.degraded",
        value: 1,
        labels: { "octelium.reason": "MEMORY_QUEUE" },
      },
      {
        name: "octelium.telemetry.pipeline.degraded",
        value: 0,
        labels: { "octelium.reason": "INTERNAL_ONLY" },
      },
    ]);
    assert.equal(await value("Stored logs"), "990");
    assert.equal(await value("Not stored"), "10");
    assert.equal(await value("Lost in components"), "4");
    assert.equal(await value("Lost in Collector"), "6");
    assert.equal(await value("Waiting AuditLogs"), "15");
    assert.equal(await value("LogStore size"), "3 GiB");
    await page.getByText("25% of the limit").waitFor();
    assert.equal(await value("Too large"), "7");
    assert.equal(await value("Splunk"), "6");
    assert.equal(await value("Queue full"), "6");
    assert.equal(await value("Storage is full"), "11");
    assert.equal(await value("Problems with the Collector configuration"), "1");
    await page.getByText("Records are queued in memory only").waitFor();
  });

  it("lists the License with the certificates that expire first", async () => {
    await tall();
    await load("/visibility/metrics/platform", [
      {
        name: "octelium.certificate.validity.remaining",
        value: 60 * 86_400,
        labels: { "octelium.certificate.name": "cluster" },
      },
      { name: "octelium.license.validity.remaining", value: 20 * 86_400 },
      {
        name: "octelium.certificate.issuances",
        value: 2,
        labels: { "octelium.outcome": "SUCCESS" },
      },
      {
        name: "octelium.notification.deliveries",
        value: 3,
        labels: { "octelium.outcome": "FAILURE" },
      },
    ]);
    assert.deepEqual(await rows(), [
      ["License of the Cluster", "20 d"],
      ["cluster", "60 d"],
    ]);
    assert.equal(await value("License that expires within 30 days"), "1");
    assert.equal(await value("Notifications that were not delivered"), "3");
    await page
      .getByRole("heading", { name: "Issued certificates, by result" })
      .waitFor();
    await load("/visibility/metrics/platform", [
      { name: "octelium.license.validity.remaining", value: 0 },
    ]);
    assert.deepEqual(await rows(), [["License of the Cluster", "Expired"]]);
    await page.getByText("It has expired").waitFor();
  });

  it("shows the directories only when one is used", async () => {
    await tall();
    const directories = page.getByRole("heading", {
      name: "Directories",
      exact: true,
    });
    await load("/visibility/metrics/identity", [
      { name: "octelium.user.count", value: 1 },
    ]);
    assert.equal(await directories.count(), 0);
    await load("/visibility/metrics/identity", [
      {
        name: "octelium.directory.changes",
        value: 8,
        labels: {
          "octelium.operation": "UPDATE",
          "octelium.outcome": "SUCCESS",
        },
      },
      {
        name: "octelium.directory.changes",
        value: 1,
        labels: {
          "octelium.operation": "DEACTIVATE",
          "octelium.outcome": "FAILURE",
        },
      },
    ]);
    await directories.waitFor();
    assert.equal(await value("Deactivate"), "1");
    assert.equal(await value("Directory changes that were not applied"), "1");
    assert.deepEqual(
      await page
        .getByRole("figure", { name: "Applied changes, by type" })
        .locator("li")
        .allTextContents(),
      ["Update8"],
    );
  });

  it("opens one component and returns to the list", async () => {
    const labels = {
      "octelium.component.type": "vigil",
      "octelium.component.namespace": "octelium",
      "service.instance.id": "octelium-vigil-a",
    };
    await load("/visibility/metrics/components", [
      { name: "process.uptime", value: 7200, labels },
      { name: "process.memory.usage", value: 100 * 1024 ** 2, labels },
    ]);
    await page.getByRole("button", { name: /vigil/ }).click();
    await page.getByRole("figure", { name: "Memory", exact: true }).waitFor();
    await waitForRoute(
      "/visibility/metrics/components?component=octelium%2Fvigil",
    );
    await page.getByRole("button", { name: /All components/ }).click();
    await page.getByRole("heading", { name: "Components" }).waitFor();
    await waitForRoute("/visibility/metrics/components");
  });

  it("falls back to the access page for an unknown view", async () => {
    await load("/visibility/metrics/unknown?range=60", DECISIONS);
    await waitForRoute("/visibility/metrics?range=60");
    await page.getByRole("heading", { name: "Access decisions" }).waitFor();
  });

  it("fits a phone without a horizontal scroll bar", async () => {
    await page.setViewportSize({ width: 390, height: 6000 });
    await load("/visibility/metrics", DECISIONS);
    await page.getByRole("heading", { name: "Upstreams" }).waitFor();
    const width = await page
      .locator("section")
      .evaluateAll((elements) =>
        Math.max(
          ...elements.map((element) => element.getBoundingClientRect().right),
        ),
      );
    assert.ok(width <= 390);
  });
});
