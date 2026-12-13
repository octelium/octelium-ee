import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));

describe("Risk Detection rules", () => {
  let modules, risk, rules;
  const spec = (json) => risk.Detection_Spec.fromJson(json);
  const valid = (json) => ({
    severity: "HIGH",
    category: "AUTHENTICATION",
    riskTarget: "USER",
    ...json,
  });

  before(async () => {
    modules = await createConsoleModules();
    [risk, rules] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/Detection/rules.ts"),
    ]);
  });
  after(async () => modules?.close());

  it("accepts the new rule of every kind", () => {
    for (const kind of ["threshold", "newValue", "sequence", "impossibleTravel"]) {
      const value = risk.Detection_Spec.create({
        severity: risk.Severity.HIGH,
        riskTarget: risk.Detection_Spec_RiskTarget.USER,
        type: rules.newRule(kind),
      });
      assert.deepEqual(rules.specIssues(value), [], kind);
    }
  });

  it("asks for a severity and a rule", () => {
    assert.deepEqual(rules.specIssues(risk.Detection_Spec.create()), [
      "Choose the severity of the Signals",
      "Choose what the Detection detects",
    ]);
    assert.deepEqual(rules.specIssues(undefined), ["Configure the Detection"]);
  });

  for (const [name, json, issue] of [
    [
      "a distinct count of a grouping field",
      {
        threshold: {
          groupBy: ["USER"],
          conditions: [{ aggregation: "DISTINCT_COUNT", field: "USER", min: 3 }],
        },
      },
      "Condition 1 cannot count a field that the Events are grouped by",
    ],
    [
      "a count of Events that sets a field",
      {
        threshold: {
          groupBy: ["USER"],
          conditions: [{ aggregation: "COUNT", field: "SERVICE", min: 3 }],
        },
      },
      "Condition 1 counts Events and cannot set a field",
    ],
    [
      "a repeated condition",
      {
        threshold: {
          groupBy: ["USER"],
          conditions: [
            { aggregation: "COUNT", min: 3 },
            { aggregation: "COUNT", min: 9 },
          ],
        },
      },
      "Condition 2 repeats another condition",
    ],
    [
      "a last sequence step that counts several Events",
      {
        sequence: {
          groupBy: ["USER"],
          steps: [
            { filter: { kinds: ["AUTHENTICATION"] }, minCount: 3 },
            { filter: { kinds: ["AUTHENTICATION"] }, minCount: 2 },
          ],
        },
      },
      "The last step must match a single Event",
    ],
    [
      "a sequence step without a condition",
      {
        sequence: {
          groupBy: ["USER"],
          steps: [{ filter: { kinds: ["AUTHENTICATION"] } }, {}],
        },
      },
      "The last step needs at least one condition",
    ],
    [
      "a learned field that is also grouped by",
      { newValue: { groupBy: ["USER", "COUNTRY"], fields: ["COUNTRY"] } },
      "A learned field cannot also be a grouping field",
    ],
    [
      "more active days than the learning period",
      {
        newValue: {
          groupBy: ["USER"],
          fields: ["COUNTRY"],
          learningPeriod: { days: 2 },
          minActiveDays: 3,
        },
      },
      "The active days cannot exceed the days of the learning period",
    ],
    [
      "an impossible travel limited to access logs",
      { filter: { kinds: ["ACCESS"] }, impossibleTravel: {} },
      "The Detection cannot match any log kind",
    ],
    [
      "an impossible travel speed below the minimum",
      { impossibleTravel: { maxSpeedKmh: 50 } },
      "The speed must be between 100 and 20,000 km/h",
    ],
    [
      "an empty exception",
      {
        exceptions: [{}],
        threshold: { groupBy: ["USER"], conditions: [{ aggregation: "COUNT", min: 3 }] },
      },
      "Exception 1 needs at least one condition",
    ],
    [
      "a User risk target without a User or a Session group",
      {
        threshold: {
          groupBy: ["SOURCE_IP"],
          conditions: [{ aggregation: "COUNT", min: 3 }],
        },
      },
      "Group by User or Session to raise the risk of Users",
    ],
    [
      "a Session risk target without a Session group",
      {
        riskTarget: "SESSION",
        threshold: { groupBy: ["USER"], conditions: [{ aggregation: "COUNT", min: 3 }] },
      },
      "Group by Session to raise the risk of Sessions",
    ],
  ]) {
    it(`rejects ${name}`, () => {
      assert.ok(rules.specIssues(spec(valid(json))).includes(issue));
    });
  }

  it("rejects intervals out of range", () => {
    const issues = rules.specIssues(
      spec(
        valid({
          interval: { seconds: 30 },
          suppression: { days: 8 },
          impossibleTravel: {},
        }),
      ),
    );
    assert.equal(issues.length, 2);
    assert.match(issues[0], /^The interval must be between /);
    assert.match(issues[1], /^The suppression must be between 0 and /);
  });

  it("validates the country codes and the networks of a filter", () => {
    const filter = risk.EventFilter.fromJson({
      countries: ["US", "de", "DEU"],
      sourceNetworks: ["10.0.0.0/8", "10.0.0.300", "2001:db8::/129"],
      actions: [""],
    });
    assert.deepEqual(rules.filterIssues(filter, "Exception 2"), [
      "Exception 2 has an empty or too long value in actions",
      "Use two-letter country codes such as US or DE (de, DEU)",
      "Use IP addresses or CIDRs (10.0.0.300, 2001:db8::/129)",
    ]);
  });

  it("accepts IP addresses and CIDRs only", () => {
    for (const value of [
      "10.0.0.0/8",
      "192.168.1.1",
      "0.0.0.0/0",
      "2001:db8::/32",
      "::1",
      "fe80::1/128",
    ]) {
      assert.equal(rules.isValidNetwork(value), true, value);
    }
    for (const value of [
      "",
      "abc",
      "10.0.0.0/33",
      "256.1.1.1",
      "01.2.3.4",
      "10.0.0.0/8/1",
      "10.0.0.0/",
      "2001:db8::/129",
      "10.0.0",
    ]) {
      assert.equal(rules.isValidNetwork(value), false, value);
    }
  });

  it("reads the log kinds that a rule can match", () => {
    const kinds = (json) => rules.getKinds(spec(valid(json)));
    assert.deepEqual(kinds({ threshold: {} }), [
      risk.Event_Kind.ACCESS,
      risk.Event_Kind.AUTHENTICATION,
      risk.Event_Kind.AUDIT,
    ]);
    assert.deepEqual(
      kinds({ filter: { kinds: ["ACCESS", "AUTHENTICATION"] }, impossibleTravel: {} }),
      [risk.Event_Kind.AUTHENTICATION],
    );
    assert.deepEqual(
      kinds({
        sequence: {
          steps: [{ filter: { kinds: ["AUDIT"] } }, { filter: { outcomes: ["DENIED"] } }],
        },
      }),
      [risk.Event_Kind.ACCESS, risk.Event_Kind.AUTHENTICATION, risk.Event_Kind.AUDIT],
    );
    assert.deepEqual(
      kinds({
        filter: { kinds: ["AUDIT"] },
        sequence: { steps: [{ filter: { kinds: ["ACCESS"] } }, { filter: { kinds: ["ACCESS"] } }] },
      }),
      [],
    );
  });

  it("describes the rules of the built-in Detections", () => {
    assert.equal(
      rules.describeRule(
        spec(
          valid({
            sequence: {
              groupBy: ["USER"],
              steps: [{ filter: { kinds: ["AUTHENTICATION"] }, minCount: 5 }, { filter: { kinds: ["AUTHENTICATION"] } }],
              maxSpan: { minutes: 60 },
            },
          }),
        ),
      ),
      "5 Events of the first step, then an Event of the last step for the same User within 1h",
    );
    assert.equal(
      rules.describeRule(
        spec(
          valid({
            interval: { minutes: 10 },
            threshold: {
              groupBy: ["SOURCE_IP"],
              conditions: [{ aggregation: "DISTINCT_COUNT", field: "USER", min: 10 }],
            },
          }),
        ),
      ),
      "At least 10 distinct Users for the same Source IP within 10m",
    );
    assert.equal(
      rules.describeRule(spec(valid({ impossibleTravel: {} }))),
      "Two successful sign-ins of a User more than 500 km apart, faster than 1,000 km/h",
    );
    assert.equal(
      rules.describeRule(spec(valid({ newValue: { groupBy: ["USER"], fields: ["COUNTRY"] } }))),
      "A Country not seen for the same User within the last 14d, once active on 3 days",
    );
    assert.equal(rules.describeRule(undefined), "No rule is configured");
  });

  it("lists the parameters of each rule", () => {
    assert.deepEqual(
      rules.ruleDetails(spec(valid({ impossibleTravel: { maxSpeedKmh: 900 } }))),
      [
        { label: "Faster than", value: "900 km/h" },
        { label: "Farther than", value: "500 km" },
      ],
    );
    assert.deepEqual(
      rules.ruleDetails(
        spec(
          valid({
            threshold: {
              conditions: [
                { aggregation: "COUNT", min: 20 },
                { aggregation: "DISTINCT_COUNT", field: "SERVICE", min: 5 },
              ],
            },
          }),
        ),
      ),
      [{ label: "Conditions", value: "At least 20 Events and 5 distinct Services" }],
    );
    assert.deepEqual(rules.ruleDetails(undefined), []);
  });
});

