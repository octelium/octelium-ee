import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import * as yaml from "js-yaml";
import { chromium } from "playwright";
import { build, preview } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="24"/></svg>';
const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aZ1sAAAAASUVORK5CYII=", "base64");

describe("Core Config resources", () => {
  let directory, server, browser, context, page, origin, errors;

  before(async () => {
    directory = await mkdtemp(join(tmpdir(), "console-config-"));
    await build({ root, logLevel: "silent", build: { outDir: directory, rolldownOptions: { input: fileURLToPath(new URL("./fixtures/config.html", import.meta.url)) } } });
    server = await preview({ root, logLevel: "silent", build: { outDir: directory }, preview: { host: "127.0.0.1", port: 0 } });
    origin = server.resolvedUrls.local[0];
    browser = await chromium.launch();
  });

  after(async () => {
    await browser?.close();
    if (server) await new Promise((resolve) => server.httpServer.close(resolve));
    if (directory) await rm(directory, { recursive: true, force: true });
  });

  beforeEach(async () => {
    context = await browser.newContext({ reducedMotion: "reduce", viewport: { width: 1440, height: 1000 } });
    page = await context.newPage();
    await page.addInitScript(() => {
      window.__OCTELIUM_GLOBALS__ = { cluster: { domain: "example.test" } };
    });
    page.setDefaultTimeout(30_000);
    errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.text().includes("only supports one blocker")) errors.push(message.text());
    });
  });

  afterEach(async () => {
    await context?.close();
    assert.deepEqual(errors, []);
  });

  const load = async (path = "/core/configs", extra = {}) => {
    await page.goto(`${origin}tests/fixtures/config.html?${new URLSearchParams({ path, ...extra })}`, { waitUntil: "domcontentloaded", timeout: 90_000 });
    await page.getByRole("navigation", { name: "Breadcrumb" }).waitFor();
  };
  const waitLocation = (path) => page.waitForFunction((path) => document.querySelector('[data-testid="location"]')?.textContent === path, path);
  const section = (title) => page.locator("section").filter({ has: page.getByText(title, { exact: true }) }).last();
  const choose = async (label, option) => {
    await page.getByRole("combobox", { name: label, exact: true }).click();
    await page.getByRole("option", { name: option, exact: true }).click();
  };
  const create = async (name = "new-config") => {
    await load("/core/configs/create");
    await page.getByRole("textbox", { name: /^Name/ }).fill(name);
  };
  const submitCreate = async () => {
    await page.getByRole("button", { name: "Create Config", exact: true }).click();
    await page.waitForFunction(() => window.configResource.created.length > 0);
    return page.evaluate(() => window.configResource.created.at(-1));
  };
  const save = async () => {
    await page.getByRole("button", { name: "Save changes", exact: true }).click();
    await page.waitForFunction(() => window.configResource.updated.length > 0);
    return page.evaluate(() => window.configResource.updated.at(-1));
  };
  const openCreatePicker = async (title) => {
    await section(title).getByRole("button", { name: /brand-icon|country-database|Select a Config/ }).first().click();
    const picker = page.getByRole("dialog");
    await picker.getByRole("button", { name: "Create a Config", exact: true }).click();
    const drawer = page.getByRole("dialog").filter({ has: page.getByRole("textbox", { name: /^Name/ }) });
    await drawer.getByRole("combobox", { name: "Data format", exact: true }).waitFor();
    return drawer;
  };
  const assertFits = async (scope) => {
    const overflow = await scope.evaluate((element) => [...element.querySelectorAll("input:not([type=file]), textarea, button")]
      .filter((child) => {
        const rect = child.getBoundingClientRect();
        return rect.width > 0 && (rect.left < -1 || rect.right > window.innerWidth + 1);
      })
      .map((child) => ({ tag: child.tagName, label: child.getAttribute("aria-label") || child.textContent.slice(0, 60) })));
    assert.deepEqual(overflow, []);
  };

  it("lists Configs through the core API and opens their overview", async () => {
    await load();
    await page.getByRole("link", { name: "brand-icon", exact: true }).click();
    const drawer = page.getByRole("dialog");
    await drawer.getByText("Not returned by API", { exact: true }).waitFor();
    await drawer.getByText("Last changed", { exact: true }).waitFor();
    assert.equal(await drawer.getByText("Write-only", { exact: true }).count(), 0);
    const calls = await page.evaluate(() => window.configResource.calls.filter((call) => call.method === "listConfig" || call.method === "getConfig"));
    assert.ok(calls.length >= 2);
    assert.ok(calls.every((call) => call.service === "octelium.api.main.core.v1.MainService"));
  });

  it("creates text Configs using inline input and keeps data at the resource root", async () => {
    await create();
    await page.getByRole("textbox", { name: "Value", exact: true }).fill(svg);
    const saved = await submitCreate();
    assert.deepEqual(saved.spec, {});
    assert.deepEqual(saved.data, { value: svg });
    await waitLocation("/core/configs/new-config");
  });

  it("loads UTF-8 files and restores each data format draft", async () => {
    await create("text-file");
    await page.locator('input[type="file"]').setInputFiles({ name: "logo.svg", mimeType: "image/svg+xml", buffer: Buffer.from(svg) });
    await choose("Data format", "Binary (Base64)");
    await page.getByRole("textbox", { name: "Value (Base64)", exact: true }).fill("AP/+gEE=");
    await choose("Data format", "Text");
    assert.equal(await page.getByRole("textbox", { name: "Value", exact: true }).inputValue(), svg);
    assert.deepEqual((await submitCreate()).data, { value: svg });
  });

  it("uploads binary files without decoding their bytes as text", async () => {
    await create("binary-file");
    await choose("Data format", "Binary (Base64)");
    const bytes = Buffer.from([0, 255, 254, 128, 65, 0, 10]);
    await page.locator('input[type="file"]').setInputFiles({ name: "database.mmdb", mimeType: "application/octet-stream", buffer: bytes });
    assert.deepEqual((await submitCreate()).data, { valueBytes: bytes.toString("base64") });
  });

  for (const [format, label, value, expected] of [
    ["Data map (JSON)", "Data map (JSON)", { "logo.svg": Buffer.from(svg).toString("base64"), "database.mmdb": "AP/+gEE=" }, "dataMap"],
    ["Attributes (JSON)", "Attributes (JSON)", { theme: "dark", retries: 3, enabled: true, nested: { values: [null, 1] } }, "attrs"],
  ]) {
    it(`creates ${format} Configs from JSON files`, async () => {
      await create();
      await choose("Data format", format);
      await page.locator('input[type="file"]').setInputFiles({ name: "config.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(value)) });
      await page.getByRole("textbox", { name: label, exact: true }).waitFor();
      const saved = await submitCreate();
      assert.deepEqual(saved.data, { [expected]: expected === "dataMap" ? { map: value } : value });
    });
  }

  it("keeps binary content in sync with YAML editing", async () => {
    await create();
    await choose("Data format", "Binary (Base64)");
    await page.getByRole("textbox", { name: "Value (Base64)", exact: true }).fill(png.toString("base64"));
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.getByText("YAML", { exact: true }).locator("xpath=ancestor::label").click();
    const editor = page.locator(".cm-content");
    await editor.waitFor();
    const config = yaml.load(await editor.innerText());
    assert.deepEqual(config.data, { valueBytes: png.toString("base64") });
    config.data = { attrs: { theme: "light", enabled: true } };
    await editor.fill(yaml.dump(config));
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.getByText("Configuration", { exact: true }).locator("xpath=ancestor::label").click();
    assert.equal(await page.getByRole("combobox", { name: "Data format", exact: true }).inputValue(), "Attributes (JSON)");
    assert.deepEqual((await submitCreate()).data, config.data);
  });

  it("blocks invalid data and rejects binary or oversized text files without losing the draft", async () => {
    await create();
    await page.getByRole("textbox", { name: "Value", exact: true }).fill(svg);
    await page.locator('input[type="file"]').setInputFiles({ name: "invalid.txt", mimeType: "text/plain", buffer: Buffer.from([255, 254]) });
    await page.getByText("The selected file is not valid UTF-8 text.", { exact: true }).waitFor();
    assert.equal(await page.getByRole("textbox", { name: "Value", exact: true }).inputValue(), svg);
    await page.locator('input[type="file"]').setInputFiles({ name: "large.txt", mimeType: "text/plain", buffer: Buffer.alloc(3 * 1024 * 1024 + 1, 65) });
    await page.getByText("The selected file exceeds 3,145,728 bytes.", { exact: true }).waitFor();
    await choose("Data format", "Binary (Base64)");
    await page.getByRole("textbox", { name: "Value (Base64)", exact: true }).fill("not valid!");
    await page.getByText("Enter valid Base64 content.", { exact: true }).first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Create Config", exact: true }).isDisabled(), true);
    assert.deepEqual(await page.evaluate(() => window.configResource.created), []);
  });

  it("requires replacement data when editing an existing Config", async () => {
    await load("/core/configs/brand-icon/edit");
    const drawer = page.getByRole("dialog");
    await drawer.getByText("The API does not return stored Config data.", { exact: false }).waitFor();
    await drawer.getByRole("textbox", { name: "Display name", exact: true }).fill("New brand");
    assert.equal(await drawer.getByRole("button", { name: "Save changes", exact: true }).isDisabled(), true);
    await drawer.getByRole("textbox", { name: "Value", exact: true }).fill(svg);
    const saved = await save();
    assert.deepEqual(saved.data, { value: svg });
    assert.equal(saved.metadata.displayName, "New brand");
    assert.equal(saved.metadata.uid, "config-brand-icon");
  });

  it("searches all Config pages and keeps the list pagination and sorting controls", async () => {
    await load("/core/configs", { scenario: "many" });
    await page.getByRole("textbox", { name: "Search resources", exact: true }).fill("far away");
    await page.getByRole("link", { name: "zz-target", exact: true }).waitFor();
    assert.equal(await page.getByRole("link", { name: "brand-icon", exact: true }).count(), 0);
    await choose("Sort resources", "Name Z–A");
    await page.getByRole("link", { name: "zz-target", exact: true }).waitFor();
    assert.equal(await page.getByText("Some URL filters are not valid for this resource type and were ignored.", { exact: true }).count(), 0);
    const calls = await page.evaluate(() => window.configResource.calls.filter((call) => call.method === "listConfig"));
    assert.ok(calls.some((call) => call.request.common?.page === 1));
    assert.ok(calls.every((call) => !Object.hasOwn(call.request.common ?? {}, "query")));
  });

  it("deletes a Config through the normal confirmation dialog", async () => {
    await load("/core/configs/brand-icon");
    await page.getByRole("dialog").getByRole("button", { name: "Delete", exact: true }).click();
    const modal = page.getByRole("dialog").filter({ has: page.getByRole("button", { name: "Delete Config", exact: true }) });
    await modal.getByRole("switch", { name: /^I understand/ }).check();
    await modal.getByRole("button", { name: "Delete Config", exact: true }).click();
    await page.waitForFunction(() => window.configResource.deleted.includes("brand-icon"));
    await waitLocation("/core/configs");
  });

  it("protects an unsaved Config when navigating away", async () => {
    await create();
    await page.getByRole("textbox", { name: "Value", exact: true }).fill("draft");
    await page.getByRole("link", { name: "Leave page", exact: true }).click();
    await page.getByText("Discard unsaved changes?", { exact: true }).waitFor();
    await page.getByRole("button", { name: "Keep editing", exact: true }).click();
    assert.equal(await page.getByRole("textbox", { name: "Value", exact: true }).inputValue(), "draft");
  });

  it("opens Config creation from the empty resource list", async () => {
    await load("/core/configs", { scenario: "empty" });
    await page.getByText("No Config resources yet", { exact: true }).waitFor();
    await page.getByRole("button", { name: "Create Config", exact: true }).first().click();
    await waitLocation("/core/configs/create");
    await page.getByRole("combobox", { name: "Data format", exact: true }).waitFor();
  });

  it("retries a Config list failure through the core API", async () => {
    await load("/core/configs", { scenario: "list-error" });
    await page.getByRole("button", { name: "Try again", exact: true }).click();
    await page.getByRole("link", { name: "brand-icon", exact: true }).waitFor();
  });

  it("keeps replacement content after the API rejects an update", async () => {
    await load("/core/configs/brand-icon/edit", { scenario: "save-error" });
    const drawer = page.getByRole("dialog");
    await drawer.getByRole("textbox", { name: "Value", exact: true }).fill(svg);
    await drawer.getByRole("button", { name: "Save changes", exact: true }).click();
    await drawer.getByText("Update failed — check the form and try again.", { exact: true }).waitFor();
    assert.equal(await drawer.getByRole("textbox", { name: "Value", exact: true }).inputValue(), svg);
    assert.equal(await drawer.getByRole("button", { name: "Save changes", exact: true }).isEnabled(), true);
    assert.deepEqual(await page.evaluate(() => window.configResource.updated), []);
  });

  it("cancels Config creation without changing the parent and protects an unfinished upload", async () => {
    await load("/core/clusterconfig");
    await page.getByLabel("X-Forwarded-For trusted Hops", { exact: true }).fill("4");
    let drawer = await openCreatePicker("Icon");
    await drawer.getByRole("button", { name: "Cancel", exact: true }).click();
    await drawer.waitFor({ state: "hidden" });
    await section("Icon").getByText("brand-icon", { exact: true }).waitFor();
    drawer = await openCreatePicker("Icon");
    await drawer.getByRole("textbox", { name: /^Name/ }).fill("unfinished-config");
    await drawer.locator('input[type="file"]').setInputFiles({ name: "logo.png", mimeType: "image/png", buffer: png });
    page.once("dialog", (dialog) => dialog.dismiss());
    await drawer.getByRole("button", { name: "Cancel", exact: true }).click();
    assert.equal(await drawer.getByRole("textbox", { name: /^Name/ }).inputValue(), "unfinished-config");
    page.once("dialog", (dialog) => dialog.accept());
    await drawer.getByRole("button", { name: "Cancel", exact: true }).click();
    await drawer.waitFor({ state: "hidden" });
    await section("Icon").getByText("brand-icon", { exact: true }).waitFor();
    assert.equal(await page.getByLabel("X-Forwarded-For trusted Hops", { exact: true }).inputValue(), "4");
    assert.deepEqual(await page.evaluate(() => window.configResource.created), []);
  });

  for (const title of ["Icon", "Geolocation"]) {
    it(`creates a Config from ${title} while preserving the unsaved ClusterConfig`, async () => {
      await load("/core/clusterconfig");
      await page.getByLabel("X-Forwarded-For trusted Hops", { exact: true }).fill("4");
      const drawer = await openCreatePicker(title);
      await drawer.getByRole("textbox", { name: /^Name/ }).fill("uploaded-config");
      await drawer.locator('input[type="file"]').setInputFiles({ name: title === "Icon" ? "logo.png" : "country.mmdb", mimeType: "application/octet-stream", buffer: png });
      await drawer.getByRole("button", { name: "Create Config", exact: true }).click();
      await drawer.waitFor({ state: "hidden" });
      await section(title).getByText("uploaded-config", { exact: true }).waitFor();
      assert.equal(await page.getByLabel("X-Forwarded-For trusted Hops", { exact: true }).inputValue(), "4");
      await page.getByRole("button", { name: "Save changes", exact: true }).click();
      await page.waitForFunction(() => !!window.configResource.cluster);
      const result = await page.evaluate(() => window.configResource);
      assert.deepEqual(result.created[0].data, { valueBytes: png.toString("base64") });
      assert.equal(result.cluster.spec.ingress.xffNumTrustedHops, 4);
      const authentication = result.cluster.spec.authentication;
      assert.equal(title === "Icon" ? authentication.login.icon.fromConfig : authentication.geolocation.mmdb.fromConfig, "uploaded-config");
      assert.ok(result.calls.filter((call) => call.method === "createConfig").every((call) => call.service === "octelium.api.main.core.v1.MainService"));
    });
  }

  it("finds Configs and offers creation in the command palette", async () => {
    await load();
    await page.getByRole("button", { name: /^Search or jump to/ }).click();
    const search = page.getByRole("combobox", { name: "Search pages and resources, or ask the agent", exact: true });
    await search.fill("config brand");
    await page.getByRole("option").filter({ has: page.getByText("brand-icon", { exact: true }) }).click();
    await waitLocation("/core/configs/brand-icon");
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: /^Search or jump to/ }).click();
    await search.fill("create config");
    await page.getByRole("option").filter({ has: page.getByText("Create Config", { exact: true }) }).click();
    await waitLocation("/core/configs/create");
    await page.getByRole("combobox", { name: "Data format", exact: true }).waitFor();
  });

  for (const theme of ["light", "dark"]) {
    for (const width of [1920, 1440, 1024, 768, 414, 390, 360, 320]) {
      it(`fits Config editing in the ${theme} theme at ${width}px`, async () => {
        await page.setViewportSize({ width, height: 1000 });
        await load("/core/configs/create", { theme });
        await page.getByRole("textbox", { name: /^Name/ }).fill("phone-config");
        await choose("Data format", "Binary (Base64)");
        await page.locator('input[type="file"]').setInputFiles({ name: `${"company-brand-".repeat(10)}logo.png`, mimeType: "image/png", buffer: png });
        await assertFits(page.locator("main"));
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
        const colors = await page.getByRole("textbox", { name: "Value (Base64)", exact: true }).evaluate((element) => {
          const canvas = document.createElement("canvas");
          const ctx = canvas.getContext("2d");
          const rgb = (color) => { ctx.fillStyle = color; ctx.fillRect(0, 0, 1, 1); return [...ctx.getImageData(0, 0, 1, 1).data].slice(0, 3); };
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
      it(`fits the Config creation drawer in the ${theme} theme at ${width}px`, async () => {
        await page.setViewportSize({ width, height: 1000 });
        await load("/core/clusterconfig", { theme });
        const drawer = await openCreatePicker("Icon");
        await drawer.getByRole("textbox", { name: /^Name/ }).fill("drawer-config");
        await drawer.locator('input[type="file"]').setInputFiles({ name: `${"brand-".repeat(15)}logo.png`, mimeType: "image/png", buffer: png });
        await page.waitForFunction((element) => element.getBoundingClientRect().right <= window.innerWidth + 1, await drawer.elementHandle());
        await assertFits(drawer);
        await drawer.getByRole("button", { name: "Create Config", exact: true }).click();
        await drawer.waitFor({ state: "hidden" });
        await section("Icon").getByText("drawer-config", { exact: true }).waitFor();
      });
    }
  }
});
