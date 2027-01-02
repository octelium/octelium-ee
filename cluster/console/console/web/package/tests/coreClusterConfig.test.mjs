import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import * as yaml from "js-yaml";
import { chromium } from "playwright";
import { createServer } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0d9488"/></svg>';
const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aZ1sAAAAASUVORK5CYII=", "base64");

describe("Core ClusterConfig", () => {
  let cacheDir, server, browser, context, page, origin, errors;

  before(async () => {
    cacheDir = await mkdtemp(join(root, "node_modules/.vite-core-config-"));
    server = await createServer({ root, cacheDir, server: { host: "127.0.0.1", port: 0, watch: null } });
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
    context = await browser.newContext({ reducedMotion: "reduce", viewport: { width: 1440, height: 1000 } });
    page = await context.newPage();
    page.setDefaultTimeout(30_000);
    errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
  });

  afterEach(async () => {
    await context?.close();
    assert.deepEqual(errors, []);
  });

  const load = async (extra = {}) => {
    await page.goto(`${origin}tests/fixtures/coreClusterConfig.html?${new URLSearchParams(extra)}`);
    await page.getByRole("button", { name: "Save changes", exact: true }).waitFor();
  };
  const section = (title) => page.locator("section").filter({ has: page.getByText(title, { exact: true }) }).last();
  const configure = (title) => section(title).getByRole("button").first().click();
  const choose = async (label, option) => {
    await page.getByRole("combobox", { name: label, exact: true }).click();
    await page.getByRole("option", { name: option, exact: true }).click();
  };
  const pickConfig = async (title, name) => {
    await section(title).getByRole("button", { name: "Select a Config…", exact: true }).click();
    await page.getByRole("option").filter({ has: page.getByText(name, { exact: true }) }).click();
  };
  const upload = (title, file) => section(title).locator('input[type="file"]').setInputFiles(file);
  const save = async () => {
    await page.getByRole("button", { name: "Save changes", exact: true }).click();
    await page.getByText("ClusterConfig successfully updated", { exact: true }).last().waitFor();
    await page.getByText("No changes", { exact: true }).waitFor();
    return page.evaluate(() => window.coreConfig.saved);
  };

  it("loads the recent fields without dirtying the form", async () => {
    await load();
    assert.equal(await page.getByRole("button", { name: "Save changes", exact: true }).isDisabled(), true);
    assert.equal(await page.getByRole("combobox", { name: "Icon source", exact: true }).inputValue(), "Inline text (SVG)");
    assert.equal(await page.getByRole("combobox", { name: "User Verification", exact: true }).inputValue(), "Preferred");
    assert.equal(await page.getByRole("combobox", { name: "Verification Mode", exact: true }).inputValue(), "Verify if present");
    assert.deepEqual(await section("Zone 1").getByLabel("Domains", { exact: true }).inputValue(), "");
    await page.getByText("internal.example.com", { exact: true }).waitFor();
    await page.getByText("fallback.example.com", { exact: true }).waitFor();
  });

  it("loads SVG text from a file and preserves unrelated configuration on save", async () => {
    await load();
    await upload("Icon", { name: "logo.svg", mimeType: "image/svg+xml", buffer: Buffer.from(svg) });
    await page.waitForFunction((value) => document.querySelector('textarea[placeholder^="<svg"]')?.value === value, svg);
    const saved = await save();
    assert.deepEqual(saved.spec.authentication.login.icon, { inline: svg });
    assert.deepEqual(saved.spec.ingress, { useForwardedForHeader: true, xffNumTrustedHops: 2 });
    assert.equal(saved.spec.session.human.maxPerUser, 12);
    assert.equal(saved.spec.authentication.geolocation.mmdb.upstream.auth.basic.username, "geo");
    assert.deepEqual(saved.spec.dns.zones[0], { domains: ["internal.example.com"], servers: ["10.0.0.53"], cacheDuration: { minutes: 5 } });
  });

  it("uploads binary images and preserves each icon source while switching", async () => {
    await load();
    await choose("Icon source", "Inline bytes");
    await upload("Icon", { name: "logo.png", mimeType: "image/png", buffer: png });
    await page.waitForFunction((value) => [...document.querySelectorAll("textarea")].some((element) => element.value === value), png.toString("base64"));
    assert.equal(await page.getByLabel("Icon content (Base64)", { exact: true }).inputValue(), png.toString("base64"));
    await choose("Icon source", "Config");
    await pickConfig("Icon", "brand-icon");
    await choose("Icon source", "Inline text (SVG)");
    assert.match(await page.getByLabel("SVG content", { exact: true }).inputValue(), /<circle/);
    await choose("Icon source", "Inline bytes");
    assert.equal(await page.getByLabel("Icon content (Base64)", { exact: true }).inputValue(), png.toString("base64"));
    await choose("Icon source", "Config");
    await section("Icon").getByText("brand-icon", { exact: true }).waitFor();
    assert.deepEqual((await save()).spec.authentication.login.icon, { fromConfig: "brand-icon" });
    await choose("Icon source", "Inline bytes");
    await upload("Icon", { name: "logo.png", mimeType: "image/png", buffer: png });
    assert.deepEqual((await save()).spec.authentication.login.icon, { inlineBytes: png.toString("base64") });
    const calls = await page.evaluate(() => window.coreConfig.calls.filter((call) => call.method === "listConfig"));
    assert.ok(calls.length > 0);
    assert.ok(calls.every((call) => call.service === "octelium.api.main.core.v1.MainService"));
  });

  it("adds, reorders and removes the default Service rules of the web login", async () => {
    await load();
    const rules = section("Default Service Rules");
    const saveButton = page.getByRole("button", { name: "Save changes", exact: true });
    const pickService = async (name) => {
      await rules.getByText("Select a Service…", { exact: true }).click();
      await page.getByRole("option").filter({ has: page.getByText(name, { exact: true }) }).click();
    };
    const every = { matchAny: true };
    const admins = { match: '"admins" in ctx.user.spec.groups' };

    await rules.getByRole("button", { name: "Add", exact: true }).click();
    await rules.getByRole("button", { name: "Match every request", exact: true }).click();
    assert.equal(await saveButton.isDisabled(), true);
    await pickService("dashboard.default");
    const icon = { inline: await page.getByLabel("SVG content", { exact: true }).inputValue() };
    assert.deepEqual((await save()).spec.authentication.login, { icon, defaultServiceRules: [{ condition: every, name: "dashboard.default" }] });

    await rules.getByRole("button", { name: "Add", exact: true }).click();
    await pickService("wiki.team");
    assert.equal(await saveButton.isDisabled(), true);
    const cel = rules.getByRole("radio", { name: "CEL", exact: true }).last();
    await page.locator(`label[for="${await cel.getAttribute("id")}"]`).click();
    await rules.getByRole("textbox", { name: "Condition as CEL", exact: true }).fill(admins.match);
    await rules.getByRole("button", { name: "Move rule 2 up" }).click();
    assert.deepEqual((await save()).spec.authentication.login.defaultServiceRules, [
      { condition: admins, name: "wiki.team" },
      { condition: every, name: "dashboard.default" },
    ]);

    await rules.getByRole("button", { name: "Remove rule 1" }).click();
    assert.deepEqual((await save()).spec.authentication.login.defaultServiceRules, [{ condition: every, name: "dashboard.default" }]);
    await rules.getByRole("button", { name: "Remove rule 1" }).click();
    assert.deepEqual((await save()).spec.authentication.login, { icon });
  });

  it("rejects oversized uploads and invalid UTF-8 without replacing the icon", async () => {
    await load();
    const original = await page.getByLabel("SVG content", { exact: true }).inputValue();
    await upload("Icon", { name: "large.svg", mimeType: "image/svg+xml", buffer: Buffer.alloc(32 * 1024 + 1, 65) });
    await page.getByText("The selected file exceeds 32,768 bytes.", { exact: true }).waitFor();
    assert.equal(await page.getByLabel("SVG content", { exact: true }).inputValue(), original);
    await upload("Icon", { name: "invalid.svg", mimeType: "image/svg+xml", buffer: Buffer.from([0xff, 0xfe, 0xfd]) });
    await page.getByText("The selected file is not valid UTF-8 text.", { exact: true }).waitFor();
    assert.equal(await page.getByLabel("SVG content", { exact: true }).inputValue(), original);
    assert.equal(await page.getByRole("button", { name: "Save changes", exact: true }).isDisabled(), true);
  });

  it("blocks invalid Base64 and counts the UTF-8 bytes of inline text", async () => {
    await load();
    await page.getByLabel("SVG content", { exact: true }).fill("é".repeat(16 * 1024 + 1));
    await section("Icon").getByText("Inline icons cannot exceed 32 KiB. Use a Config for larger icons.", { exact: true }).waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes", exact: true }).isDisabled(), true);
    await choose("Icon source", "Inline bytes");
    await page.getByLabel("Icon content (Base64)", { exact: true }).fill("not valid!");
    await section("Icon").getByText("Enter valid Base64 content.", { exact: true }).waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes", exact: true }).isDisabled(), true);
    await upload("Icon", { name: "logo.png", mimeType: "image/png", buffer: png });
    assert.deepEqual((await save()).spec.authentication.login.icon, { inlineBytes: png.toString("base64") });
  });

  it("configures and removes login branding from an empty singleton", async () => {
    await load({ scenario: "empty" });
    for (const title of ["Authentication", "Login", "Icon"]) await configure(title);
    await upload("Icon", { name: "logo.png", mimeType: "image/png", buffer: png });
    assert.deepEqual((await save()).spec.authentication.login.icon, { inlineBytes: png.toString("base64") });
    await page.getByRole("button", { name: "Remove Icon", exact: true }).click();
    assert.deepEqual((await save()).spec.authentication.login, {});
    await page.getByRole("button", { name: "Remove Authentication", exact: true }).click();
    assert.deepEqual((await save()).spec, {});
  });

  it("accepts a 32 KiB image and rejects larger Base64 content", async () => {
    await load({ scenario: "bytes" });
    const content = Buffer.from(svg.padEnd(32 * 1024, " "));
    await page.getByLabel("Icon content (Base64)", { exact: true }).fill(Buffer.concat([content, Buffer.from(" ")]).toString("base64"));
    await section("Icon").getByText("Inline icons cannot exceed 32 KiB. Use a Config for larger icons.", { exact: true }).waitFor();
    assert.equal(await page.getByRole("button", { name: "Save changes", exact: true }).isDisabled(), true);
    await upload("Icon", { name: "logo.svg", mimeType: "image/svg+xml", buffer: content });
    assert.deepEqual((await save()).spec.authentication.login.icon, { inlineBytes: content.toString("base64") });
  });

  it("configures the new optional DNS and Authenticator fields from an empty singleton", async () => {
    await load({ scenario: "empty" });
    await configure("DNS");
    await configure("Fallback Zone");
    await section("Fallback Zone").getByLabel("Servers", { exact: true }).fill("1.1.1.1");
    await page.keyboard.press("Enter");
    await section("Zones").getByRole("button", { name: "Add", exact: true }).click();
    await section("Zone 1").getByLabel("Domains", { exact: true }).fill("internal.example.com");
    await page.keyboard.press("Enter");
    for (const title of ["Authenticator", "FIDO", "TPM", "Endorsement Trust"]) await configure(title);
    await choose("User Verification", "Required");
    await choose("Verification Mode", "Verify if present");
    const saved = await save();
    assert.deepEqual(saved.spec.dns.fallbackZone.servers, ["1.1.1.1"]);
    assert.deepEqual(saved.spec.dns.zones, [{ domains: ["internal.example.com"] }]);
    assert.equal(saved.spec.authenticator.fido.userVerification, "REQUIRED");
    assert.equal(saved.spec.authenticator.tpm.endorsementTrust.mode, "VERIFY_IF_PRESENT");
    await page.getByRole("button", { name: "Remove DNS", exact: true }).click();
    await page.getByRole("button", { name: "Remove Authenticator", exact: true }).click();
    assert.deepEqual((await save()).spec, {});
  });

  it("edits FIDO verification, TPM trust and individual certificate files", async () => {
    await load();
    await choose("User Verification", "Required");
    await choose("Verification Mode", "Require verified");
    const certificate = "-----BEGIN CERTIFICATE-----\nbmV3LXJvb3Q=\n-----END CERTIFICATE-----";
    await section("Trusted CAs").getByRole("button", { name: "Add", exact: true }).click();
    await section("Trusted CAs").locator('input[type="file"]').last().setInputFiles({ name: "root.pem", mimeType: "application/x-pem-file", buffer: Buffer.from(certificate) });
    await section("Trusted CAs").getByRole("button", { name: "Remove Certificate 1", exact: true }).click();
    const saved = await save();
    assert.equal(saved.spec.authenticator.fido.userVerification, "REQUIRED");
    assert.equal(saved.spec.authenticator.tpm.endorsementTrust.mode, "REQUIRE_VERIFIED");
    assert.deepEqual(saved.spec.authenticator.tpm.endorsementTrust.trustedCAs, [certificate]);
    assert.equal(saved.spec.authenticator.tpm.endorsementTrust.intermediateCAs.length, 1);
    assert.equal(saved.spec.authenticator.enablePasskeyLogin, true);
  });

  it("adds and removes DNS zones without mixing their fields", async () => {
    await load();
    await section("Zones").getByRole("button", { name: "Add", exact: true }).click();
    for (const [label, value] of [["Domains", "private.example.com"], ["Servers", "10.0.0.54"]]) {
      await section("Zone 2").getByLabel(label, { exact: true }).fill(value);
      await page.keyboard.press("Enter");
    }
    await page.getByRole("button", { name: "Remove Zone 1", exact: true }).click();
    const saved = await save();
    assert.deepEqual(saved.spec.dns.zones, [{ domains: ["private.example.com"], servers: ["10.0.0.54"] }]);
    assert.deepEqual(saved.spec.dns.fallbackZone.domains, ["fallback.example.com"]);
  });

  it("selects a geolocation Config and restores upstream authentication", async () => {
    await load();
    await choose("Database source", "Config");
    await pickConfig("Geolocation", "geo-database");
    await choose("Database source", "Upstream URL");
    assert.equal(await section("Geolocation").getByLabel("URL", { exact: true }).inputValue(), "https://geo.example.com/country.mmdb");
    assert.equal(await page.getByLabel("Username", { exact: true }).inputValue(), "geo");
    await choose("Database source", "Config");
    assert.deepEqual((await save()).spec.authentication.geolocation, { mmdb: { fromConfig: "geo-database" } });
  });

  for (const scenario of ["bytes", "config"]) {
    it(`round-trips existing ${scenario} sources through YAML`, async () => {
      await load({ scenario });
      await page.getByText("YAML", { exact: true }).locator("xpath=ancestor::label").click();
      const editor = page.locator(".cm-content");
      await editor.waitFor();
      const config = yaml.load(await editor.innerText());
      config.spec.authenticator.fido.userVerification = "DISCOURAGED";
      await editor.fill(yaml.dump(config));
      await page.getByText("Configuration", { exact: true }).locator("xpath=ancestor::label").click();
      assert.equal(await page.getByRole("combobox", { name: "User Verification", exact: true }).inputValue(), "Discouraged");
      const saved = await save();
      assert.deepEqual(saved.spec.authentication, config.spec.authentication);
    });
  }

  it("completes each rule condition with the input that the authserver evaluates it with", async () => {
    await load({ scenario: "rules" });
    const menu = page.locator(".cm-tooltip-autocomplete");
    for (const [title, expected] of [
      ["Post-Authentication Rules", ["authenticator", "info", "session", "user"]],
      ["Authentication Enforcement Rules", ["authenticatorList", "identityProvider", "session", "user"]],
      ["Registration Enforcement Rules", ["authenticatorList", "identityProvider", "session", "user"]],
      ["Default Service Rules", ["session", "user"]],
    ]) {
      const rules = section(title);
      const id = await rules.getByRole("radio", { name: "CEL", exact: true }).first().getAttribute("id");
      await page.locator(`label[for="${id}"]`).click();
      const editor = rules.getByRole("textbox", { name: "Condition as CEL", exact: true });
      await editor.fill("ctx.");
      await editor.press("Control+Space");
      await menu.getByText(expected[0], { exact: true }).waitFor();
      assert.deepEqual((await menu.locator(".cm-completionLabel").allTextContents()).sort(), expected, title);
      await editor.press("Escape");
      await menu.waitFor({ state: "hidden" });
    }
  });

  for (const theme of ["light", "dark"]) {
    for (const width of [1920, 1440, 1024, 768, 414, 390, 360, 320]) {
      it(`fits the new controls in the ${theme} theme at ${width}px`, async () => {
        await page.setViewportSize({ width, height: 1000 });
        await load({ theme, scenario: "bytes" });
        await upload("Icon", { name: `${"company-brand-".repeat(10)}logo.png`, mimeType: "image/png", buffer: png });
        const overflow = await page.locator("main").evaluate((main) => [...main.querySelectorAll("input:not([type=file]), textarea, section, button")]
          .filter((element) => {
            const rect = element.getBoundingClientRect();
            return rect.width > 0 && (rect.left < -1 || rect.right > window.innerWidth + 1);
          })
          .map((element) => ({ tag: element.tagName, label: element.getAttribute("aria-label") || element.textContent.slice(0, 80), left: element.getBoundingClientRect().left, right: element.getBoundingClientRect().right })));
        assert.deepEqual(overflow, []);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
        const colors = await page.getByLabel("Icon content (Base64)", { exact: true }).evaluate((element) => {
          const canvas = document.createElement("canvas");
          const ctx = canvas.getContext("2d");
          const rgb = (color) => {
            ctx.fillStyle = color;
            ctx.fillRect(0, 0, 1, 1);
            return [...ctx.getImageData(0, 0, 1, 1).data].slice(0, 3);
          };
          return { text: rgb(getComputedStyle(element).color), background: rgb(getComputedStyle(element).backgroundColor) };
        });
        const luminance = (rgb) => rgb.map((value) => {
          const s = value / 255;
          return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        }).reduce((sum, value, index) => sum + value * [0.2126, 0.7152, 0.0722][index], 0);
        const text = luminance(colors.text);
        const background = luminance(colors.background);
        assert.ok((Math.max(text, background) + 0.05) / (Math.min(text, background) + 0.05) >= 4.5);
        assert.equal(background < text, theme === "dark");
      });
    }

    for (const width of [1440, 768, 320]) {
      it(`fits the Config pickers in the ${theme} theme at ${width}px`, async () => {
        await page.setViewportSize({ width, height: 1000 });
        await load({ theme });
        for (const [label, title, name] of [["Icon source", "Icon", "brand-icon"], ["Database source", "Geolocation", "geo-database"]]) {
          await choose(label, "Config");
          await section(title).getByRole("button", { name: "Select a Config…", exact: true }).click();
          const dialog = page.getByRole("dialog");
          await dialog.waitFor();
          await dialog.getByRole("option").first().waitFor();
          await page.waitForFunction((element) => {
            const rect = element.getBoundingClientRect();
            return rect.left >= -1 && rect.right <= window.innerWidth + 1;
          }, await dialog.elementHandle());
          const overflow = await dialog.evaluate((element) => [...element.querySelectorAll("input, button, [role=option]")]
            .filter((child) => {
              const rect = child.getBoundingClientRect();
              return rect.width > 0 && (rect.left < -1 || rect.right > window.innerWidth + 1);
            })
            .map((child) => child.textContent));
          assert.deepEqual(overflow, []);
          assert.equal(await dialog.getByRole("button", { name: "Create a Config", exact: true }).count(), 1);
          await dialog.getByRole("option").filter({ has: page.getByText(name, { exact: true }) }).click();
        }
        const saved = await save();
        assert.deepEqual(saved.spec.authentication.login.icon, { fromConfig: "brand-icon" });
        assert.deepEqual(saved.spec.authentication.geolocation, { mmdb: { fromConfig: "geo-database" } });
      });
    }
  }
});
