import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));

const authentication = (outcome) => ({
  all: { of: [{ kind: "AUTHENTICATION" }, { outcome }] },
});

describe("Risk event filters", () => {
  let modules, risk, filters;
  const parse = (json) => filters.parseFilter(risk.EventFilter.fromJson(json));
  const compile = (node) => {
    const filter = filters.compileFilter(node);
    return filter && risk.EventFilter.toJson(filter);
  };
  const shape = (node) =>
    node.kind === "group"
      ? { [node.op]: node.children.map(shape) }
      : {
          [node.field]: node.values.map(filters.valueText),
          ...(node.negate ? { not: true } : {}),
          ...(node.op !== "exact" ? { op: node.op } : {}),
        };

  before(async () => {
    modules = await createConsoleModules();
    [risk, filters] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/DetectionRule/filter.ts"),
    ]);
  });
  after(async () => modules?.close());

  it("shows the values of the same field as one condition", () => {
    assert.deepEqual(
      shape(
        parse({
          all: {
            of: [
              { kind: "ACCESS" },
              { any: { of: [{ country: "US" }, { country: "DE" }] } },
              { not: { any: { of: [{ reason: { prefix: "Get" } }, { reason: { prefix: "List" } }] } } },
              { any: { of: [{ country: "FR" }, { outcome: "DENIED" }] } },
              { any: { of: [{ reason: { exact: "a" } }, { reason: { prefix: "b" } }] } },
              { any: { of: [{ match: "ctx.a" }, { match: "ctx.b" }] } },
              { not: { match: "ctx.c" } },
            ],
          },
        }),
      ),
      {
        all: [
          { kind: ["Access"] },
          { country: ["US", "DE"] },
          { reason: ["Get", "List"], not: true, op: "prefix" },
          { any: [{ country: ["FR"] }, { outcome: ["Denied"] }] },
          { any: [{ reason: ["a"] }, { reason: ["b"], op: "prefix" }] },
          { any: [{ match: ["ctx.a"] }, { match: ["ctx.b"] }] },
          { match: ["ctx.c"], not: true },
        ],
      },
    );
  });

  for (const json of [
    { kind: "ACCESS" },
    { not: { kind: "ACCESS" } },
    { any: { of: [{ userType: "HUMAN" }, { userType: "WORKLOAD" }] } },
    { not: { any: { of: [{ country: "US" }, { outcome: "DENIED" }] } } },
    { not: { all: { of: [{ country: "US" }, { outcome: "DENIED" }] } } },
    {
      all: {
        of: [
          { mode: "LLM" },
          { code: { min: 500, max: 599 } },
          { asn: "64500" },
          { userRef: { apiVersion: "core/v1", kind: "User", name: "alice", uid: "uid-alice" } },
          { not: { reason: { contains: "/admin" } } },
          { any: { of: [{ flag: "TOOL_ERROR" }, { all: { of: [{ kind: "AUDIT" }, { reason: { suffix: "ED" } }] } }] } },
        ],
      },
    },
    {
      all: {
        of: [
          { kind: "AUDIT" },
          { match: 'ctx.auditLog.entry.method.startsWith("Delete")' },
          { not: { createdAt: { from: "2026-12-01T00:00:00Z", to: "2026-12-02T00:00:00Z" } } },
          { createdAt: { to: "2026-12-03T00:00:00Z" } },
        ],
      },
    },
  ]) {
    it(`keeps ${JSON.stringify(json).slice(0, 60)} unchanged`, () => {
      assert.deepEqual(compile(parse(json)), json);
    });
  }

  it("has no filter without a condition", () => {
    assert.equal(filters.compileFilter(filters.parseFilter(undefined)), undefined);
  });

  it("validates the values of the conditions", () => {
    const filter = risk.EventFilter.fromJson({
      all: {
        of: [
          { country: "US" },
          { country: "de" },
          { any: { of: [{ country: "DEU" }, { sourceNetwork: "10.0.0.300" }] } },
          { sourceNetwork: "10.0.0.0/8" },
          { not: { sourceNetwork: "2001:db8::/129" } },
          { reason: { exact: "" } },
          { code: { min: 10, max: 2 } },
          { createdAt: {} },
          { createdAt: { from: "2026-12-02T00:00:00Z", to: "2026-12-01T00:00:00Z" } },
          { not: { match: "ctx.auditLog.entry.method ==" } },
          { any: {} },
        ],
      },
    });
    assert.deepEqual(filters.filterIssues(filter, "The first step"), [
      "The first step has a condition without a value",
      "The first step has an empty or too long reason",
      "The first step needs a lowest status code below the highest one",
      "The first step needs the start or the end of a time",
      "The first step needs a time that ends after it starts",
      "Complete the log expression of the first step",
      "Use two-letter country codes such as US or DE (de, DEU)",
      "Use IP addresses or CIDRs (10.0.0.300, 2001:db8::/129)",
    ]);
    assert.deepEqual(
      filters.filterIssues(risk.EventFilter.fromJson({ match: `ctx.a == "${"a".repeat(8192)}"` })),
      ["A log expression must not exceed 8,192 bytes"],
    );
    assert.deepEqual(
      filters.filterIssues(
        risk.EventFilter.fromJson({
          all: {
            of: [
              { createdAt: { from: "2026-12-01T00:00:00Z" } },
              { createdAt: { to: "2026-12-01T00:00:00Z" } },
              { match: 'ctx.auditLog.entry.method == "DeleteUser"' },
            ],
          },
        }),
      ),
      [],
    );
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
      assert.equal(filters.isValidNetwork(value), true, value);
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
      assert.equal(filters.isValidNetwork(value), false, value);
    }
  });

  it("builds the exception of a Detection from what it was grouped by", () => {
    const exception = (status) =>
      risk.EventFilter.toJson(
        filters.getExceptionFilter(risk.Detection.fromJson({ status })),
      );
    assert.deepEqual(
      exception({
        groupBy: [
          { field: "USER", value: "alice" },
          { field: "SOURCE_IP", value: "203.0.113.7" },
        ],
        userRef: { uid: "uid-alice", name: "alice" },
        threshold: { count: 3 },
      }),
      {
        all: {
          of: [
            { userRef: { apiVersion: "core/v1", kind: "User", uid: "uid-alice", name: "alice" } },
            { sourceNetwork: "203.0.113.7" },
          ],
        },
      },
    );
    assert.deepEqual(
      exception({
        groupBy: [{ field: "REASON", value: "INVALID_CREDENTIAL" }],
        threshold: { count: 3 },
      }),
      { reason: { exact: "INVALID_CREDENTIAL" } },
    );
    assert.equal(filters.getExceptionFilter(risk.Detection.create()), undefined);
  });

  it("adds an exception to a filter as a negated condition", () => {
    const add = (filter, exception) =>
      risk.EventFilter.toJson(
        filters.addException(filter && risk.EventFilter.fromJson(filter), risk.EventFilter.fromJson(exception)),
      );
    const workload = { userType: "WORKLOAD" };
    assert.deepEqual(add(undefined, workload), { not: workload });
    assert.deepEqual(add({ kind: "AUDIT" }, workload), { all: { of: [{ kind: "AUDIT" }, { not: workload }] } });
    assert.deepEqual(add({ any: { of: [{ kind: "AUDIT" }, { country: "US" }] } }, workload), {
      all: { of: [{ any: { of: [{ kind: "AUDIT" }, { country: "US" }] } }, { not: workload }] },
    });
    assert.deepEqual(add({ all: { of: [{ kind: "AUDIT" }, { country: "US" }] } }, workload), {
      all: { of: [{ kind: "AUDIT" }, { country: "US" }, { not: workload }] },
    });
  });

  it("describes the time and the log expression of a condition", () => {
    const text = (json) => filters.valueText(risk.EventFilter.fromJson(json));
    assert.match(text({ createdAt: { from: "2026-12-01T12:00:00Z" } }), /^after Dec [12], 2026 · /);
    assert.match(text({ createdAt: { to: "2026-12-01T12:00:00Z" } }), /^before Dec [12], 2026 · /);
    assert.match(
      text({ createdAt: { from: "2026-12-01T12:00:00Z", to: "2026-12-05T12:00:00Z" } }),
      /^Dec [12], 2026 · .+ – Dec [56], 2026 · /,
    );
    assert.equal(text({ match: "ctx.a" }), "ctx.a");
    const verb = (json) => filters.conditionVerb(filters.parseFilter(risk.EventFilter.fromJson(json)).children[0]);
    assert.equal(verb({ match: "ctx.a" }), "is true");
    assert.equal(verb({ not: { match: "ctx.a" } }), "is false");
    assert.equal(verb({ not: { createdAt: { to: "2026-12-01T12:00:00Z" } } }), "is not within");
    assert.equal(verb({ not: { reason: { prefix: "a" } } }), "not: starts with");
  });
});