describe("Risk Response Policy rules", () => {
  let modules, risk, rules, seed;
  const policy = (json) => risk.ResponsePolicy_Spec.fromJson(json);
  const action = (json) => risk.Action_Spec.fromJson(json);

  before(async () => {
    modules = await createConsoleModules();
    [risk, rules, seed] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/ResponsePolicy/rules.ts"),
      modules.load("pages/risk/Action/seed.ts"),
    ]);
  });
  after(async () => modules?.close());

  it("accepts a complete Response Policy", () => {
    assert.deepEqual(
      rules.responsePolicyIssues(
        policy({
          mode: "REQUIRE_APPROVAL",
          trigger: { riskLevel: { entityKind: "USER", minLevel: "HIGH" } },
          excludedGroups: ["sre-oncall"],
          actions: [{ restrictAccess: { duration: { hours: 4 } } }, { revokeSession: {} }],
        }),
      ),
      [],
    );
    assert.deepEqual(
      rules.responsePolicyIssues(
        policy({
          mode: "AUTOMATIC",
          trigger: { signal: { detections: ["impossible-travel"], minSeverity: "HIGH" } },
          actions: [{ revokeSession: {} }],
          maxActionsPerHour: 10000,
        }),
      ),
      [],
    );
  });

  it("asks for a mode, a trigger and an Action", () => {
    assert.deepEqual(rules.responsePolicyIssues(risk.ResponsePolicy_Spec.create()), [
      "Choose a mode",
      "Choose what triggers it",
      "Add at least one Action",
    ]);
  });

  for (const [name, json, issue] of [
    [
      "a Signal trigger without a Detection",
      { trigger: { signal: { minSeverity: "HIGH" } } },
      "Choose at least one Detection",
    ],
    [
      "a Signal trigger with too many Detections",
      {
        trigger: {
          signal: {
            detections: Array.from({ length: 33 }, (_, index) => `detection-${index}`),
            minSeverity: "HIGH",
          },
        },
      },
      "Choose at most 32 Detections",
    ],
    [
      "a risk trigger without a level",
      { trigger: { riskLevel: { entityKind: "SESSION" } } },
      "Choose the risk level that triggers it",
    ],
    [
      "a User trigger with Session Actions only",
      {
        trigger: { riskLevel: { entityKind: "USER", minLevel: "HIGH" } },
        actions: [{ revokeSession: {} }, { requireReauthentication: {} }],
      },
      "A User trigger needs an Action that applies to a User, such as restricting the access",
    ],
    [
      "an Action that names its target",
      {
        trigger: { riskLevel: { entityKind: "USER", minLevel: "HIGH" } },
        actions: [{ user: "alice", restrictAccess: {} }],
      },
      "Action 1 must not set a User or a Session: they come from the match",
    ],
    [
      "too many Actions",
      { actions: Array.from({ length: 9 }, () => ({ restrictAccess: {} })) },
      "Use at most 8 Actions",
    ],
    [
      "too many Actions per hour",
      { maxActionsPerHour: 10001 },
      "Use at most 10,000 Actions per hour",
    ],
    [
      "an empty excluded User",
      { excludedUsers: [""] },
      "The excluded Users have an empty or too long name",
    ],
  ]) {
    it(`rejects ${name}`, () => {
      assert.ok(
        rules.responsePolicyIssues(policy({ mode: "REPORT_ONLY", ...json })).includes(issue),
      );
    });
  }

  it("validates manual Actions", () => {
    assert.deepEqual(rules.actionIssues(action({ user: "alice", restrictAccess: {} }), false), []);
    assert.deepEqual(rules.actionIssues(action({ restrictAccess: {} }), false), [
      "Choose a User or a Session",
    ]);
    assert.deepEqual(rules.actionIssues(action({ user: "alice", revokeSession: {} }), false), [
      "Revoke Session needs a Session",
    ]);
    assert.deepEqual(
      rules.actionIssues(
        action({ user: "alice", restrictAccess: { duration: { seconds: 30 }, services: [""] } }),
        false,
      ),
      [
        "The restriction must be between 1m and 7d",
        "The Services have an empty or too long name",
      ],
    );
    assert.deepEqual(
      rules.actionIssues(action({ session: "alice-laptop", reason: "x".repeat(1025), revokeSession: {} }), false),
      ["The reason of the action must not exceed 1024 characters"],
    );
    assert.deepEqual(rules.actionIssues(action({ user: "alice" }), false), [
      "Choose what the action does",
    ]);
  });

  it("describes the triggers and the Actions", () => {
    assert.equal(
      rules.describeTrigger(policy({ trigger: { riskLevel: { entityKind: "SESSION", minLevel: "CRITICAL" } } })),
      "When the risk of a Session reaches critical",
    );
    assert.equal(
      rules.describeTrigger(policy({ trigger: { signal: { detections: ["a", "b"], minSeverity: "MEDIUM" } } })),
      "When one of 2 Detections raises a medium or more severe Signal",
    );
    assert.equal(rules.describeTrigger(policy({})), "No trigger");
    assert.equal(
      rules.describeAction(action({ restrictAccess: { duration: { hours: 4 }, services: ["payments.production"] } })),
      "Restrict access to payments.production for 4h",
    );
    assert.equal(rules.describeAction(action({ restrictAccess: {} })), "Restrict access to every Service for 1h");
    assert.equal(rules.describeAction(action({ revokeSession: {} })), "Revoke the Session");
  });

  it("names manual Actions after their target", () => {
    const now = Date.UTC(2026, 11, 13, 12);
    const suffix = Math.floor(now / 1000).toString(36);
    assert.equal(seed.manualActionName("alice", now), `alice-${suffix}`);
    assert.equal(seed.manualActionName("Bob.Smith@corp", now), `bob-smith-corp-${suffix}`);
    assert.equal(seed.manualActionName("--", now), `action-${suffix}`);
    assert.equal(seed.manualActionName("a".repeat(60), now), `${"a".repeat(40)}-${suffix}`);
    const yaml = seed.manualActionYAML({ user: "alice", reason: "Case case-alice" });
    assert.match(yaml, /kind: Action/);
    assert.match(yaml, /user: alice/);
    assert.match(yaml, /reason: Case case-alice/);
    assert.match(yaml, /restrictAccess: \{\}/);
  });
});

