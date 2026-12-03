import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));

describe("DirectoryProvider token state and sources", () => {
  let modules, core, state, sources;
  const DAY = 86_400_000;
  const now = Date.UTC(2026, 11, 3, 12);
  const ts = (time) => ({
    seconds: Math.floor(time / 1000),
    nanos: (time % 1000) * 1e6,
  });
  const session = ({ expiresAt, setAt, months = 6 } = {}) =>
    core.Session.create({
      spec: expiresAt === undefined ? {} : { expiresAt: ts(expiresAt) },
      status: {
        authentication:
          setAt === undefined
            ? undefined
            : {
                setAt: ts(setAt),
                tokenID: "token",
                accessTokenDuration: {
                  type: { oneofKind: "months", months },
                },
              },
      },
    });

  before(async () => {
    modules = await createConsoleModules();
    [core, state, sources] = await Promise.all([
      modules.load("apis/corev1/corev1.ts"),
      modules.load("pages/enterprise/DirectoryProvider/state.ts"),
      modules.load("pages/enterprise/DirectoryProvider/sources.tsx"),
    ]);
  });
  after(async () => modules?.close());

  it("expires the token with the Session when it is regenerated later", () => {
    const expiry = state.getScimTokenExpiry(
      session({ expiresAt: now + 10 * DAY, setAt: now - DAY }),
    );
    assert.equal(expiry.getTime(), now + 10 * DAY);
  });

  it("expires the token 6 months of 30 days after it was set when that comes first", () => {
    const expiry = state.getScimTokenExpiry(
      session({ expiresAt: now + 400 * DAY, setAt: now - DAY }),
    );
    assert.equal(expiry.getTime(), now - DAY + 180 * DAY);
  });

  it("uses whichever expiry is known", () => {
    assert.equal(
      state.getScimTokenExpiry(session({ expiresAt: now + DAY })).getTime(),
      now + DAY,
    );
    assert.equal(
      state.getScimTokenExpiry(session({ setAt: now, months: 1 })).getTime(),
      now + 30 * DAY,
    );
    assert.equal(state.getScimTokenExpiry(session()), undefined);
    assert.equal(state.getScimTokenExpiry(undefined), undefined);
  });

  for (const [name, opts, key, label] of [
    ["without a Session", { hasSession: false }, "none", "No token yet"],
    [
      "whose Session was deleted",
      { hasSession: true, isMissing: true },
      "expired",
      "Expired",
    ],
    [
      "while the Session loads",
      { hasSession: true, isLoading: true },
      "loading",
      "Loading",
    ],
    [
      "when the Session can't be read",
      { hasSession: true },
      "unknown",
      "Unavailable",
    ],
  ]) {
    it(`reports a token ${name}`, () => {
      const result = state.getScimTokenState({ ...opts, now });
      assert.equal(result.key, key);
      assert.equal(result.label, label);
    });
  }

  for (const [name, expiresIn, key, tone] of [
    ["valid", 15 * DAY, "valid", "success"],
    ["expiring", 14 * DAY, "expiring", "warning"],
    ["expiring", 60_000, "expiring", "warning"],
    ["expired", 0, "expired", "danger"],
    ["expired", -DAY, "expired", "danger"],
  ]) {
    it(`reports a token that expires in ${expiresIn / DAY} days as ${name}`, () => {
      const result = state.getScimTokenState({
        hasSession: true,
        session: session({ expiresAt: now + expiresIn, setAt: now - DAY }),
        now,
      });
      assert.equal(result.key, key);
      assert.equal(result.tone, tone);
      assert.equal(result.generatedAt.getTime(), now - DAY);
      assert.equal(result.expiresAt.getTime(), now + expiresIn);
    });
  }

  it("builds the SCIM endpoint from the Cluster domain and the provider ID", () => {
    assert.equal(
      sources.getScimEndpoint("example.com", "c6a1f0e2"),
      "https://dirsync.octelium.example.com/scim/c6a1f0e2",
    );
    assert.equal(sources.getScimEndpoint("example.com", ""), undefined);
    assert.equal(sources.getScimEndpoint("example.com", undefined), undefined);
  });

  it("offers every DirectoryProvider type and SCIM client once", () => {
    assert.deepEqual(
      sources.SOURCES.map((source) => source.kind),
      ["scim", "googleWorkspace", "keycloak"],
    );
    assert.deepEqual(
      sources.SCIM_CLIENTS.map((client) => client.kind),
      [
        "okta",
        "entra",
        "onelogin",
        "pingone",
        "jumpcloud",
        "authentik",
        "generic",
      ],
    );
    for (const kind of ["scim", "googleWorkspace", "keycloak"]) {
      assert.equal(sources.isSourceKind(kind), true, kind);
    }
    for (const kind of ["okta", "generic"]) {
      assert.equal(sources.isScimClientKind(kind), true, kind);
    }
    for (const value of ["ldap", "", undefined]) {
      assert.equal(sources.isSourceKind(value), false, String(value));
    }
    for (const value of ["scim", "google", null]) {
      assert.equal(sources.isScimClientKind(value), false, String(value));
    }
  });
});