describe("Risk Detection Rules", () => {
  let modules, risk, rules, mitre;
  const spec = (json) => risk.DetectionRule_Spec.fromJson(json);
  const valid = (json) => ({
    severity: "HIGH",
    risk: { target: "USER" },
    ...json,
  });

  before(async () => {
    modules = await createConsoleModules();
    [risk, rules, mitre] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/DetectionRule/rules.ts"),
      modules.load("pages/risk/mitre.ts"),
    ]);
  });
  after(async () => modules?.close());

  it("accepts the new rule of every kind", () => {
    for (const kind of ["threshold", "newValue", "sequence", "impossibleTravel"]) {
      const value = risk.DetectionRule_Spec.create({
        severity: risk.Severity.HIGH,
        risk: { target: risk.EntityRisk_Kind.USER },
        type: rules.newRule(kind),
      });
      assert.deepEqual(rules.specIssues(value), [], kind);
    }
  });

  it("asks for a severity and a rule", () => {
    assert.deepEqual(rules.specIssues(risk.DetectionRule_Spec.create()), [
      "Choose the severity of the Detections",
      "Choose what the Detection Rule detects",
    ]);
    assert.deepEqual(rules.specIssues(undefined), ["Configure the Detection Rule"]);
  });

  for (const [name, json, issue] of [
    [
      "a threshold without a minimum",
      { threshold: { groupBy: ["USER"] } },
      "Set how many Events or distinct values are needed",
    ],
    [
      "a threshold without a group",
      { threshold: { minCount: 3 } },
      "Choose at least one grouping field",
    ],
    [
      "a distinct count of a grouping field",
      { threshold: { groupBy: ["USER"], distinctCounts: [{ field: "USER", min: 3 }] } },
      "Distinct count 1 cannot count a field that the Events are grouped by",
    ],
    [
      "a repeated distinct count",
      {
        threshold: {
          groupBy: ["USER"],
          distinctCounts: [
            { field: "SERVICE", min: 3 },
            { field: "SERVICE", min: 9 },
          ],
        },
      },
      "Distinct count 2 repeats another field",
    ],
    [
      "a sequence without a last step",
      { sequence: { groupBy: ["USER"], first: { kind: "AUTHENTICATION" } } },
      "The last step needs at least one condition",
    ],
    [
      "a sequence step that the filter excludes",
      {
        filter: { kind: "AUDIT" },
        sequence: { groupBy: ["USER"], first: { kind: "ACCESS" }, last: { kind: "AUDIT" } },
      },
      "The first step cannot match any Event",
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
      { filter: { kind: "ACCESS" }, impossibleTravel: {} },
      "The Detection Rule can never match any Event",
    ],
    [
      "an impossible travel speed below the minimum",
      { impossibleTravel: { maxSpeedKmh: 50 } },
      "The speed must be between 100 and 20,000 km/h",
    ],
    [
      "too many log expressions",
      {
        filter: { any: { of: Array.from({ length: 9 }, (_, index) => ({ match: `ctx.a == ${index}` })) } },
        threshold: { groupBy: ["USER"], minCount: 3 },
      },
      "Use at most 8 different log expressions",
    ],
    [
      "a User risk target without a User or a Session group",
      { threshold: { groupBy: ["SOURCE_IP"], minCount: 3 } },
      "Group by User or Session to raise the risk of Users",
    ],
    [
      "a Session risk target without a Session group",
      { risk: { target: "SESSION" }, threshold: { groupBy: ["USER"], minCount: 3 } },
      "Group by Session to raise the risk of Sessions",
    ],
    [
      "a merge period shorter than the window",
      {
        mergePeriod: { minutes: 30 },
        threshold: { groupBy: ["USER"], minCount: 3, window: { hours: 2 } },
      },
      "The merge period must be between 2h and 1d",
    ],
    [
      "an invalid technique",
      { mitreTechniqueIDs: ["T1110", "T1110.3"], impossibleTravel: {} },
      "Use MITRE ATT&CK technique IDs such as T1110 or T1110.003",
    ],
    [
      "a repeated technique",
      { mitreTechniqueIDs: ["T1110", "T1110"], impossibleTravel: {} },
      "Use each MITRE ATT&CK technique only once",
    ],
    [
      "too many techniques",
      {
        mitreTechniqueIDs: Array.from({ length: 17 }, (_, index) => `T${1000 + index}`),
        impossibleTravel: {},
      },
      "Use at most 16 MITRE ATT&CK techniques",
    ],
    [
      "a risk that is raised for too long",
      { risk: { target: "USER", duration: { days: 31 } }, impossibleTravel: {} },
      "The risk duration must be between 5m and 30d",
    ],
  ]) {
    it(`rejects ${name}`, () => {
      const issues = rules.specIssues(spec(valid(json)));
      assert.ok(issues.includes(issue), JSON.stringify(issues));
    });
  }

  it("reads and links the MITRE ATT&CK techniques", () => {
    assert.deepEqual(mitre.parseMitreTechniques([" t1110.003", "T1078", "T1078", "T10", ""]), [
      "T1110.003",
      "T1078",
    ]);
    assert.equal(mitre.mitreTechniqueURL("T1078"), "https://attack.mitre.org/techniques/T1078/");
    assert.equal(
      mitre.mitreTechniqueURL("T1110.003"),
      "https://attack.mitre.org/techniques/T1110/003/",
    );
  });

  it("raises the risk of the Session of an impossible travel", () => {
    assert.deepEqual(
      rules.specIssues(spec(valid({ risk: { target: "SESSION" }, impossibleTravel: {} }))),
      [],
    );
  });

  it("derives the defaults from the window and the severity", () => {
    const threshold = (window) =>
      spec(valid({ threshold: { groupBy: ["USER"], minCount: 3, window } }));
    assert.equal(rules.getDefaultMergePeriod(threshold({ minutes: 5 })), 3600);
    assert.equal(rules.getDefaultMergePeriod(threshold({ hours: 6 })), 6 * 3600);
    assert.deepEqual(
      ["LOW", "MEDIUM", "HIGH", "CRITICAL"].map(
        (severity) => rules.getDefaultRiskDuration(risk.Severity[severity]) / 3600,
      ),
      [4, 24, 24, 72],
    );
  });

  it("reads the log kinds that a rule can match", () => {
    const kinds = (json) => rules.getKinds(spec(valid(json)));
    const { ACCESS, AUTHENTICATION, AUDIT } = risk.Event_Kind;
    assert.deepEqual(kinds({ threshold: { groupBy: ["USER"] } }), [ACCESS, AUTHENTICATION, AUDIT]);
    assert.deepEqual(kinds({ threshold: { groupBy: ["SOURCE_IP"] } }), [ACCESS, AUTHENTICATION]);
    assert.deepEqual(kinds({ impossibleTravel: {} }), [AUTHENTICATION]);
    assert.deepEqual(
      kinds({ filter: { not: { kind: "ACCESS" } }, threshold: { groupBy: ["USER"] } }),
      [AUTHENTICATION, AUDIT],
    );
    assert.deepEqual(
      kinds({ filter: { not: { mode: "SSH" } }, threshold: { groupBy: ["USER"] } }),
      [ACCESS, AUTHENTICATION, AUDIT],
    );
    assert.deepEqual(
      kinds({
        sequence: { groupBy: ["USER"], first: { kind: "AUDIT" }, last: { outcome: "DENIED" } },
      }),
      [ACCESS, AUDIT],
    );
    assert.deepEqual(
      kinds({
        filter: { kind: "AUDIT" },
        sequence: { groupBy: ["USER"], first: { kind: "ACCESS" }, last: { kind: "ACCESS" } },
      }),
      [],
    );
  });

  it("describes the rules of the built-in Detection Rules", () => {
    const describe = (json) => rules.describeRule(spec(valid(json)));
    assert.equal(
      describe({
        sequence: {
          groupBy: ["USER"],
          first: authentication("FAILURE"),
          minFirstCount: 5,
          last: authentication("SUCCESS"),
        },
      }),
      "5 Events of the first step, then an Event of the last step for the same User within 1h",
    );
    assert.equal(
      describe({
        threshold: {
          groupBy: ["SOURCE_IP"],
          distinctCounts: [{ field: "USER", min: 10 }],
          window: { minutes: 10 },
        },
      }),
      "At least 10 distinct Users for the same Source IP within 10m",
    );
    assert.equal(
      describe({ impossibleTravel: {} }),
      "Two successful sign-ins of a User more than 500 km apart, faster than 1,000 km/h",
    );
    assert.equal(
      describe({ newValue: { groupBy: ["USER"], fields: ["COUNTRY"] } }),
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
              groupBy: ["USER"],
              minCount: 20,
              distinctCounts: [{ field: "SERVICE", min: 5 }],
            },
          }),
        ),
      ),
      [
        { label: "At least", value: "20 Events and 5 distinct Services" },
        { label: "Within", value: "5m" },
      ],
    );
    assert.deepEqual(rules.ruleDetails(undefined), []);
  });
});

