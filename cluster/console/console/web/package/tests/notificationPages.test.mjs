import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));

describe("Notification filter model", () => {
  let modules, filter, webhook, pb, enterprise, celContext, paths;

  before(async () => {
    modules = await createConsoleModules();
    [filter, webhook, pb, enterprise, celContext, paths] = await Promise.all([
      modules.load("pages/enterprise/Notification/filter.ts"),
      modules.load("pages/enterprise/Notification/webhook.ts"),
      modules.load("utils/pb/index.ts"),
      modules.load("apis/enterprisev1/enterprisev1.ts"),
      modules.load("components/Condition/celContext.ts"),
      modules.load("utils/pb/paths.ts"),
    ]);
  });
  after(async () => modules?.close());

  const parse = (json) =>
    filter.parseFilter(enterprise.Notification_Spec_Filter.fromJson(json));
  const roundTrip = (json) =>
    enterprise.Notification_Spec_Filter.toJson(
      filter.compileFilter(parse(json)),
    );
  const kinds = [
    ["core/v1", "Service"],
    ["core/v1", "User"],
    ["core/v1", "Session"],
    ["core/v1", "Device"],
    ["enterprise/v1", "Secret"],
    ["cordium/v1", "Workspace"],
  ].map(([apiVersion, kind]) => ({ apiVersion, kind }));
  const issues = (json) => filter.filterIssues(parse(json), kinds);

  it("round-trips every filter shape", () => {
    for (const json of [
      { matchAny: true },
      { eventType: { types: ["com.octelium.core.v1.*.deleted"] } },
      {
        resource: {
          apiVersion: "core/v1",
          kind: "Service",
          name: "my-api.production",
          namespace: "production",
          labels: { env: "prod" },
          operations: ["CREATE", "DELETE"],
        },
      },
      { actor: { userRef: { name: "alice" } } },
      { actor: { cluster: {} } },
      { changed: { paths: ["spec.config.upstream"] } },
      { condition: { match: 'ctx.event.subject.endsWith(".production")' } },
      { not: { actor: { cluster: {} } } },
      {
        all: {
          of: [
            { resource: { apiVersion: "core/v1", kind: "Service" } },
            {
              not: {
                any: {
                  of: [
                    {
                      eventType: {
                        types: ["com.octelium.core.v1.Service.deleted"],
                      },
                    },
                    { changed: { paths: ["spec.isPublic"] } },
                  ],
                },
              },
            },
            { not: { all: { of: [{ actor: { cluster: {} } }] } } },
          ],
        },
      },
    ]) {
      assert.deepEqual(roundTrip(json), json);
    }
  });

  it("simplifies double negations to the same filter", () => {
    assert.deepEqual(
      roundTrip({ not: { not: { changed: { paths: ["spec"] } } } }),
      {
        changed: { paths: ["spec"] },
      },
    );
  });

  it("reads Not(Any) as a None group and other negations as flags", () => {
    const none = parse({
      not: { any: { of: [{ changed: { paths: ["spec"] } }] } },
    });
    assert.equal(none.kind, "group");
    assert.equal(none.op, "none");
    assert.equal(none.negate, undefined);
    const negated = parse({
      not: { all: { of: [{ actor: { cluster: {} } }] } },
    });
    assert.equal(negated.op, "all");
    assert.equal(negated.negate, true);
    assert.equal(
      parse({ not: { not: { actor: { cluster: {} } } } }).negate,
      undefined,
    );
  });

  it("mirrors the server validation rules", () => {
    assert.deepEqual(issues({ all: { of: [] } }), [
      "Add a filter to the empty group",
    ]);
    assert.deepEqual(issues({ eventType: { types: ["bad"] } }), [
      "Invalid event type: bad",
    ]);
    assert.deepEqual(
      issues({ eventType: { types: ["com.octelium.core.v1.Nope.created"] } }),
      [
        "com.octelium.core.v1.Nope.created does not match any resource event type",
      ],
    );
    assert.deepEqual(
      issues({ eventType: { types: ["com.octelium.*.*.Secret.*"] } }),
      [],
    );
    assert.deepEqual(
      issues({
        resource: { apiVersion: "core/v1", kind: "User", namespace: "default" },
      }),
      ["A Namespace can only be set for Services"],
    );
    assert.deepEqual(
      issues({
        resource: {
          apiVersion: "core/v1",
          kind: "Service",
          name: "my-api.default",
          namespace: "production",
        },
      }),
      ["The Service my-api.default is not in the Namespace production"],
    );
    assert.deepEqual(
      issues({
        resource: { apiVersion: "core/v1", kind: "Service", name: "a.b.c" },
      }),
      [
        "Enter a Service name, optionally followed by its Namespace (e.g. my-api.default)",
      ],
    );
    assert.deepEqual(
      issues({
        resource: {
          apiVersion: "core/v1",
          kind: "Service",
          labels: { Env: "prod", app: "Bad_Value" },
        },
      }),
      ["Invalid label key: Env", "Invalid value of the label app"],
    );
    assert.deepEqual(
      issues({ resource: { apiVersion: "core/v1", kind: "Nope" } }),
      ["Unknown resource kind: core/v1 Nope"],
    );
    assert.deepEqual(issues({ actor: { groupRef: {} } }), ["Pick the Group"]);
    assert.deepEqual(issues({ changed: { paths: ["Spec.bad"] } }), [
      "Invalid field path: Spec.bad",
    ]);
    assert.deepEqual(issues({ condition: { match: "" } }), [
      "Write the CEL expression",
    ]);
    assert.deepEqual(issues({ condition: { match: "ctx.event.type ==" } }), [
      "Finish the CEL expression",
    ]);
    assert.deepEqual(issues({ condition: { opa: { inline: "package x" } } }), [
      "OPA policies are not supported in Notification filters",
    ]);

    let deep = { changed: { paths: ["spec"] } };
    for (let i = 0; i < 8; i++) deep = { all: { of: [deep] } };
    assert.ok(issues(deep).includes("Nest the filters 8 levels deep at most"));
    const conditions = Array.from({ length: 9 }, (_, index) => ({
      condition: { match: `ctx.event.type == "${index}"` },
    }));
    assert.ok(
      issues({ any: { of: conditions } }).includes(
        "Use 8 CEL conditions at most",
      ),
    );
    const many = Array.from({ length: 64 }, () => ({
      changed: { paths: ["spec"] },
    }));
    assert.ok(issues({ any: { of: many } }).includes("Use 64 filters at most"));
  });

  it("derives the watched kinds like the server", () => {
    const kindsOf = (json) => {
      const ret = filter.filterKinds(parse(json), kinds);
      return ret ? [...ret].sort() : undefined;
    };
    assert.deepEqual(
      kindsOf({ resource: { apiVersion: "core/v1", kind: "Service" } }),
      ["core/v1/Service"],
    );
    assert.deepEqual(
      kindsOf({ eventType: { types: ["com.octelium.*.*.Secret.*"] } }),
      ["enterprise/v1/Secret"],
    );
    assert.deepEqual(
      kindsOf({
        all: {
          of: [
            { eventType: { types: ["com.octelium.core.v1.*.updated"] } },
            { resource: { apiVersion: "core/v1", kind: "User" } },
            { actor: { cluster: {} } },
          ],
        },
      }),
      ["core/v1/User"],
    );
    assert.deepEqual(
      kindsOf({
        any: {
          of: [
            { resource: { apiVersion: "core/v1", kind: "User" } },
            { resource: { apiVersion: "core/v1", kind: "Service" } },
          ],
        },
      }),
      ["core/v1/Service", "core/v1/User"],
    );
    assert.equal(
      kindsOf({
        any: {
          of: [
            { resource: { apiVersion: "core/v1", kind: "User" } },
            { changed: { paths: ["spec"] } },
          ],
        },
      }),
      undefined,
    );
    assert.equal(
      kindsOf({ not: { resource: { apiVersion: "core/v1", kind: "User" } } }),
      undefined,
    );
    assert.equal(kindsOf({ matchAny: true }), undefined);
  });

  it("summarizes filters in plain language", () => {
    const describe = (json) =>
      filter.describeFilter(enterprise.Notification_Spec_Filter.fromJson(json));
    assert.equal(describe({ matchAny: true }), "Every event");
    assert.equal(
      describe({
        resource: {
          apiVersion: "core/v1",
          kind: "Service",
          namespace: "production",
          operations: ["UPDATE", "DELETE"],
        },
      }),
      "Updates and deletions of Services in production",
    );
    assert.equal(
      describe({
        eventType: {
          types: [
            "com.octelium.core.v1.*.deleted",
            "com.octelium.*.*.Secret.*",
          ],
        },
      }),
      "Any core/v1 resource deleted or 1 more event type",
    );
    assert.equal(
      describe({
        all: {
          of: [
            { resource: { apiVersion: "core/v1", kind: "User" } },
            { not: { actor: { cluster: {} } } },
            {
              any: {
                of: [
                  { changed: { paths: ["spec.email"] } },
                  { actor: { userRef: { name: "alice" } } },
                ],
              },
            },
          ],
        },
      }),
      "Changes of every User and not (Made by the Cluster) and (Changed spec.email or Made by User alice)",
    );
    assert.equal(filter.describeFilter(undefined), "No filter");
  });

  it("validates webhook settings like the server", () => {
    assert.equal(
      webhook.webhookURLError("https://hooks.example.com/x"),
      undefined,
    );
    assert.equal(
      webhook.webhookURLError("ftp://hooks.example.com"),
      "Use an https:// URL",
    );
    assert.equal(
      webhook.webhookURLError("https://u:p@hooks.example.com"),
      "Remove the credentials",
    );
    assert.equal(
      webhook.webhookURLError("https://hooks.example.com/#x"),
      "Remove the fragment",
    );
    assert.equal(
      webhook.webhookURLError("https://hooks.example.com:0/"),
      "Use a port between 1 and 65535",
    );
    assert.equal(
      webhook.webhookURLError(`https://a.com/${"x".repeat(2048)}`),
      "Use 2048 bytes at most",
    );
    assert.equal(webhook.getURLReach("http://10.0.0.1/hook"), "http");
    assert.equal(webhook.getURLReach("https://192.168.1.4/hook"), "private");
    assert.equal(webhook.getURLReach("https://[fd00::1]/hook"), "private");
    assert.equal(webhook.getURLReach("https://localhost/hook"), "private");
    assert.equal(webhook.getURLReach("https://8.8.8.8/hook"), "public");
    assert.equal(webhook.getURLReach("https://hooks.example.com"), "public");

    for (const key of [
      "Content-Type",
      "authorization",
      "Webhook-Id",
      "ce-type",
      "Octelium-X",
      "Proxy-Authorization",
      "TE",
    ]) {
      assert.equal(
        webhook.headerNameError(key),
        "This header is set by the Cluster",
        key,
      );
    }
    assert.equal(webhook.headerNameError("X-Team"), undefined);
    assert.equal(
      webhook.headerNameError(" X-Team"),
      "Remove the surrounding spaces",
    );
    assert.equal(webhook.headerNameError("X Team"), "Invalid header name");
    assert.equal(webhook.headerValueError("a\tb"), undefined);
    assert.equal(
      webhook.headerValueError("a\nb"),
      "Remove the control characters",
    );
    assert.equal(
      webhook.headerValueError("x".repeat(1025)),
      "Use 1 KiB at most",
    );
    assert.equal(webhook.usernameError("a:b"), "Remove the colon");
    assert.equal(
      webhook.usernameError("a\u0001"),
      "Remove the control characters",
    );
    assert.equal(
      webhook.usernameError("x".repeat(257)),
      "Use 256 characters at most",
    );
    assert.equal(
      webhook.caPEMError("nope"),
      "Paste one or more PEM certificates",
    );
  });

  it("generates Standard Webhooks HMAC secrets and valid Secret names", () => {
    const secrets = new Set();
    for (let i = 0; i < 16; i++) {
      const secret = webhook.generateHMACSecret();
      assert.match(secret, /^whsec_[A-Za-z0-9+/]+=*$/);
      assert.equal(Buffer.from(secret.slice(6), "base64").length, 32);
      secrets.add(secret);
    }
    assert.equal(secrets.size, 16);
    for (const name of [
      undefined,
      "ops-webhook",
      "9-Very_Long.Notification.Name-that-goes-on",
    ]) {
      const value = webhook.secretNameFor(name);
      assert.equal(webhook.secretNameError(value), undefined, value);
    }
    assert.match(
      webhook.secretNameFor("ops-webhook"),
      /^ops-webhook-hmac-[a-z0-9]{6}$/,
    );
    assert.ok(webhook.secretNameError("a--b"));
  });

  it("registers the Notification resource and its CEL context", () => {
    assert.equal(
      paths.getResourcePathFromAPIKind({
        api: "enterprise",
        kind: "Notification",
      }),
      "notifications",
    );
    assert.deepEqual(
      paths.getAPIKindFromPath("/enterprise/notifications/ops/edit"),
      {
        api: "enterprise",
        kind: "Notification",
      },
    );
    assert.equal(pb.isClientListQuery("enterprise", "Notification"), true);
    assert.equal(pb.isClientListQuery("enterprise", "Secret"), false);
    const context = celContext.celContexts.notification;
    assert.ok(context.schema.properties.ctx.properties.event.properties.data);
    assert.ok(context.examples.length > 0);
    const payload = celContext.celContexts.notificationPayload;
    assert.ok(payload.schema.properties.ctx.properties.event.properties.data);
    assert.ok(payload.examples.length > 0);
  });

  it("checks the payload expression", () => {
    assert.equal(
      webhook.payloadEvalError(webhook.DEFAULT_PAYLOAD_EVAL),
      undefined,
    );
    assert.ok(webhook.payloadEvalError(" \n"));
    assert.equal(webhook.payloadEvalError("a".repeat(8192)), undefined);
    assert.ok(webhook.payloadEvalError("a".repeat(8193)));
    assert.ok(webhook.payloadEvalError("é".repeat(4097)));
  });
});