describe("DirectoryProvider pages", () => {
  let cacheDir, server, browser, context, page, origin, errors;

  before(async () => {
    cacheDir = await mkdtemp(
      join(root, "node_modules/.vite-directoryprovider-"),
    );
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
      `${origin}tests/fixtures/directoryProvider.html?${new URLSearchParams({ path, ...extra })}`,
    );
  };
  const value = () => page.evaluate(() => window.directoryProvider.value);
  const calls = (method) =>
    page.evaluate(
      (name) =>
        window.directoryProvider.calls.filter((call) => call.method === name),
      method,
    );
  const overviewTab = (label) =>
    page
      .getByRole("radiogroup", { name: "Overview content" })
      .locator(`label:has-text("${label}")`)
      .click();
  const openGuide = async (name) => {
    await open(`/enterprise/directoryproviders/${name}`, { names: name });
    await overviewTab("Setup guide");
    await page
      .getByRole("radiogroup", { name: "Show the guide for" })
      .waitFor();
  };
  const step = (id) => page.locator(`#directoryprovider-guide-${id}`);
  const source = (name) =>
    page
      .getByRole("radiogroup", { name: "Show the guide for" })
      .getByRole("radio", { name: new RegExp(`^${name}`) });
  const client = (name) =>
    page
      .getByRole("radiogroup", { name: "Provision from" })
      .getByRole("radio", { name: new RegExp(`^${name}`) });
  const picker = (name) =>
    page
      .getByRole("radiogroup", { name: "Directory source" })
      .getByRole("radio", { name: new RegExp(`^${name}`) });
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
    it(`fits the overview, the guide and the form in the ${theme} theme at ${width}px`, async () => {
      await page.setViewportSize({ width, height: 1000 });
      for (const name of ["okta", "google", "keycloak"]) {
        await open(`/enterprise/directoryproviders/${name}`, {
          theme,
          names: name,
        });
        await page
          .getByRole("radiogroup", { name: "Overview content" })
          .waitFor();
        assert.deepEqual(await overflow(), [], `${name} details`);
        await overviewTab("Setup guide");
        await page
          .getByRole("radiogroup", { name: "Show the guide for" })
          .waitFor();
        assert.deepEqual(await overflow(), [], `${name} guide`);
        assert.equal(
          await page.evaluate(() => document.documentElement.scrollWidth),
          width,
        );
      }
      await open("/enterprise/directoryproviders/google/edit", {
        theme,
        names: "google",
      });
      await page
        .getByRole("radiogroup", { name: "Directory source" })
        .waitFor();
      assert.deepEqual(await overflow(), []);
    });
  }

  it("opens the SCIM guide with the endpoint, the token and the pilot", async () => {
    await openGuide("okta");
    assert.equal(await source("SCIM").getAttribute("aria-checked"), "true");
    assert.equal(await client("Okta").getAttribute("aria-checked"), "true");
    await page.getByRole("heading", { name: "Provision from Okta" }).waitFor();
    assert.match(await step("endpoint").textContent(), /Ready/);
    assert.match(
      await step("endpoint").textContent(),
      /https:\/\/dirsync\.octelium\.[^/]+\/scim\/c6a1f0e2-91d2-4a1e-8f1b-okta00000000/,
    );
    assert.match(await step("token").textContent(), /Valid/);
    assert.match(await step("verify").textContent(), /128 users/);
    assert.match(
      await step("okta-connect").textContent(),
      /Unique identifier field for users/,
    );
  });

  it("shows the guide of each SCIM client and remembers the choice", async () => {
    await openGuide("okta");
    for (const [label, heading, stepID] of [
      [
        "Microsoft Entra ID",
        "Provision from Microsoft Entra ID",
        "entra-connect",
      ],
      ["OneLogin", "Provision from OneLogin", "onelogin-connect"],
      ["PingOne", "Provision from PingOne", "pingone-connection"],
      ["JumpCloud", "Provision from JumpCloud", "jumpcloud-connect"],
      ["authentik", "Provision from authentik", "authentik-provider"],
      [
        "Other SCIM 2.0 client",
        "Provision with any SCIM 2.0 client",
        "generic-connect",
      ],
    ]) {
      await client(label).click();
      await page.getByRole("heading", { name: heading }).waitFor();
      assert.equal(await client(label).getAttribute("aria-checked"), "true");
      assert.equal(await step(stepID).count(), 1, label);
      assert.equal(await step("endpoint").count(), 1, label);
      assert.equal(await step("verify").count(), 1, label);
    }
    await client("PingOne").click();
    await openGuide("okta");
    await page
      .getByRole("heading", { name: "Provision from PingOne" })
      .waitFor();
    assert.match(
      await step("pingone-preferences").textContent(),
      /userName eq "%s"/,
    );
  });

  it("shows the pull guides with the saved configuration", async () => {
    await openGuide("google");
    await page
      .getByRole("heading", { name: "Synchronize Google Workspace" })
      .waitFor();
    assert.equal(
      await page.getByRole("radiogroup", { name: "Provision from" }).count(),
      0,
    );
    assert.match(await step("secret").textContent(), /Stored/);
    assert.match(await step("configure").textContent(), /Saved/);
    assert.match(await step("configure").textContent(), /C03az79cb/);
    assert.match(await step("synchronize").textContent(), /Synchronized/);
    assert.match(
      await step("delegation").textContent(),
      /admin\.directory\.user\.readonly,\s*https:\/\/www\.googleapis\.com\/auth\/admin\.directory\.group\.readonly,\s*https:\/\/www\.googleapis\.com\/auth\/admin\.directory\.group\.member\.readonly/,
    );

    await openGuide("google-draft");
    assert.match(await step("secret").textContent(), /Missing/);
    await step("secret")
      .getByText("The selected Secret does not exist")
      .waitFor();
    assert.match(await step("configure").textContent(), /1 to fill/);
    assert.match(await step("synchronize").textContent(), /Never synchronized/);

    await openGuide("keycloak");
    await page.getByRole("heading", { name: "Synchronize Keycloak" }).waitFor();
    assert.match(await step("synchronize").textContent(), /Failed/);
    await step("synchronize")
      .getByText("The last synchronization failed")
      .waitFor();
    await step("synchronize")
      .getByText(
        /Polling is not set, so this DirectoryProvider is only synchronized\s+on demand\./,
      )
      .waitFor();
    assert.match(
      await step("configure").textContent(),
      /https:\/\/sso\.example\.com\/auth/,
    );
  });

  it("shows the guide of another type without the current configuration", async () => {
    await openGuide("okta");
    await source("Keycloak").click();
    await page.getByRole("heading", { name: "Synchronize Keycloak" }).waitFor();
    assert.equal(
      await page.getByRole("radiogroup", { name: "Provision from" }).count(),
      0,
    );
    assert.match(await step("configure").textContent(), /Not selected/);
    assert.match(await step("secret").textContent(), /Not selected/);
    await source("SCIM").click();
    await page.getByRole("heading", { name: "Provision from Okta" }).waitFor();
  });

  it("warns about the token in the overview", async () => {
    await open("/enterprise/directoryproviders/entra", { names: "entra" });
    await page.getByText("The bearer token expires soon.").waitFor();
    await overviewTab("Setup guide");
    assert.match(await step("token").textContent(), /Expires soon/);

    await open("/enterprise/directoryproviders/expired", { names: "expired" });
    await page.getByText("The bearer token has expired.").waitFor();

    await open("/enterprise/directoryproviders/fresh", { names: "fresh" });
    await page.getByText("No token yet.").waitFor();
    await overviewTab("Setup guide");
    assert.match(await step("token").textContent(), /No token yet/);
    assert.doesNotMatch(await step("endpoint").textContent(), /Ready/);
    assert.match(
      await step("endpoint").textContent(),
      /Save a SCIM DirectoryProvider to get its endpoint/,
    );

    await open("/enterprise/directoryproviders/okta", { names: "okta" });
    await page
      .getByText(/Expires in/)
      .first()
      .waitFor();
    for (const text of [
      "The bearer token expires soon.",
      "The bearer token has expired.",
      "No token yet.",
    ]) {
      assert.equal(await page.getByText(text).count(), 0, text);
    }
  });

  it("reads the Session again after a token is generated", async () => {
    await open("/enterprise/directoryproviders/okta", { names: "okta" });
    await page
      .getByText(/Expires in/)
      .first()
      .waitFor();
    const before = (await calls("getSession")).length;
    await page
      .getByRole("toolbar", { name: "Actions for okta" })
      .getByRole("button", { name: "Generate token" })
      .click();
    const dialog = page
      .getByRole("dialog")
      .filter({
        has: page.getByRole("heading", { name: "SCIM bearer token" }),
      });
    await dialog.getByText(/the new one keeps its expiry date/).waitFor();
    await dialog
      .getByRole("switch", {
        name: "I understand that the previous token will be invalidated",
      })
      .click();
    await dialog.getByRole("button", { name: "Generate token" }).click();
    await dialog.getByText("Copy this token now").waitFor();
    await page.waitForFunction(
      (count) =>
        window.directoryProvider.calls.filter(
          (call) => call.method === "getSession",
        ).length > count,
      before,
    );
    const [call] = await calls("generateDirectoryProviderCredential");
    assert.equal(call.request.directoryProviderRef.name, "okta");
  });

  it("explains how often a pull provider synchronizes", async () => {
    await open("/enterprise/directoryproviders/google", { names: "google" });
    await page.getByText("Synchronizes Users and Groups every 15m").waitFor();
    await open("/enterprise/directoryproviders/google-draft", {
      names: "google-draft",
    });
    await page
      .getByText("Synchronizes Users and Groups every 5m (minimum)")
      .waitFor();
    await open("/enterprise/directoryproviders/keycloak", {
      names: "keycloak",
    });
    await page.getByText("Synchronizes Users and Groups on demand").waitFor();
    await page.getByText("On demand only").waitFor();
    assert.equal(await page.getByText("Default interval").count(), 0);
  });

  it("switches the source with the picker and keeps each configuration", async () => {
    await open("/edit-only", { name: "google" });
    await page.getByRole("radiogroup", { name: "Directory source" }).waitFor();
    assert.equal(
      await picker("Google Workspace").getAttribute("aria-checked"),
      "true",
    );
    await page
      .getByText(
        /or my_customer for the account of the impersonated administrator/,
      )
      .waitFor();
    await page
      .getByText(/Intervals under 5 minutes are raised to 5 minutes\./)
      .first()
      .waitFor();

    await picker("Keycloak").click();
    assert.equal(await picker("Keycloak").getAttribute("aria-checked"), "true");
    assert.ok((await value()).spec.keycloak);
    await page.getByText(/with its path prefix if it has one/).waitFor();

    await picker("SCIM").click();
    assert.deepEqual((await value()).spec.scim, {});
    await page.getByText(/follow its Setup guide/).waitFor();

    await picker("Google Workspace").click();
    assert.equal((await value()).spec.googleWorkspace.customer, "C03az79cb");
  });

  it("labels each DirectoryProvider with its type and brand in the list", async () => {
    await open("/enterprise/directoryproviders", {
      names: "okta,google,keycloak",
    });
    await page.getByText("Google Workspace").first().waitFor();
    const text = await page.locator("#root").textContent();
    assert.match(text, /SCIM/);
    assert.match(text, /Keycloak/);
    assert.ok(
      (await page.locator("svg[data-brand]").count()) >= 3,
      "brand marks",
    );
  });
});