describe("Risk Detections", () => {
  let modules, risk, results, filters;
  const status = (json) => risk.Detection_Status.fromJson(json);

  before(async () => {
    modules = await createConsoleModules();
    [risk, results, filters] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/Detection/result.ts"),
      modules.load("pages/risk/Detection/filters.ts"),
    ]);
  });
  after(async () => modules?.close());

  it("describes the result of every kind of rule", () => {
    for (const [json, text] of [
      [
        { threshold: { count: 36, distinctCounts: [{ field: "SOURCE_IP", count: 34 }] } },
        "36 Events and 34 distinct source IPs",
      ],
      [{ threshold: { count: 1 } }, "1 Event"],
      [
        {
          newValue: {
            values: [
              { fields: [{ field: "COUNTRY", value: "BR" }] },
              { fields: [{ field: "COUNTRY", value: "FR" }] },
            ],
          },
        },
        "First seen: Country Brazil and 1 other value",
      ],
      [
        { sequence: { firstCount: 9 } },
        "9 Events of the first step, followed by the last step",
      ],
      [
        {
          impossibleTravel: {
            from: { createdAt: "2026-12-16T10:00:00Z", country: "NL" },
            to: { createdAt: "2026-12-16T10:45:00Z", sourceIP: "198.51.100.23" },
            distanceKm: 10512,
          },
        },
        "Netherlands to 198.51.100.23, 10,512 km apart within 45m",
      ],
    ]) {
      assert.equal(results.describeResult(status(json)), text);
    }
  });

  it("knows which Detections raise the risk", () => {
    const raises = (json) => results.raisesRisk(status(json), Date.UTC(2026, 11, 16));
    const value = { expiresAt: "2026-12-17T00:00:00Z" };
    assert.equal(raises({ risk: value }), true);
    assert.equal(raises({ risk: value, review: { state: "TRUE_POSITIVE" } }), true);
    assert.equal(raises({ risk: value, review: { state: "FALSE_POSITIVE" } }), false);
    assert.equal(raises({ risk: value, isPartial: true }), false);
    assert.equal(raises({ risk: value, isRetracted: true }), false);
    assert.equal(raises({ risk: { expiresAt: "2026-12-15T00:00:00Z" } }), false);
    assert.equal(raises({}), false);
  });

  it("lists the open Detections unless another review is asked for", () => {
    const options = (search) =>
      risk.ListDetectionOptions.toJson(filters.getListOptions(new URLSearchParams(search)));
    assert.deepEqual(options(""), {
      common: { itemsPerPage: 25 },
      reviewStates: ["OPEN", "ACKNOWLEDGED"],
    });
    assert.deepEqual(options("review=all&severities[]=HIGH&userRef.name=alice&page=2"), {
      common: { page: 2, itemsPerPage: 25 },
      severities: ["HIGH"],
      userRef: { name: "alice" },
    });
    assert.deepEqual(options("review=TRUE_POSITIVE").reviewStates, ["TRUE_POSITIVE"]);
    assert.deepEqual(
      options("mitreTechniqueIDs[]=t1110&mitreTechniqueIDs[]=x").mitreTechniqueIDs,
      ["T1110"],
    );
  });

  it("keeps the filters of the list behind an open Detection", () => {
    const search = (arg) => filters.getListSearch({ search: "?review=all", ...arg });
    const drawer = "/risk/detections/a";
    assert.equal(search({ pathname: "/risk/detections" }), "?review=all");
    assert.equal(search({ pathname: drawer, returnTo: "/risk/detections?page=2" }), "?page=2");
    assert.equal(search({ pathname: drawer, returnTo: "/risk/rules?x=1" }), "?review=all");
    assert.equal(search({ pathname: drawer }), "?review=all");
  });
});