describe("Notification pages", () => {
  let cacheDir, server, browser, context, page, origin, errors;

  before(async () => {
    cacheDir = await mkdtemp(join(root, "node_modules/.vite-notification-"));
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
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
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

  const open = (path, extra = {}) =>
    page.goto(
      `${origin}tests/fixtures/notificationPages.html?${new URLSearchParams({ path, ...extra })}`,
    );
  const loadEdit = async (extra = {}) => {
    await open("/edit-only", extra);
    await page.getByText("Destination", { exact: true }).waitFor();
  };
  const loadFilter = async (json) => {
    await open("/filter-only", json ? { filter: JSON.stringify(json) } : {});
    await page.locator("[data-filter-builder]").waitFor();
  };
  const loadOverview = async (name) => {
    await open(`/enterprise/notifications/${name}`);
    await page.getByRole("radiogroup", { name: "Overview content" }).waitFor();
  };
  const value = () => page.evaluate(() => window.notification.value);
  const filterValue = () => page.evaluate(() => window.notification.filter);
  const calls = (method) =>
    page.evaluate(
      (name) =>
        window.notification.calls
          .filter((call) => call.method === name)
          .map((call) => call.request),
      method,
    );
  const segment = (group, label) =>
    page
      .getByRole("radiogroup", { name: group })
      .locator(`label:has-text("${label}")`)
      .click();
  const choose = (group, name) =>
    page
      .getByRole("radiogroup", { name: group })
      .getByRole("radio", { name: new RegExp(`^${name}`) })
      .click();
  const field = (name) =>
    page.getByRole("textbox", { name: new RegExp(`^${name}`) });
  const overflow = (selector = "#resource-item-drawer .mantine-Drawer-body") =>
    page.evaluate((selector) => {
      const root =
        [...document.querySelectorAll(selector)].at(-1) ?? document.body;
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
    }, selector);

  it("starts from a preset and combines filters as a tree", async () => {
    await loadFilter();
    await page.getByText("No filter yet", { exact: true }).waitFor();
    await page.getByRole("button", { name: /^Service changes/ }).click();
    assert.deepEqual(await filterValue(), {
      resource: { apiVersion: "core/v1", kind: "Service" },
    });

    await page.getByRole("button", { name: "Add filter" }).click();
    await page.getByRole("menuitem", { name: /^Actor/ }).click();
    await page.getByText("Pick the User", { exact: true }).waitFor();
    assert.deepEqual(await filterValue(), {
      all: {
        of: [
          { resource: { apiVersion: "core/v1", kind: "Service" } },
          { actor: { userRef: {} } },
        ],
      },
    });

    await segment("Actor type", "The Cluster");
    await segment("How the filters combine", "Any");
    assert.deepEqual(await filterValue(), {
      any: {
        of: [
          { resource: { apiVersion: "core/v1", kind: "Service" } },
          { actor: { cluster: {} } },
        ],
      },
    });
    await segment("How the filters combine", "None");
    assert.deepEqual((await filterValue()).not.any.of.length, 2);
  });

  for (const [title, of] of [
    [
      "Severe Detections",
      [
        { resource: { apiVersion: "risk/v1", kind: "Detection", operations: ["CREATE"] } },
        {
          condition: {
            match: 'ctx.event.data.object.status.severity in ["HIGH", "CRITICAL"]',
          },
        },
      ],
    ],
    [
      "User risk changes",
      [
        { resource: { apiVersion: "core/v1", kind: "User", operations: ["UPDATE"] } },
        { changed: { paths: ["status.risk.level"] } },
      ],
    ],
    [
      "Responses to approve",
      [
        { resource: { apiVersion: "risk/v1", kind: "ResponseAction", operations: ["CREATE"] } },
        {
          condition: {
            match: 'ctx.event.data.object.status.state == "PENDING_APPROVAL"',
          },
        },
      ],
    ],
  ]) {
    it(`starts from the ${title} preset`, async () => {
      await loadFilter();
      await page.getByRole("button", { name: new RegExp(`^${title}`) }).click();
      assert.deepEqual(await filterValue(), { all: { of } });
    });
  }

  it("keeps a nested filter intact while editing it", async () => {
    const json = {
      all: {
        of: [
          {
            resource: {
              apiVersion: "core/v1",
              kind: "Service",
              name: "my-api.production",
              namespace: "production",
              labels: { env: "prod" },
              operations: ["CREATE", "DELETE"],
            },
          },
          { not: { actor: { cluster: {} } } },
          {
            not: {
              any: {
                of: [
                  {
                    eventType: {
                      types: ["com.octelium.core.v1.Service.deleted"],
                    },
                  },
                  { changed: { paths: ["spec.isPublic"] } },
                ],
              },
            },
          },
          { condition: { match: 'ctx.event.subject.endsWith(".production")' } },
        ],
      },
    };
    await loadFilter(json);
    await page.getByText("Not", { exact: true }).first().waitFor();
    assert.equal(
      await page
        .getByRole("radiogroup", { name: "How the filters combine" })
        .nth(1)
        .getByRole("radio", { name: "None" })
        .isChecked(),
      true,
    );
    const root = page
      .getByRole("radiogroup", { name: "How the filters combine" })
      .first();
    await root.locator('label:has-text("Any")').click();
    assert.ok((await filterValue()).any);
    await root.locator('label:has-text("All")').click();
    assert.deepEqual(await filterValue(), json);
  });

  it("shows the server rules next to each filter", async () => {
    await loadFilter({
      all: {
        of: [
          {
            resource: {
              apiVersion: "core/v1",
              kind: "User",
              namespace: "default",
            },
          },
          {
            eventType: { types: ["com.octelium.core.v1.Nope.created", "bad"] },
          },
          { changed: { paths: ["Spec.bad"] } },
        ],
      },
    });
    for (const text of [
      "A Namespace can only be set for Services",
      "com.octelium.core.v1.Nope.created does not match any resource event type",
      "Invalid event type: bad",
      "Invalid field path: Spec.bad",
    ]) {
      await page.getByText(text, { exact: true }).first().waitFor();
    }
  });

  for (const [json, note] of [
    [{ matchAny: true }, "Every kind of resource is watched."],
    [
      { eventType: { types: ["com.octelium.*.*.*.deleted"] } },
      "Frequent changes.",
    ],
  ]) {
    it(`warns about ${note}`, async () => {
      await loadFilter(json);
      await page.getByRole("note").getByText(note).waitFor();
    });
  }

  it("does not warn about narrow filters", async () => {
    await loadFilter({ resource: { apiVersion: "core/v1", kind: "Service" } });
    await page.getByText("Resource", { exact: true }).waitFor();
    assert.equal(await page.getByRole("note").count(), 0);
  });

  it("picks event types from the Cluster's list", async () => {
    await loadFilter({ eventType: { types: [] } });
    const input = page.getByRole("combobox", { name: /^Event types/ });
    await input.fill("Workspace deleted");
    await page.getByRole("option", { name: /Workspace deleted/ }).click();
    assert.deepEqual(await filterValue(), {
      eventType: { types: ["com.octelium.cordium.v1.Workspace.deleted"] },
    });
  });

  it("validates the destination and explains private networks", async () => {
    await loadEdit();
    const url = field("Webhook URL");
    await url.fill("https://u:p@hooks.example.com/x");
    await page.getByText("Remove the credentials", { exact: true }).waitFor();
    await url.fill("https://hooks.example.com/x#top");
    await page.getByText("Remove the fragment", { exact: true }).waitFor();
    await url.fill("http://10.1.2.3/hook");
    await page.getByText("The events are sent unencrypted").waitFor();
    await page.getByText(/10\.0\.0\.0\/8/).waitFor();
    await url.fill("https://192.168.1.10/hook");
    await page.getByText("Private address", { exact: true }).waitFor();
    await url.fill("https://hooks.example.com/octelium");
    assert.equal(
      (await value()).spec.webhook.endpoint.url,
      "https://hooks.example.com/octelium",
    );
    assert.equal(await page.getByRole("note").count(), 0);
  });

  it("reads the webhook URL from a Secret", async () => {
    await loadEdit();
    await field("Webhook URL").fill("http://10.1.2.3/hook");
    await page.getByText("The events are sent unencrypted").waitFor();
    await choose("URL source", "From a Secret");
    assert.equal(await field("Webhook URL").count(), 0);
    assert.equal(await page.getByRole("note").count(), 0);
    await page.getByRole("button", { name: /Select a Secret/ }).click();
    await page
      .getByRole("dialog")
      .getByText("chat-url", { exact: true })
      .first()
      .click();
    await page.waitForFunction(
      () =>
        window.notification.value.spec.webhook.endpoint.fromSecret ===
        "chat-url",
    );
    assert.deepEqual((await value()).spec.webhook.endpoint, {
      fromSecret: "chat-url",
    });

    await choose("URL source", "Plain URL");
    assert.deepEqual((await value()).spec.webhook.endpoint, {
      url: "http://10.1.2.3/hook",
    });
    await choose("URL source", "From a Secret");
    assert.deepEqual((await value()).spec.webhook.endpoint, {
      fromSecret: "chat-url",
    });
  });

  it("shows the Secret of the webhook URL", async () => {
    await loadOverview("chat-custom");
    await page
      .getByText("From Secret chat-url", { exact: true })
      .first()
      .waitFor();
    await page.getByRole("link", { name: /chat-url/ }).waitFor();
    await segment("Overview content", "Setup guide");
    const endpoint = page.locator("#notification-guide-endpoint");
    await endpoint.getByText("Secret with the URL").waitFor();
    await endpoint.getByText("chat-url", { exact: true }).waitFor();
  });

  it("rejects http URLs when no private network is allowed", async () => {
    await loadEdit({ networks: "none", disabled: "true" });
    await page
      .getByText("Notifications are disabled for the Cluster")
      .waitFor();
    await field("Webhook URL").fill("http://10.1.2.3/hook");
    await page.getByText("http:// URLs are rejected").waitFor();
  });

  it("checks the authentication and the static headers", async () => {
    await loadEdit();
    await choose("Method", "Custom header");
    await field("Header").fill("Authorization");
    await page
      .getByText("Use the bearer or basic authentication instead")
      .waitFor();
    await field("Header").fill("Webhook-Foo");
    await page.getByText("This header is set by the Cluster").waitFor();
    await field("Header").fill("X-API-Key");
    assert.equal((await value()).spec.webhook.auth.custom.header, "X-API-Key");

    await choose("Method", "Basic");
    await field("Username").fill("a:b");
    await page.getByText("Remove the colon").waitFor();
    await choose("Method", "Custom header");
    assert.equal(await field("Header").inputValue(), "X-API-Key");

    await page.getByRole("button", { name: /Advanced options/ }).click();
    await page.getByRole("button", { name: "Add header" }).click();
    await page
      .getByRole("textbox", { name: "Static headers 1 key" })
      .fill("Content-Type");
    await page.getByText("This header is set by the Cluster").waitFor();
    await page
      .getByRole("textbox", { name: "Static headers 1 key" })
      .fill("x-api-key");
    await page.getByText("Already set by the authentication").waitFor();
    await page
      .getByRole("textbox", { name: "Static headers 1 key" })
      .fill("X-Team");
    await page
      .getByRole("textbox", { name: "Static headers 1 value" })
      .fill("platform");
    assert.deepEqual((await value()).spec.webhook.headers, [
      { key: "X-Team", value: "platform" },
    ]);
    await page.getByRole("textbox", { name: /^CA certificates/ }).fill("nope");
    await page.getByText("Paste one or more PEM certificates").waitFor();
  });

  it("switches to the thin payload and back", async () => {
    await loadEdit();
    await choose("Content", "Thin");
    assert.equal((await value()).spec.webhook.payload.mode, "THIN");
    await choose("Content", "Full");
    assert.equal((await value()).spec.webhook.payload, undefined);
  });

  it("builds a custom payload with a CEL expression", async () => {
    await loadEdit();
    await choose("Content", "Custom");
    const editor = page.getByRole("textbox", { name: "Payload expression" });
    await editor.waitFor();
    await page
      .getByText("Each request is the JSON object that your expression returns.")
      .waitFor();
    assert.deepEqual((await value()).spec.webhook.payload, {
      eval: '{\n  "text": ctx.event.type + " " + ctx.event.subject\n}',
    });

    await editor.fill("");
    await page.getByText("Write an expression that returns a map").waitFor();
    assert.equal(await editor.getAttribute("aria-invalid"), "true");

    await editor.fill('{"id": ctx.event.id}');
    await page.waitForFunction(
      () =>
        window.notification.value.spec.webhook.payload.eval ===
        '{"id": ctx.event.id}',
    );
    assert.equal(await editor.getAttribute("aria-invalid"), "false");

    await choose("Content", "Thin");
    assert.deepEqual((await value()).spec.webhook.payload, { mode: "THIN" });
    assert.equal(await editor.count(), 0);
    await choose("Content", "Custom");
    assert.deepEqual((await value()).spec.webhook.payload, {
      eval: '{"id": ctx.event.id}',
    });
  });

  it("keeps the saved payload expression", async () => {
    await loadEdit({ name: "chat-custom" });
    const editor = page.getByRole("textbox", { name: "Payload expression" });
    assert.equal(
      await editor.innerText(),
      '{"text": ctx.event.data.object.metadata.name}',
    );
    await choose("Content", "Full");
    assert.equal((await value()).spec.webhook.payload, undefined);
    await choose("Content", "Custom");
    assert.deepEqual((await value()).spec.webhook.payload, {
      eval: '{"text": ctx.event.data.object.metadata.name}',
    });
  });

  it("shows why a custom payload could not be evaluated", async () => {
    await loadOverview("chat-custom");
    await page.getByText("Custom payload", { exact: true }).waitFor();
    await page.getByText("Custom (CEL expression)").waitFor();
    await page.getByRole("button", { name: "Send test event" }).click();
    await page
      .getByText("Could not evaluate the payload: no such key: object")
      .waitFor();

    await segment("Overview content", "Deliveries");
    const row = page.getByRole("button", {
      name: "Delivery msg_0193f6b1-0011",
    });
    await row.getByText("Payload error").waitFor();
    await row.click();
    const drawer = page
      .getByRole("dialog")
      .filter({ hasText: "msg_0193f6b1-0011" })
      .last();
    await drawer
      .getByRole("alert")
      .getByText("Could not evaluate the payload: no such key: object")
      .waitFor();
    await drawer.getByText("No attempt was made.").waitFor();
    await drawer.getByText("The payload could not be evaluated.").waitFor();
    await drawer.getByRole("button", { name: "Redeliver" }).click();
    await page.getByText("The delivery failed again").waitFor();
  });

  it("queues a fixed payload again and shows the custom body", async () => {
    await open("/enterprise/notifications/chat-custom", { fixed: "true" });
    await segment("Overview content", "Deliveries");
    await page
      .getByRole("button", { name: "Delivery msg_0193f6b1-0011" })
      .click();
    await page.getByRole("button", { name: "Redeliver" }).click();
    await page.getByText("The delivery is queued again").waitFor();

    await loadOverview("chat-custom");
    await segment("Overview content", "Deliveries");
    await page
      .getByRole("button", { name: "Delivery msg_0193f6b1-0010" })
      .click();
    await page.getByText("JSON body", { exact: true }).waitFor();
    await page.getByText('"text": "my-api.production"').waitFor();
  });

  it("guides the receivers of a custom payload", async () => {
    await loadOverview("chat-custom");
    await segment("Overview content", "Setup guide");
    await page.getByText("Octelium POSTs your payload").waitFor();
    await page
      .locator("#notification-guide-endpoint")
      .getByText("application/json", { exact: true })
      .waitFor();
    await page
      .getByText(/evaluated against the full event below, as ctx\.event/)
      .waitFor();
  });

  it("generates an HMAC secret in the browser and shows it once", async () => {
    await loadEdit();
    await page.getByRole("switch", { name: /HMAC signature/ }).click();
    await page.getByRole("button", { name: "Generate secret" }).click();
    const dialog = page
      .getByRole("dialog")
      .filter({ hasText: "Generate an HMAC secret" });
    const name = dialog.getByRole("textbox", { name: /^Secret name/ });
    assert.match(await name.inputValue(), /^notification-hmac-[a-z0-9]{6}$/);
    await name.fill("my-hook-hmac");
    await dialog.getByRole("button", { name: "Generate and save" }).click();
    await dialog.getByText("Copy this secret now").waitFor();

    const [created] = await calls("createSecret");
    assert.equal(created.metadata.name, "my-hook-hmac");
    assert.match(created.data.value, /^whsec_/);
    assert.equal(Buffer.from(created.data.value.slice(6), "base64").length, 32);
    assert.equal(
      await dialog.getByLabel("Signing secret", { exact: true }).inputValue(),
      created.data.value,
    );

    await dialog.getByRole("button", { name: "Done" }).click();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual((await value()).spec.webhook.signature, {
      hmac: { secret: { fromSecret: "my-hook-hmac" } },
    });
  });

  it("rotates the HMAC secret and keeps the previous one", async () => {
    await loadEdit({ name: "ops-webhook" });
    await page.getByRole("button", { name: "Generate secret" }).click();
    const dialog = page
      .getByRole("dialog")
      .filter({ hasText: "Generate an HMAC secret" });
    assert.equal(
      await dialog
        .getByRole("checkbox", { name: /Keep signing with ops-hmac/ })
        .isChecked(),
      true,
    );
    await dialog
      .getByRole("textbox", { name: /^Secret name/ })
      .fill("ops-hmac-2");
    await dialog.getByRole("button", { name: "Generate and save" }).click();
    await dialog.getByText(/signed with both secrets/).waitFor();
    await dialog.getByRole("button", { name: "Done" }).click();
    assert.deepEqual((await value()).spec.webhook.signature, {
      hmac: {
        secret: { fromSecret: "ops-hmac-2" },
        previousSecret: { fromSecret: "ops-hmac" },
      },
    });
  });

  it("creates a webhook Notification with the event filter", async () => {
    await open("/enterprise/notifications/create");
    await page.getByText("No filter yet").waitFor();
    await page.getByRole("button", { name: /^Policy changes/ }).click();
    const summary = page.locator("p", { hasText: /^Delivers/ });
    await summary.waitFor();
    assert.equal(
      await summary.textContent(),
      "Delivers Changes of every Policy or Changes of every access Policy",
    );
  });

  it("shows the overview with the counters and the verification values", async () => {
    await loadOverview("ops-webhook");
    await page
      .getByText("hooks.example.com", { exact: true })
      .first()
      .waitFor();
    await page.getByText("1,280", { exact: true }).waitFor();
    await page.getByText("ep_ops-webhook").first().waitFor();
    await page
      .getByText(
        "https://public.octelium.example.com/.well-known/notifications/jwks",
      )
      .first()
      .waitFor();
    await page
      .getByText("whpk_EnZIIaBQMaow+LBseW5t0VPnZkbM/JO9e3vvC2SylDE=")
      .waitFor();
    await page
      .getByText(
        "Updates of Services in production and Changed spec.config.upstream",
      )
      .waitFor();

    await page.getByRole("button", { name: "Send test event" }).click();
    await page.getByText("Test event delivered").waitFor();
    assert.deepEqual((await calls("testNotification")).at(-1), {
      notificationRef: {
        apiVersion: "enterprise/v1",
        kind: "Notification",
        uid: "0193f6a2-8000-7000-8000-000000000011",
        name: "ops-webhook",
      },
    });
  });

  it("reports a failed test delivery", async () => {
    await loadOverview("siem");
    await page.getByText("Deliveries are failing.").waitFor();
    await page.getByRole("button", { name: "Send test event" }).click();
    await page.getByText("The test delivery failed").waitFor();
    await page
      .getByText("dial tcp 10.0.0.5:8080: connection refused")
      .waitFor();
  });

  it("resumes a suspended Notification", async () => {
    await loadOverview("audit-sink");
    await page.getByText("Deliveries are suspended.").waitFor();
    await page.getByText("37 events were dropped.").waitFor();
    await page.getByRole("button", { name: "Resume" }).click();
    await page.getByText("Deliveries resumed").waitFor();
    assert.equal(
      (await calls("resumeNotification")).at(-1).notificationRef.name,
      "audit-sink",
    );
  });

  it("lists the deliveries and opens one with its attempts and exact payload", async () => {
    await loadOverview("ops-webhook");
    await segment("Overview content", "Deliveries");
    const list = page.getByRole("list", { name: "Deliveries" });
    await list.getByRole("button").first().waitFor();
    assert.equal(await list.getByRole("button").count(), 2);
    await page.getByRole("button", { name: "Load more" }).click();
    await page.waitForFunction(
      () =>
        document.querySelectorAll('[aria-label="Deliveries"] button').length ===
        3,
    );
    assert.equal(
      (await calls("listNotificationDelivery")).at(-1).cursor,
      "msg_0193f6b1-0002",
    );

    await segment("Delivery state", "Failed");
    await page.waitForFunction(
      () =>
        document.querySelectorAll('[aria-label="Deliveries"] button').length ===
        1,
    );
    assert.deepEqual((await calls("listNotificationDelivery")).at(-1).states, [
      "FAILED",
    ]);

    await page
      .getByRole("button", { name: "Delivery msg_0193f6b1-0003" })
      .click();
    const drawer = page
      .getByRole("dialog")
      .filter({ hasText: "msg_0193f6b1-0003" })
      .last();
    await drawer.getByText("Attempt 2 · HTTP 500").waitFor();
    await drawer
      .getByText('{"error":"upstream unavailable"}')
      .first()
      .waitFor();
    await drawer.getByText('"specversion": "1.0"', { exact: false }).waitFor();
    await segment("Payload view", "Raw");
    await drawer
      .getByText("The exact bytes that were signed and sent.")
      .waitFor();
    assert.match(
      await drawer.locator("pre code").last().textContent(),
      /^\{"specversion":"1\.0","id":"6f1d6a1e/,
    );

    await drawer.getByRole("button", { name: "Redeliver" }).click();
    await page.getByText("The delivery is queued again").waitFor();
    assert.deepEqual(await calls("redeliverNotificationDelivery"), [
      { id: "msg_0193f6b1-0003" },
    ]);
  });

  it("guides the receiver setup with the live verification values", async () => {
    await loadOverview("ops-webhook");
    await segment("Overview content", "Setup guide");
    const verify = page.locator("#notification-guide-verify");
    await verify.getByText("ep_ops-webhook").first().waitFor();
    await page
      .locator("#notification-guide-test")
      .getByText("Delivered", { exact: true })
      .waitFor();
    assert.match(
      await verify.locator("pre code").last().textContent(),
      /NewWebhookAsymmetric\("ep_ops-webhook", \[\]string\{"whpk_EnZIIaBQ[^"]+", "whpk_AAECAw[^"]+"\}\)/,
    );
    await segment("Language", "Python");
    await verify
      .getByText("pip install 'standardwebhooks[asymmetric]>=1.4.2' flask")
      .waitFor();
    await verify.getByText(/WebhookAsymmetric\("ep_ops-webhook"/).waitFor();
  });

  it("labels the list items and counts the states", async () => {
    await open("/list-only");
    const ops = page.getByTestId("ops-webhook");
    await ops.getByText("hooks.example.com").waitFor();
    await ops.getByText("Active").waitFor();
    await page.getByTestId("audit-sink").getByText("Suspended").waitFor();
    await page.getByTestId("audit-sink").getByText("Thin").waitFor();
    await page.getByTestId("chat-custom").getByText("Custom").waitFor();
    await page
      .getByTestId("chat-custom")
      .getByText("From Secret chat-url")
      .waitFor();
    await page
      .getByTestId("audit-sink")
      .getByText("Any core/v1 resource deleted")
      .waitFor();
    await page.getByTestId("siem").getByText("Every event").waitFor();
    await page.getByText("Total", { exact: true }).waitFor();
  });

  for (const [theme, width, path] of [
    ["light", 1440, "/enterprise/notifications/ops-webhook/edit"],
    ["dark", 1440, "/enterprise/notifications/ops-webhook/edit"],
    ["light", 390, "/enterprise/notifications/ops-webhook/edit"],
    ["dark", 1440, "/enterprise/notifications/chat-custom/edit"],
    ["light", 390, "/enterprise/notifications/chat-custom/edit"],
    ["light", 1440, "/enterprise/notifications/ops-webhook"],
    ["dark", 1440, "/enterprise/notifications/audit-sink"],
    ["light", 390, "/enterprise/notifications/ops-webhook"],
  ]) {
    it(`fits ${path} in the ${theme} theme at ${width}px`, async () => {
      await page.setViewportSize({ width, height: 1000 });
      await open(path, { theme });
      if (path.endsWith("/edit")) {
        await page.getByText("Destination", { exact: true }).waitFor();
        await page.getByRole("button", { name: /Advanced options/ }).click();
        await page.getByRole("textbox", { name: /^CA certificates/ }).waitFor();
      } else {
        await page
          .getByRole("radiogroup", { name: "Overview content" })
          .waitFor();
        await page.getByText("Signing keys").first().waitFor();
      }
      assert.deepEqual(await overflow(), []);
    });
  }

  for (const [theme, width] of [
    ["dark", 1440],
    ["light", 390],
  ]) {
    it(`fits the guide and the delivery drawer in the ${theme} theme at ${width}px`, async () => {
      await page.setViewportSize({ width, height: 1000 });
      await open("/enterprise/notifications/ops-webhook", { theme });
      await segment("Overview content", "Setup guide");
      await page.locator("#notification-guide-verify pre").first().waitFor();
      assert.deepEqual(await overflow(), []);

      await segment("Overview content", "Deliveries");
      await page
        .getByRole("button", { name: "Delivery msg_0193f6b1-0003" })
        .click();
      await page.getByText("Attempt 2 · HTTP 500").waitFor();
      assert.equal(
        await page.evaluate(() =>
          [...document.querySelectorAll(".mantine-Drawer-body")]
            .at(-1)
            .textContent.includes("Attempt 2 · HTTP 500"),
        ),
        true,
      );
      assert.deepEqual(await overflow(".mantine-Drawer-body"), []);
    });
  }
});
