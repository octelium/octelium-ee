import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));

describe("Service edit", () => {
  let cacheDir, server, browser, context, page, origin, errors;

  before(async () => {
    cacheDir = await mkdtemp(join(root, "node_modules/.vite-service-edit-"));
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

  const load = async (path, extra = {}) => {
    await page.goto(
      `${origin}tests/fixtures/serviceEdit.html?${new URLSearchParams({ path, ...extra })}`,
    );
    await page.getByText("Mode", { exact: true }).first().waitFor();
  };
  const tabs = () =>
    page.getByRole("tab").evaluateAll((items) =>
      items.map((item) => item.textContent.replace(/\d+$/, "")),
    );
  const overflow = () =>
    page.evaluate(() => {
      const root =
        document.querySelector("#resource-item-drawer .mantine-Drawer-body") ??
        document.body;
      const right = root.getBoundingClientRect().right;
      return [...root.querySelectorAll("*")]
        .filter((el) => {
          const rect = el.getBoundingClientRect();
          if (rect.width === 0 || rect.right <= right + 1) return false;
          for (let node = el.parentElement; node && node !== root; node = node.parentElement) {
            const style = getComputedStyle(node);
            if (
              (style.overflowX === "auto" || style.textOverflow === "ellipsis") &&
              node.getBoundingClientRect().right <= right + 1
            ) return false;
          }
          return true;
        })
        .map((el) => el.tagName);
    });

  for (const [theme, width] of [
    ["light", 1440],
    ["dark", 1440],
    ["light", 390],
  ]) {
    it(`fits the item drawer in the ${theme} theme at ${width}px`, async () => {
      await page.setViewportSize({ width, height: 1000 });
      await load("/core/services/web-app/edit", { theme });
      await page
        .getByRole("button", { name: "Environment variables", exact: true })
        .click();
      await page.getByRole("textbox", { name: "Variable 1 name" }).waitFor();
      assert.deepEqual(await overflow(), []);
      await page.getByRole("tab", { name: "Settings" }).click();
      const status = page.getByText("Disable this Service", { exact: true });
      const criticality = page.getByRole("combobox", { name: "Criticality" });
      const bar = await page.getByRole("tablist").boundingBox();
      assert.ok((await status.boundingBox()).y >= bar.y + bar.height);
      const box = await criticality.boundingBox();
      assert.ok(box.y + box.height < 900);
      assert.deepEqual(await overflow(), []);
      assert.equal(
        await page.evaluate(() => document.documentElement.scrollWidth),
        width,
      );
    });
  }

  it("sets the criticality of a Service", async () => {
    await load("/edit-only", { name: "tcp-raw" });
    await page.getByRole("tab", { name: "Settings" }).click();
    const criticality = page.getByRole("combobox", { name: "Criticality", exact: true });
    assert.equal(await criticality.getAttribute("placeholder"), "Unclassified");
    await criticality.click();
    await page.getByRole("option", { name: /^Critical/ }).click();
    assert.equal(await page.evaluate(() => window.serviceEdit.value.spec.criticality), "CRITICAL");
  });

  it("keeps the query and the statement visibility of SQL Services independent", async () => {
    const visibility = (mode) =>
      page.evaluate((key) => window.serviceEdit.value.spec.config[key].visibility, mode);
    const query = () => page.getByRole("switch", { name: /^Do not record the query text/ });
    const statement = () => page.getByRole("switch", { name: /^Do not record the statement information/ });

    await load("/edit-only", { name: "mysql-main" });
    await page.getByRole("tab", { name: "MySQL" }).click();
    assert.equal(await statement().isChecked(), true);
    await query().check();
    assert.deepEqual(await visibility("mysql"), { disableQuery: true, statementMode: "DISABLED" });
    await query().uncheck();
    assert.deepEqual(await visibility("mysql"), { statementMode: "DISABLED" });
    await statement().uncheck();
    assert.equal(await visibility("mysql"), undefined);

    await load("/edit-only", { name: "pg-main" });
    await page.getByRole("tab", { name: /^Postgre/ }).click();
    assert.equal(await query().isChecked(), true);
    await statement().check();
    assert.deepEqual(await visibility("postgres"), { disableQuery: true, statementMode: "DISABLED" });
  });

  it("keeps exposure in Settings and policy evaluation in Access Control", async () => {
    await load("/edit-only", { name: "anon-docs" });
    await page.getByRole("tab", { name: "Settings" }).click();
    await page.getByRole("radio", { name: /^Anonymous/, checked: true }).waitFor();
    assert.equal(await page.getByText("Authorization", { exact: true }).count(), 0);
    await page.getByRole("tab", { name: "Access Control" }).click();
    assert.equal(await page.getByRole("radiogroup", { name: "Exposure" }).count(), 0);
    await page.getByRole("switch", { name: /^Evaluate Policies/ }).check();
    await page.getByText("Select one or more Policy resources…").click();
    await page.getByRole("option", { name: /allow-engineering/ }).click();
    await page.getByRole("button", { name: "Done" }).click();
    const value = await page.evaluate(() => window.serviceEdit.value);
    assert.deepEqual(value.spec.authorization, {
      enableAnonymous: true,
      policies: ["allow-engineering"],
    });
  });

  it("omits a blank upstream when Kubernetes uses a kubeconfig", async () => {
    await load("/edit-only", { name: "k8s-kubeconfig" });
    const url = page.getByRole("textbox", { name: /^URL/ });
    const upstream = page.getByRole("tab", { name: "Upstream" });
    assert.equal(await url.getAttribute("required"), null);
    await url.fill("");
    assert.equal(await upstream.getAttribute("title"), null);
    const config = await page.evaluate(() => window.serviceEdit.value.spec.config);
    assert.equal(config.upstream, undefined);
    assert.deepEqual(config.kubernetes.kubeconfig, {
      fromSecret: "kubeconfig",
      context: "admin@cluster",
    });
    await url.fill("invalid");
    assert.equal(await upstream.getAttribute("title"), "Fix the upstream URL");
    await url.fill("");
    await page.getByRole("tab", { name: "Kubernetes" }).click();
    await page.getByRole("radio", { name: /^Bearer token/ }).click();
    assert.equal(await upstream.getAttribute("title"), "Set the upstream URL");
    await upstream.click();
    assert.equal(await url.getAttribute("required"), "");
  });

  it("saves a Kubernetes Service without an upstream override", async () => {
    await load("/core/services/k8s-kubeconfig/edit");
    await page.getByRole("textbox", { name: /^URL/ }).fill("");
    await page.getByRole("button", { name: "Save changes" }).click();
    await page.waitForFunction(() =>
      window.serviceEdit.calls.some((call) => call.method === "updateService"),
    );
    const config = await page.evaluate(() =>
      window.serviceEdit.calls.find((call) => call.method === "updateService")
        .request.spec.config,
    );
    assert.equal(config.upstream, undefined);
    assert.equal(config.type.kubernetes.type.kubeconfig.type.fromSecret, "kubeconfig");
  });

  it("starts a Kubernetes Service with only a kubeconfig", async () => {
    await load("/edit-only");
    await page.getByRole("button", { name: /Change the mode/ }).click();
    await page.getByRole("textbox", { name: "Search modes" }).fill("k8s");
    await page.keyboard.press("Enter");
    await page.getByRole("tab", { name: "Kubernetes" }).click();
    await page.getByText("Select a Secret…").click();
    await page.getByRole("option", { name: /kubeconfig/ }).click();
    const config = await page.evaluate(() => window.serviceEdit.value.spec.config);
    assert.equal(config.upstream, undefined);
    assert.equal(config.kubernetes.kubeconfig.fromSecret, "kubeconfig");
  });

  it("hides quick edits on a system Service", async () => {
    await load("/core/services/system-portal");
    await page.getByText("System", { exact: true }).waitFor();
    for (const name of ["Edit status", "Edit criticality", "Policies"]) {
      assert.equal(await page.getByRole("button", { name, exact: true }).count(), 0);
    }
  });

  it("offers upstream TLS only in the modes that use it", async () => {
    await load("/edit-only", { name: "prod-ssh" });
    assert.equal(await page.getByText("Upstream TLS").count(), 0);
    await load("/edit-only", { name: "k8s-cluster" });
    assert.equal(await page.getByText("Upstream TLS").count(), 0);
    await load("/edit-only", { name: "mysql-main" });
    assert.equal(await page.getByText("Upstream TLS").count(), 0);
    await load("/edit-only", { name: "tcp-raw" });
    await page.getByText("Upstream TLS").waitFor();
  });

  it("shows a protocol section only for modes with their own settings", async () => {
    await load("/edit-only", { name: "tcp-raw" });
    assert.deepEqual(await tabs(), [
      "Upstream",
      "Access Control",
      "Dynamic Config",
      "Settings",
    ]);
    await load("/edit-only", { name: "prod-ssh" });
    assert.ok((await tabs()).includes("SSH"));
  });

  it("offers the Kubernetes client certificate stored in the Service", async () => {
    await load("/edit-only", { name: "k8s-cluster" });
    await page.getByRole("tab", { name: "Kubernetes" }).click();
    assert.equal(
      await page
        .getByRole("radio", { name: /^Client certificate/ })
        .getAttribute("aria-checked"),
      "true",
    );
  });

  it("resets the exposure when the new mode cannot be public", async () => {
    await load("/edit-only", { name: "api-gateway" });
    await page.getByRole("button", { name: /Change the mode/ }).click();
    await page.getByRole("textbox", { name: "Search modes" }).fill("ssh");
    await page.keyboard.press("Enter");
    await page.getByRole("tab", { name: "SSH" }).waitFor();
    const value = await page.evaluate(() => window.serviceEdit.value);
    assert.equal(value.spec.mode, "SSH");
    assert.equal(value.spec.isPublic, undefined);
    assert.equal(value.spec.isTLS, undefined);
    assert.equal(value.spec.config.tls, undefined);
  });

  const pickSSHMode = async () => {
    await page.getByRole("button", { name: /Change the mode/ }).click();
    await page.getByRole("textbox", { name: "Search modes" }).fill("ssh");
    await page.keyboard.press("Enter");
    await page.getByRole("tab", { name: "SSH" }).waitFor();
  };
  const hostKeyKind = () =>
    page
      .getByRole("radiogroup", { name: "Verify the server with" })
      .getByRole("radio", { checked: true })
      .textContent();
  const sshIssues = () =>
    page.getByRole("tab", { name: "SSH" }).getAttribute("title");
  const sshValue = () =>
    page.evaluate(() => window.serviceEdit.value?.spec.config.ssh);
  const caCallout = () =>
    page.getByRole("note").filter({ hasText: "needs a host certificate" });

  it("pins a host key by default in new SSH Services", async () => {
    await load("/edit-only");
    await pickSSHMode();
    assert.equal(await sshIssues(), "Set the host public key of the SSH server");
    assert.deepEqual((await sshValue()).upstreamHostKey, { key: "" });

    await page.getByRole("tab", { name: "SSH" }).click();
    assert.match(await hostKeyKind(), /^Pinned key/);
    assert.equal(await caCallout().count(), 0);
    await page
      .getByRole("textbox", { name: /^Host public key/ })
      .fill("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample");
    assert.equal(await sshIssues(), null);
    assert.deepEqual((await sshValue()).upstreamHostKey, {
      key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample",
    });

    await page.getByRole("textbox", { name: /^Host public key/ }).fill("  \n");
    assert.equal(await sshIssues(), "Set the host public key of the SSH server");

    await page.getByRole("radio", { name: /^Cluster CA/ }).click();
    assert.equal(await sshIssues(), null);
    assert.equal((await sshValue()).upstreamHostKey, undefined);
    await caCallout().waitFor();
  });

  it("pins a host key only in a new SSH Configuration", async () => {
    await load("/edit-only", { name: "ssh-defaults" });
    await page.getByRole("button", { name: /Change the mode/ }).click();
    await page.getByRole("textbox", { name: "Search modes" }).fill("http");
    await page.keyboard.press("Enter");
    await page.getByRole("tab", { name: "HTTP" }).waitFor();
    await pickSSHMode();
    assert.equal(await sshIssues(), null);
    assert.equal((await sshValue()).upstreamHostKey, undefined);

    await load("/edit-only", { name: "api-gateway" });
    await pickSSHMode();
    assert.deepEqual((await sshValue()).upstreamHostKey, { key: "" });
  });

  for (const name of ["ssh-defaults", "ssh-ca"]) {
    it(`keeps the Cluster CA of the existing ${name} Service`, async () => {
      await load("/edit-only", { name });
      await page.getByRole("tab", { name: "SSH" }).click();
      assert.match(await hostKeyKind(), /^Cluster CA/);
      await caCallout().waitFor();
      assert.equal(await sshIssues(), null);

      await page.getByRole("switch", { name: /^Subsystems/ }).check();
      const value = await sshValue();
      assert.equal(value.enableSubsystem, true);
      assert.equal(value.upstreamHostKey, undefined);
    });
  }

  it("keeps the pinned host key of an existing SSH Service", async () => {
    await load("/edit-only", { name: "prod-ssh" });
    await page.getByRole("tab", { name: "SSH" }).click();
    assert.match(await hostKeyKind(), /^Pinned key/);
    assert.equal(await caCallout().count(), 0);
    assert.equal(
      await page.getByRole("textbox", { name: /^Host public key/ }).inputValue(),
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample",
    );

    await page.getByRole("tab", { name: "Upstream" }).click();
    await page.getByRole("radio", { name: /^Connected client/ }).click();
    const value = await sshValue();
    assert.equal(value.eSSHMode, true);
    assert.deepEqual(value.upstreamHostKey, {
      key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample",
    });
  });

  it("drops the empty pinned host key for embedded SSH", async () => {
    await load("/edit-only");
    await pickSSHMode();
    await page.getByRole("radio", { name: /^Connected client/ }).click();
    const value = await sshValue();
    assert.equal(value.eSSHMode, true);
    assert.equal(value.upstreamHostKey, undefined);
    assert.equal(await sshIssues(), null);
  });

  it("inherits the host key in new dynamic SSH settings", async () => {
    await load("/edit-only", { name: "prod-ssh" });
    await page.getByRole("tab", { name: "Dynamic Config" }).click();
    await page.getByRole("button", { name: "Add Configuration" }).click();
    await page.getByRole("button", { name: "Add SSH settings" }).click();
    const value = await page.evaluate(() => window.serviceEdit.value);
    assert.deepEqual(value.spec.dynamicConfig.configs[0].ssh, {});
    assert.deepEqual(value.spec.config.ssh.upstreamHostKey, {
      key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample",
    });
  });

  for (const theme of ["light", "dark"]) {
    it(`fits the host key choices at 390px in the ${theme} theme`, async () => {
      await page.setViewportSize({ width: 390, height: 1000 });
      for (const [name, element] of [
        ["ssh-ca", caCallout],
        ["prod-ssh", () => page.getByRole("textbox", { name: /^Host public key/ })],
      ]) {
        await load("/edit-only", { name, theme });
        await page.getByRole("tab", { name: "SSH" }).click();
        for (const locator of [
          page.getByRole("radiogroup", { name: "Verify the server with" }),
          element(),
        ]) {
          const box = await locator.boundingBox();
          assert.ok(box.x >= 0 && box.x + box.width <= 390, `${name}: ${JSON.stringify(box)}`);
        }
        assert.equal(
          await page.evaluate(() => document.documentElement.scrollWidth),
          390,
        );
      }
    });
  }

  it("only offers public access without anonymous for Kubernetes", async () => {
    await load("/edit-only", { name: "k8s-cluster" });
    await page.getByRole("tab", { name: "Settings" }).click();
    await page.getByRole("radio", { name: /^Public/ }).waitFor();
    assert.equal(await page.getByRole("radio", { name: /^Anonymous/ }).count(), 0);
  });
});