describe("Risk Response Policy rules", () => {
  let modules, risk, rules, filters, seed;
  const policy = (json) => risk.ResponsePolicy_Spec.fromJson(json);
  const action = (json) => risk.ResponseAction_Spec.fromJson(json);
  const user = { kind: "User", name: "alice" };
  const session = { kind: "Session", name: "alice-laptop" };
  const riskLevel = { riskLevel: { kind: "USER", minLevel: "HIGH" } };
  const withRiskFilter = (filter) => ({ riskLevel: { ...riskLevel.riskLevel, filter } });

  before(async () => {
    modules = await createConsoleModules();
    [risk, rules, filters, seed] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/ResponsePolicy/rules.ts"),
      modules.load("pages/risk/ResponsePolicy/filter.ts"),
      modules.load("pages/risk/ResponseAction/seed.ts"),
    ]);
  });
  after(async () => modules?.close());

  for (const json of [
    { minSeverity: "HIGH" },
    { not: { match: "ctx.user.spec.isDisabled" } },
    { any: { of: [{ match: "true" }, { match: "has(ctx.session)" }] } },
    { any: { of: [{ minSeverity: "LOW" }, { minSeverity: "HIGH" }] } },
    {
      all: {
        of: [
          { any: { of: [{ detectionRuleRef: { name: "a" } }, { detectionRuleRef: { name: "b" } }] } },
          { not: { groupRef: { name: "break-glass" } } },
          { not: { any: { of: [{ userRef: { name: "root" } }, { userType: "WORKLOAD" }] } } },
        ],
      },
    },
  ]) {
    it(`keeps the trigger filter ${JSON.stringify(json).slice(0, 60)} unchanged`, () => {
      const { fromJson, toJson } = risk.ResponsePolicy_Spec_Trigger_Filter;
      const filter = fromJson.call(risk.ResponsePolicy_Spec_Trigger_Filter, json);
      assert.deepEqual(
        toJson.call(
          risk.ResponsePolicy_Spec_Trigger_Filter,
          filters.compileFilter(filters.parseFilter(filter)),
        ),
        json,
      );
    });
  }

  it("accepts a complete Response Policy", () => {
    assert.deepEqual(
      rules.responsePolicyIssues(
        policy({
          mode: "REQUIRE_APPROVAL",
          trigger: {
            riskLevel: {
              ...riskLevel.riskLevel,
              filter: { not: { groupRef: { name: "sre-oncall" } } },
            },
          },
          target: "USER",
          effects: [
            { restrictAccess: { duration: { hours: 4 }, allServices: true } },
            { revokeSessions: {} },
          ],
        }),
      ),
      [],
    );
    assert.deepEqual(
      rules.responsePolicyIssues(
        policy({
          mode: "AUTOMATIC",
          trigger: { detection: { filter: { minSeverity: "LOW" } } },
          target: "SESSION",
          effects: [{ revokeSessions: {} }],
          maxActionsPerHour: 10000,
        }),
      ),
      [],
    );
  });

  it("asks for a mode, a trigger, a target and an effect", () => {
    assert.deepEqual(rules.responsePolicyIssues(risk.ResponsePolicy_Spec.create()), [
      "Choose a mode",
      "Choose what triggers it",
      "Choose whether it acts on the User or only on the Session",
      "Choose at least one effect",
    ]);
  });

  for (const [name, json, issue] of [
    [
      "a Detection trigger without a filter",
      { trigger: { detection: {} } },
      "Choose the Detections that trigger it",
    ],
    [
      "a risk trigger with a Detection condition",
      { trigger: withRiskFilter({ not: { minSeverity: "HIGH" } }) },
      "Only Detections can be filtered by Severity",
    ],
    [
      "an empty group",
      { trigger: withRiskFilter({ all: { of: [{ userType: "HUMAN" }, { any: {} }] } }) },
      "The filter has a condition without a value",
    ],
    [
      "an unset severity",
      { trigger: { detection: { filter: { minSeverity: "SEVERITY_UNSET" } } } },
      "Choose the severity of the filter",
    ],
    [
      "a reference without a name",
      { trigger: withRiskFilter({ userRef: {} }) },
      "The filter has an empty User",
    ],
    [
      "an empty expression",
      { trigger: withRiskFilter({ match: " " }) },
      "Complete the expression of the filter or remove it",
    ],
    [
      "an incomplete expression",
      { trigger: withRiskFilter({ match: 'ctx.user.spec.type == "HUMAN" &&' }) },
      "Complete the expression of the filter or remove it",
    ],
    [
      "a too long expression",
      { trigger: withRiskFilter({ match: `"${"x".repeat(8192)}" != ""` }) },
      "An expression must not exceed 8,192 bytes",
    ],
    [
      "too many nested groups",
      {
        trigger: withRiskFilter(
          Array.from({ length: 8 }).reduce((filter) => ({ not: filter }), { userType: "HUMAN" }),
        ),
      },
      "The filter has too many nested groups",
    ],
    [
      "too many conditions",
      {
        trigger: withRiskFilter({
          any: { of: Array.from({ length: 256 }, (_, index) => ({ userRef: { name: `u-${index}` } })) },
        }),
      },
      "Use at most 256 conditions in the filter",
    ],
    [
      "a risk trigger without a level",
      { trigger: { riskLevel: { kind: "SESSION" } } },
      "Choose the risk level that triggers it",
    ],
    [
      "a User trigger that acts on the Session",
      { trigger: riskLevel, target: "SESSION" },
      "The risk of a User can only act on the User",
    ],
    [
      "a repeated effect",
      { effects: [{ restrictAccess: {} }, { restrictAccess: {} }] },
      "Use each effect only once",
    ],
    [
      "effects that contradict each other",
      { effects: [{ revokeSessions: {} }, { requireReauthentication: {} }] },
      "Either revoke the Sessions or require a re-authentication, not both",
    ],
    [
      "too many Response Actions per hour",
      { maxActionsPerHour: 10001 },
      "Use at most 10,000 Response Actions per hour",
    ],
    [
      "an hourly limit below the effects",
      { effects: [{ restrictAccess: {} }, { revokeSessions: {} }], maxActionsPerHour: 1 },
      "The hourly limit cannot be lower than the number of effects",
    ],
  ]) {
    it(`rejects ${name}`, () => {
      const issues = rules.responsePolicyIssues(policy({ mode: "REPORT_ONLY", ...json }));
      assert.ok(issues.includes(issue), JSON.stringify(issues));
    });
  }

  it("validates manual Response Actions", () => {
    const issues = (json) => rules.responseActionIssues(action(json));
    assert.deepEqual(issues({ entityRef: user, effect: { restrictAccess: { allServices: true } } }), []);
    assert.deepEqual(issues({ entityRef: user, effect: { revokeSessions: {} } }), []);
    assert.deepEqual(issues({ entityRef: { kind: "User" }, effect: { restrictAccess: { allServices: true } } }), [
      "Choose a User or a Session",
    ]);
    assert.deepEqual(
      issues({
        entityRef: session,
        effect: { restrictAccess: { duration: { seconds: 30 }, allServices: true } },
        reason: "x".repeat(1025),
      }),
      [
        "The restriction must be between 1m and 7d",
        "The reason must not exceed 1024 characters",
      ],
    );
    assert.deepEqual(issues({ entityRef: user }), ["Choose what is done"]);
  });

  it("asks for an explicit scope", () => {
    const scope = "Choose the Services to restrict, or every Service";
    const issues = (restrictAccess) =>
      rules.responseActionIssues(action({ entityRef: user, effect: { restrictAccess } }));
    assert.deepEqual(issues({}), [scope]);
    assert.deepEqual(issues({ allServices: true }), []);
    assert.deepEqual(issues({ serviceRefs: [{ name: "payments.production" }] }), []);
    assert.deepEqual(issues({ namespaceRefs: [{ name: "staging" }] }), []);
  });

  it("describes the triggers and the Response Actions", () => {
    const trigger = (json) => rules.describeTrigger(policy({ trigger: json }));
    assert.equal(
      trigger({ riskLevel: { kind: "SESSION", minLevel: "CRITICAL" } }),
      "When the risk of a Session reaches critical",
    );
    assert.equal(
      trigger(withRiskFilter({ userType: "HUMAN" })),
      "When the risk of a User that matches its filter reaches high",
    );
    const detection = (filter) => trigger({ detection: { filter } });
    const ruleRefs = {
      any: { of: [{ detectionRuleRef: { name: "a" } }, { detectionRuleRef: { name: "b" } }] },
    };
    assert.equal(
      detection({ all: { of: [ruleRefs, { minSeverity: "MEDIUM" }] } }),
      "When one of 2 Detection Rules raises a medium or more severe Detection",
    );
    assert.equal(
      detection({ detectionRuleRef: { name: "a" } }),
      "When a raises a Detection",
    );
    assert.equal(detection({ minSeverity: "LOW" }), "When any Detection Rule raises a Detection");
    assert.equal(
      detection({ all: { of: [{ minSeverity: "HIGH" }, { not: ruleRefs }] } }),
      "When any Detection Rule raises a high or more severe Detection that matches its filter",
    );
    assert.equal(
      detection({ any: { of: [{ minSeverity: "HIGH" }, { userType: "HUMAN" }] } }),
      "When any Detection Rule raises a Detection that matches its filter",
    );
    assert.equal(
      detection({ not: { minSeverity: "HIGH" } }),
      "When any Detection Rule raises a Detection that matches its filter",
    );
    assert.equal(trigger({ detection: {} }), "When a chosen Detection is raised");
    assert.equal(rules.describeTrigger(policy({})), "No trigger");

    const describe = (entityRef, effect) => rules.describeAction(action({ entityRef, effect }));
    assert.equal(
      describe(user, {
        restrictAccess: {
          duration: { hours: 4 },
          serviceRefs: [{ name: "payments.production" }],
          namespaceRefs: [{ name: "staging" }],
        },
      }),
      "Restrict access to payments.production and the Namespace staging for 4h",
    );
    assert.equal(
      describe(user, { restrictAccess: { allServices: true } }),
      "Restrict access to every Service for 1h",
    );
    assert.equal(
      describe(user, { restrictAccess: {} }),
      "Restrict access to the chosen Services for 1h",
    );
    assert.equal(describe(user, { revokeSessions: {} }), "Revoke every Session of the User");
    assert.equal(describe(session, { revokeSessions: {} }), "Revoke the Session");
  });

  it("names manual Response Actions after their target", () => {
    const now = Date.UTC(2026, 11, 13, 12);
    const suffix = Math.floor(now / 1000).toString(36);
    assert.equal(seed.responseActionName("alice", now), `alice-${suffix}`);
    assert.equal(seed.responseActionName("Bob.Smith@corp", now), `bob-smith-corp-${suffix}`);
    assert.equal(seed.responseActionName("--", now), `response-${suffix}`);
    assert.equal(seed.responseActionName("2fa-bot", now), `fa-bot-${suffix}`);
    for (const target of ["a".repeat(60), "a".repeat(40), `${"a".repeat(32)}-b`]) {
      assert.match(seed.responseActionName(target, now), /^[a-z][a-z0-9-]{0,38}[a-z0-9]$/);
    }
    const yaml = seed.responseActionYAML({ entityRef: user, reason: "Detection travel-1" });
    assert.match(yaml, /kind: ResponseAction/);
    assert.match(yaml, /name: alice\n/);
    assert.match(yaml, /reason: Detection travel-1/);
    assert.match(yaml, /restrictAccess: \{\}/);
  });
});

