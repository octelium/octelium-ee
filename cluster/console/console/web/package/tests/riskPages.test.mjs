import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));

let modules;
before(async () => {
  modules = await createConsoleModules();
});
after(async () => modules?.close());

const authentication = (outcome) => ({
  all: { of: [{ kind: "AUTHENTICATION" }, { outcome }] },
});

describe("Risk event filters", () => {
  let risk, filters;
  const parse = (json) => filters.parseFilter(risk.DetectionRule_Spec_Condition.fromJson(json));
  const compile = (node) => {
    const filter = filters.compileFilter(node);
    return filter && risk.DetectionRule_Spec_Condition.toJson(filter);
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
    [risk, filters] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/DetectionRule/filter.ts"),
    ]);
  });

  it("keeps the selected Service criticalities in one condition", () => {
    const json = { any: { of: [{ serviceCriticality: "HIGH" }, { serviceCriticality: "CRITICAL" }] } };
    const node = parse(json);
    assert.deepEqual(shape(node), { all: [{ serviceCriticality: ["High", "Critical"] }] });
    assert.deepEqual(compile(node), json);
    assert.deepEqual(filters.filterIssues(risk.DetectionRule_Spec_Condition.fromJson(json)), []);
  });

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
    const filter = risk.DetectionRule_Spec_Condition.fromJson({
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
      filters.filterIssues(risk.DetectionRule_Spec_Condition.fromJson({ match: `ctx.a == "${"a".repeat(8192)}"` })),
      ["A log expression must not exceed 8,192 bytes"],
    );
    assert.deepEqual(
      filters.filterIssues(
        risk.DetectionRule_Spec_Condition.fromJson({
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
    const exception = (status, metadata = { name: "failures-1a2b3" }) =>
      risk.DetectionRule_Spec_Exception.toJson(
        filters.getException(risk.Detection.fromJson({ metadata, status })),
      );
    assert.deepEqual(
      exception({
        groupBy: [
          { field: "USER", value: "alice", ref: { uid: "uid-alice", name: "alice" } },
          { field: "SOURCE_IP", value: "203.0.113.7" },
        ],
        userRef: { uid: "uid-alice", name: "alice" },
        threshold: { count: 3 },
        triage: { status: "CLOSED", verdict: "FALSE_POSITIVE", reason: "A load test" },
      }),
      {
        condition: {
          all: {
            of: [
              { userRef: { apiVersion: "core/v1", kind: "User", uid: "uid-alice", name: "alice" } },
              { sourceNetwork: "203.0.113.7" },
            ],
          },
        },
        reason: "A load test",
      },
    );
    assert.deepEqual(
      exception({
        groupBy: [{ field: "REASON", value: "INVALID_CREDENTIAL" }],
        threshold: { count: 3 },
      }),
      { condition: { reason: { exact: "INVALID_CREDENTIAL" } }, reason: "Detection failures-1a2b3" },
    );
    assert.equal(filters.getException(risk.Detection.create()), undefined);
  });

  it("offers every condition except a log expression to an exception", () => {
    const fields = (sections) => sections.flatMap((section) => section.fields);
    assert.deepEqual(
      fields(filters.EXCEPTION_FIELD_SECTIONS),
      fields(filters.FIELD_SECTIONS).filter((field) => field !== "match"),
    );
  });

  it("describes the time and the log expression of a condition", () => {
    const text = (json) => filters.valueText(risk.DetectionRule_Spec_Condition.fromJson(json));
    assert.match(text({ createdAt: { from: "2026-12-01T12:00:00Z" } }), /^after Dec [12], 2026 · /);
    assert.match(text({ createdAt: { to: "2026-12-01T12:00:00Z" } }), /^before Dec [12], 2026 · /);
    assert.match(
      text({ createdAt: { from: "2026-12-01T12:00:00Z", to: "2026-12-05T12:00:00Z" } }),
      /^Dec [12], 2026 · .+ – Dec [56], 2026 · /,
    );
    assert.equal(text({ match: "ctx.a" }), "ctx.a");
    const verb = (json) => filters.conditionVerb(filters.parseFilter(risk.DetectionRule_Spec_Condition.fromJson(json)).children[0]);
    assert.equal(verb({ match: "ctx.a" }), "is true");
    assert.equal(verb({ not: { match: "ctx.a" } }), "is false");
    assert.equal(verb({ not: { createdAt: { to: "2026-12-01T12:00:00Z" } } }), "is not within");
    assert.equal(verb({ not: { reason: { prefix: "a" } } }), "not: starts with");
  });
});

describe("Risk Detection Rules", () => {
  let risk, rules, mitre;
  const spec = (json) => risk.DetectionRule_Spec.fromJson(json);
  const valid = (json) => ({
    severity: "HIGH",
    risk: { target: "USER" },
    ...json,
  });

  before(async () => {
    [risk, rules, mitre] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/DetectionRule/rules.ts"),
      modules.load("pages/risk/mitre.ts"),
    ]);
  });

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

  it("asks for the Events and the reason of every exception", () => {
    const issues = (...exceptions) =>
      rules.specIssues(
        spec(valid({ exceptions, threshold: { groupBy: ["USER"], minCount: 3 } })),
      );
    const condition = { sourceNetwork: "192.0.2.10" };
    const reason = "The nightly scanner";
    assert.deepEqual(issues({ condition, reason }, { condition, reason, expiresAt: "2026-01-01T00:00:00Z" }), []);
    assert.deepEqual(issues({ condition, reason }, {}), [
      "Exception 2 needs a condition",
      "Exception 2 needs a reason",
    ]);
    assert.deepEqual(issues({ condition: { all: {} }, reason: "  " }), [
      "Exception 1 has a condition without a value",
      "Exception 1 needs a reason",
    ]);
    assert.deepEqual(issues({ condition: { sourceNetwork: "10.0.0" }, reason: "a".repeat(1025) }), [
      "Use IP addresses or CIDRs (10.0.0)",
      "The reason of exception 1 must not exceed 1024 characters",
    ]);
    assert.deepEqual(issues({ condition: { not: { match: "ctx.accessLog.entry.info.http.path == '/a'" } }, reason }), [
      "Exception 1 cannot use a log expression",
    ]);
    assert.deepEqual(issues(...Array.from({ length: 257 }, () => ({ condition, reason }))), [
      "Use at most 256 conditions in the whole Detection Rule",
    ]);
  });

  for (const [name, json, issue] of [
    [
      "a threshold without a minimum",
      { threshold: { groupBy: ["USER"] } },
      "Set how many Events, distinct values, data or LLM tokens are needed",
    ],
    [
      "a total without a measure",
      { threshold: { groupBy: ["USER"], sums: [{ min: "5" }] } },
      "Total 1 needs what is added up",
    ],
    [
      "a total without a minimum",
      { threshold: { groupBy: ["USER"], sums: [{ measure: "TOKENS" }] } },
      "Total 1 needs a minimum of at least 1",
    ],
    [
      "a repeated total",
      {
        threshold: {
          groupBy: ["USER"],
          sums: [
            { measure: "TOKENS", min: "1" },
            { measure: "TOKENS", min: "2" },
          ],
        },
      },
      "Total 2 repeats another total",
    ],
    [
      "a total of Events that have no size",
      {
        condition: { kind: "AUTHENTICATION" },
        threshold: { groupBy: ["USER"], sums: [{ measure: "SENT_BYTES", min: "1" }] },
      },
      "The Detection Rule can never match any Event",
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
        condition: { kind: "AUDIT" },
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
      { condition: { kind: "ACCESS" }, impossibleTravel: {} },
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
        condition: { any: { of: Array.from({ length: 9 }, (_, index) => ({ match: `ctx.a == ${index}` })) } },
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
      "The risk duration must be between 15m and 30d",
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

  it("requires a User target for scored impossible travel with an entity", () => {
    assert.deepEqual(
      rules.specIssues(spec(valid({ risk: { target: "SESSION" }, impossibleTravel: {} }))),
      ["Impossible travel can only raise the risk of Users"],
    );
  });

  it("validates the severity band, confidence and decay independently of the risk target", () => {
    const issues = (risk, confidence = 100) =>
      rules.specIssues(spec({ severity: "HIGH", confidence, impossibleTravel: {}, risk }));
    assert.deepEqual(issues({ baseScore: 51, duration: { minutes: 15 }, decayInterval: { minutes: 5 } }), []);
    assert.deepEqual(issues({ baseScore: 75 }), []);
    for (const baseScore of [50, 76]) {
      assert.deepEqual(issues({ baseScore }), ["The base score of a high Detection must be between 51 and 75"]);
    }
    assert.deepEqual(issues({}, 101), ["The confidence must be between 1 and 100"]);
    assert.deepEqual(issues({ decayInterval: { hours: 24 } }), [
      "The decay interval must be shorter than the risk duration",
    ]);
    assert.deepEqual(issues({ decayInterval: { minutes: 4 } }), [
      "The decay interval must be between 5m and 30d",
    ]);
  });

  it("validates and collects the behaviors", () => {
    const issues = (behavior) =>
      rules.specIssues(spec({ severity: "HIGH", impossibleTravel: {}, risk: { target: "USER", behavior } }));
    for (const behavior of ["", "a", "denied-access", "tier-1-denied", "a".repeat(64)]) {
      assert.deepEqual(issues(behavior), [], behavior);
    }
    for (const behavior of ["-", "-denied", "denied-", "denied--access", "Denied", "denied access", "denied_access", "a".repeat(65)]) {
      assert.deepEqual(
        issues(behavior),
        ["The behavior must be lowercase letters, digits and hyphens such as denied-access, up to 64 characters"],
        behavior,
      );
    }
    assert.deepEqual(
      rules.getBehaviors([
        undefined,
        ...["unusual-location", "", "denied-access", "unusual-location"].map((behavior) =>
          spec({ severity: "HIGH", impossibleTravel: {}, risk: { behavior } }),
        ),
      ]),
      ["denied-access", "unusual-location"],
    );
  });

  it("derives the defaults from the window and the severity", () => {
    assert.equal(rules.DEFAULT_MERGE_PERIOD, 24 * 3600);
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
      kinds({ condition: { serviceCriticality: "HIGH" }, threshold: { groupBy: ["USER"] } }),
      [ACCESS],
    );
    assert.deepEqual(
      kinds({ condition: { not: { kind: "ACCESS" } }, threshold: { groupBy: ["USER"] } }),
      [AUTHENTICATION, AUDIT],
    );
    assert.deepEqual(
      kinds({ condition: { not: { mode: "SSH" } }, threshold: { groupBy: ["USER"] } }),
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
        condition: { kind: "AUDIT" },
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
      describe({
        threshold: {
          groupBy: ["USER"],
          sums: [
            { measure: "SENT_BYTES", min: `${5 * 1024 ** 3}` },
            { measure: "RECEIVED_BYTES", min: `${1.5 * 1024 ** 2}` },
            { measure: "TOKENS", min: "50000000" },
          ],
        },
      }),
      "At least 5 GiB downloaded and 1.50 MiB uploaded and 50,000,000 LLM tokens for the same User within 5m",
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

  it("only uses the access logs to add up data and tokens", () => {
    const kinds = (sums) => rules.getKinds(spec(valid({ threshold: { groupBy: ["USER"], minCount: 1, sums } })));
    assert.equal(kinds([]).length, 3);
    assert.deepEqual(kinds([{ measure: "TOKENS", min: "1" }]), [risk.Event_Kind.ACCESS]);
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
  let risk, visibility, results, filters, matches;
  const status = (json) => risk.Detection_Status.fromJson(json);

  before(async () => {
    [risk, visibility, results, filters, matches] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("apis/visibilityv1/risk/vriskv1.ts"),
      modules.load("pages/risk/Detection/result.ts"),
      modules.load("pages/risk/Detection/filters.ts"),
      modules.load("pages/risk/Detection/matches.ts"),
    ]);
  });

  it("describes the result of every kind of rule", () => {
    for (const [json, text] of [
      [
        { threshold: { count: 36, distinctCounts: [{ field: "SOURCE_IP", count: 34 }] } },
        "36 Events and 34 distinct source IPs",
      ],
      [{ threshold: { count: 1 } }, "1 Event"],
      [
        {
          threshold: {
            count: 4210,
            sums: [
              { measure: "SENT_BYTES", value: "6657199309" },
              { measure: "TOKENS", value: "125000" },
            ],
          },
        },
        "4,210 Events, 6.20 GiB downloaded and 125,000 LLM tokens",
      ],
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

  it("fills the hours without matches", () => {
    const bucket = (startAt, count) => ({ startAt, count });
    const hours = (matchBuckets) =>
      matches.getMatchHours(status({ matchBuckets }))
        .map((hour) => [hour.startAt.toISOString().slice(8, 16), hour.count]);
    assert.deepEqual(hours([]), []);
    assert.deepEqual(hours([bucket("2026-12-16T10:00:00Z", 3)]), [["16T10:00", 3]]);
    assert.deepEqual(
      hours([bucket("2026-12-16T22:00:00Z", 3), bucket("2026-12-17T01:00:00Z", 1)]),
      [["16T22:00", 3], ["16T23:00", 0], ["17T00:00", 0], ["17T01:00", 1]],
    );
  });

  it("splits the Events between the first and the last match", () => {
    const groups = (json, times) =>
      matches.getEventGroups(
        status({ firstMatchAt: "2026-12-16T10:00:00Z", ...json }),
        times.map((createdAt) => risk.Event.fromJson({ id: createdAt, createdAt })),
      ).map((group) => [group.title, group.events.length]);
    const before = ["2026-12-16T09:58:00Z", "2026-12-16T10:00:00Z"];
    const later = ["2026-12-16T15:00:00Z"];
    assert.deepEqual(groups({ threshold: {} }, [...before, ...later]), [["First match", 2], ["Last match", 1]]);
    assert.deepEqual(groups({ threshold: {} }, before), [[undefined, 2]]);
    assert.deepEqual(groups({ newValue: {} }, [...before, ...later]), [[undefined, 3]]);
    assert.deepEqual(groups({ threshold: {} }, []), [[undefined, 0]]);
  });

  it("knows which Detections raise the risk", () => {
    const entityRef = { kind: "User", name: "alice" };
    assert.equal(results.raisesRisk(status({ state: "ACTIVE", entityRef })), true);
    assert.equal(results.raisesRisk(status({ state: "ACTIVE" })), false);
    for (const state of ["CLOSED", "RETIRED", "EXPIRED", "RETRACTED"]) {
      assert.equal(results.raisesRisk(status({ state, entityRef })), false, state);
    }
    assert.equal(results.describeResult(status({ manual: { reason: "Incident" } })), "Incident");
  });

  it("projects remaining score changes from the last match and stops at expiry", () => {
    const steps = (score, scoreExpiresAt) =>
      results.getScoreSteps(status({
        score,
        baseScore: 65,
        lastMatchAt: "2026-12-16T10:00:00Z",
        scoreExpiresAt,
        expiresAt: "2026-12-16T18:00:00Z",
      })).map((step) => [step.at.getUTCHours(), step.score]);
    assert.deepEqual(steps(40, "2026-12-16T12:00:00Z"), [[12, 15], [13, 1], [18, 0]]);
    assert.deepEqual(steps(65, "2026-12-16T14:00:00Z"), [[14, 40], [18, 0]]);
    assert.deepEqual(steps(65, "2026-12-16T18:00:00Z"), [[18, 0]]);
    assert.deepEqual(steps(0, "2026-12-16T18:00:00Z"), []);
  });

  it("filters by triage, verdict and lifecycle state independently", () => {
    const options = (search) =>
      visibility.ListDetectionOptions.toJson(filters.getListOptions(new URLSearchParams(search)));
    assert.deepEqual(options(""), {
      common: { itemsPerPage: 25 },
      triageStatuses: ["OPEN", "INVESTIGATING"],
    });
    assert.deepEqual(options("triage=all&severities[]=HIGH&userRef.name=alice&page=2"), {
      common: { page: 2, itemsPerPage: 25 },
      severities: ["HIGH"],
      userRef: { name: "alice" },
    });
    assert.deepEqual(options("triage=INVESTIGATING").triageStatuses, ["INVESTIGATING"]);
    assert.deepEqual(options("triage=all&states[]=ACTIVE&entityRef.kind=Session&entityRef.name=alice-cli"), {
      common: { itemsPerPage: 25 },
      entityRef: { apiVersion: "core/v1", kind: "Session", name: "alice-cli" },
      states: ["ACTIVE"],
    });
    assert.deepEqual(options("triage=closed&verdicts[]=FALSE_POSITIVE&states[]=CLOSED&assigneeRef.name=alice"), {
      common: { itemsPerPage: 25 },
      triageStatuses: ["CLOSED"],
      verdicts: ["FALSE_POSITIVE"],
      states: ["CLOSED"],
      assigneeRef: { name: "alice" },
    });
    assert.deepEqual(
      options("mitreTechniqueIDs[]=t1110&mitreTechniqueIDs[]=x").mitreTechniqueIDs,
      ["T1110"],
    );
  });

  it("maps the search, the sort and the flags of the inbox", () => {
    const options = (search) =>
      visibility.ListDetectionOptions.toJson(filters.getListOptions(new URLSearchParams(search)));
    assert.deepEqual(options("triage=all&query=%20alice%20&sort=severity&isUnassigned=true&isStale=true"), {
      common: { itemsPerPage: 25, query: "alice" },
      isUnassigned: true,
      isStale: true,
      orderBy: { type: "SEVERITY", mode: "DESC" },
    });
    assert.deepEqual(options("triage=all&sort=oldest").orderBy, { type: "FIRST_MATCH_AT", mode: "ASC" });
    assert.deepEqual(options("triage=all&isManual=true&isResponded=true"), {
      common: { itemsPerPage: 25 },
      origin: "MANUAL",
      isResponded: true,
    });
    assert.deepEqual(options("triage=all&sort=x&isStale=1"), { common: { itemsPerPage: 25 } });
  });

  it("only asks for the alerts unless a mode is chosen", () => {
    const modes = (search) =>
      visibility.ListDetectionOptions.toJson(filters.getListOptions(new URLSearchParams(search))).modes;
    assert.equal(modes(""), undefined);
    assert.equal(modes("mode=ALERT"), undefined);
    assert.equal(modes("mode=x"), undefined);
    assert.deepEqual(modes("mode=SIGNAL"), ["SIGNAL"]);
    assert.deepEqual(modes("mode=TEST"), ["TEST"]);
    assert.deepEqual(modes("mode=all"), ["ALERT", "SIGNAL", "TEST"]);
  });

  it("accepts the ranges of the dashboards", () => {
    const range = (value) => filters.getRange(new URLSearchParams(value === undefined ? "" : { range: value }));
    assert.equal(range("1440"), 1440);
    assert.equal(range("30"), 30);
    assert.equal(range("43200"), 43200);
    for (const value of [undefined, "", "24h", "-5", "0", "1.5", "99999999"]) {
      assert.equal(range(value), undefined, `${value}`);
    }
    assert.deepEqual([60, 1440, 43200, 90, 45].map(filters.rangeLabel), ["1h", "24h", "30d", "90m", "45m"]);
  });

  it("keeps the filters of the list behind an open Detection", () => {
    const search = (arg) => filters.getListSearch({ search: "?triage=all", ...arg });
    const drawer = "/risk/detections/a";
    assert.equal(search({ pathname: "/risk/detections" }), "?triage=all");
    assert.equal(search({ pathname: drawer, returnTo: "/risk/detections?page=2" }), "?page=2");
    assert.equal(search({ pathname: drawer, returnTo: "/risk/rules?x=1" }), "?triage=all");
    assert.equal(search({ pathname: drawer }), "?triage=all");
  });
});

describe("Risk Response Policy rules", () => {
  let risk, rules, filters, seed;
  const policy = (json) => risk.ResponsePolicy_Spec.fromJson(json);
  const action = (json) => risk.ResponseAction_Spec.fromJson(json);
  const user = { kind: "User", name: "alice" };
  const session = { kind: "Session", name: "alice-laptop" };
  before(async () => {
    [risk, rules, filters, seed] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/ResponsePolicy/rules.ts"),
      modules.load("pages/risk/ResponsePolicy/filter.ts"),
      modules.load("pages/risk/ResponseAction/seed.ts"),
    ]);
  });

  for (const json of [
    { minSeverity: "HIGH" },
    { minConfidence: 75 },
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
    it(`keeps the condition ${JSON.stringify(json).slice(0, 60)} unchanged`, () => {
      const condition = risk.ResponsePolicy_Spec_Condition.fromJson(json);
      assert.deepEqual(
        risk.ResponsePolicy_Spec_Condition.toJson(filters.compileFilter(filters.parseFilter(condition))),
        json,
      );
    });
  }

  it("accepts a complete Response Policy", () => {
    assert.deepEqual(
      rules.responsePolicyIssues(
        policy({
          mode: "REQUIRE_APPROVAL",
          condition: { not: { groupRef: { name: "sre-oncall" } } },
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
          condition: { detectionRuleRef: { name: "a" } },
          target: "SESSION",
          effects: [{ revokeSessions: {} }],
          maxActionsPerHour: 10000,
        }),
      ),
      [],
    );
  });

  it("asks for a mode, a target and an effect", () => {
    assert.deepEqual(rules.responsePolicyIssues(risk.ResponsePolicy_Spec.create()), [
      "Choose a mode",
      "Choose whether it acts on the User or only on the Session",
      "Choose at least one effect",
    ]);
  });

  for (const [name, json, issue] of [
    [
      "an unbound automatic policy",
      { mode: "AUTOMATIC", condition: { minSeverity: "HIGH" } },
      "Limit an automatic Response Policy to chosen Detection Rules",
    ],
    [
      "an empty group",
      { condition: { all: { of: [{ userType: "HUMAN" }, { any: {} }] } } },
      "The condition has an empty group",
    ],
    [
      "an unset severity",
      { condition: { minSeverity: "SEVERITY_UNSET" } },
      "Choose the severity of the condition",
    ],
    [
      "an invalid confidence",
      { condition: { minConfidence: 101 } },
      "The confidence must be between 1 and 100",
    ],
    [
      "a reference without a name",
      { condition: { userRef: {} } },
      "The condition has an empty User",
    ],
    [
      "an empty expression",
      { condition: { match: " " } },
      "Complete the expression of the condition or remove it",
    ],
    [
      "an incomplete expression",
      { condition: { match: 'ctx.user.spec.type == "HUMAN" &&' } },
      "Complete the expression of the condition or remove it",
    ],
    [
      "a too long expression",
      { condition: { match: `"${"x".repeat(8192)}" != ""` } },
      "An expression must not exceed 8,192 bytes",
    ],
    [
      "too many nested groups",
      { condition: Array.from({ length: 8 }).reduce((filter) => ({ not: filter }), { userType: "HUMAN" }) },
      "The condition has too many nested groups",
    ],
    [
      "too many conditions",
      {
        condition: {
          any: { of: Array.from({ length: 256 }, (_, index) => ({ userRef: { name: `u-${index}` } })) },
        },
      },
      "Use at most 256 conditions",
    ],
    [
      "a repeated effect",
      { effects: [{ restrictAccess: {} }, { restrictAccess: {} }] },
      "Use each effect only once",
    ],
    [
      "a step-up of a Session",
      { target: "SESSION", effects: [{ requireStepUp: { allServices: true } }] },
      "A step-up can only be required from a User, not from a single Session",
    ],
    [
      "a step-up without Services",
      { effects: [{ requireStepUp: {} }] },
      "Choose the Services to protect, or every Service",
    ],
    [
      "a step-up via TOTP with a PIN",
      {
        effects: [
          {
            requireStepUp: {
              allServices: true,
              stepUp: { authenticatorTypes: ["FIDO", "TOTP"], requireUserVerification: true },
            },
          },
        ],
      },
      "TOTP cannot check a PIN or biometrics. Only use FIDO",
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
    assert.deepEqual(issues({ entityRef: user, effect: { requireStepUp: { allServices: true } } }), []);
    assert.deepEqual(issues({ entityRef: session, effect: { requireStepUp: { allServices: true } } }), [
      "A step-up can only be required from a User, not from a single Session",
    ]);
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
    assert.deepEqual(issues({ allServices: true, namespaceRefs: [{ name: "production" }] }), [
      "Choose either every Service or specific Services and Namespaces",
    ]);
    assert.deepEqual(issues({ serviceRefs: [{ name: "payments.production" }] }), []);
    assert.deepEqual(issues({ namespaceRefs: [{ name: "staging" }] }), []);
  });

  it("requires every alternative of an automatic policy to select a Detection Rule", () => {
    const bound = (condition) => filters.isConditionBound(policy({ condition }).condition);
    const rule = { detectionRuleRef: { name: "a" } };
    const severity = { minSeverity: "HIGH" };
    assert.equal(filters.isConditionBound(undefined), false);
    assert.equal(bound({ not: rule }), false);
    assert.equal(bound({ any: { of: [rule, severity] } }), false);
    assert.equal(bound({ any: { of: [rule, { all: { of: [rule, severity] } }] } }), true);
  });

  it("describes the conditions and the Response Actions", () => {
    const detection = (condition) => rules.describeCondition(policy({ condition }));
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
      "When any Detection Rule raises a high or more severe Detection that matches its condition",
    );
    assert.equal(
      detection({ any: { of: [{ minSeverity: "HIGH" }, { userType: "HUMAN" }] } }),
      "When any Detection Rule raises a Detection that matches its condition",
    );
    assert.equal(
      detection({ not: { minSeverity: "HIGH" } }),
      "When any Detection Rule raises a Detection that matches its condition",
    );
    assert.equal(rules.describeCondition(policy({})), "When any Detection becomes active");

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
    assert.equal(
      describe(user, { requireStepUp: { allServices: true } }),
      "Require a step-up via FIDO or TOTP to access every Service for 1d",
    );
    assert.equal(
      describe(user, {
        requireStepUp: {
          duration: { hours: 2 },
          serviceRefs: [{ name: "payments.production" }],
          stepUp: { requireUserVerification: true },
        },
      }),
      "Require a step-up via FIDO with a PIN or biometrics to access payments.production for 2h",
    );
    assert.equal(
      describe(user, {
        requireStepUp: { allServices: true, stepUp: { maxAge: { minutes: 15 } } },
      }),
      "Require a step-up via FIDO or TOTP within the last 15m to access every Service for 1d",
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

describe("Detection activity", () => {
  let risk, activity;
  const user = (name) => ({ kind: "User", name, uid: `uid-${name}` });
  const describeChange = (oldValue, newValue, userRef = user("root")) =>
    activity.describeTriage(
      risk.DetectionActivity.fromJson({ userRef, triage: { ...(oldValue && { oldValue }), newValue } }),
    );

  before(async () => {
    [risk, activity] = await Promise.all([
      modules.load("apis/riskv1/riskv1.ts"),
      modules.load("pages/risk/Detection/timeline.ts"),
    ]);
  });

  it("describes what changed in the triage", () => {
    const alice = user("alice");
    for (const [oldValue, newValue, text] of [
      [undefined, { status: "INVESTIGATING", verdict: "TRUE_POSITIVE" }, "created the Detection"],
      [{ status: "OPEN" }, { status: "INVESTIGATING" }, "started to investigate"],
      [{ status: "INVESTIGATING" }, { status: "OPEN" }, "stopped investigating"],
      [{ status: "OPEN" }, { status: "CLOSED", verdict: "FALSE_POSITIVE" }, "closed it as false positive"],
      [
        { status: "OPEN" },
        { status: "INVESTIGATING", verdict: "TRUE_POSITIVE", assigneeRef: alice },
        "started to investigate, set the verdict to true positive and assigned it to alice",
      ],
      [{ status: "CLOSED", verdict: "FALSE_POSITIVE" }, { status: "OPEN" }, "reopened it"],
      [
        { status: "CLOSED", verdict: "FALSE_POSITIVE" },
        { status: "INVESTIGATING" },
        "reopened it to investigate",
      ],
      [
        { status: "CLOSED", verdict: "FALSE_POSITIVE" },
        { status: "CLOSED", verdict: "TRUE_POSITIVE" },
        "changed the verdict from false positive to true positive",
      ],
      [{ status: "OPEN" }, { status: "OPEN", verdict: "TRUE_POSITIVE" }, "set the verdict to true positive"],
      [{ status: "OPEN" }, { status: "OPEN", assigneeRef: user("root") }, "took it over"],
      [{ status: "OPEN", assigneeRef: alice }, { status: "OPEN" }, "unassigned alice"],
      [{ status: "OPEN" }, { status: "OPEN" }, "explained the triage"],
    ]) {
      assert.equal(describeChange(oldValue, newValue), text);
    }
  });

  it("merges the activity with what happened to the Detection", () => {
    const at = (minute) => new Date(Date.UTC(2026, 11, 1, 12, minute)).toISOString();
    const comment = (uid, minute) =>
      risk.DetectionActivity.fromJson({ uid, createdAt: at(minute), comment: { text: uid } });
    const item = risk.Detection.fromJson({
      metadata: { name: "a", createdAt: at(0) },
      status: {
        threshold: { count: 3 },
        responses: [{ createdAt: at(2) }],
        retirement: { reason: "DELETED", createdAt: at(9) },
      },
    });
    const keys = (activities, hasMore) =>
      activity.getTimeline(item, activities, hasMore).map(({ key }) => key);

    assert.deepEqual(keys([], false), ["retired", "response-0", "raised"]);
    assert.deepEqual(keys([comment("c", 5), comment("b", 3), comment("b", 3), comment("a", 1)], false), [
      "retired",
      "c",
      "b",
      "response-0",
      "a",
      "raised",
    ]);
    assert.deepEqual(keys([comment("c", 5), comment("b", 3)], true), ["retired", "c", "b"]);

    const manual = risk.Detection.fromJson({ metadata: { createdAt: at(0) }, status: { manual: {} } });
    assert.deepEqual(activity.getTimeline(manual, [], false), []);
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
        ["/risk", () => page.getByText("Critical Detections to triage").waitFor()],
        ["/risk/templates", () => page.getByText("Failed authentications of many Users from one IP address").first().waitFor()],
        ["/risk/entities", () => page.getByText("manual-dave", { exact: true }).waitFor()],
        ["/risk/rules", () => page.getByText("llm-guardrail-violations").first().waitFor()],
        ["/risk/rules/bulk-deletions", overview],
        ["/risk/responsepolicies", () => page.getByText("Require approval").first().waitFor()],
        ["/risk/rules/bulk-deletions/edit", () => page.getByText("What it detects").waitFor()],
        ["/risk/rules/brute-force-then-success/edit", () => page.getByText("What it detects").waitFor()],
        ["/risk/detections", () => page.getByText("Top Users").waitFor()],
        ["/risk/detections/impossible-travel-p9x3m", overview],
        ["/risk/responses", () => page.getByText("To approve").waitFor()],
        ["/risk/responses/revoke-on-travel-alice-1", overview],
        ["/risk/responsepolicies/restrict-high-risk", overview],
        ["/risk/responsepolicies/revoke-on-travel/edit", () => page.getByText("Response Actions per hour").waitFor()],
        ["/risk/responsepolicies/restrict-high-risk/edit", () => page.getByText("Only the Detections where").waitFor()],
        ["/risk/clusterconfig", () => page.getByText("Publish risk scores and levels").waitFor()],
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

  const panel = (title) =>
    page.locator("section").filter({ has: page.getByRole("heading", { name: title, exact: true }) });
  const widget = async (id) => {
    const section = page.locator(`#section-${id}`);
    await section.scrollIntoViewIfNeeded();
    return section;
  };
  const span = (request) => Math.round((Date.now() - Date.parse(request.from)) / 3600_000);

  it("summarizes the risk of the Cluster", async () => {
    await open("/risk");
    const signals = page.getByRole("region", { name: "Risk signals" });
    const tile = (label) => signals.getByRole("link", { name: new RegExp(`^${label}`, "i") });
    await tile("To triage").getByText("oldest 1d 6h").waitFor();
    assert.match(await tile("To triage").textContent(), /^To triage4/);
    assert.match(await tile("High-risk entities").textContent(), /^High-risk entities\d/);
    assert.match(await tile("Detections · 24h").textContent(), /41/);
    assert.match(await tile("True positives").textContent(), /30%/);
    assert.match(await tile("Time to triage").textContent(), /45m/);
    assert.match(await tile("Responses to approve").textContent(), /^Responses to approve1/);

    const summaries = (await calls("getClusterSummary")).map((call) => call.request);
    const totals = summaries.filter((request) => !request.common);
    const ranges = summaries.filter((request) => request.common);
    assert.ok(totals.length > 0 && ranges.length > 0);
    for (const request of summaries) {
      assert.deepEqual(request.kinds, [
        "RISK_DETECTION_RULE",
        "RISK_DETECTION",
        "RISK_RESPONSE_POLICY",
        "RISK_RESPONSE_ACTION",
      ]);
    }
    assert.equal(span(ranges[0].common), 24);
    assert.equal(ranges[0].common.compareTo, ranges[0].common.from);
  });

  it("reports what needs attention and the state of the engine", async () => {
    await open("/risk");
    const attention = panel("Needs attention");
    const card = (label) => attention.getByRole("link", { name: new RegExp(label) });
    await card("Critical Detections to triage").waitFor();
    await card("Matches that raised no Detection").waitFor();
    assert.match(await card("Confirmed threats to resolve").textContent(), /^1/);
    assert.equal(
      await card("Confirmed threats to resolve").getAttribute("href"),
      "/risk/detections?verdicts[]=TRUE_POSITIVE",
    );
    assert.match(await card("Matches that raised no Detection").textContent(), /^12/);
    assert.equal(
      await card("Detection Rules failing").getAttribute("href"),
      "/risk/rules/bulk-deletions",
    );
    await attention.getByText("2 active Detections pending", { exact: false }).waitFor();
    await attention.getByText("Response evaluation timed out").waitFor();
    assert.equal(await page.getByText("The risk is not published to Policies.").count(), 0);
    await (await widget("sources")).getByText("~1,820 logs").waitFor();
  });

  it("starts from the templates when there is no Detection Rule", async () => {
    await open("/risk", { summary: "empty" });
    await page.getByText("No Detection Rule yet.").waitFor();
    assert.equal(
      await page.getByRole("link", { name: "Start from a built-in Detection Rule" }).getAttribute("href"),
      "/risk/templates",
    );
  });

  it("says when a summary is unavailable", async () => {
    await open("/risk", { summary: "partial" });
    await page
      .getByText("Some summaries could not be loaded, so this list may be incomplete.")
      .waitFor();
    const signals = page.getByRole("region", { name: "Risk signals" });
    assert.equal(
      await signals.locator('[data-agent-label="Responses to approve"]').getAttribute("data-agent-value"),
      "unavailable",
    );
    assert.equal(
      await signals.locator('[data-agent-label="To triage"]').getAttribute("data-agent-value"),
      "4",
    );
  });

  it("queues the Detections, the entities and the Response Actions to act on", async () => {
    await open("/risk");
    await panel("Detections to triage")
      .getByText("9 Events of the first step, followed by the last step", { exact: false })
      .waitFor();
    await panel("Responses to approve")
      .getByText("Restrict access to payments.production for 4h")
      .waitFor();
    await panel("Entities at risk").getByRole("link", { name: /alice/ }).first().waitFor();
    assert.deepEqual((await calls("listDetection")).at(-1).request, {
      common: { itemsPerPage: 6 },
      triageStatuses: ["OPEN", "INVESTIGATING"],
      orderBy: { type: "SEVERITY", mode: "DESC" },
    });
    assert.deepEqual((await calls("listResponseAction")).at(-1).request, {
      common: { itemsPerPage: 6 },
      state: "PENDING_APPROVAL",
      orderBy: { type: "APPROVAL_EXPIRES_AT", mode: "ASC" },
    });
    await panel("Entities at risk").getByRole("link", { name: /alice/ }).first().click();
    await page.getByRole("searchbox", { name: "Search the entities" }).waitFor();
    assert.match(await location(), /^\/risk\/entities\?kind=(USER|SESSION)&query=alice/);
  });

  it("breaks the activity down and opens the Detections behind each number", async () => {
    await open("/risk?range=10080");
    const activity = await widget("activity");
    await activity.getByText("Raised in the last 7d, by severity").waitFor();
    await activity.getByText("Alice Moreau").waitFor();
    const points = await waitForCall("getDetectionDataPoint");
    assert.equal(points.groupBy, "SEVERITY");
    assert.equal(points.basis, "FIRST_MATCH_AT");
    assert.equal(span(points), 7 * 24);
    const link = async (name) =>
      decodeURIComponent(await activity.getByRole("link", { name }).first().getAttribute("href"));
    assert.equal(
      await link(/T1078\.004/),
      "/risk/detections?triage=all&mitreTechniqueIDs[]=T1078.004&range=10080",
    );
    assert.equal(
      await link(/203\.0\.113\.7/),
      "/risk/detections?triage=all&sourceIP=203.0.113.7&range=10080",
    );
    await activity.getByRole("link", { name: /^High & critical/ }).click();
    await page.getByRole("searchbox", { name: "Search the Detections" }).waitFor();
    await page.getByText("9 Events of the first step, followed by the last step").waitFor();
    const request = (await calls("listDetection")).at(-1).request;
    assert.deepEqual(request.severities, ["HIGH", "CRITICAL"]);
    assert.equal(request.triageStatuses, undefined);
    assert.equal(span(request.common), 7 * 24);
  });

  it("shows how each Detection Rule was judged and what the responses did", async () => {
    await open("/risk");
    const rules = await widget("rules");
    const row = rules.getByRole("row", { name: /llm-guardrail-violations/ });
    await row.getByText("63% false: tune this rule").waitFor();
    assert.equal(await rules.getByText("tune this rule").count(), 1);
    await rules.getByRole("row", { name: /impossible-travel/ }).getByText("No verdict yet").waitFor();

    const responses = await widget("responses");
    await responses.getByText("Most affected Users").waitFor();
    assert.equal((await waitForCall("getResponseActionDataPoint")).groupBy, "EFFECT_TYPE");
    await responses.getByRole("link", { name: /^restrict-high-risk/ }).click();
    await page.getByText("Response Policy: ", { exact: false }).first().waitFor();
    assert.deepEqual((await calls("listResponseAction")).at(-1).request.responsePolicyRef, {
      name: "restrict-high-risk",
    });
  });

  it("lists the Detections to triage and filters them", async () => {
    await open("/risk/detections");
    await page.getByText("9 Events of the first step, followed by the last step").waitFor();
    const request = await waitForCall("listDetection");
    assert.deepEqual(request.triageStatuses, ["OPEN", "INVESTIGATING"]);
    assert.equal(await page.getByText("36 Events", { exact: true }).count(), 0);

    await page.getByRole("button", { name: /^carol/ }).click();
    await page.getByText("9 Events of the first step", { exact: false }).waitFor({ state: "detached" });
    assert.equal(await location(), "/risk/detections?userRef.name=carol");
    await page.getByRole("button", { name: "Remove the User filter" }).click();
    await page.locator('label:has-text("Closed")').click();
    await page.getByText("36 Events", { exact: true }).waitFor();
    await page.getByText("First seen: Country Brazil").waitFor();
    assert.equal(await location(), "/risk/detections?triage=closed");
  });

  it("searches, sorts and narrows the Detections on the server", async () => {
    await open("/risk/detections?range=30");
    await page.getByText("12 Events").waitFor();
    assert.match(await page.getByRole("combobox", { name: "First match" }).inputValue(), /Last 30m/);
    await page.getByRole("searchbox", { name: "Search the Detections" }).fill("carol");
    await page.getByText("9 Events of the first step", { exact: false }).waitFor({ state: "detached" });
    assert.equal(await location(), "/risk/detections?range=30&query=carol");
    assert.equal((await calls("listDetection")).at(-1).request.common.query, "carol");

    await page.getByRole("combobox", { name: "Sort by" }).click();
    await page.getByRole("option", { name: "Highest score" }).click();
    await page.getByRole("button", { name: "More filters" }).click();
    await page.getByRole("checkbox", { name: "Without an assignee" }).click();
    await page.getByRole("button", { name: "Remove the Without an assignee filter" }).waitFor();
    await page.waitForFunction(() => {
      const last = window.riskPages.calls.filter((call) => call.method === "listDetection").at(-1);
      return last.request.isUnassigned && last.request.orderBy?.type === "SCORE";
    });
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Remove the Without an assignee filter" }).click();
    await page.getByRole("searchbox", { name: "Search the Detections" }).fill("");
    await page.getByText("9 Events of the first step", { exact: false }).waitFor();
    assert.equal(await location(), "/risk/detections?range=30&sort=score");

    const tops = (await calls("listDetectionTop")).map((call) => call.request);
    assert.deepEqual([...new Set(tops.map((item) => item.dimension))].sort(), ["DETECTION_RULE", "USER"]);
    assert.deepEqual(tops.at(-1).triageStatuses, ["OPEN", "INVESTIGATING"]);
  });

  it("keeps both of two filter changes made at once", async () => {
    await open("/risk/detections?userRef.name=carol");
    await page.getByRole("button", { name: "Remove the User filter" }).waitFor();
    await page.getByText("12 Events").waitFor();
    await page.evaluate(() => {
      document.querySelector('button[aria-label="Remove the User filter"]').click();
      [...document.querySelectorAll("label")].find((item) => item.textContent === "Closed").click();
    });
    await page.getByText("36 Events", { exact: true }).waitFor();
    assert.equal(await location(), "/risk/detections?triage=closed");
  });

  it("filters the Detections with the navigation view of high and critical ones", async () => {
    await open("/risk/detections?severities[]=HIGH&severities[]=CRITICAL");
    await page.getByText("9 Events of the first step, followed by the last step").waitFor();
    const request = await waitForCall("listDetection");
    assert.deepEqual(request.severities, ["HIGH", "CRITICAL"]);
    assert.equal(await page.getByText("12 Events").count(), 0);
  });

  it("hides the signal and test Detections until their mode is chosen", async () => {
    const mode = page.getByRole("combobox", { name: "Mode" });
    const choose = async (name) => {
      await mode.click();
      await page.getByRole("option", { name, exact: true }).click();
    };
    await open("/risk/detections", { modes: "true" });
    await page.getByText("12 Events").waitFor();
    assert.equal(await mode.inputValue(), "Alerts");
    assert.equal((await waitForCall("listDetection")).modes, undefined);
    assert.equal(await page.getByText("denied-request-burst").count(), 0);
    assert.equal(await page.getByText("new-admin-tool").count(), 0);

    await choose("Signals");
    await page.getByText("61 Events").waitFor();
    assert.equal(await location(), "/risk/detections?mode=SIGNAL");
    assert.equal(await page.getByText("12 Events").count(), 0);
    assert.equal(await page.getByText("27 Events").count(), 0);
    assert.deepEqual((await calls("listDetection")).at(-1).request.modes, ["SIGNAL"]);
    await page.waitForFunction(() =>
      window.riskPages.calls
        .filter((call) => call.method === "listDetectionTop")
        .slice(-2)
        .every((call) => call.request.modes?.[0] === "SIGNAL"),
    );

    await choose("Any mode");
    await page.getByText("27 Events").waitFor();
    await page.getByText("12 Events").waitFor();
    assert.equal(await page.getByRole("row", { name: /61 Events Signal/ }).count(), 1);
    assert.equal(await page.getByRole("row", { name: /27 Events Test/ }).count(), 1);
    await choose("Alerts");
    await page.getByText("27 Events").waitFor({ state: "detached" });
    assert.equal(await location(), "/risk/detections");
  });

  it("explains why a signal or a test Detection is hidden", async () => {
    await open("/risk/detections/denied-request-burst-a1b2c", { modes: "true" });
    await overview();
    await page.getByText("Its Detection Rule was in the signal mode", { exact: false }).waitFor();
    await page.getByText("It raises the risk until it expires", { exact: false }).waitFor();
    await open("/risk/detections/new-admin-tool-a1b2c", { modes: "true" });
    await overview();
    await page.getByText("Its Detection Rule was in the test mode, so it is not listed", { exact: false }).waitFor();
    await page.getByText("Its Detection Rule was in the test mode, so it raises no risk.").waitFor();
  });

  it("shows the signals that raise the risk of an entity", async () => {
    await open("/risk/entities", { modes: "true" });
    const row = page.getByRole("row", { name: /erin/ });
    await row.getByRole("link", { name: /15 denied-request-burst Signal/ }).waitFor();
    assert.equal(await page.getByRole("row", { name: /frank/ }).count(), 0);
    await page.getByRole("button", { name: "Close the Detections of erin" }).click();
    await modal("Close the contributing Detections").getByRole("button", { name: "Close 1 Detection" }).waitFor();
    assert.deepEqual((await waitForCall("listDetection")).modes, ["ALERT", "SIGNAL", "TEST"]);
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

  it("triages several Detections at once", async () => {
    await open("/risk/detections");
    await page.getByRole("checkbox", { name: "Select brute-force-then-success-7k2qd" }).click();
    await page.getByRole("checkbox", { name: "Select impossible-travel-p9x3m" }).click();
    await page.getByText("2 Detections selected").waitFor();
    await page.getByRole("button", { name: "Triage", exact: true }).click();
    const dialog = modal("Triage 2 Detections");
    const confirm = dialog.getByRole("button", { name: "Save triage" });
    assert.equal(await confirm.isDisabled(), true);
    await dialog.getByRole("radio", { name: /^Benign positive/ }).click();
    await dialog.getByText("They no longer raise any risk.", { exact: false }).waitFor();
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Known pentest");
    await confirm.click();
    const request = await waitForCall("triageDetection");
    assert.deepEqual(
      request.detectionRefs.map((item) => [item.uid, !!item.resourceVersion]),
      [
        ["uid-brute-force-then-success-7k2qd", true],
        ["uid-impossible-travel-p9x3m", true],
      ],
    );
    assert.equal(request.status, "CLOSED");
    assert.equal(request.verdict, "BENIGN_POSITIVE");
    assert.equal(request.reason, "Known pentest");
    await page.getByText("9 Events of the first step", { exact: false }).waitFor({ state: "detached" });
    assert.equal(await page.getByText("2 Detections selected").count(), 0);
  });

  it("triages the Detections as they were selected", async () => {
    await open("/risk/detections");
    const travel = page.getByRole("checkbox", { name: "Select impossible-travel-p9x3m" });
    await page.getByRole("checkbox", { name: "Select brute-force-then-success-7k2qd" }).click();
    await travel.click();
    const triage = page.getByRole("button", { name: "Triage", exact: true });
    await triage.click();
    const dialog = modal("Triage 2 Detections");
    await dialog.getByRole("radio", { name: /^Benign positive/ }).click();
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Known pentest");
    await page.evaluate(() => {
      window.riskPages.updateDetection("brute-force-then-success-7k2qd");
      window.riskPages.updateDetection("impossible-travel-p9x3m", 3);
    });
    await travel.waitFor({ state: "detached" });
    await dialog.getByRole("button", { name: "Save triage" }).click();
    const request = await waitForCall("triageDetection");
    assert.deepEqual(
      request.detectionRefs.map((item) => [item.uid, item.resourceVersion]),
      [
        ["uid-brute-force-then-success-7k2qd", "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b"],
        ["uid-impossible-travel-p9x3m", "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b"],
      ],
    );
    await dialog.waitFor({ state: "detached" });
    await page.getByText("1 Detection selected").waitFor();
    await triage.click();
    const again = modal("Triage the Detection");
    await again.getByRole("radio", { name: /^Benign positive/ }).click();
    await again.getByRole("textbox", { name: /Reason/ }).fill("Known pentest");
    await again.getByRole("button", { name: "Save triage" }).click();
    await again.waitFor({ state: "detached" });
    assert.deepEqual(
      (await calls("triageDetection")).map((call) => call.request.detectionRefs.length),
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

  it("investigates, closes and reopens a Detection", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    await page.getByRole("button", { name: "Investigate" }).click();
    assert.equal((await waitForCall("triageDetection")).status, "INVESTIGATING");
    await page.getByRole("button", { name: "Investigate" }).waitFor({ state: "detached" });
    await page.locator("#resource-item-drawer").getByRole("button", { name: "Triage", exact: true }).click();
    const dialog = modal("Triage the Detection");
    assert.equal(await dialog.getByRole("radio", { name: /^Investigating/ }).count(), 0);
    await dialog.getByRole("radio", { name: /^True positive/ }).click();
    const save = dialog.getByRole("button", { name: "Save triage" });
    assert.equal(await save.isEnabled(), true);
    await dialog.getByRole("radio", { name: /^Closed/ }).click();
    assert.equal(await save.isDisabled(), true);
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Contained");
    await save.click();
    await page.getByRole("button", { name: "Reopen" }).click();
    await page.getByRole("button", { name: "Investigate" }).waitFor();
    assert.deepEqual(
      (await calls("triageDetection")).map(({ request }) => [request.status, request.verdict]),
      [["INVESTIGATING", undefined], ["CLOSED", "TRUE_POSITIVE"], ["OPEN", undefined]],
    );
  });

  it("keeps the risk of a confirmed Detection until it is resolved", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    const drawer = page.locator("#resource-item-drawer");
    await drawer.getByText("Score timeline").waitFor();
    assert.equal(await drawer.getByRole("button", { name: "Resolve" }).count(), 0);
    await drawer.getByRole("button", { name: "Triage", exact: true }).click();
    let dialog = modal("Triage the Detection");
    await dialog
      .getByRole("radio", { name: /^True positive.*It keeps its full score until it is closed\./ })
      .click();
    await dialog.getByRole("button", { name: "Save triage" }).click();

    await drawer.getByRole("button", { name: "Resolve" }).waitFor();
    await drawer.getByText("Raises the risk until it is closed").waitFor();
    await drawer.getByText("Confirmed: it raises the risk with its full score until it is closed.").waitFor();
    await drawer.getByText("When it is closed", { exact: true }).waitFor();
    assert.equal(await drawer.getByText("Score timeline").count(), 0);

    await drawer.getByRole("button", { name: "Resolve" }).click();
    dialog = modal("Triage the Detection");
    await dialog.getByText("Close a real threat only once it is handled.", { exact: false }).waitFor();
    const save = dialog.getByRole("button", { name: "Save triage" });
    assert.equal(await save.isDisabled(), true);
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Password reset");
    await save.click();
    await drawer.getByText("Closed: it no longer raises any risk.").waitFor();
    assert.equal(await drawer.getByRole("button", { name: "Resolve" }).count(), 0);
    assert.deepEqual(
      (await calls("triageDetection")).map(({ request }) => [request.status, request.verdict, request.reason]),
      [[undefined, "TRUE_POSITIVE", undefined], ["CLOSED", undefined, "Password reset"]],
    );
  });

  it("requires a reason to change a closed verdict without reopening", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.getByRole("button", { name: "Triage", exact: true }).click();
    const dialog = modal("Triage the Detection");
    await dialog.getByRole("radio", { name: /^True positive/ }).click();
    const save = dialog.getByRole("button", { name: "Save triage" });
    assert.equal(await save.isDisabled(), true);
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Incident confirmed");
    await save.click();
    const request = await waitForCall("triageDetection");
    assert.equal(request.verdict, "TRUE_POSITIVE");
    assert.equal(request.status, undefined);
    assert.equal(request.reason, "Incident confirmed");
    await dialog.waitFor({ state: "detached" });
    await page.getByRole("button", { name: "Reopen" }).waitFor();
  });

  const activity = async () => {
    await page.getByRole("radiogroup", { name: "Overview content" }).locator('label:has-text("Activity")').click();
    const list = page.getByRole("list", { name: "Activity" });
    await list.waitFor();
    return list;
  };

  it("shows who triaged a Detection, why, and what else happened to it", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    const entries = (await activity()).getByRole("listitem");
    const texts = await entries.allInnerTexts();
    assert.equal(texts.length, 4);
    assert.match(texts[0], /^root closed it as benign positive\s[^]*Planned cleanup of the staging Namespace\.$/);
    assert.match(texts[1], /^alice commented\s[^]*Asked bob about it\.\nThe cleanup is in the ticket/);
    assert.match(texts[2], /^alice started to investigate and assigned it to root\s[^]*On call this week\.$/);
    assert.match(texts[3], /^Raised by bulk-deletions/);
  });

  it("comments on a Detection and keeps the text when it fails", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    const list = await activity();
    const field = page.getByRole("textbox", { name: "Comment" });
    const add = page.getByRole("button", { name: "Add comment" });
    assert.equal(await add.isDisabled(), true);
    await field.fill("   ");
    assert.equal(await add.isDisabled(), true);
    await field.fill("é".repeat(4097));
    await page.getByText("Use at most 4096 characters").waitFor();
    assert.equal(await add.isDisabled(), true);

    await field.fill("fail");
    await add.click();
    await page.getByText("The riskman is unavailable", { exact: false }).first().waitFor();
    assert.equal(await field.inputValue(), "fail");

    await field.fill(" Reviewed with bob\n<b>twice</b> ");
    await add.click();
    await list.getByText("Reviewed with bob").waitFor();
    assert.match(
      (await list.getByRole("listitem").allInnerTexts())[0],
      /^root commented\s[^]*Reviewed with bob\n<b>twice<\/b>$/,
    );
    assert.equal(await field.inputValue(), "");
    const request = (await calls("createDetectionComment")).at(-1).request;
    assert.equal(request.text, "Reviewed with bob\n<b>twice</b>");
    assert.equal(request.detectionRef.uid, "uid-bulk-deletions-q1w8e");
    assert.equal((await calls("triageDetection")).length, 0);
  });

  it("adds each triage to the activity and does not keep the reason of a reopened Detection", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    const list = await activity();
    await page.getByRole("button", { name: "Reopen" }).click();
    await list.getByText("reopened it").waitFor();
    assert.equal(await list.getByRole("listitem").count(), 5);
    await list.getByText("Planned cleanup of the staging Namespace.").waitFor();
    await page.getByRole("radiogroup", { name: "Overview content" }).locator('label:has-text("Details")').click();
    await page.getByText("No reason was given.", { exact: false }).waitFor();
    assert.equal(await page.getByText("Planned cleanup of the staging Namespace.").count(), 0);
  });

  it("loads the earlier activity of a Detection", async () => {
    await open("/risk/detections/llm-guardrail-violations-z5v6b");
    await overview();
    const list = await activity();
    await list.getByText("Note 60", { exact: true }).waitFor();
    assert.equal(await list.getByRole("listitem").count(), 50);
    assert.equal(await list.getByText("Raised by", { exact: false }).count(), 0);
    const more = page.getByRole("button", { name: "Show earlier activity" });
    await more.click();
    await list.getByText("Note 1", { exact: true }).waitFor();
    assert.equal(await list.getByRole("listitem").count(), 61);
    await more.waitFor({ state: "detached" });
    assert.match((await list.getByRole("listitem").allInnerTexts()).at(-1), /^Raised by llm-guardrail-violations/);
  });

  it("says when the activity is unavailable", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e", { activity: "error" });
    await overview();
    await page.getByRole("radiogroup", { name: "Overview content" }).locator('label:has-text("Activity")').click();
    await page.getByText("The service is temporarily unavailable. Try again shortly.").waitFor();
    assert.equal(await page.getByRole("list", { name: "Activity" }).count(), 0);
  });

  for (const [theme, width] of [
    ["light", 1440],
    ["dark", 390],
  ]) {
    it(`fits the activity in the ${theme} theme at ${width}px`, async () => {
      await page.setViewportSize({ width, height: 1000 });
      await open("/risk/detections/bulk-deletions-q1w8e", { theme });
      await overview();
      await activity();
      assert.deepEqual(await overflow(), []);
    });
  }

  it("explains that an expired or closed Detection does not raise the risk", async () => {
    await open("/risk/detections/impossible-travel-p9x3m");
    await overview();
    await page
      .getByText("Netherlands to Singapore, 10,512 km apart within 45m")
      .first()
      .waitFor();
    await page.getByText("Expired: it no longer raises any risk.").waitFor();
    await page.getByText("Asking alice about the trip.", { exact: false }).waitFor();
    await page.getByText("14,016 km/h").waitFor();
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.getByText("Closed: it no longer raises any risk.").waitFor();
    assert.equal(await page.getByRole("button", { name: "Respond" }).count(), 0);
  });

  it("shows what happened in the logs of the evidence Events", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    await events();
    const request = await waitForCall("listDetectionEvent");
    assert.equal(request.detectionRef.uid, "uid-brute-force-then-success-7k2qd");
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
    await page.getByText("High criticality", { exact: true }).waitFor();
  });

  it("adds an exception to the rule of a closed Detection", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.getByRole("button", { name: "Add exception" }).click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await location(), "/risk/rules/bulk-deletions/edit");
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.deepEqual(request.spec.exceptions, [
      {
        condition: { userRef: { apiVersion: "core/v1", kind: "User", uid: "uid-bob", name: "bob" } },
        reason: "Planned cleanup of the staging Namespace.",
      },
    ]);
    assert.equal(request.spec.condition.all.of.length, 3);
  });

  it("edits the exceptions of a Detection Rule", async () => {
    await open("/risk/rules/impossible-travel/edit");
    await page.getByText("What it detects").waitFor();
    const exception = (index) => page.getByRole("listitem", { name: `Exception ${index}`, exact: true });
    assert.equal(
      await exception(1).getByRole("textbox", { name: "Reason" }).inputValue(),
      "The egress of the corporate VPN",
    );
    await page.getByRole("button", { name: "Remove exception 1", exact: true }).click();
    await exception(2).waitFor({ state: "detached" });
    assert.equal(await exception(1).getByRole("textbox", { name: "Reason" }).inputValue(), "A business trip");

    await page.getByRole("button", { name: "Add exception", exact: true }).click();
    await page.getByText("Exception 2 needs a condition", { exact: true }).waitFor();
    await page.getByText("Exception 2 needs a reason", { exact: true }).waitFor();
    await exception(2).getByRole("button", { name: "Add condition" }).click();
    assert.equal(await page.getByRole("menuitem", { name: /^Log expression/ }).count(), 0);
    await page.getByRole("menuitem", { name: /^Source network/ }).click();
    const network = exception(2).getByPlaceholder("10.0.0.0/8, 192.0.2.10");
    await network.fill("198.51.100.7");
    await network.press("Enter");
    await exception(2).getByRole("textbox", { name: "Reason" }).fill("The nightly scanner");
    await exception(2).getByText("Never expires").click();
    await page.getByRole("button", { name: "In 1 week", exact: true }).click();
    assert.equal(await page.getByText("Exception 2 needs", { exact: false }).count(), 0);
    await page.setViewportSize({ width: 390, height: 1000 });
    assert.deepEqual(await overflow(), []);
    await page.setViewportSize({ width: 1440, height: 1000 });

    await page.getByRole("button", { name: "Run preview" }).click();
    assert.equal((await waitForCall("previewDetectionRule")).spec.exceptions.length, 2);
    await page.getByRole("button", { name: "Save changes" }).click();
    const { exceptions } = (await waitForCall("updateDetectionRule")).spec;
    assert.deepEqual(exceptions.map((item) => item.reason), ["A business trip", "The nightly scanner"]);
    assert.deepEqual(exceptions[1].condition, { sourceNetwork: "198.51.100.7" });
    const days = (Date.parse(exceptions[1].expiresAt) - Date.now()) / 86400_000;
    assert.ok(days > 6 && days < 8, `${days}`);
  });

  it("shows the exceptions of a Detection Rule", async () => {
    await open("/risk/rules/impossible-travel");
    await overview();
    await page.getByText("The egress of the corporate VPN", { exact: true }).waitFor();
    await page.getByText(/^A business trip · Expired /).waitFor();
    await page.getByText("192.0.2.0/24", { exact: true }).waitFor();
  });

  it("does not add an exception to another Detection Rule with the same name", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.evaluate(() => window.riskPages.replaceRule("bulk-deletions"));
    await page.getByRole("button", { name: "Add exception" }).click();
    await page.getByText("Its exception has not been added to this one", { exact: false }).waitFor();
    assert.equal(await location(), "/risk/rules/bulk-deletions/edit");
    assert.equal(await page.getByRole("button", { name: "Remove bob" }).count(), 0);
    assert.equal(await page.getByRole("button", { name: "Remove exception 1" }).count(), 0);
  });

  it("removes the selected resources of a condition with the keyboard", async () => {
    await open("/risk/detections/bulk-deletions-q1w8e");
    await overview();
    await page.getByRole("button", { name: "Add exception" }).click();
    await page.getByText("What it detects").waitFor();
    const exception = page.getByRole("listitem", { name: "Exception 1", exact: true });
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
    assert.equal(request.spec.detectionRef.name, "brute-force-then-success-7k2qd");
  });

  it("searches and filters the Detection Rules on the server", async () => {
    await open("/risk/rules?common.query=travel");
    await page.getByText("impossible-travel").first().waitFor();
    assert.equal(await page.getByText("bulk-deletions").count(), 0);
    assert.equal((await waitForCall("listDetectionRule")).common.query, "travel");

    await open("/risk/rules");
    await page.getByText("bulk-deletions").first().waitFor();
    await page.getByRole("combobox", { name: "Rule", exact: true }).click();
    await page.getByRole("option", { name: "Impossible travel" }).click();
    await page.getByText("bulk-deletions").first().waitFor({ state: "detached" });
    assert.equal((await calls("listDetectionRule")).at(-1).request.type, "IMPOSSIBLE_TRAVEL");
    assert.equal(await location(), "/risk/rules?type=IMPOSSIBLE_TRAVEL");
  });

  it("summarizes the Detection Rules, the Response Policies and the Response Actions", async () => {
    const link = (name) => page.getByRole("link", { name }).first();
    await open("/risk/rules");
    await link(/Impossible travel/).waitFor();
    assert.equal(
      await link(/Impossible travel/).getAttribute("href"),
      "/risk/rules?type=IMPOSSIBLE_TRAVEL",
    );
    await open("/risk/responsepolicies");
    await link(/Restrict access/).waitFor();
    await open("/risk/responses");
    await link(/To approve/).waitFor();
    await link(/Manual/).click();
    await page.getByText("restrict-high-risk-alice-1").waitFor({ state: "detached" });
    await page.getByText("manual-carol-revoke").first().waitFor();
    assert.equal((await calls("listResponseAction")).at(-1).request.origin, "USER");
    assert.equal((await calls("getResponseActionSummary")).length, 1);
  });

  it("shows and filters the mode of the Detection Rules", async () => {
    await open("/risk/rules", { modes: "true" });
    await page.getByText("new-admin-tool").first().waitFor();
    await page.getByRole("link", { name: /^1\s*Signal|Signal\s*1$/ }).first().click();
    await page.getByText("new-admin-tool").first().waitFor({ state: "detached" });
    await page.getByText("denied-request-burst").first().waitFor();
    assert.equal(await location(), "/risk/rules?mode=SIGNAL");
    assert.equal((await calls("listDetectionRule")).at(-1).request.mode, "SIGNAL");

    await open("/risk/rules/denied-request-burst", { modes: "true" });
    await overview();
    await page.getByText("Too weak to triage alone", { exact: false }).first().waitFor();
    await page
      .getByRole("radiogroup", { name: "Overview content" })
      .locator('label:has-text("Detections")')
      .click();
    await page.getByText("61 Events").waitFor();
    assert.deepEqual((await waitForCall("listDetection")).modes, ["ALERT", "SIGNAL", "TEST"]);
    await page
      .getByRole("radiogroup", { name: "Overview content" })
      .locator('label:has-text("Last 14 days")')
      .click();
    assert.deepEqual((await waitForCall("getDetectionSummary")).modes, ["ALERT", "SIGNAL", "TEST"]);
    assert.deepEqual((await waitForCall("getDetectionDataPoint")).modes, ["ALERT", "SIGNAL", "TEST"]);
  });

  it("changes the mode of a Detection Rule", async () => {
    await open("/risk/rules/bulk-deletions/edit");
    await page.getByText("What it detects").waitFor();
    assert.equal(await radio("Mode", "Alert").getAttribute("aria-checked"), "true");
    assert.equal(await page.getByText("Ignored in the test mode.").count(), 0);
    await radio("Mode", "Test").click();
    await page.getByText("Ignored in the test mode.").waitFor();
    await radio("Mode", "Signal").click();
    await page.getByText("Ignored in the test mode.").waitFor({ state: "detached" });
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.equal(request.spec.mode, "SIGNAL");
    assert.equal(request.spec.risk.target, "USER");
  });

  it("shows the last 14 days of a Detection Rule and of a Response Policy", async () => {
    await open("/risk/rules/brute-force-then-success");
    await overview();
    await page
      .getByRole("radiogroup", { name: "Overview content" })
      .locator('label:has-text("Last 14 days")')
      .click();
    await page.getByText("30% true positives").waitFor();
    const request = await waitForCall("getDetectionSummary");
    assert.equal(request.detectionRuleRef.name, "brute-force-then-success");
    assert.equal(span(request.common), 14 * 24);

    await open("/risk/responsepolicies/restrict-high-risk");
    await page.getByText("8 applied · 2 to approve · 2 simulated · 1 failed").waitFor();
    assert.equal(
      (await waitForCall("getResponseActionSummary")).responsePolicyRef.name,
      "restrict-high-risk",
    );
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
    assert.deepEqual(request.spec.condition, authentication("FAILURE"));
    assert.equal(request.spec.severity, "HIGH");
    assert.deepEqual(request.spec.mitreTechniqueIDs, ["T1110"]);
  });

  it("edits the data and the tokens that a Detection Rule adds up", async () => {
    const minimum = (index) => page.getByRole("textbox", { name: `Minimum of total ${index}` });
    const choose = async (name, option) => {
      await page.getByRole("combobox", { name }).click();
      await page.getByRole("option", { name: option, exact: true }).click();
    };
    await open("/risk/templates", { sums: "true" });
    await page.getByRole("button", { name: "Create Detection Rule: Large amount of downloaded data" }).click();
    await page.getByText("What it detects").waitFor();
    assert.equal(await minimum(1).inputValue(), "5");
    assert.equal(await page.getByRole("combobox", { name: "Unit of total 1" }).inputValue(), "GiB");
    await page.getByText("At least 5 GiB downloaded for the same User within 1h").first().waitFor();

    await minimum(1).fill("1536");
    assert.equal(await page.getByRole("combobox", { name: "Unit of total 1" }).inputValue(), "GiB");
    await choose("Unit of total 1", "MiB");
    assert.equal(await minimum(1).inputValue(), "1,536");
    await page.getByText("At least 1.50 GiB downloaded for the same User within 1h").first().waitFor();

    await page.getByRole("button", { name: "Add up data or tokens" }).click();
    assert.equal(await page.getByRole("combobox", { name: "Measure of total 2" }).inputValue(), "Uploaded data");
    await choose("Measure of total 2", "LLM tokens");
    assert.equal(await minimum(2).inputValue(), "1,000,000");
    assert.equal(await page.getByRole("combobox", { name: "Unit of total 2" }).count(), 0);
    await minimum(2).fill("250000");
    await page.getByRole("button", { name: "Add up data or tokens" }).click();
    assert.equal(await page.getByRole("button", { name: "Add up data or tokens" }).count(), 0);
    await page.getByRole("button", { name: "Remove total 3" }).click();

    await page.getByRole("button", { name: "Create DetectionRule" }).click();
    const request = await waitForCall("createDetectionRule");
    assert.deepEqual(request.spec.threshold, {
      groupBy: ["USER"],
      sums: [
        { measure: "SENT_BYTES", min: `${1536 * 1024 ** 2}` },
        { measure: "TOKENS", min: "250000" },
      ],
      window: { minutes: 60 },
    });
  });

  it("shows the data and the tokens of a Detection", async () => {
    await open("/risk/detections/large-downloads-d4t4x", { sums: "true" });
    await overview();
    await page.getByText("4,210 Events and 6.20 GiB downloaded").first().waitFor();
    await page.getByText("Downloaded data", { exact: true }).waitFor();
    await page.getByText("6.20 GiB", { exact: true }).waitFor();
    await events();
    await page.getByText("1.50 GiB downloaded · 2 KiB uploaded", { exact: true }).waitFor();
    await page.getByText("900 Bytes downloaded · 125,000 LLM tokens", { exact: true }).waitFor();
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

  it("filters access Events by Service criticality", async () => {
    await open("/risk/rules/llm-guardrail-violations/edit");
    await page.getByText("What it detects").waitFor();
    await page.getByRole("button", { name: "Add condition", exact: true }).click();
    await page.getByRole("menuitem", { name: /^Service criticality/ }).click();
    const levels = page.getByRole("group", { name: "Service criticality", exact: true });
    await levels.getByRole("button", { name: "High" }).click();
    await levels.getByRole("button", { name: "Critical" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.deepEqual(request.spec.condition.all.of.at(-1), {
      any: { of: [{ serviceCriticality: "HIGH" }, { serviceCriticality: "CRITICAL" }] },
    });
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
    assert.deepEqual(request.spec.condition, {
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
    assert.deepEqual(request.spec.condition.not.all.of.slice(0, 2), [
      { sourceNetwork: "10.20.0.0/16" },
      { userType: "WORKLOAD" },
    ]);
    assert.ok(request.spec.condition.not.all.of[2].createdAt.to);
  });

  it("shares a behavior between Detection Rules", async () => {
    await open("/risk/rules/brute-force-then-success", {});
    await overview();
    await page.getByText("Its own", { exact: true }).waitFor();

    await open("/risk/rules/brute-force-then-success/edit");
    const behavior = page.getByRole("combobox", { name: "Behavior" });
    await behavior.click();
    await page.getByRole("option", { name: "cluster-administration", exact: true }).waitFor();
    await behavior.fill("Unusual");
    await page.getByText("The behavior must be lowercase letters", { exact: false }).first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes" }).isDisabled(), true);
    await behavior.fill("unusual");
    await page.getByRole("option", { name: "unusual-location", exact: true }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.deepEqual(request.spec.risk, { target: "USER", behavior: "unusual-location" });

    await open("/risk/rules/impossible-travel");
    await overview();
    await page.getByText("unusual-location", { exact: true }).waitFor();
  });

  it("resets the score when the severity changes and preserves the confidence", async () => {
    await open("/risk/rules/brute-force-then-success/edit");
    await page.getByPlaceholder("Default: 65").fill("72");
    await page.getByPlaceholder("Unknown", { exact: true }).fill("85");
    await radio("Severity", "Critical").click();
    const score = page.getByPlaceholder("Default: 90");
    assert.equal(await score.inputValue(), "");
    await score.fill("95");
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateDetectionRule");
    assert.equal(request.spec.confidence, 85);
    assert.equal(request.spec.severity, "CRITICAL");
    assert.deepEqual(request.spec.risk, { target: "USER", baseScore: 95 });
  });

  it("previews the current rule over the chosen time range", async () => {
    await open("/risk/rules/brute-force-then-success/edit", { partial: "true" });
    await page.getByText("What it detects").waitFor();
    await page.locator('label:has-text("7 days")').click();
    await page.getByRole("button", { name: "Run preview" }).click();
    const request = await waitForCall("previewDetectionRule");
    assert.equal(Math.round((Date.now() - Date.parse(request.from)) / 3600_000), 7 * 24);
    assert.equal(Date.parse(request.to) - Date.parse(request.from), 7 * 24 * 3600_000);
    assert.equal(request.spec.sequence.minFirstCount, 5);
    await page.getByText("3 Detections", { exact: true }).waitFor();
    await page.getByText("Partial result.").waitFor();
    await page.getByText(/^Learning until /).waitFor();
    await page.getByText("1 expression could not be evaluated for some logs.").waitFor();
    await page.getByText("no such overload", { exact: false }).waitFor();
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
      "/risk/detections?triage=all&mode=all&detectionRuleRef.name=bulk-deletions",
    );
  });

  it("shows that a Detection Rule is still learning", async () => {
    await open("/risk/rules/new-country", { evaluation: "learning" });
    await overview();
    await page.getByText("Still learning", { exact: true }).waitFor();
    await page.getByText(/^Learning until /).first().waitFor();
    await page.getByText("Learning", { exact: true }).first().waitFor();
    assert.equal(await page.getByText("could not be evaluated", { exact: false }).count(), 0);
    await open("/risk/rules", { evaluation: "learning" });
    await page.getByText("Learning", { exact: true }).waitFor();
    await page.getByText("Failing", { exact: true }).waitFor();
    await open("/risk", { evaluation: "learning" });
    assert.equal(
      await page.getByRole("link", { name: /Detection Rules still learning/ }).getAttribute("href"),
      "/risk/rules/new-country",
    );
  });

  it("shows the expressions of a Detection Rule that cannot be evaluated", async () => {
    await open("/risk/rules/new-country", { evaluation: "errors" });
    await overview();
    await page.getByText("1 expression could not be evaluated for some logs.").waitFor();
    await page.getByText("ctx.accessLog.entry.common.isPublic > 1", { exact: true }).waitFor();
    await page.getByText("no such overload", { exact: false }).waitFor();
    await page.getByText("Expression errors", { exact: true }).first().waitFor();
    await open("/risk", { evaluation: "errors" });
    assert.equal(
      await page.getByRole("link", { name: /Detection Rules with expression errors/ }).getAttribute("href"),
      "/risk/rules/new-country",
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
    assert.equal(approved.responseActionRef.uid, "uid-restrict-high-risk-alice-1");
    assert.equal(approved.responseActionRef.resourceVersion, "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b");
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
    assert.equal(request.responseActionRef.resourceVersion, "019a3b2c-7d4e-7f10-8a2b-3c4d5e6f7a8b");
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

  it("creates a manual Detection for a selected Session from the inbox", async () => {
    await open("/risk/detections");
    await page.getByRole("button", { name: "Create Detection" }).click();
    const dialog = modal("Create a Detection");
    await dialog.locator('label:has-text("Session")').click();
    await dialog.getByRole("button", { name: "Select a Session…" }).click();
    await page.getByRole("option", { name: /alice-laptop/ }).click();
    await dialog.getByRole("radio", { name: /^High/ }).click();
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Leaked credentials");
    await dialog.getByRole("button", { name: "Create Detection" }).click();
    const request = await waitForCall("createDetection");
    assert.equal(request.entityRef.kind, "Session");
    assert.equal(request.entityRef.uid, "uid-alice-laptop");
    assert.equal(request.severity, "HIGH");
    assert.equal(request.baseScore, undefined);
    await page.getByText("Leaked credentials", { exact: true }).waitFor();
  });

  it("searches and sorts the entities on the server", async () => {
    await open("/risk/entities");
    await page.getByText("manual-dave", { exact: true }).waitFor();
    await page.getByText("2 Users and 1 Session at risk from 3 active Detections · highest score 90").waitFor();
    await page.getByRole("searchbox", { name: "Search the entities" }).fill("dave");
    await page.getByRole("button", { name: "Create a Detection for alice" }).first().waitFor({ state: "detached" });
    await page.getByRole("combobox", { name: "Sort by" }).click();
    await page.getByRole("option", { name: "Most Detections" }).click();
    await page.waitForFunction(() => {
      const last = window.riskPages.calls.filter((call) => call.method === "listEntityRisk").at(-1);
      return last.request.common.query === "dave" && last.request.orderBy?.type === "CONTRIBUTION_COUNT";
    });
    await page.getByRole("searchbox", { name: "Search the entities" }).fill("nobody");
    await page.getByText("No User or Session matches the filters").waitFor();

    await open("/risk/entities?detectionRuleRef.name=impossible-travel");
    const filter = page.getByRole("button", { name: "Remove the Detection Rule filter" });
    await filter.waitFor();
    assert.equal((await waitForCall("listEntityRisk")).detectionRuleRef.name, "impossible-travel");
    await filter.click();
    await filter.waitFor({ state: "detached" });
    assert.equal(await location(), "/risk/entities");
  });

  it("filters entities by level and creates a manual Detection with a score", async () => {
    await open("/risk/entities?kind=USER&minLevel=HIGH");
    await page.getByText("manual-dave", { exact: true }).waitFor();
    const list = await waitForCall("listEntityRisk");
    assert.equal(list.kind, "USER");
    assert.equal(list.minLevel, "HIGH");
    assert.equal(await page.getByRole("link", { name: /carol-cli/ }).count(), 0);

    await page.getByRole("button", { name: "Create a Detection for alice" }).click();
    const dialog = modal("Create a Detection");
    const confirm = dialog.getByRole("button", { name: "Create Detection" });
    await dialog.getByRole("radio", { name: /^Critical/ }).click();
    assert.equal(await confirm.isDisabled(), true);
    await dialog.getByPlaceholder("Default: 90").fill("95");
    await dialog.getByRole("textbox", { name: /Reason/ }).fill(" Phishing ");
    await confirm.click();
    const request = await waitForCall("createDetection");
    assert.equal(request.entityRef.kind, "User");
    assert.equal(request.entityRef.uid, "uid-alice");
    assert.equal(request.severity, "CRITICAL");
    assert.equal(request.baseScore, 95);
    assert.equal(request.reason, "Phishing");
    await dialog.waitFor({ state: "detached" });
    const row = page.getByRole("row", { name: /alice/ });
    await row.getByRole("link", { name: /95 manual/ }).waitFor();
    await row.getByText("When closed", { exact: true }).waitFor();
    assert.equal(request.duration, undefined);
    assert.equal(await row.count(), 1);
  });

  it("shows what every Detection adds to the risk of an entity", async () => {
    await open("/risk/entities?query=grace", { behaviors: "true" });
    await page.getByText("plus 15% of the highest score of every other behavior, up to 25 more", { exact: false }).waitFor();
    const row = page.getByRole("row", { name: /grace/ });
    await row.getByText("77/100", { exact: true }).waitFor();
    assert.equal(
      await row.getByRole("link", { name: "65 travel" }).getAttribute("title"),
      "Score 65, the highest score\nBehavior: unusual-location",
    );
    assert.equal(
      await row.getByRole("link", { name: "+6 denied-breadth" }).getAttribute("title"),
      "Score 40, adds 6 as another behavior\nBehavior: denied-access",
    );
    assert.equal(
      await row.getByRole("link", { name: "+6 dns-tunneling" }).getAttribute("title"),
      "Score 40, adds 6 as another behavior",
    );
    assert.equal(await row.getByText("denied-burst").count(), 0);
    await row.getByRole("link", { name: "View all 5 Detections", exact: true }).waitFor();
  });

  it("only uses the highest score after the behaviors are no longer combined", async () => {
    await open("/risk/clusterconfig", { behaviors: "true" });
    await page.getByRole("switch", { name: "Combine different behaviors" }).click();
    await page.getByText("The risk score is only the highest score", { exact: false }).waitFor();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateClusterConfig");
    assert.deepEqual(request.spec.scoring, { isHighestOnly: true });
    assert.equal(request.spec.publication, undefined);
    assert.equal(request.spec.response.protectedUserRefs[0].name, "root");

    await page.getByRole("switch", { name: "Combine different behaviors" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    await page.waitForFunction(
      () => window.riskPages.calls.filter((call) => call.method === "updateClusterConfig").length === 2,
    );
    assert.equal((await calls("updateClusterConfig")).at(-1).request.spec.scoring, undefined);
  });

  it("closes only the active Detections contributing to a Session", async () => {
    await open("/risk/entities");
    await page.getByRole("button", { name: "Close the Detections of carol-cli" }).click();
    const dialog = modal("Close the contributing Detections");
    const confirm = dialog.getByRole("button", { name: "Close 1 Detection" });
    const list = await waitForCall("listDetection");
    assert.equal(list.entityRef.kind, "Session");
    assert.equal(list.entityRef.uid, "uid-carol-cli");
    assert.deepEqual(list.states, ["ACTIVE"]);
    assert.equal(list.common.itemsPerPage, 100);
    await dialog.getByRole("radio", { name: /^False positive/ }).click();
    assert.equal(await confirm.isDisabled(), true);
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("Testing guardrails");
    await confirm.click();
    const request = await waitForCall("triageDetection");
    assert.equal(request.status, "CLOSED");
    assert.equal(request.verdict, "FALSE_POSITIVE");
    assert.deepEqual(request.detectionRefs.map((ref) => ref.uid), ["uid-llm-guardrail-violations-z5v6b"]);
    assert.ok(request.detectionRefs[0].resourceVersion);
    await dialog.waitFor({ state: "detached" });
    await page.getByRole("row", { name: /carol-cli/ }).waitFor({ state: "detached" });
  });

  it("shows how an ongoing problem continued in one Detection", async () => {
    await open("/risk/detections/failed-authentications-c8n4s", { ongoing: "true" });
    await overview();
    await page.getByText("At most 41 in an hour").waitFor();
    assert.equal(await page.getByRole("listitem").filter({ hasText: /: \d+ match/ }).count(), 9);
    await page.setViewportSize({ width: 390, height: 1000 });
    assert.deepEqual(await overflow(), []);
    await events();
    const headers = page.getByRole("rowheader");
    await headers.first().waitFor();
    assert.deepEqual(await headers.allTextContents(), ["First match", "Last match"]);
    await page.getByRole("radiogroup", { name: "Overview content" }).locator('label:has-text("Responses")').click();
    await page.getByText("Another Response Action is already pending or in effect").waitFor();
    await page.getByRole("link", { name: /restrict-high-risk-alice-1/ }).first().waitFor();
    await page.getByRole("link", { name: /revoke-on-travel-alice-1/ }).first().waitFor();
  });

  it("shows Response Actions and reasons for skipped policies on the Detection", async () => {
    await open("/risk/detections/brute-force-then-success-7k2qd");
    await overview();
    await page.getByRole("radiogroup", { name: "Overview content" }).locator('label:has-text("Responses")').click();
    await page.getByText("Over the hourly limit of Response Actions").waitFor();
    await page.getByRole("link", { name: /restrict-high-risk-alice-1/ }).first().waitFor();
  });

  it("removes the assignee without changing the status or verdict", async () => {
    await open("/risk/detections/impossible-travel-p9x3m");
    await overview();
    await page.getByRole("button", { name: "Triage", exact: true }).click();
    const dialog = modal("Triage the Detection");
    await dialog.getByRole("checkbox", { name: "Remove the assignee" }).check();
    await dialog.getByRole("button", { name: "Save triage" }).click();
    const request = await waitForCall("triageDetection");
    assert.equal(request.unassign, true);
    assert.equal(request.assigneeRef, undefined);
    assert.equal(request.status, undefined);
    assert.equal(request.verdict, undefined);
  });

  it("explains a retracted Detection and a cancelled Response Action", async () => {
    await open("/risk/detections/brute-force-then-success-m3r8t");
    await overview();
    await page.getByText("Logs that arrived late show", { exact: false }).waitFor();
    await page.getByText("Retracted: it no longer raises any risk.").waitFor();
    await open("/risk/responses/restrict-high-risk-bob-1");
    await overview();
    await page.getByText("Cancelled").first().waitFor();
    await page.getByText("closed before the effect", { exact: false }).waitFor();
    await page.getByRole("link", { name: /bulk-deletions-q1w8e/ }).first().waitFor();
  });

  it("chooses the Detections and the Services of a Response Policy", async () => {
    await open("/risk/responsepolicies/revoke-on-travel/edit");
    await page.getByText("Response Actions per hour").waitFor();
    const save = page.getByRole("button", { name: "Save changes" });
    await page.getByRole("button", { name: "Remove severity" }).click();
    await page.getByRole("button", { name: "Remove detection rule" }).click();
    await page.getByText("Limit an automatic Response Policy to chosen Detection Rules").first().waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.getByRole("button", { name: "Add condition" }).click();
    await page.getByRole("menuitem", { name: /^Severity/ }).click();
    await radio("Severity", "Medium").click();
    assert.equal(await save.isDisabled(), true);
    await radio("Mode", "Require approval").click();
    await page.locator('label:has-text("Chosen Services")').click();
    await page.getByText("Choose the Services to restrict, or every Service").first().waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.locator('label:has-text("Every Service")').click();
    await save.click();
    const request = await waitForCall("updateResponsePolicy");
    assert.equal(request.spec.mode, "REQUIRE_APPROVAL");
    assert.deepEqual(request.spec.condition, { minSeverity: "MEDIUM" });
    assert.deepEqual(request.spec.effects.at(-1), {
      restrictAccess: { duration: { hours: 1 }, allServices: true },
    });
  });

  it("creates a Response Policy from a preset", async () => {
    await open("/risk/responsepolicies/create");
    await page.getByRole("button", { name: /^Step-up on confident Detections/ }).click();
    await page.getByText("Response Actions per hour").waitFor();
    await page.getByRole("textbox", { name: /^Name/ }).fill("step-up");
    await page.getByLabel("Minimum confidence").fill("90");
    await page.getByRole("button", { name: "Create ResponsePolicy" }).click();
    const request = await waitForCall("createResponsePolicy");
    assert.equal(request.metadata.name, "step-up");
    assert.equal(request.spec.mode, "REQUIRE_APPROVAL");
    assert.deepEqual(request.spec.condition, {
      all: { of: [{ minSeverity: "MEDIUM" }, { minConfidence: 90 }] },
    });
    assert.equal(request.spec.target, "USER");
    assert.deepEqual(request.spec.effects, [{ requireStepUp: { allServices: true } }]);
  });

  it("combines the effects and asks for one", async () => {
    await open("/risk/responsepolicies/revoke-on-travel/edit");
    await page.getByText("Response Actions per hour").waitFor();
    const effect = (name) => page.getByRole("checkbox", { name });
    await effect("Restrict access").click();
    await effect("Revoke Sessions").click();
    await page.getByText("Choose at least one effect").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes" }).isDisabled(), true);
    await effect("Revoke Sessions").click();
    await effect("Require step-up").click();
    assert.equal(await effect("Revoke Sessions").isChecked(), true);
    await page.getByText("Sessions that cannot ask the User").waitFor();
    await page.getByRole("checkbox", { name: "FIDO", exact: true }).click();
    await page.getByRole("radio", { name: /^Only the Session/ }).click();
    await page.getByText("A step-up can only be required from a User, not from a single Session").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes" }).isDisabled(), true);
    await page.getByRole("radio", { name: /^The User/ }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateResponsePolicy");
    assert.deepEqual(request.spec.effects, [
      { revokeSessions: {} },
      { requireStepUp: { allServices: true, stepUp: { authenticatorTypes: ["TOTP"] } } },
    ]);
    assert.equal(
      request.spec.condition.all.of[0].detectionRuleRef.uid,
      "uid-impossible-travel",
    );
  });

  it("edits the nested condition of a Response Policy", async () => {
    await open("/risk/responsepolicies/restrict-high-risk/edit");
    await page.getByText("Only the Detections where").waitFor();
    const group = page.getByRole("region", { name: "Group of conditions" });
    await group.getByRole("button", { name: "Remove expression" }).click();
    await group.getByRole("button", { name: "Add condition" }).click();
    await page.getByRole("menuitem", { name: /^Detection Rule/ }).waitFor();
    await page.getByRole("menuitem", { name: /^Expression/ }).click();
    await page.getByText("Complete the expression of the condition or remove it").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes" }).isDisabled(), true);
    await group.getByRole("textbox", { name: "CEL expression" }).fill("ctx.user.spec.isDisabled");
    await group
      .getByRole("radiogroup", { name: "Expression comparison" })
      .locator("label", { hasText: "is false" })
      .click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateResponsePolicy");
    const { all } = request.spec.condition;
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
      .getByText("When any Detection Rule raises a high or more severe Detection that matches its condition", { exact: false })
      .first()
      .waitFor();
    await page.getByText("Group is not").waitFor();
    await page.getByText("Any of").waitFor();
    await page.getByText("ctx.detection.status.score >= 70").waitFor();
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

  it("disables policy actions while preserving the protected Users", async () => {
    await open("/risk/clusterconfig");
    await page.getByRole("switch", { name: "Create Response Actions" }).click();
    await page.getByText("Pending policy actions are cancelled.", { exact: false }).waitFor();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateClusterConfig");
    assert.equal(request.spec.response.isDisabled, true);
    assert.equal(request.spec.response.protectedUserRefs[0].name, "root");
    assert.equal(request.spec.publication, undefined);
  });

  it("stops publishing the risk from the ClusterConfig", async () => {
    await open("/risk/clusterconfig");
    await page.getByText("Policies can deny or step up the access", { exact: false }).waitFor();
    await page.getByText("Detections already active at that time are skipped.", { exact: false }).waitFor();
    await page.getByText("ctx.user.status.risk.score >= 70", { exact: true }).waitFor();
    await page.getByRole("switch", { name: "Publish risk scores and levels" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const request = await waitForCall("updateClusterConfig");
    assert.deepEqual(request.spec.publication, { isDisabled: true });
    assert.equal(request.spec.response.protectedUserRefs[0].name, "root");
  });
});