describe("Risk pages", () => {
  let cacheDir, server, browser, context, page, origin, errors;
  const nesting = /cannot be a descendant of|cannot contain a nested/;

  before(async () => {
    cacheDir = await mkdtemp(join(root, "node_modules/.vite-riskpages-"));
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
      locale: "en-US",
      reducedMotion: "reduce",
      viewport: { width: 1440, height: 1000 },
    });
    page = await context.newPage();
    page.setDefaultTimeout(30_000);
    errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error" && !nesting.test(message.text())) {
        errors.push(message.text());
      }
    });
  });
  afterEach(async () => {
    await context?.close();
    assert.deepEqual(errors, []);
  });

  const open = async (path, extra = {}) => {
    await page.goto(
      `${origin}tests/fixtures/riskPages.html?${new URLSearchParams({ path, ...extra })}`,
    );
  };
  const calls = (method) =>
    page.evaluate(
      (name) => window.riskPages.calls.filter((call) => call.method === name),
      method,
    );
  const waitForCall = async (method) => {
    await page.waitForFunction(
      (name) => window.riskPages.calls.some((call) => call.method === name),
      method,
    );
    return (await calls(method)).at(-1).request;
  };
  const location = () => page.getByTestId("location").textContent();
  const overview = () =>
    page.getByRole("radiogroup", { name: "Overview content" }).waitFor();
  const modal = (title) =>
    page.locator(".mantine-Modal-content").filter({ hasText: title });
  const radio = (group, name) =>
    page.getByRole("radiogroup", { name: group }).getByRole("radio", { name: new RegExp(`^${name}`) });
  const overflow = () =>
    page.evaluate(() => {
      const root =
        document.querySelector("#resource-item-drawer .mantine-Drawer-body") ??
        document.body;
      const right = root.getBoundingClientRect().right + 0.5;
      const scrolls = (element) => {
        for (
          let node = element.parentElement;
          node && node !== root;
          node = node.parentElement
        ) {
          if (["auto", "scroll"].includes(getComputedStyle(node).overflowX))
            return true;
        }
        return false;
      };
      return [...root.querySelectorAll("*")]
        .filter((el) => {
          if (el.ownerSVGElement) return false;
          const rect = el.getBoundingClientRect();
          return rect.width > 0 && rect.right > right && !scrolls(el);
        })
        .map((el) => `${el.tagName}.${el.className}`.slice(0, 80))
        .slice(0, 5);
    });

  for (const [theme, width] of [
    ["light", 1440],
    ["dark", 1440],
    ["light", 390],
    ["dark", 390],
  ]) {
    it(`fits every risk page in the ${theme} theme at ${width}px`, async () => {
      await page.setViewportSize({ width, height: 1000 });
      for (const [path, ready] of [
        ["/risk", () => page.getByText("Raised in the last 24 hours, by severity").waitFor()],
        ["/risk/templates", () => page.getByText("Password spray from a single source").first().waitFor()],
        ["/risk/entities", () => page.getByText("Confirmed phishing victim", { exact: false }).waitFor()],
        ["/risk/detections", () => page.getByText("llm-guardrail-violations").first().waitFor()],
        ["/risk/detections/brute-force-then-success", overview],
        ["/risk/detections/brute-force-then-success/edit", () => page.getByText("What it detects").waitFor()],
        ["/risk/signals/impossible-travel-p9x3m", overview],
        ["/risk/cases/case-alice", overview],
        ["/risk/actions/revoke-on-travel-alice-1", overview],
        ["/risk/responsepolicies/revoke-on-travel/edit", () => page.getByText("Automatic Actions per hour").waitFor()],
        ["/risk/clusterconfig", () => page.getByText("Publish risk levels").waitFor()],
      ]) {
        await open(path, { theme });
        await ready();
        assert.deepEqual(await overflow(), [], path);
        assert.equal(
          await page.evaluate(() => document.documentElement.scrollWidth),
          width,
          path,
        );
      }
    });
  }

  it("summarizes the Signals, the decisions and the log sources", async () => {
    await open("/risk");
    await page.getByText("Raised in the last 24 hours, by severity").waitFor();
    const first = await waitForCall("getSignalSummary");
    const span = (request) => Math.round((Date.now() - Date.parse(request.from)) / 3600_000);
    assert.equal(span(first), 24);
    await page.getByText("1 Detection is failing.").waitFor();
    await page.getByText("The risk is not published to Policies.", { exact: false }).waitFor();
    const stat = (label) =>
      page.getByRole("link", { name: new RegExp(`^${label}`, "i") }).first();
    assert.match(await stat("Open cases").textContent(), /3/);
    assert.match(await stat("To approve").textContent(), /1/);
    assert.match(await stat("High-risk users").textContent(), /2/);
    await page.getByText("Restrict access to payments.production for 4h").waitFor();
    await page.getByText("~1,820 logs").waitFor();
    await page.locator('label:has-text("7 days")').click();
    await page.getByText("Raised in the last 7 days, by severity").waitFor();
    const summaries = await calls("getSignalSummary");
    assert.equal(span(summaries.at(-1).request), 7 * 24);
  });

  it("filters the Signals with the navigation view of high and critical Signals", async () => {
    await open("/risk/signals?severities[]=HIGH&severities[]=CRITICAL");
    await page.getByText("impossible-travel-p9x3m").first().waitFor();
    const request = await waitForCall("listSignal");
    assert.deepEqual(request.severities, ["HIGH", "CRITICAL"]);
    assert.equal(await page.getByText("llm-guardrail-violations-z5v6b").count(), 0);
  });

  it("searches the Detections on the client side", async () => {
    await open("/risk/detections?common.query=travel");
    await page.getByText("impossible-travel").first().waitFor();
    assert.equal(await page.getByText("bulk-deletions").count(), 0);
    const request = await waitForCall("listDetection");
    assert.equal(request.common.itemsPerPage, 100);
  });

  it("creates a Detection from a built-in template", async () => {
    await open("/risk/templates");
    await page
      .getByRole("button", { name: "Create Detection: Password spray from a single source" })
      .click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await location(), "/risk/detections/create");
    assert.equal(await page.getByRole("textbox", { name: /^Name/ }).inputValue(), "password-spray");
    assert.equal(await radio("Rule", "Threshold").getAttribute("aria-checked"), "true");
    await page.getByRole("button", { name: "Create Detection" }).click();
    const request = await waitForCall("createDetection");
    assert.equal(request.metadata.name, "password-spray");
    assert.deepEqual(request.spec.threshold, {
      groupBy: ["SOURCE_IP"],
      conditions: [{ aggregation: "DISTINCT_COUNT", field: "USER", min: "10" }],
    });
    assert.equal(request.spec.severity, "HIGH");
  });

  it("marks the templates of existing Detections and filters them by category", async () => {
    await open("/risk/templates");
    const card = (name) => page.getByRole("button", { name: `Create Detection: ${name}` });
    await card("Impossible travel").waitFor();
    assert.match(await card("Impossible travel").textContent(), /Already created/);
    assert.doesNotMatch(await card("Password spray from a single source").textContent(), /Already created/);
    await page.locator('label:has-text("AI")').first().click();
    await card("Repeated LLM guardrail violations").waitFor();
    assert.equal(await card("Impossible travel").count(), 0);
  });

  it("starts a new Detection from a template or a blank rule", async () => {
    await open("/risk/detections/create");
    await page.getByRole("button", { name: "Use: Impossible travel" }).waitFor();
    await page.getByRole("button", { name: "Sequence", exact: true }).click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await radio("Rule", "Sequence").getAttribute("aria-checked"), "true");
    await page.getByText("First these Events").waitFor();
    await page.getByText("Then this Event").waitFor();
  });

  it("blocks saving until the risk target and the grouping agree", async () => {
    await open("/risk/detections/brute-force-then-success/edit");
    await page.getByText("What it detects").waitFor();
    const save = page.getByRole("button", { name: "Save changes" });
    await radio("Raises the risk of", "Session").click();
    await page.getByText("Group by Session to raise the risk of Sessions").first().waitFor();
    assert.equal(await save.isDisabled(), true);
    await page
      .getByRole("group", { name: /Group by/ })
      .getByRole("button", { name: "Session", exact: true })
      .click();
    await page.getByText("Group by Session to raise the risk of Sessions").first().waitFor({ state: "detached" });
    await save.click();
    const request = await waitForCall("updateDetection");
    assert.equal(request.spec.riskTarget, "SESSION");
    assert.deepEqual(request.spec.sequence.groupBy, ["USER", "SESSION"]);
    assert.deepEqual(request.spec.exceptions, [
      { sourceNetworks: ["10.20.0.0/16"], userTypes: ["WORKLOAD"] },
    ]);
  });

  it("previews the current rule over the chosen time range", async () => {
    await open("/risk/detections/brute-force-then-success/edit", { partial: "true" });
    await page.getByText("What it detects").waitFor();
    await page.locator('label:has-text("7 days")').click();
    await page.getByRole("button", { name: "Run preview" }).click();
    const request = await waitForCall("previewDetection");
    assert.equal(Math.round((Date.now() - Date.parse(request.from)) / 3600_000), 7 * 24);
    assert.equal(request.spec.sequence.steps[0].minCount, 5);
    await page.getByText("3 Signals").waitFor();
    await page.getByText("from 5 matches", { exact: false }).waitFor();
    await page.getByText("Partial result.").waitFor();
    await radio("Severity", "Critical").click();
    await page.getByText("The Detection has changed.").waitFor();
  });

  it("shows the rule, the evaluation state and the failures of a Detection", async () => {
    await open("/risk/detections/bulk-deletions");
    await overview();
    await page.getByText("The evaluation is failing").waitFor();
    await page.getByText('Binder Error: Referenced column "target" not found', { exact: false }).waitFor();
    await page.getByText("At least 20 distinct targets", { exact: false }).first().waitFor();
    assert.equal(
      await page.getByRole("link", { name: /View Signals/ }).getAttribute("href"),
      "/risk/signals?detectionRef.name=bulk-deletions",
    );
  });

  it("dismisses a Signal with a reason", async () => {
    await open("/risk/signals/brute-force-then-success-7k2qd");
    await overview();
    await page.getByRole("button", { name: "Dismiss" }).click();
    const dialog = modal("Dismiss the Signal");
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Known pentest");
    await dialog.getByRole("button", { name: "Dismiss" }).click();
    const request = await waitForCall("dismissSignal");
    assert.equal(request.signalRef.name, "brute-force-then-success-7k2qd");
    assert.equal(request.reason, "Known pentest");
  });

  it("explains that a partial or dismissed Signal does not raise the risk", async () => {
    await open("/risk/signals/impossible-travel-p9x3m");
    await overview();
    await page.getByText("This Signal is reported, but it does not contribute to any risk.").waitFor();
    await page.getByText("Some logs are missing.").waitFor();
    await page.getByText("Singapore").waitFor();
    await open("/risk/signals/bulk-deletions-q1w8e");
    await overview();
    await page.getByText("Dismissed: it no longer contributes to any risk.").waitFor();
    assert.equal(await page.getByRole("button", { name: "Dismiss" }).count(), 0);
  });

  it("resolves a Case and warns that dismissing conclusions dismiss its Signals", async () => {
    await open("/risk/cases/case-alice");
    await overview();
    await page.getByRole("button", { name: "Resolve", exact: true }).click();
    const dialog = modal("Resolve the Case");
    const confirm = dialog.getByRole("button", { name: "Resolve" });
    assert.equal(await confirm.isDisabled(), true);
    await dialog.getByRole("radio", { name: /^False positive/ }).click();
    await dialog.getByText("Every Signal of the Case is dismissed", { exact: false }).waitFor();
    await confirm.click();
    const request = await waitForCall("resolveCase");
    assert.equal(request.caseRef.name, "case-alice");
    assert.equal(request.disposition, "FALSE_POSITIVE");
  });

  it("acknowledges an open Case and reopens a resolved one", async () => {
    await open("/risk/cases/case-alice");
    await overview();
    await page.getByRole("button", { name: "Acknowledge" }).click();
    await modal("Acknowledge").getByRole("button", { name: "Acknowledge" }).click();
    assert.equal((await waitForCall("acknowledgeCase")).caseRef.name, "case-alice");
    await open("/risk/cases/case-bob");
    await overview();
    assert.equal(await page.getByRole("button", { name: "Resolve", exact: true }).count(), 0);
    await page.getByRole("button", { name: "Reopen" }).click();
    await modal("Reopen").getByRole("button", { name: "Reopen" }).click();
    assert.equal((await waitForCall("reopenCase")).caseRef.name, "case-bob");
  });

  it("takes an Action from a Case with the User and the reason filled in", async () => {
    await open("/risk/cases/case-alice");
    await overview();
    await page.getByRole("button", { name: "Take action" }).click();
    await page.getByText("Who the Action applies to.").waitFor();
    assert.equal(await location(), "/risk/actions/create");
    assert.equal(
      await page.getByRole("textbox", { name: /^Reason/ }).inputValue(),
      "Case case-alice",
    );
    assert.match(await page.getByRole("textbox", { name: /^Name/ }).inputValue(), /^alice-/);
    await page.getByRole("button", { name: "Create Action" }).click();
    const request = await waitForCall("createAction");
    assert.equal(request.spec.user, "alice");
    assert.deepEqual(request.spec.restrictAccess, {});
  });

  it("approves a pending Action and reverts an applied one", async () => {
    await open("/risk/actions/restrict-high-risk-alice-1");
    await overview();
    await page.getByRole("button", { name: "Approve" }).click();
    await modal("Approve").getByRole("button", { name: "Approve and apply" }).click();
    assert.equal((await waitForCall("approveAction")).actionRef.name, "restrict-high-risk-alice-1");
    await open("/risk/actions/revoke-on-travel-alice-1");
    await overview();
    await page.getByText("risk-action-revoke-on-travel-alice-1").waitFor();
    await page.getByRole("button", { name: "Revert" }).click();
    const dialog = modal("Revert");
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("False alarm");
    await dialog.getByRole("button", { name: "Revert" }).click();
    const request = await waitForCall("revertAction");
    assert.equal(request.actionRef.name, "revoke-on-travel-alice-1");
    assert.equal(request.reason, "False alarm");
  });

  it("filters the entities at risk and sets and clears manual levels", async () => {
    await open("/risk/entities?entityKind=USER&minLevel=HIGH");
    await page.getByText("Confirmed phishing victim", { exact: false }).waitFor();
    const list = await waitForCall("listEntityRisk");
    assert.equal(list.entityKind, "USER");
    assert.equal(list.minLevel, "HIGH");
    assert.equal(await page.getByRole("link", { name: /carol-cli/ }).count(), 0);

    await page.getByRole("row", { name: /alice/ }).getByRole("button", { name: "Set level" }).click();
    const dialog = modal("Set the risk level");
    const confirm = dialog.getByRole("button", { name: "Set risk level" });
    await dialog.getByRole("radio", { name: /^Critical/ }).click();
    assert.equal(await confirm.isDisabled(), true);
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Phishing");
    await confirm.click();
    const request = await waitForCall("setEntityRisk");
    assert.equal(request.entityRef.kind, "User");
    assert.equal(request.entityRef.name, "alice");
    assert.equal(request.level, "CRITICAL");
    assert.equal(request.reason, "Phishing");

    await page.getByRole("button", { name: "Clear the manual level of dave" }).click();
    await modal("Clear the manual risk level").getByRole("button", { name: "Clear" }).click();
    assert.equal((await waitForCall("clearEntityRisk")).entityRef.name, "dave");
  });

  it("creates a Response Policy from a preset", async () => {
    await open("/risk/responsepolicies/create");
    await page.getByRole("button", { name: /^Revoke critical Sessions/ }).click();
    await page.getByText("Automatic Actions per hour").waitFor();
    await page.getByRole("textbox", { name: /^Name/ }).fill("revoke-critical");
    await page.getByRole("button", { name: "Create ResponsePolicy" }).click();
    const request = await waitForCall("createResponsePolicy");
    assert.equal(request.metadata.name, "revoke-critical");
    assert.equal(request.spec.mode, "AUTOMATIC");
    assert.deepEqual(request.spec.trigger, {
      riskLevel: { entityKind: "SESSION", minLevel: "CRITICAL" },
    });
    assert.deepEqual(request.spec.actions, [{ revokeSession: {} }]);
  });

  it("asks for the Detections of a Signal trigger before saving", async () => {
    await open("/risk/responsepolicies/create");
    await page.getByRole("button", { name: /^React to a Detection/ }).click();
    await page.getByRole("textbox", { name: /^Name/ }).fill("react");
    await page.getByText("Choose at least one Detection").first().waitFor();
    assert.equal(
      await page.getByRole("button", { name: "Create ResponsePolicy" }).isDisabled(),
      true,
    );
  });

  it("publishes the risk from the ClusterConfig", async () => {
    await open("/risk/clusterconfig");
    await page.getByRole("switch", { name: "Publish risk levels" }).click();
    await page.getByText("Policies can deny or step up the access", { exact: false }).waitFor();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateClusterConfig");
    assert.deepEqual(request.spec.publication, { isEnabled: true });
    assert.deepEqual(request.spec.protectedUsers, ["root"]);
  });
});