describe("Risk pages", () => {
  let cacheDir, server, browser, context, page, origin, errors;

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
      if (message.type() === "error") errors.push(message.text());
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
  const events = () =>
    page.getByRole("radiogroup", { name: "Overview content" }).locator('label:has-text("Events")').click();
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
        ["/risk/templates", () => page.getByText("Failed authentications of many Users from one IP address").first().waitFor()],
        ["/risk/entities", () => page.getByText("Confirmed phishing victim", { exact: false }).waitFor()],
        ["/risk/rules", () => page.getByText("llm-guardrail-violations").first().waitFor()],
        ["/risk/rules/bulk-deletions", overview],
        ["/risk/rules/bulk-deletions/edit", () => page.getByText("What it detects").waitFor()],
        ["/risk/rules/brute-force-then-success/edit", () => page.getByText("What it detects").waitFor()],
        ["/risk/detections", () => page.getByText("Top Users").waitFor()],
        ["/risk/detections/impossible-travel-p9x3m", overview],
        ["/risk/responses", () => page.getByText("To approve").waitFor()],
        ["/risk/responses/revoke-on-travel-alice-1", overview],
        ["/risk/responsepolicies/restrict-high-risk", overview],
        ["/risk/responsepolicies/revoke-on-travel/edit", () => page.getByText("Automatic Response Actions per hour").waitFor()],
        ["/risk/responsepolicies/restrict-high-risk/edit", () => page.getByText("Reaches at least").waitFor()],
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

  it("summarizes the Detections, the decisions and the log sources", async () => {
    await open("/risk");
    await page.getByText("Raised in the last 24 hours, by severity").waitFor();
    const first = await waitForCall("getDetectionSummary");
    const span = (request) => Math.round((Date.now() - Date.parse(request.from)) / 3600_000);
    assert.equal(span(first), 24);
    await page.getByText("1 Detection Rule cannot be evaluated.").waitFor();
    assert.equal(await page.getByText("The risk is not published to Policies.").count(), 0);
    const stat = (label) =>
      page.getByRole("link", { name: new RegExp(`^${label}`, "i") }).first();
    await page.getByText("Restrict access to payments.production for 4h").waitFor();
    assert.match(await stat("To review").textContent(), /3/);
    assert.match(await stat("To approve").textContent(), /1/);
    assert.match(await stat("High-risk users").textContent(), /2/);
    await page.getByText("9 Events of the first step, followed by the last step").waitFor();
    await page.getByText("~1,820 logs").waitFor();
    await page.locator('label:has-text("7 days")').click();
    await page.getByText("Raised in the last 7 days, by severity").waitFor();
    const summaries = await calls("getDetectionSummary");
    assert.equal(span(summaries.at(-1).request), 7 * 24);
  });

  it("lists the Detections to review and filters them", async () => {
    await open("/risk/detections");
    await page.getByText("9 Events of the first step, followed by the last step").waitFor();
    const request = await waitForCall("listDetection");
    assert.deepEqual(request.reviewStates, ["OPEN", "ACKNOWLEDGED"]);
    assert.equal(await page.getByText("36 Events", { exact: true }).count(), 0);

    await page.getByRole("button", { name: /^carol/ }).click();
    await page.getByText("9 Events of the first step", { exact: false }).waitFor({ state: "detached" });
    assert.equal(await location(), "/risk/detections?userRef.name=carol");
    await page.getByRole("button", { name: "Remove the User filter" }).click();
    await page.locator('label:has-text("Reviewed")').click();
    await page.getByText("36 Events", { exact: true }).waitFor();
    await page.getByText("First seen: Country Brazil").waitFor();
    assert.equal(await location(), "/risk/detections?review=reviewed");
  });

  it("keeps both of two filter changes made at once", async () => {
    await open("/risk/detections?userRef.name=carol");
    await page.getByRole("button", { name: "Remove the User filter" }).waitFor();
    await page.getByText("12 Events").waitFor();
    await page.evaluate(() => {
      document.querySelector('button[aria-label="Remove the User filter"]').click();
      [...document.querySelectorAll("label")].find((item) => item.textContent === "Reviewed").click();
    });
    await page.getByText("36 Events", { exact: true }).waitFor();
    assert.equal(await location(), "/risk/detections?review=reviewed");
  });

  it("filters the Detections with the navigation view of high and critical ones", async () => {
    await open("/risk/detections?severities[]=HIGH&severities[]=CRITICAL");
    await page.getByText("9 Events of the first step, followed by the last step").waitFor();
    const request = await waitForCall("listDetection");
    assert.deepEqual(request.severities, ["HIGH", "CRITICAL"]);
    assert.equal(await page.getByText("12 Events").count(), 0);
  });

  it("filters the Detections by MITRE ATT&CK technique", async () => {
    await open("/risk/detections");
    await page.getByText("12 Events").waitFor();
    const techniques = page.getByRole("combobox", { name: "ATT&CK techniques" });
    await techniques.fill("phishing");
    await techniques.press("Enter");
    await page.getByText("phishing is not a technique ID such as T1110.003").waitFor();
    assert.equal(await location(), "/risk/detections");
    await techniques.fill("t1110");
    await techniques.press("Enter");
    await page.getByText("12 Events").waitFor({ state: "detached" });
    await page.getByText("9 Events of the first step, followed by the last step").waitFor();
    assert.equal(
      decodeURIComponent(await location()),
      "/risk/detections?mitreTechniqueIDs[]=T1110",
    );
    assert.deepEqual((await calls("listDetection")).at(-1).request.mitreTechniqueIDs, ["T1110"]);
    assert.equal(
      await page.getByText("is not a technique ID", { exact: false }).count(),
      0,
    );
  });

  it("links the MITRE ATT&CK techniques of a Detection", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    assert.equal(
      await page.getByRole("link", { name: "T1110", exact: true }).getAttribute("href"),
      "https://attack.mitre.org/techniques/T1110/",
    );
  });

  it("reviews several Detections at once", async () => {
    await open("/risk/detections");
    await page.getByRole("checkbox", { name: "Select brute-force-then-success-7k2qd" }).click();
    await page.getByRole("checkbox", { name: "Select impossible-travel-p9x3m" }).click();
    await page.getByText("2 Detections selected").waitFor();
    await page.getByRole("button", { name: "Review", exact: true }).click();
    const dialog = modal("Review 2 Detections");
    const confirm = dialog.getByRole("button", { name: "Save review" });
    assert.equal(await confirm.isDisabled(), true);
    await dialog.getByRole("radio", { name: /^Benign positive/ }).click();
    await dialog.getByText("They no longer raise any risk.").waitFor();
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Known pentest");
    await confirm.click();
    const request = await waitForCall("reviewDetection");
    assert.deepEqual(
      request.detectionRefs.map((item) => [item.uid, !!item.resourceVersion]),
      [
        ["uid-brute-force-then-success-7k2qd", true],
        ["uid-impossible-travel-p9x3m", true],
      ],
    );
    assert.equal(request.state, "BENIGN_POSITIVE");
    assert.equal(request.reason, "Known pentest");
    await page.getByText("9 Events of the first step", { exact: false }).waitFor({ state: "detached" });
    assert.equal(await page.getByText("2 Detections selected").count(), 0);
  });

  it("reviews the Detections as they were selected", async () => {
    await open("/risk/detections");
    const travel = page.getByRole("checkbox", { name: "Select impossible-travel-p9x3m" });
    await page.getByRole("checkbox", { name: "Select brute-force-then-success-7k2qd" }).click();
    await travel.click();
    const review = page.getByRole("button", { name: "Review", exact: true });
    await review.click();
    const dialog = modal("Review 2 Detections");
    await dialog.getByRole("radio", { name: /^Benign positive/ }).click();
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Known pentest");
    await page.evaluate(() => {
      window.riskPages.updateDetection("brute-force-then-success-7k2qd");
      window.riskPages.updateDetection("impossible-travel-p9x3m", 3);
    });
    await travel.waitFor({ state: "detached" });
    await dialog.getByRole("button", { name: "Save review" }).click();
    const request = await waitForCall("reviewDetection");
    assert.deepEqual(
      request.detectionRefs.map((item) => [item.uid, item.resourceVersion]),
      [
        ["uid-brute-force-then-success-7k2qd", "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b"],
        ["uid-impossible-travel-p9x3m", "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b"],
      ],
    );
    await dialog.waitFor({ state: "detached" });
    await page.getByText("1 Detection selected").waitFor();
    await review.click();
    const again = modal("Review the Detection");
    await again.getByRole("radio", { name: /^Benign positive/ }).click();
    await again.getByRole("textbox", { name: /Reason/ }).fill("Known pentest");
    await again.getByRole("button", { name: "Save review" }).click();
    await again.waitFor({ state: "detached" });
    assert.deepEqual(
      (await calls("reviewDetection")).map((call) => call.request.detectionRefs.length),
      [2, 1],
    );
  });

  it("keeps the filters of the list behind an open Detection", async () => {
    await open("/risk/detections?userRef.name=alice");
    await page.getByRole("link", { name: "brute-force-then-success", exact: true }).first().click();
    await overview();
    assert.equal(
      await location(),
      "/risk/detections/brute-force-then-success-7k2qd?userRef.name=alice",
    );
    await page.keyboard.press("Escape");
    await page.getByRole("radiogroup", { name: "Overview content" }).waitFor({ state: "detached" });
    assert.equal(await location(), "/risk/detections?userRef.name=alice");
  });

  it("acknowledges, reviews and reopens a Detection", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    await page.getByRole("button", { name: "Acknowledge" }).click();
    assert.equal((await waitForCall("reviewDetection")).state, "ACKNOWLEDGED");
    await page.getByRole("button", { name: "Acknowledge" }).waitFor({ state: "detached" });
    await page.locator("#resource-item-drawer").getByRole("button", { name: "Review", exact: true }).click();
    const dialog = modal("Review the Detection");
    assert.equal(await dialog.getByRole("radio", { name: /^Acknowledged/ }).count(), 0);
    await dialog.getByRole("radio", { name: /^True positive/ }).click();
    await dialog.getByRole("button", { name: "Save review" }).click();
    await page.getByRole("button", { name: "Reopen" }).click();
    await page.getByRole("button", { name: "Acknowledge" }).waitFor();
    assert.deepEqual(
      (await calls("reviewDetection")).map((call) => call.request.state),
      ["ACKNOWLEDGED", "TRUE_POSITIVE", "OPEN"],
    );
  });

  it("explains that a partial or dismissed Detection does not raise the risk", async () => {
    await open("/risk/detections/impossible-travel-p9x3m");
    await overview();
    await page
      .getByText("Netherlands to Singapore, 10,512 km apart within 45m")
      .first()
      .waitFor();
    await page.getByText("Reported only: some logs are missing, so it raises no risk.").waitFor();
    await page.getByText("Asking alice about the trip.", { exact: false }).waitFor();
    await page.getByText("14,016 km/h").waitFor();
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.getByText("Dismissed: it no longer raises any risk.").waitFor();
    assert.equal(await page.getByRole("button", { name: "Respond" }).count(), 0);
  });

  it("shows what happened in the logs of the evidence Events", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    await events();
    await page.getByText("CREDENTIAL alice-password", { exact: true }).waitFor();
    await page.getByText("IDENTITY_PROVIDER github", { exact: true }).waitFor();
    assert.equal(await page.getByText("The log is not available").count(), 1);
    await page.getByRole("button", { name: "JSON" }).first().click();
    await page.getByText("AuthenticationLog", { exact: true }).waitFor();

    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await events();
    await page.getByText("DeleteService core/v1/Service/payments.production", { exact: true }).waitFor();

    await open("/risk/detections/llm-guardrail-violations-z5v6b");
    await overview();
    await events();
    await page.getByText("GENERATE gpt-4.1", { exact: true }).waitFor();
  });

  it("adds an exception to the rule of a dismissed Detection", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.getByRole("button", { name: "Add exception" }).click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await location(), "/risk/rules/bulk-deletions/edit");
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.deepEqual(request.spec.filter.all.of.at(-1), {
      not: { userRef: { apiVersion: "core/v1", kind: "User", uid: "uid-bob", name: "bob" } },
    });
    assert.equal(request.spec.filter.all.of.length, 4);
    assert.equal(request.spec.exceptions, undefined);
  });

  it("does not add an exception to another Detection Rule with the same name", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.evaluate(() => window.riskPages.replaceRule("bulk-deletions"));
    await page.getByRole("button", { name: "Add exception" }).click();
    await page.getByText("Its exception has not been added to this one", { exact: false }).waitFor();
    assert.equal(await location(), "/risk/rules/bulk-deletions/edit");
    assert.equal(await page.getByRole("button", { name: "Remove bob" }).count(), 0);
  });

  it("removes the selected resources of a condition with the keyboard", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.getByRole("button", { name: "Add exception" }).click();
    await page.getByText("What it detects").waitFor();
    const exception = page
      .getByRole("listitem")
      .filter({ has: page.getByRole("button", { name: "Remove user", exact: true }) })
      .last();
    await exception.getByText("bob").waitFor();
    const trigger = exception.getByRole("button", { name: "Select one or more User resources…" });
    await trigger.click();
    await page.getByRole("dialog").getByRole("button", { name: "Done" }).click();
    await page.getByRole("dialog").filter({ hasText: "Done" }).waitFor({ state: "detached" });
    const remove = exception.getByRole("button", { name: "Remove bob" });
    await remove.focus();
    await page.keyboard.press("Enter");
    await remove.waitFor({ state: "detached" });
    assert.equal(await page.getByRole("dialog").filter({ hasText: "Done" }).count(), 0);
    await exception.getByText("Select one or more User resources…").waitFor();
  });

  it("responds to a Detection with the User and the reason filled in", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    await page.getByRole("button", { name: "Respond" }).click();
    await page.getByText("Who the Response Action applies to.").waitFor();
    assert.equal(await location(), "/risk/responses/create");
    assert.equal(
      await page.getByRole("textbox", { name: /^Reason/ }).inputValue(),
      "Detection brute-force-then-success-7k2qd",
    );
    assert.match(await page.getByRole("textbox", { name: /^Name/ }).inputValue(), /^alice-/);
    await page.getByText("Choose the Services to restrict, or every Service").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Create ResponseAction" }).isDisabled(), true);
    await page.locator('label:has-text("Every Service")').click();
    await page.getByRole("button", { name: "Create ResponseAction" }).click();
    const request = await waitForCall("createResponseAction");
    assert.equal(request.spec.entityRef.kind, "User");
    assert.equal(request.spec.entityRef.uid, "uid-alice");
    assert.deepEqual(request.spec.effect, { restrictAccess: { allServices: true } });
    assert.equal(request.spec.detectionRefs[0].name, "brute-force-then-success-7k2qd");
  });

  it("searches the Detection Rules on the client side", async () => {
    await open("/risk/rules?common.query=travel");
    await page.getByText("impossible-travel").first().waitFor();
    assert.equal(await page.getByText("bulk-deletions").count(), 0);
    const request = await waitForCall("listDetectionRule");
    assert.equal(request.common.itemsPerPage, 100);
  });

  it("creates a Detection Rule from a built-in template", async () => {
    await open("/risk/templates");
    await page
      .getByRole("button", { name: "Create Detection Rule: Failed authentications of many Users from one IP address" })
      .click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await location(), "/risk/rules/create");
    assert.equal(await page.getByRole("textbox", { name: /^Name/ }).inputValue(), "many-users-one-ip-failures");
    assert.equal(await radio("Rule", "Threshold").getAttribute("aria-checked"), "true");
    await page.getByRole("button", { name: "Create DetectionRule" }).click();
    const request = await waitForCall("createDetectionRule");
    assert.equal(request.metadata.name, "many-users-one-ip-failures");
    assert.deepEqual(request.spec.threshold, {
      groupBy: ["SOURCE_IP"],
      distinctCounts: [{ field: "USER", min: 10 }],
      window: { minutes: 10 },
    });
    assert.deepEqual(request.spec.filter, authentication("FAILURE"));
    assert.equal(request.spec.severity, "HIGH");
    assert.deepEqual(request.spec.mitreTechniqueIDs, ["T1110"]);
  });

  it("filters the templates by category", async () => {
    await open("/risk/templates");
    const card = (name) => page.getByRole("button", { name: `Create Detection Rule: ${name}` });
    const category = (name) =>
      page.getByRole("group", { name: "Template categories" }).getByRole("button", { name });
    await card("Impossible travel").waitFor();
    assert.equal(await category("Infrastructure").count(), 0);
    await category("AI (1)").click();
    await card("Impossible travel").waitFor({ state: "detached" });
    assert.equal(await page.getByRole("button", { name: /^Create Detection Rule: / }).count(), 1);
    await category("Administration (1)").click();
    await card("Bulk deletion of Cluster resources").waitFor();
    assert.equal(await page.getByRole("button", { name: /^Create Detection Rule: / }).count(), 2);
    await page.getByRole("textbox", { name: "Search templates" }).fill("impossible");
    await page.getByText("No template matches").waitFor();
    await category("AI (1)").click();
    await category("Administration (1)").click();
    await card("Impossible travel").waitFor();
  });

  it("filters the templates of a new Detection Rule", async () => {
    await open("/risk/rules/create");
    await page.getByRole("button", { name: "Use: Impossible travel" }).waitFor();
    await page
      .getByRole("group", { name: "Template categories" })
      .getByRole("button", { name: "AI (1)" })
      .click();
    await page.getByRole("button", { name: "Use: Impossible travel" }).waitFor({ state: "detached" });
    await page.getByRole("button", { name: "Use: Repeated LLM guardrail violations" }).click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await radio("Rule", "Threshold").getAttribute("aria-checked"), "true");
    await page.getByText("T1699").first().waitFor();
  });

  it("marks the templates of existing Detection Rules and searches them", async () => {
    await open("/risk/templates");
    const card = (name) => page.getByRole("button", { name: `Create Detection Rule: ${name}` });
    await card("Impossible travel").waitFor();
    assert.match(await card("Impossible travel").textContent(), /Already created/);
    assert.doesNotMatch(await card("Failed authentications of many Users from one IP address").textContent(), /Already created/);
    await page.getByRole("textbox", { name: "Search templates" }).fill("t1699");
    await card("Impossible travel").waitFor({ state: "detached" });
    await card("Repeated LLM guardrail violations").waitFor();
  });

  it("starts a new Detection Rule from a template or a blank rule", async () => {
    await open("/risk/rules/create");
    await page.getByRole("button", { name: "Use: Impossible travel" }).waitFor();
    await page.getByRole("button", { name: "Sequence", exact: true }).click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await radio("Rule", "Sequence").getAttribute("aria-checked"), "true");
    await page.getByText("First these Events").waitFor();
    await page.getByText("Then this Event").waitFor();
  });

  it("edits the conditions of a filter", async () => {
    await open("/risk/rules/impossible-travel/edit");
    await page.getByText("What it detects").waitFor();
    const filter = page.locator("section").filter({ hasText: "Impossible travel only reads" });
    await filter.getByRole("button", { name: "Add condition" }).click();
    await page.getByRole("menuitem", { name: /^User type/ }).click();
    await page.getByText("The filter has a condition without a value").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes" }).isDisabled(), true);
    await filter.getByRole("button", { name: "Human", exact: true }).click();
    await filter.getByRole("button", { name: "Add condition" }).click();
    await page.getByRole("menuitem", { name: /^Source network/ }).click();
    const networks = filter.getByPlaceholder("10.0.0.0/8, 192.0.2.10");
    await networks.fill("10.0.0.0/8");
    await networks.press("Enter");
    await filter.getByLabel("Source network", { exact: true }).last().fill("192.0.2.1");
    await page.keyboard.press("Enter");
    await filter
      .getByRole("radiogroup", { name: "Source network comparison" })
      .locator("label", { hasText: "is not" })
      .click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.deepEqual(request.spec.filter, {
      all: {
        of: [
          { userType: "HUMAN" },
          {
            not: {
              any: { of: [{ sourceNetwork: "10.0.0.0/8" }, { sourceNetwork: "192.0.2.1" }] },
            },
          },
        ],
      },
    });
  });

  it("blocks saving until the risk target and the grouping agree", async () => {
    await open("/risk/rules/brute-force-then-success/edit");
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
    const request = await waitForCall("updateDetectionRule");
    assert.deepEqual(request.spec.risk, { target: "SESSION" });
    assert.deepEqual(request.spec.sequence.groupBy, ["USER", "SESSION"]);
    assert.deepEqual(request.spec.sequence.first, authentication("FAILURE"));
    assert.deepEqual(request.spec.filter.not.all.of.slice(0, 2), [
      { sourceNetwork: "10.20.0.0/16" },
      { userType: "WORKLOAD" },
    ]);
    assert.ok(request.spec.filter.not.all.of[2].createdAt.to);
  });

  it("previews the current rule over the chosen time range", async () => {
    await open("/risk/rules/brute-force-then-success/edit", { partial: "true" });
    await page.getByText("What it detects").waitFor();
    await page.locator('label:has-text("7 days")').click();
    await page.getByRole("button", { name: "Run preview" }).click();
    const request = await waitForCall("previewDetectionRule");
    assert.equal(Math.round((Date.now() - Date.parse(request.from)) / 3600_000), 7 * 24);
    assert.equal(request.spec.sequence.minFirstCount, 5);
    await page.getByText("3 Detections", { exact: true }).waitFor();
    await page.getByText("Partial result.").waitFor();
    await radio("Severity", "Critical").click();
    await page.getByText("The Detection Rule has changed.").waitFor();
  });

  it("shows the rule, the evaluation state and the failures of a Detection Rule", async () => {
    await open("/risk/rules/bulk-deletions");
    await overview();
    await page.getByText("The evaluation is failing").waitFor();
    await page.getByText('Binder Error: Referenced column "target" not found', { exact: false }).waitFor();
    await page.getByText("At least 20 Events for the same User", { exact: false }).first().waitFor();
    await page.getByText("None of", { exact: true }).waitFor();
    assert.equal(
      await page.getByRole("link", { name: /View Detections/ }).getAttribute("href"),
      "/risk/detections?review=all&detectionRuleRef.name=bulk-deletions",
    );
  });

  it("approves a pending Response Action and reverts an applied one", async () => {
    await open("/risk/responses/restrict-high-risk-alice-1");
    await overview();
    await page.getByRole("button", { name: "Approve" }).click();
    const approval = modal("Approve");
    await approval.getByRole("textbox", { name: /Reason/ }).fill("Confirmed");
    await approval.getByRole("button", { name: "Approve and apply" }).click();
    const approved = await waitForCall("approveResponseAction");
    assert.equal(approved.responseActionRef.name, "restrict-high-risk-alice-1");
    assert.equal(approved.reason, "Confirmed");
    await page.getByText("Response Action approved. It is being applied").waitFor();
    await open("/risk/responses/revoke-on-travel-alice-1");
    await overview();
    await page.getByText("Confirmed with alice", { exact: false }).waitFor();
    await page.getByRole("button", { name: "Revert" }).click();
    const dialog = modal("Revert");
    await dialog.getByText("Any other restriction stays in place.", { exact: false }).waitFor();
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("False alarm");
    await dialog.getByRole("button", { name: "Revert" }).click();
    const request = await waitForCall("revertResponseAction");
    assert.equal(request.responseActionRef.name, "revoke-on-travel-alice-1");
    assert.equal(request.reason, "False alarm");
    await page.getByText("Revert requested. The restriction is being lifted").waitFor();
  });

  it("lists the Response Actions to approve", async () => {
    await open("/risk/responses?state=PENDING_APPROVAL");
    await page.getByText("restrict-high-risk-alice-1").first().waitFor();
    assert.equal(await page.getByText("manual-carol-revoke").count(), 0);
    assert.ok(
      (await calls("listResponseAction")).some(
        (call) => call.request.state === "PENDING_APPROVAL" && call.request.common?.itemsPerPage !== 1,
      ),
    );
  });

  it("filters the entities at risk and sets and clears manual levels", async () => {
    await open("/risk/entities?kind=USER&minLevel=HIGH");
    await page.getByText("Confirmed phishing victim", { exact: false }).waitFor();
    const list = await waitForCall("listEntityRisk");
    assert.equal(list.kind, "USER");
    assert.equal(list.minLevel, "HIGH");
    assert.equal(await page.getByRole("link", { name: /carol-cli/ }).count(), 0);

    await page.getByRole("row", { name: /alice/ }).getByRole("button", { name: "Set level" }).click();
    const dialog = modal("Set the risk level");
    const confirm = dialog.getByRole("button", { name: "Set risk level" });
    await dialog.getByRole("radio", { name: /^Critical/ }).click();
    assert.equal(await confirm.isDisabled(), true);
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Phishing");
    await confirm.click();
    const request = await waitForCall("setRiskOverride");
    assert.equal(request.entityRef.kind, "User");
    assert.equal(request.entityRef.name, "alice");
    assert.equal(request.level, "CRITICAL");
    assert.equal(request.reason, "Phishing");

    await page.getByRole("button", { name: "Clear the manual level of dave" }).click();
    await modal("Clear the manual risk level").getByRole("button", { name: "Clear" }).click();
    assert.equal((await waitForCall("clearRiskOverride")).entityRef.name, "dave");
  });

  it("replaces and clears the manual level that was shown", async () => {
    await open("/risk/entities");
    await page.getByRole("row", { name: /dave/ }).getByRole("button", { name: "Set level" }).click();
    const dialog = modal("Set the risk level");
    await dialog.getByText("It replaces the current manual level", { exact: false }).waitFor();
    await dialog.getByText("set by root", { exact: false }).waitFor();
    await dialog.getByRole("radio", { name: /^Low/ }).click();
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Password reset");
    await dialog.getByRole("button", { name: "Set risk level" }).click();
    const request = await waitForCall("setRiskOverride");
    assert.equal(request.entityRef.name, "dave");
    assert.equal(request.level, "LOW");
    assert.equal(request.resourceVersion, "version-dave-1");
    await dialog.waitFor({ state: "detached" });

    await page.getByRole("row", { name: /alice/ }).getByRole("button", { name: "Set level" }).click();
    await dialog.getByRole("radio", { name: /^Low/ }).waitFor();
    assert.equal(await dialog.getByText("It replaces the current manual level", { exact: false }).count(), 0);
    await dialog.getByRole("button", { name: "Cancel" }).click();

    await page.getByRole("button", { name: "Clear the manual level of dave" }).click();
    await modal("Clear the manual risk level").getByRole("button", { name: "Clear" }).click();
    assert.equal((await waitForCall("clearRiskOverride")).resourceVersion, "version-dave-1");
  });

  it("explains a retracted Detection and a cancelled Response Action", async () => {
    await open("/risk/detections/brute-force-then-success-m3r8t");
    await overview();
    await page.getByText("Logs that arrived late show", { exact: false }).waitFor();
    await page.getByText("Retracted: it no longer raises any risk.").waitFor();
    await open("/risk/responses/restrict-high-risk-bob-1");
    await overview();
    await page.getByText("Cancelled").first().waitFor();
    await page.getByText("has fallen below the level", { exact: false }).waitFor();
    await page.getByRole("link", { name: /bob-cli/ }).first().waitFor();
  });

  it("chooses the Detections and the Services of a Response Policy", async () => {
    await open("/risk/responsepolicies/revoke-on-travel/edit");
    await page.getByText("Automatic Response Actions per hour").waitFor();
    const save = page.getByRole("button", { name: "Save changes" });
    await page.getByRole("button", { name: "Remove severity" }).click();
    await page.getByRole("button", { name: "Remove detection rule" }).click();
    await page.getByText("Choose the Detections that trigger it").first().waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.getByRole("button", { name: "Add condition" }).click();
    await page.getByRole("menuitem", { name: /^Severity/ }).click();
    await radio("Severity", "Medium").click();
    await page.locator('label:has-text("Chosen Services")').click();
    await page.getByText("Choose the Services to restrict, or every Service").first().waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.locator('label:has-text("Every Service")').click();
    await save.click();
    const request = await waitForCall("updateResponsePolicy");
    assert.deepEqual(request.spec.trigger, {
      detection: { filter: { minSeverity: "MEDIUM" } },
    });
    assert.deepEqual(request.spec.effects.at(-1), {
      restrictAccess: { duration: { hours: 1 }, allServices: true },
    });
  });

  it("creates a Response Policy from a preset", async () => {
    await open("/risk/responsepolicies/create");
    await page.getByRole("button", { name: /^Revoke critical Sessions/ }).click();
    await page.getByText("Automatic Response Actions per hour").waitFor();
    await page.getByRole("textbox", { name: /^Name/ }).fill("revoke-critical");
    await page.getByRole("button", { name: "Create ResponsePolicy" }).click();
    const request = await waitForCall("createResponsePolicy");
    assert.equal(request.metadata.name, "revoke-critical");
    assert.equal(request.spec.mode, "AUTOMATIC");
    assert.deepEqual(request.spec.trigger, {
      riskLevel: { kind: "SESSION", minLevel: "CRITICAL" },
    });
    assert.equal(request.spec.target, "SESSION");
    assert.deepEqual(request.spec.effects, [{ revokeSessions: {} }]);
  });

  it("replaces the effects that cannot be used together and asks for one", async () => {
    await open("/risk/responsepolicies/revoke-on-travel/edit");
    await page.getByText("Automatic Response Actions per hour").waitFor();
    const effect = (name) => page.getByRole("checkbox", { name });
    await effect("Require re-authentication").click();
    assert.equal(await effect("Revoke Sessions").isChecked(), false);
    await effect("Require re-authentication").click();
    await effect("Restrict access").click();
    await page.getByText("Choose at least one effect").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes" }).isDisabled(), true);
    await effect("Revoke Sessions").click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateResponsePolicy");
    assert.deepEqual(request.spec.effects, [{ revokeSessions: {} }]);
    assert.equal(
      request.spec.trigger.detection.filter.all.of[0].detectionRuleRef.uid,
      "uid-impossible-travel",
    );
  });

  it("edits the nested filter of a risk trigger", async () => {
    await open("/risk/responsepolicies/restrict-high-risk/edit");
    await page.getByText("Only the Users where").waitFor();
    const group = page.getByRole("region", { name: "Group of conditions" });
    await group.getByRole("button", { name: "Remove expression" }).click();
    await group.getByRole("button", { name: "Add condition" }).click();
    assert.equal(await page.getByRole("menuitem", { name: /^Detection Rule/ }).count(), 0);
    await page.getByRole("menuitem", { name: /^Expression/ }).click();
    await page.getByText("Complete the expression of the filter or remove it").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes" }).isDisabled(), true);
    await group.getByRole("textbox", { name: "CEL expression" }).fill("ctx.user.spec.isDisabled");
    await group
      .getByRole("radiogroup", { name: "Expression comparison" })
      .locator("label", { hasText: "is false" })
      .click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateResponsePolicy");
    const { all } = request.spec.trigger.riskLevel.filter;
    assert.deepEqual(
      all.of[0].not.any.of.map((item) => item.groupRef.uid),
      ["uid-sre-oncall", "uid-break-glass"],
    );
    assert.deepEqual(all.of[1], {
      any: { of: [{ userType: "HUMAN" }, { not: { match: "ctx.user.spec.isDisabled" } }] },
    });
  });

  it("shows the filter of a Response Policy", async () => {
    await open("/risk/responsepolicies/restrict-high-risk");
    await overview();
    await page
      .getByText("When the risk of a User that matches its filter reaches high", { exact: false })
      .first()
      .waitFor();
    await page.getByText("Group is not").waitFor();
    await page.getByText("Any of").waitFor();
    await page.getByText("size(ctx.entityRisk.contributions) >= 2").waitFor();
  });

  it("tags a Detection Rule with MITRE ATT&CK techniques", async () => {
    await open("/risk/rules/impossible-travel/edit");
    const techniques = page.getByRole("combobox", { name: "MITRE ATT&CK techniques" });
    await techniques.fill("t1090");
    await techniques.press("Enter");
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.deepEqual(request.spec.mitreTechniqueIDs, ["T1078", "T1090"]);
  });

  it("stops publishing the risk from the ClusterConfig", async () => {
    await open("/risk/clusterconfig");
    await page.getByText("Policies can deny or step up the access", { exact: false }).waitFor();
    await page.getByRole("switch", { name: "Publish risk levels" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateClusterConfig");
    assert.deepEqual(request.spec.publication, { isDisabled: true });
    assert.equal(request.spec.response.protectedUserRefs[0].name, "root");
  });
});
