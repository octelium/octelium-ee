import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium, firefox } from "playwright";
import { createServer } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const storageKey = "octelium-color-scheme";

for (const [name, browserType] of Object.entries({ chromium, firefox })) {
  describe(`Access portal in ${name}`, () => {
    let cacheDir;
    let server;
    let browser;
    let context;
    let page;
    let origin;
    let errors;

    before(async () => {
      cacheDir = await mkdtemp(join(root, "node_modules/.vite-portal-"));
      server = await createServer({
        root,
        cacheDir,
        optimizeDeps: {
          entries: ["tests/fixtures/portal.tsx"],
          include: ["react/jsx-runtime"],
        },
        plugins: [{
          name: "portal-test-entry",
          transformIndexHtml: {
            order: "pre",
            handler: (html) => html.replace("/src/main.tsx", "/tests/fixtures/portal.tsx"),
          },
        }],
        server: { host: "127.0.0.1", port: 0, watch: null, hmr: false },
      });
      await server.listen();
      origin = server.resolvedUrls.local[0];
      browser = await browserType.launch();
    });

    after(async () => {
      await browser?.close();
      await server?.close();
      if (cacheDir) await rm(cacheDir, { recursive: true, force: true });
    });

    beforeEach(async () => {
      context = await browser.newContext({
        colorScheme: "dark",
        reducedMotion: "reduce",
        viewport: { width: 1440, height: 1000 },
      });
      page = await context.newPage();
      page.setDefaultTimeout(15_000);
      errors = [];
      page.on("pageerror", (error) => errors.push(error.message));
    });

    afterEach(async () => {
      await context?.close();
      assert.deepEqual(errors, []);
    });

    const load = async (path = "/user/new", options = {}) => {
      await page.goto(`${origin}?${new URLSearchParams({ path, ...options })}`);
      await page.getByRole("heading", { level: 1 }).waitFor();
    };

    const scheme = () => page.locator("html").getAttribute("data-mantine-color-scheme");

    const discardDialog = () => page.getByRole("dialog", { name: "Discard unsaved changes?", exact: true });

    const warnsBeforeUnload = () => page.evaluate(() => {
      const event = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(event);
      return event.defaultPrevented;
    });

    it("uses Plus Jakarta Sans and JetBrains Mono with no trace of Ubuntu", async () => {
      await load();
      const fonts = await page.evaluate(async () => {
        await document.fonts.ready;
        const probe = document.createElement("span");
        probe.className = "font-mono font-bold";
        document.body.append(probe);
        const body = getComputedStyle(document.body);
        const mono = getComputedStyle(probe);
        const result = {
          body: body.fontFamily,
          bodyWeight: body.fontWeight,
          bodySpacing: parseFloat(body.wordSpacing),
          faces: [...document.fonts].map((face) => face.family),
          mono: mono.fontFamily,
          monoWeight: mono.fontWeight,
          monoLigatures: mono.fontVariantLigatures,
          monoSpacing: mono.wordSpacing,
        };
        probe.remove();
        return result;
      });
      assert.match(fonts.body, /^"?Plus Jakarta Sans"?,/);
      assert.equal(fonts.bodyWeight, "500");
      assert.ok(fonts.bodySpacing > 0);
      assert.ok(fonts.faces.length > 0);
      assert.ok(fonts.faces.every((family) => !/ubuntu/i.test(family)));
      assert.match(fonts.mono, /^"?JetBrains Mono"?,/);
      assert.equal(fonts.monoWeight, "400");
      assert.equal(fonts.monoLigatures, "none");
      assert.equal(fonts.monoSpacing, "0px");
    });

    it("uses the neutral dark palette of the Octelium portal", async () => {
      await load();
      assert.equal(await scheme(), "dark");
      const token = (name) => page.evaluate(
        (name) => getComputedStyle(document.documentElement).getPropertyValue(name),
        name,
      );
      assert.match(await token("--color-canvas"), /^oklch\(13\.5% 0?\.002 270\)$/);
      assert.match(await token("--color-white"), /^oklch\(17% 0?\.002 270\)$/);
      assert.match(await token("--color-slate-200"), /^oklch\(26(\.0)?% 0?\.002 270\)$/);
      assert.match(await token("--color-slate-900"), /^oklch\(96(\.0)?% 0?\.002 270\)$/);
    });

    it("uses the system theme before the application starts", async () => {
      await page.route("**/tests/fixtures/portal.tsx", (route) => route.abort());
      for (const colorScheme of ["dark", "light"]) {
        await page.emulateMedia({ colorScheme });
        await page.goto(origin);
        assert.equal(await scheme(), colorScheme);
        assert.equal(await page.evaluate((key) => localStorage.getItem(key), storageKey), null);
      }
    });

    it("follows system changes until an explicit choice is saved", async () => {
      await load("/settings");
      assert.equal(await scheme(), "dark");
      assert.equal(await page.getByRole("radio", { name: "System", exact: true }).isChecked(), true);
      await page.emulateMedia({ colorScheme: "light" });
      await page.waitForFunction(() => document.documentElement.dataset.mantineColorScheme === "light");
      assert.equal(await page.evaluate((key) => localStorage.getItem(key), storageKey), null);
      await page.getByText("Dark", { exact: true }).click();
      assert.equal(await scheme(), "dark");
      await page.reload();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      assert.equal(await scheme(), "dark");
      assert.equal(await page.evaluate((key) => localStorage.getItem(key), storageKey), "dark");
      await page.getByText("System", { exact: true }).click();
      await page.waitForFunction(() => document.documentElement.dataset.mantineColorScheme === "light");
      await page.emulateMedia({ colorScheme: "dark" });
      await page.waitForFunction(() => document.documentElement.dataset.mantineColorScheme === "dark");
    });

    it("respects a saved light choice during startup and navigation", async () => {
      await page.addInitScript((key) => localStorage.setItem(key, "light"), storageKey);
      await load();
      assert.equal(await scheme(), "light");
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      assert.equal(await scheme(), "light");
    });

    it("falls back to the system for invalid or unavailable storage", async () => {
      await page.addInitScript((key) => localStorage.setItem(key, "invalid"), storageKey);
      await load();
      assert.equal(await scheme(), "dark");
      await page.addInitScript(() => {
        Storage.prototype.getItem = () => { throw new Error("Storage unavailable"); };
      });
      await page.reload();
      await page.getByRole("heading", { level: 1 }).waitFor();
      assert.equal(await scheme(), "dark");
    });

    for (const [state, options, message] of [
      ["success", {}, "Access request submitted"],
      ["error", { failCreate: "1" }, "Submission failed"],
    ]) {
      it(`keeps ${state} notifications readable at the bottom center in both themes`, async () => {
        await load("/user/new", options);
        await page.getByRole("button", { name: /Database/ }).click();
        await page.getByRole("button", { name: "Submit Request", exact: true }).click();
        await page.getByRole("dialog", { name: "Submit this access request?", exact: true })
          .getByRole("button", { name: "Submit request", exact: true }).click();
        const notification = page.locator(".mantine-Notification-root", { hasText: message });
        await notification.waitFor();
        const backgrounds = new Set();
        for (const colorScheme of ["dark", "light"]) {
          await page.emulateMedia({ colorScheme });
          await page.waitForFunction((value) => document.documentElement.dataset.mantineColorScheme === value, colorScheme);
          for (const width of [1440, 320]) {
            await page.setViewportSize({ width, height: 1000 });
            await notification.hover();
            const { background, contrast } = await notification.evaluate((element) => {
              const canvas = document.createElement("canvas");
              canvas.width = canvas.height = 1;
              const context = canvas.getContext("2d");
              const luminance = (color) => {
                context.fillStyle = color;
                context.fillRect(0, 0, 1, 1);
                const [r, g, b] = [...context.getImageData(0, 0, 1, 1).data]
                  .slice(0, 3)
                  .map((value) => value / 255)
                  .map((value) => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
                return 0.2126 * r + 0.7152 * g + 0.0722 * b;
              };
              const background = getComputedStyle(element).backgroundColor;
              const foreground = luminance(getComputedStyle(element.querySelector(".mantine-Notification-description")).color);
              const surface = luminance(background);
              return {
                background,
                contrast: (Math.max(foreground, surface) + 0.05) / (Math.min(foreground, surface) + 0.05),
              };
            });
            backgrounds.add(background);
            assert.ok(contrast >= 4.5, `${colorScheme} ${state} notification contrast: ${contrast}`);
            const bounds = await notification.boundingBox();
            assert.ok(Math.abs(bounds.x + bounds.width / 2 - width / 2) <= 1);
            assert.ok(bounds.x >= 0);
            assert.ok(bounds.x + bounds.width <= width);
            assert.ok(bounds.y + bounds.height <= 1000);
            assert.ok(1000 - bounds.y - bounds.height <= 32);
          }
        }
        assert.equal(backgrounds.size, 2);
        await notification.getByRole("button", { name: "Dismiss notification", exact: true }).click();
        await notification.waitFor({ state: "hidden" });
      });
    }

    it("offers all six urgency levels in a keyboard accessible selector", async () => {
      await load();
      const urgency = page.getByRole("combobox", { name: "Urgency", exact: true });
      assert.equal(await urgency.inputValue(), "Normal");
      for (const label of ["Very Low", "Low", "Normal", "High", "Very High", "Highest"]) {
        await urgency.click();
        await page.getByRole("option", { name: label, exact: true }).click();
        assert.equal(await urgency.inputValue(), label);
      }
      await urgency.focus();
      await page.keyboard.press("ArrowDown");
      await page.getByRole("listbox").waitFor();
      await page.keyboard.press("ArrowUp");
      await page.keyboard.press("Enter");
      await page.waitForFunction(() => document.querySelector('input[aria-label="Urgency"]').value === "Very High");
    });

    it("discovers and connects to catalog services from the landing page", async () => {
      await load("/", { cordium: "1" });
      await page.getByRole("heading", { name: "Services", exact: true }).waitFor();
      const host = new URL(origin).host;
      const connect = page.getByRole("link", { name: "Connect to db.default in a new tab" });
      assert.equal(await connect.getAttribute("href"), `https://workspaces.${host}/services/default.database/connect`);
      assert.equal(await connect.getAttribute("rel"), "noopener noreferrer");
      const hostname = await page.getByRole("button", { name: "db.default", exact: true }).boundingBox();
      const action = await connect.boundingBox();
      assert.ok(hostname.x + hostname.width < action.x);
      assert.ok(Math.abs(hostname.y - action.y) < 12);
      const open = page.getByRole("link", { name: "Open dashboard in a new tab" });
      assert.equal(await open.getAttribute("href"), `https://dashboard.${host}`);
      assert.equal(await page.getByRole("link", { name: /Open db.default/ }).count(), 0);

      const search = page.getByRole("textbox", { name: "Search services" });
      await search.fill("customer 5432 10.1");
      await open.waitFor({ state: "hidden" });
      await page.getByRole("button", { name: "Show details of db.default" }).click();
      await page.getByText(`db.default.local.${host}`, { exact: true }).waitFor();
      await page.getByText("10.1.2.3", { exact: true }).waitFor();
      await page.getByRole("link", { name: "Request access to db.default" }).click();
      await page.getByRole("heading", { name: "New Request" }).waitFor();
      await page.getByText("Customer records", { exact: true }).waitFor();
      await page.waitForFunction(() => window.calls.some((call) =>
        call.method === "previewRequest" && call.request.spec?.resource?.type?.catalog?.serviceRefs?.[0]?.name === "default.database"));
      const calls = await page.evaluate(() => window.calls);
      assert.equal(calls.some((call) => call.method.startsWith("userv1.")), false);
      for (const method of ["listNamespace", "listService"]) {
        assert.ok(calls.some((call) => call.method === method && call.request.subjectRef?.name === "alice"));
      }
    });

    it("searches all result pages and skips terminal links for RDP", async () => {
      await load("/user/services", { pagedServices: "1", cordium: "1" });
      await page.getByRole("link", { name: "Request access to app9" }).waitFor();
      assert.equal(await page.getByRole("link", { name: /Connect to|Open app/ }).count(), 0);
      await page.getByRole("textbox", { name: "Search services" }).fill("dashboard tls");
      await page.getByRole("link", { name: "Connect to dashboard in a new tab" }).waitFor();
      assert.equal(await page.getByRole("link", { name: /Request access to app/ }).count(), 0);
      assert.ok((await page.evaluate(() => window.calls)).some((call) =>
        call.method === "listService" && call.request.common.page === 1 && call.request.subjectRef.name === "alice"));
    });

    it("requires a current preview and shows the effective duration before submitting", async () => {
      await load("/user/new", { failPreview: "1", cappedPreview: "1" });
      await page.getByRole("button", { name: /Database/ }).click();
      const retry = page.getByRole("button", { name: "Retry", exact: true });
      await retry.waitFor();
      const submit = page.getByRole("button", { name: "Submit Request", exact: true });
      assert.equal(await submit.isDisabled(), true);
      await retry.click();
      await page.getByText("Goes to review", { exact: true }).waitFor();
      await page.getByRole("button", { name: "4 hours", exact: true }).click();
      await page.getByText("If approved, access will last 1 hour.", { exact: true }).waitFor();
      await submit.click();
      const dialog = page.getByRole("dialog", { name: "Submit this access request?" });
      await dialog.getByText("Effective duration", { exact: true }).waitFor();
      await dialog.getByText("1 hour", { exact: true }).waitFor();
      await dialog.getByText("4 hours", { exact: true }).waitFor();
    });

    it("compares catalogs before preview and keeps a service request narrow", async () => {
      await load("/user/new?serviceRef.name=default.database", { multiple: "1" });
      await page.getByText("Choose a catalog", { exact: true }).waitFor();
      const calls = await page.evaluate(() => window.calls);
      assert.ok(calls.some(({ method, request }) => method === "listCatalog" &&
        request.subjectRef.name === "alice" && request.serviceRef.uid === "db-uid"));
      assert.ok(calls.some(({ method, request }) => method === "getService" && request.subjectRef.name === "alice"));
      assert.equal(calls.some(({ method }) => method === "previewRequest"), false);
      for (const colorScheme of ["dark", "light"]) {
        await page.emulateMedia({ colorScheme });
        await page.setViewportSize({ width: 320, height: 844 });
        await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 320);
      }
      await page.getByRole("button", { name: /Primary storage/ }).click();
      await page.getByRole("radio", { name: "Read only" }).check();
      await page.waitForFunction(() => window.calls.some(({ method, request }) => method === "previewRequest" &&
        request.spec.resource.type.catalog.accessLevel === "read-only" &&
        request.spec.resource.type.catalog.serviceRefs[0]?.uid === "db-uid"));
      await page.getByRole("button", { name: "Change catalog" }).click();
      await page.getByRole("button", { name: /Entire catalog required/ }).click();
      await page.getByText(/This request covers the entire catalog/).waitFor();
      await page.waitForFunction(() => window.calls.some(({ method, request }) => method === "previewRequest" &&
        request.spec.resource.type.catalog.catalogRef.name === "team-namespace" &&
        request.spec.resource.type.catalog.accessLevel === "full" &&
        !request.spec.resource.type.catalog.serviceRefs.length));
    });

    it("links independent grant counts to requests for this service and blocks a denied draft", async () => {
      await load("/user/services", { grants: "1" });
      await page.getByRole("link", { name: "Active grants for default.database" }).waitFor();
      await page.getByRole("link", { name: "Pending for default.database" }).click();
      await page.waitForFunction(() => window.calls.some(({ method, request }) => method === "listRequest" &&
        request.serviceRef?.uid === "db-uid" && request.relation === 2 && request.state));
      await load("/user/new?serviceRef.name=default.database", { grants: "1", denied: "1" });
      await page.getByText(/has a different scope or permissions/).waitFor();
      await page.getByText("Would be denied", { exact: true }).waitFor();
      assert.equal(await page.getByRole("button", { name: "Submit Request", exact: true }).isDisabled(), true);
    });

    it("requires a choice even when the only catalog grants a whole namespace", async () => {
      await load("/user/new?serviceRef.name=this-namespace.dashboard");
      const choose = page.getByRole("button", { name: /Entire catalog required/ });
      await choose.waitFor();
      assert.equal((await page.evaluate(() => window.calls)).some(({ method }) => method === "previewRequest"), false);
      await choose.click();
      await page.getByText(/services added to its namespaces later/).waitFor();
      await page.getByText("Goes to review", { exact: true }).waitFor();
    });

    it("adds a second service without dropping the original service", async () => {
      await load("/user/new?serviceRef.name=default.database", { additional: "1" });
      await page.getByRole("button", { name: "Add services" }).click();
      await page.getByPlaceholder("Search or select services").click();
      await page.getByRole("option", { name: /Dashboard/ }).click();
      await page.keyboard.press("Escape");
      await page.waitForFunction(() => window.calls.some(({ method, request }) => method === "previewRequest" &&
        request.spec.resource.type.catalog.serviceRefs.length === 2));
      const calls = await page.evaluate(() => window.calls);
      const subset = calls.filter(({ method }) => method === "previewRequest").at(-1).request.spec.resource.type.catalog.serviceRefs;
      assert.deepEqual(subset.map(({ name }) => name), ["default.database", "this-namespace.dashboard"]);
      assert.ok(calls.some(({ method, request }) => method === "listCatalogService" && request.subjectRef.name === "alice"));
    });

    it("shows a reviewer's overlapping history once with the selected scope", async () => {
      await load("/reviewer/requests/queue-first", { history: "1" });
      const history = page.locator("section", { hasText: "Context" });
      await history.getByText("behalf-active", { exact: true }).waitFor();
      await history.getByText(/default.database/).waitFor();
      assert.equal(await history.getByText("behalf-active", { exact: true }).count(), 1);
    });

    it("blocks an unavailable resource before requesting a preview", async () => {
      await load("/user/new?serviceRef.name=missing");
      await page.getByText("This resource is unavailable to you.", { exact: true }).waitFor();
      assert.equal(await page.getByRole("button", { name: "Submit Request", exact: true }).isDisabled(), true);
      await page.getByRole("button", { name: "Change resource" }).click();
      await page.getByRole("button", { name: /Database/ }).waitFor();
      assert.equal((await page.evaluate(() => window.calls)).some((call) => call.method === "previewRequest"), false);
    });

    it("filters services through a namespace and a type without Cordium", async () => {
      await load("/user/namespaces");
      await page.getByRole("textbox", { name: "Search namespaces" }).fill("this");
      await page.getByRole("link", { name: /this-namespace.*View Services/ }).click();
      const namespace = page.getByRole("combobox", { name: "Namespace", exact: true });
      await page.getByRole("link", { name: "Open dashboard in a new tab" }).waitFor();
      assert.equal(await namespace.inputValue(), "this-namespace");
      assert.equal(await page.getByRole("link", { name: /Connect to/ }).count(), 0);
      await page.getByRole("combobox", { name: "Service type" }).click();
      await page.getByRole("option", { name: "TCP", exact: true }).click();
      await page.getByText("No services found", { exact: true }).waitFor();
      await page.getByRole("button", { name: "Clear filters" }).click();
      await page.getByText("Customer records", { exact: true }).waitFor();
    });

    it("drills into a catalog namespace without leaving its scope", async () => {
      await load("/user/catalogs");
      await page.getByRole("button", { name: "View the contents of Team namespace" }).click();
      const drawer = page.getByRole("dialog", { name: "Team namespace" });
      await drawer.getByText("Dashboard", { exact: true }).waitFor();
      await drawer.getByText("Namespaces", { exact: true }).click();
      await drawer.getByRole("button", { name: /this-namespace.*View Services/ }).click();
      await drawer.getByText("Dashboard", { exact: true }).waitFor();
      await drawer.getByRole("textbox").fill("database");
      await drawer.getByText("No matching services", { exact: true }).waitFor();
      await drawer.getByRole("button", { name: "Select this catalog" }).click();
      await page.getByRole("heading", { name: "New Request" }).waitFor();
      await page.getByRole("button", { name: "Change resource" }).waitFor();
      await page.waitForFunction(() => window.calls.some((call) =>
        call.method === "previewRequest" && call.request.spec?.resource?.type?.catalog?.catalogRef?.name === "team-namespace"));
    });

    it("never submits an empty service selection as an entire catalog", async () => {
      await load("/user/new?catalogRef.name=storage", { requireTicket: "1" });
      await page.getByText("Select services", { exact: true }).click();
      const submit = page.getByRole("button", { name: "Submit Request", exact: true });
      await page.getByText("Select at least one service or choose the entire catalog").waitFor();
      assert.equal(await submit.isDisabled(), true);
      await page.getByPlaceholder("Search or select services").click();
      await page.getByRole("option", { name: /Database/ }).click();
      await page.keyboard.press("Escape");
      await page.getByRole("textbox", { name: /Change ticket/ }).fill("CHG-9000");
      await submit.click();
      const dialog = page.getByRole("dialog", { name: "Submit this access request?" });
      await dialog.getByText("default.database", { exact: true }).waitFor();
      await dialog.getByRole("button", { name: "Submit request", exact: true }).click();
      await page.getByText("Access request submitted", { exact: true }).waitFor();
      const create = (await page.evaluate(() => window.calls)).find((call) => call.method === "createRequest");
      assert.deepEqual(create.request.spec.resource.type.catalog.serviceRefs.map((ref) => ref.name), ["default.database"]);
    });

    it("keeps discovery, details and request controls within the viewport", async () => {
      for (const path of ["/user/services", "/user/namespaces", "/user/catalogs", "/user/new"]) {
        await load(path, { cordium: "1" });
        if (path === "/user/services" || path === "/user/new") {
          await page.getByRole("button", { name: "Show details of db.default" }).click();
          await page.getByText("10.1.2.3", { exact: true }).waitFor();
        } else if (path === "/user/catalogs") {
          await page.getByRole("button", { name: "View the contents of Team namespace" }).click();
          await page.getByText("Dashboard", { exact: true }).waitFor();
        } else {
          await page.getByRole("link", { name: /this-namespace.*View Services/ }).waitFor();
        }
        for (const colorScheme of ["dark", "light"]) {
          await page.emulateMedia({ colorScheme });
          for (const width of [320, 390, 768, 1024, 1280, 1440]) {
            await page.setViewportSize({ width, height: 844 });
            await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
            const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
            assert.ok(overflow <= 0, `${path} at ${width} in ${colorScheme} overflows by ${overflow}px`);
            const clipped = await page.locator(".mantine-Button-label:visible").evaluateAll((labels) =>
              labels.filter((label) => label.scrollWidth > label.clientWidth + 1).map((label) => label.textContent));
            assert.deepEqual(clipped, [], `${path} at ${width} clips ${clipped.join(", ")}`);
          }
        }
      }
    });

    it("filters services by namespace and combines it with search", async () => {
      await load();
      const namespace = page.getByRole("combobox", { name: "Namespace", exact: true });
      const search = page.getByRole("textbox", { name: "Search services", exact: true });
      await page.getByRole("button", { name: /Database/ }).waitFor();
      assert.equal(await namespace.inputValue(), "All namespaces");
      await namespace.fill("this");
      await page.getByRole("option", { name: "this-namespace", exact: true }).click();
      await page.getByRole("button", { name: /Dashboard/ }).waitFor();
      assert.equal(await page.getByRole("button", { name: /Database/ }).count(), 0);
      assert.ok((await page.evaluate(() => window.calls)).some(
        (call) => call.method === "listService" && call.request.namespaceRef?.name === "this-namespace",
      ));
      await search.fill("database");
      await page.getByText("No services found", { exact: true }).waitFor();
      await namespace.click();
      await page.getByRole("option", { name: "All namespaces", exact: true }).click();
      await page.getByRole("button", { name: /Database/ }).waitFor();
      assert.equal(await search.inputValue(), "database");
    });

    it("discovers services through the access API only", async () => {
      await load("/user/new?serviceRef.name=default.database");
      await page.getByRole("button", { name: "Submit Request", exact: true }).waitFor();
      await page.getByRole("button", { name: /Database/ }).waitFor();
      await page.getByRole("button", { name: "Change resource" }).click();
      await page.getByRole("button", { name: /Dashboard/ }).waitFor();
      const methods = (await page.evaluate(() => window.calls)).map((call) => call.method);
      for (const method of ["listService", "listNamespace", "getService"]) {
        assert.ok(methods.includes(method), method);
      }
      assert.deepEqual(methods.filter((method) => method.startsWith("userv1.")), []);
    });

    it("discovers what can be requested for the chosen recipient", async () => {
      await load();
      await page.waitForFunction(() =>
        ["listService", "listNamespace"].every((method) =>
          window.calls.some((call) => call.method === method && call.request.subjectRef?.name === "alice")));
      await page.getByRole("button", { name: /Database/ }).click();
      assert.equal(await page.getByRole("button", { name: /Database/ }).getAttribute("aria-pressed"), "true");
      await page.getByText("Another user", { exact: true }).click();
      await page.getByRole("textbox", { name: "Search users", exact: true }).fill("bo");
      await page.getByRole("button", { name: /Bob Lee/ }).click();
      await page.getByText("Recipient", { exact: true }).waitFor();
      const dashboard = page.getByRole("button", { name: /Dashboard/ });
      await dashboard.waitFor();
      assert.equal(await page.getByRole("button", { name: /Database/ }).count(), 0);
      assert.equal(await dashboard.getAttribute("aria-pressed"), "false");
      await page.getByText("Catalogs", { exact: true }).click();
      await page.getByRole("button", { name: /^Team namespace/ }).waitFor();
      assert.equal(await page.getByRole("button", { name: /^Primary storage/ }).count(), 0);
      const calls = await page.evaluate(() => window.calls);
      for (const method of ["listService", "listNamespace", "listCatalog"]) {
        assert.ok(calls.some((call) => call.method === method && call.request.subjectRef?.name === "bob"), method);
      }
    });

    it("lists every Service of a large request to its reviewers", async () => {
      await load("/reviewer/requests/queue-large");
      const card = page.locator("section", { hasText: "Requested resource" });
      const toggle = card.getByRole("button", { name: "Show all 14", exact: true });
      await toggle.waitFor();
      assert.equal(await card.getByText("this-namespace.dashboard", { exact: true }).count(), 0);
      await toggle.click();
      await card.getByText("this-namespace.dashboard", { exact: true }).waitFor();
      await card.getByText("app12.default", { exact: true }).waitFor();
      await card.getByRole("button", { name: "Show fewer", exact: true }).click();
      await card.getByRole("button", { name: "Show all 14", exact: true }).waitFor();
      assert.ok((await page.evaluate(() => window.calls)).some((call) =>
        call.method === "listRequestService" && call.request.requestRef?.name === "queue-large"));
    });

    it("keeps route changes and Select usable with an inaccessible shadow root", async () => {
      await load();
      await page.evaluate(() => {
        const forbidden = document.createElement("div");
        Object.defineProperty(forbidden, "shadowRoot", {
          get() { throw new Error('Permission denied to access property "shadowRoot"'); },
        });
        document.body.append(forbidden);
      });
      for (const path of ["/settings", "/reviewer/requests", "/user/requests", "/user/new"]) {
        await page.locator(`css:light=a[href="${path}"]`).first().click();
        await page.locator(`css:light=a[href="${path}"][aria-current="page"]`).waitFor();
        assert.equal(await page.locator('css:light=a[aria-current="page"]').getAttribute("href"), path);
      }
      await page.locator('css:light=input[aria-label="Urgency"]').click();
      await page.locator('css:light=[role="option"]').filter({ hasText: /^High$/ }).click();
      assert.equal(await page.locator('css:light=input[aria-label="Urgency"]').inputValue(), "High");
      assert.equal(await page.locator("css:light=h1").textContent(), "New Request");
    });

    it("preserves nested shadow searches while skipping inaccessible hosts", async () => {
      await load();
      const result = await page.evaluate(async () => {
        const { findElementBySelector, findElementsBySelector, getRootElement } =
          await import("/src/utils/mantine/find-element-in-shadow-dom.js");
        const host = document.createElement("div");
        const shadow = host.attachShadow({ mode: "open" });
        const forbidden = document.createElement("div");
        Object.defineProperty(forbidden, "shadowRoot", { get() { throw new Error("Denied"); } });
        shadow.append(forbidden);
        const nested = document.createElement("div");
        const child = nested.attachShadow({ mode: "open" });
        child.innerHTML = '<span class="target">Found</span>';
        shadow.append(nested);
        document.body.append(host);
        return [
          findElementBySelector(".target", shadow)?.textContent,
          findElementsBySelector(".target", shadow).length,
          getRootElement(child.querySelector("span")) === child,
          findElementBySelector(".missing"),
          findElementsBySelector(".missing").length,
        ];
      });
      assert.deepEqual(result, ["Found", 1, true, null, 0]);
    });

    it("keeps account actions visible in both themes and allows canceling sign out", async () => {
      await load();
      for (const colorScheme of ["dark", "light"]) {
        await page.emulateMedia({ colorScheme });
        await page.waitForFunction((value) => document.documentElement.dataset.mantineColorScheme === value, colorScheme);
        const authenticator = page.getByRole("link", { name: "Authenticators", exact: true });
        const signOut = page.getByRole("button", { name: "Sign out", exact: true });
        for (const action of [authenticator, signOut]) {
          assert.equal(await action.isVisible(), true);
          await action.evaluate(async (element) => {
            await Promise.all(element.getAnimations().map((animation) => animation.finished.catch(() => null)));
          });
          const contrast = await action.evaluate((element) => {
            const canvas = document.createElement("canvas");
            canvas.width = canvas.height = 1;
            const context = canvas.getContext("2d");
            const luminance = (color) => {
              context.fillStyle = color;
              context.fillRect(0, 0, 1, 1);
              const [r, g, b] = [...context.getImageData(0, 0, 1, 1).data]
                .slice(0, 3)
                .map((value) => value / 255)
                .map((value) => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
              return 0.2126 * r + 0.7152 * g + 0.0722 * b;
            };
            let parent = element;
            while (parent && getComputedStyle(parent).backgroundColor === "rgba(0, 0, 0, 0)") {
              parent = parent.parentElement;
            }
            const foreground = luminance(getComputedStyle(element).color);
            const background = luminance(getComputedStyle(parent).backgroundColor);
            return (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
          });
          assert.ok(contrast >= 4.5, `${colorScheme} account action contrast: ${contrast}`);
        }
        await signOut.click();
        const dialog = page.getByRole("dialog", { name: "Sign out", exact: true });
        await dialog.waitFor();
        await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
        await dialog.waitFor({ state: "hidden" });
      }
      assert.equal((await page.evaluate(() => window.calls)).filter((call) => call.method === "logout").length, 0);
    });

    it("lists only the services of a namespace scoped catalog", async () => {
      await load();
      await page.getByText("Catalogs", { exact: true }).click();
      await page.getByRole("button", { name: "View the contents of Team namespace", exact: true }).click();
      const drawer = page.getByRole("dialog", { name: "Team namespace", exact: true });
      await drawer.getByText("Dashboard", { exact: true }).waitFor();
      assert.equal(await drawer.getByText("Database", { exact: true }).count(), 0);
      assert.equal(await drawer.getByText("0", { exact: true }).count(), 0);
    });

    it("rejects fractional durations before they reach the API", async () => {
      await load();
      await page.getByRole("button", { name: "Custom duration", exact: true }).click();
      const amount = page.getByRole("textbox", { name: "Duration amount", exact: true });
      await amount.fill("");
      await amount.pressSequentially("1.5");
      assert.equal((await amount.inputValue()).includes("."), false);
    });

    it("offers the access duration presets in both themes", async () => {
      await load();
      const duration = page.getByRole("group", { name: "Duration", exact: true });
      const summary = page.locator("section", { has: page.getByRole("heading", { name: "Access details", exact: true }) })
        .locator("p", { hasText: "Alice Morgan" });
      const presets = ["30 minutes", "1 hour", "4 hours", "8 hours", "1 day"];
      for (const colorScheme of ["light", "dark"]) {
        await page.emulateMedia({ colorScheme });
        await page.waitForFunction((value) => document.documentElement.dataset.mantineColorScheme === value, colorScheme);
        await duration.getByRole("button", { name: "1 hour", exact: true }).click();
        assert.equal(await duration.getByRole("button", { name: "1 hour", exact: true }).getAttribute("aria-pressed"), "true");
        assert.equal(await page.getByRole("textbox", { name: "Duration amount", exact: true }).count(), 0);
        for (const label of presets) {
          const preset = duration.getByRole("button", { name: label, exact: true });
          await preset.click();
          assert.equal(await preset.getAttribute("aria-pressed"), "true");
          assert.equal(await duration.locator('[aria-pressed="true"]').count(), 1);
          assert.ok((await summary.textContent()).includes(label));
        }
      }
      assert.equal((await page.evaluate(() => window.calls)).some((call) => call.method === "createRequest"), false);
    });

    it("applies custom durations explicitly and discards canceled changes", async () => {
      await load();
      const custom = page.getByRole("button", { name: "Custom duration", exact: true });
      const dialog = page.getByRole("dialog", { name: "Custom duration", exact: true });
      const amount = dialog.getByRole("textbox", { name: "Duration amount", exact: true });
      const unit = dialog.getByRole("group", { name: "Unit", exact: true });
      await custom.click();
      assert.equal(await amount.inputValue(), "1");
      assert.equal(await unit.getByRole("radio", { name: "Hours" }).isChecked(), true);
      await amount.fill("3");
      assert.equal(await warnsBeforeUnload(), false);
      await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
      await dialog.waitFor({ state: "hidden" });
      assert.equal(await warnsBeforeUnload(), false);
      await custom.click();
      assert.equal(await amount.inputValue(), "1");
      await amount.fill("90");
      await unit.getByText("Minutes", { exact: true }).click();
      await dialog.getByText("Access for 90 minutes", { exact: true }).waitFor();
      await dialog.getByRole("button", { name: "Apply duration", exact: true }).click();
      await dialog.waitFor({ state: "hidden" });
      await page.getByText("Custom duration: 90 minutes", { exact: true }).waitFor();
      assert.equal(await custom.getAttribute("aria-pressed"), "true");
      assert.equal(await warnsBeforeUnload(), true);
      await custom.click();
      assert.equal(await amount.inputValue(), "90");
      assert.equal(await unit.getByRole("radio", { name: "Minutes" }).isChecked(), true);
      await amount.fill("120");
      await page.keyboard.press("Escape");
      await dialog.waitFor({ state: "hidden" });
      await page.getByText("Custom duration: 90 minutes", { exact: true }).waitFor();
      await custom.click();
      assert.equal(await amount.inputValue(), "90");
    });

    it("requires a positive custom duration and supports keyboard apply", async () => {
      await load();
      const custom = page.getByRole("button", { name: "Custom duration", exact: true });
      await custom.focus();
      await page.keyboard.press("Enter");
      const dialog = page.getByRole("dialog", { name: "Custom duration", exact: true });
      const amount = dialog.getByRole("textbox", { name: "Duration amount", exact: true });
      const apply = dialog.getByRole("button", { name: "Apply duration", exact: true });
      await amount.fill("");
      assert.equal(await apply.isDisabled(), true);
      await dialog.getByText("Enter a whole number from 1 to 100,000", { exact: true }).waitFor();
      await amount.press("Enter");
      assert.equal(await dialog.isVisible(), true);
      assert.equal(await warnsBeforeUnload(), false);
      await amount.fill("6");
      await amount.press("Enter");
      await dialog.waitFor({ state: "hidden" });
      await page.getByText("Custom duration: 6 hours", { exact: true }).waitFor();
      assert.equal(await custom.evaluate((element) => element === document.activeElement), true);
    });

    for (const [label, kind] of [["Days", "days"], ["Weeks", "weeks"]]) {
      it(`submits custom access durations in ${kind}`, async () => {
        await load();
        await page.getByRole("button", { name: /Database/ }).click();
        const trigger = page.getByRole("button", { name: "Custom duration", exact: true });
        const dialog = page.getByRole("dialog", { name: "Custom duration", exact: true });
        const amount = dialog.getByRole("textbox", { name: "Duration amount", exact: true });
        const unit = dialog.getByRole("group", { name: "Unit", exact: true });
        await trigger.click();
        await amount.fill("2");
        await unit.getByText(label, { exact: true }).click();
        await dialog.getByText(`Access for 2 ${kind}`, { exact: true }).waitFor();
        await dialog.getByRole("button", { name: "Apply duration", exact: true }).click();
        await dialog.waitFor({ state: "hidden" });
        await page.getByText(`Custom duration: 2 ${kind}`, { exact: true }).waitFor();
        await trigger.click();
        assert.equal(await amount.inputValue(), "2");
        assert.equal(await unit.getByRole("radio", { name: label }).isChecked(), true);
        await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
        await dialog.waitFor({ state: "hidden" });
        await page.getByRole("button", { name: "Submit Request", exact: true }).click();
        await page.getByRole("dialog", { name: "Submit this access request?", exact: true })
          .getByRole("button", { name: "Submit request", exact: true }).click();
        await page.getByText("Access request submitted", { exact: true }).waitFor();
        const create = (await page.evaluate(() => window.calls)).find((call) => call.method === "createRequest");
        assert.equal(create.request.spec.duration.type.oneofKind, kind);
        assert.equal(create.request.spec.duration.type[kind], 2);
      });
    }

    it("warns that any edit restarts the review", async () => {
      await load("/user/requests/own-pending");
      await page.getByRole("button", { name: "Edit", exact: true }).click();
      const edit = page.getByRole("dialog", { name: "Edit pending request", exact: true });
      const note = edit.getByText(/Saving any change checks the request against the access policies again/);
      await edit.getByRole("textbox", { name: "Ticket", exact: true }).waitFor();
      assert.equal(await note.count(), 0);
      await edit.getByRole("textbox", { name: "Ticket", exact: true }).fill("INC-7");
      await note.waitFor();
      await edit.getByRole("textbox", { name: "Ticket", exact: true }).fill("");
      await note.waitFor({ state: "hidden" });
    });

    it("edits existing custom durations without submitting the request form", async () => {
      await load("/user/requests/own-pending");
      await page.getByRole("button", { name: "Edit", exact: true }).click();
      const edit = page.getByRole("dialog", { name: "Edit pending request", exact: true });
      await edit.getByText("Custom duration: 2 hours", { exact: true }).waitFor();
      await edit.getByRole("button", { name: "Custom duration", exact: true }).click();
      const custom = page.getByRole("dialog", { name: "Custom duration", exact: true });
      const amount = custom.getByRole("textbox", { name: "Duration amount", exact: true });
      assert.equal(await amount.inputValue(), "2");
      await amount.fill("3");
      await custom.getByRole("radio", { name: "Hours" }).focus();
      await page.keyboard.press("ArrowRight");
      assert.equal(await custom.getByRole("radio", { name: "Days" }).isChecked(), true);
      await page.keyboard.press("Escape");
      await custom.waitFor({ state: "hidden" });
      assert.equal(await edit.isVisible(), true);
      assert.equal(await warnsBeforeUnload(), false);
      await edit.getByRole("button", { name: "Custom duration", exact: true }).click();
      assert.equal(await amount.inputValue(), "2");
      await amount.fill("24");
      await amount.press("Enter");
      await custom.waitFor({ state: "hidden" });
      assert.equal(await edit.getByRole("button", { name: "1 day", exact: true }).getAttribute("aria-pressed"), "true");
      assert.equal((await page.evaluate(() => window.calls)).some((call) => call.method === "updateRequest"), false);
      await edit.getByRole("button", { name: "Save changes", exact: true }).click();
      await edit.waitFor({ state: "hidden" });
      const update = (await page.evaluate(() => window.calls)).find((call) => call.method === "updateRequest");
      assert.equal(update.request.spec.duration.type.oneofKind, "hours");
      assert.equal(update.request.spec.duration.type.hours, 24);
    });

    it("keeps duration presets and the custom popover within narrow screens", async () => {
      await page.setViewportSize({ width: 320, height: 844 });
      await load();
      const duration = page.getByRole("group", { name: "Duration", exact: true });
      const custom = duration.getByRole("button", { name: "Custom duration", exact: true });
      for (const colorScheme of ["light", "dark"]) {
        await page.emulateMedia({ colorScheme });
        await custom.click();
        const dialog = page.getByRole("dialog", { name: "Custom duration", exact: true });
        await dialog.getByRole("textbox", { name: "Duration amount", exact: true }).waitFor();
        for (const label of ["Minutes", "Hours", "Days", "Weeks"]) {
          const unit = dialog.getByText(label, { exact: true });
          await unit.click();
          const bounds = await dialog.boundingBox();
          const rect = await unit.boundingBox();
          assert.ok(rect.x >= bounds.x && rect.x + rect.width <= bounds.x + bounds.width);
          assert.ok(rect.y >= bounds.y && rect.y + rect.height <= bounds.y + bounds.height);
          assert.equal(await dialog.getByRole("radio", { name: label }).isChecked(), true);
        }
        const bounds = await dialog.boundingBox();
        assert.ok(bounds.x >= 0);
        assert.ok(bounds.x + bounds.width <= 320);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
        await dialog.waitFor({ state: "hidden" });
      }
    });

    it("shows the recipient only for requests made on behalf of another user", async () => {
      await load("/user/requests");
      await page.getByText("for", { exact: false }).filter({ hasText: "bob" }).first().waitFor();
      assert.equal(await page.getByText(/for\s+alice/).count(), 0);
    });

    it("shows the effective duration of a capped grant", async () => {
      await load("/user/requests/capped");
      await page.getByText("Granted for", { exact: true }).waitFor();
      assert.equal(await page.getByText("48 hours", { exact: true }).count() > 0, true);
      assert.equal(await page.getByText("2 hours", { exact: true }).count() > 0, true);
      assert.equal(
        await page.locator("section", { hasText: "Access window" }).getByText("48 hours", { exact: true }).count(),
        0,
      );
    });

    it("keeps a workflow cleared after its approved access expired", async () => {
      await load("/user/requests/expired-after-approval");
      await page.getByText("All 1 step cleared", { exact: true }).waitFor();
      assert.equal(await page.getByText("Stopped here", { exact: true }).count(), 0);
    });

    it("names the reviewer and the decision of each applied step", async () => {
      await load("/user/requests/expired-after-approval");
      const workflow = page.locator("section", { hasText: "Review workflow" });
      await workflow.getByText("Approved", { exact: true }).waitFor();
      await workflow.getByText("carol", { exact: true }).waitFor();
      assert.equal(await page.getByText("Decision recorded", { exact: false }).count(), 0);
      await page.getByText("Approved by carol", { exact: true }).waitFor();
    });

    it("requests a chosen access level of a Catalog with its required ticket", async () => {
      await load("/user/new", { requireTicket: "1" });
      await page.getByText("Catalogs", { exact: true }).click();
      await page.getByRole("button", { name: /^Primary storage/ }).click();
      const level = page.getByRole("radiogroup", { name: "Access level", exact: true });
      await level.waitFor();
      await page.getByText("Read only", { exact: true }).click();
      const preview = page.getByLabel("What happens next", { exact: true });
      await preview.getByText("Goes to review", { exact: true }).waitFor();
      await page.getByText("Change ticket is required for this access", { exact: true }).waitFor();
      assert.equal(await page.getByRole("button", { name: "Submit Request", exact: true }).isDisabled(), true);
      await page.getByRole("textbox", { name: /Change ticket/ }).fill("CHG-1234");
      await page.getByRole("button", { name: "Submit Request", exact: true }).click();
      await page.getByRole("dialog", { name: "Submit this access request?", exact: true })
        .getByRole("button", { name: "Submit request", exact: true }).click();
      await page.getByText("Access request submitted", { exact: true }).waitFor();
      const create = (await page.evaluate(() => window.calls)).find((call) => call.method === "createRequest");
      assert.equal(create.request.spec.resource.type.catalog.catalogRef.name, "storage");
      assert.equal(create.request.spec.resource.type.catalog.accessLevel, "read-only");
      assert.equal(create.request.spec.ticket, "CHG-1234");
    });

    it("starts from the default duration of the chosen access level", async () => {
      await load();
      await page.getByText("Catalogs", { exact: true }).click();
      await page.getByRole("button", { name: /^Primary storage/ }).click();
      await page.getByRole("radiogroup", { name: "Access level", exact: true }).waitFor();
      await page.getByText("Read only", { exact: true }).click();
      await page.getByText("requires a session signed in at AAL2 or higher", { exact: false }).waitFor();
      await page.waitForFunction(() =>
        window.calls.some((call) => call.method === "previewRequest" &&
          call.request.spec?.resource?.type?.catalog?.accessLevel === "read-only" &&
          call.request.spec?.duration?.type?.minutes === 15));
      assert.equal(await warnsBeforeUnload(), true);
    });

    it("extends an access granted to another user with the same recipient and Services", async () => {
      await load("/user/requests/behalf-active", { bobStorage: "1" });
      await page.locator("section", { hasText: "Granted access" })
        .getByText("AAL2 or higher", { exact: true }).waitFor();
      const extend = page.getByRole("link", { name: "Extend", exact: true });
      const params = new URL(await extend.getAttribute("href"), origin).searchParams;
      assert.equal(params.get("extends"), "behalf-active");
      assert.equal(params.get("subject"), "bob");
      assert.deepEqual(params.getAll("serviceRefs.name"), ["default.database"]);
      await extend.click();
      await page.getByRole("heading", { name: "Extend Access", exact: true }).waitFor();
      await page.getByText("Current recipient", { exact: true }).waitFor();
      const levels = page.getByRole("radiogroup", { name: "Access level", exact: true });
      assert.equal(await levels.getByRole("radio", { name: "Full access" }).isChecked(), true);
      assert.equal(await levels.getByRole("radio", { name: "Read only" }).isDisabled(), true);
      await page.waitForFunction(() =>
        window.calls.some((call) => call.method === "previewRequest" &&
          call.request.spec?.subject?.type?.userRef?.name === "bob" &&
          call.request.spec?.extendsRef?.name === "behalf-active" &&
          call.request.spec?.resource?.type?.catalog?.serviceRefs?.[0]?.name === "default.database"));
    });

    it("searches every request on the server", async () => {
      await load("/user/requests");
      await page.getByPlaceholder("Search by resource, request ID, recipient or reason").fill("CHG-1234");
      await page.waitForFunction(() =>
        window.calls.some((call) => call.method === "listRequest" && call.request.query === "CHG-1234"));
      const call = (await page.evaluate(() => window.calls))
        .find((value) => value.method === "listRequest" && value.request.query === "CHG-1234");
      assert.equal(call.request.common?.page ?? 0, 0);
    });

    it("ends an active access and offers to extend it", async () => {
      await load("/user/requests/capped");
      const extend = page.getByRole("link", { name: "Extend", exact: true });
      assert.equal(new URL(await extend.getAttribute("href"), origin).searchParams.get("extends"), "capped");
      await page.getByRole("button", { name: "End access", exact: true }).click();
      const dialog = page.getByRole("dialog", { name: "End this access now?", exact: true });
      await dialog.getByRole("textbox", { name: /Reason/ }).fill("Done with the migration");
      await dialog.getByRole("button", { name: "End access", exact: true }).click();
      await page.getByText("Access ended", { exact: true }).waitFor();
      const end = (await page.evaluate(() => window.calls)).find((call) => call.method === "endAccess");
      assert.equal(end.request.requestRef.name, "capped");
      assert.equal(end.request.reason, "Done with the migration");
    });

    it("answers the question of a reviewer", async () => {
      await load("/user/requests/behalf-pending");
      await page.locator("section", { hasText: "Questions from reviewers" })
        .getByText("Which tables does bob need?", { exact: true }).waitFor();
      await page.getByRole("heading", { name: "More information requested", exact: true }).waitFor();
      await page.getByRole("textbox", { name: /Your response/ }).fill("Only the orders table");
      await page.getByRole("button", { name: "Send response", exact: true }).click();
      await page.getByText("Response sent to the reviewers", { exact: true }).waitFor();
      const respond = (await page.evaluate(() => window.calls)).find((call) => call.method === "respondToRequest");
      assert.equal(respond.request.requestRef.name, "behalf-pending");
      assert.equal(respond.request.response, "Only the orders table");
    });

    it("approves a shorter duration bound to the displayed revision", async () => {
      await load("/reviewer/requests/queue-second");
      await page.getByText("Approve a shorter duration", { exact: true }).filter({ visible: true }).click();
      await page.getByRole("button", { name: "1 hour", exact: true }).filter({ visible: true }).click();
      await page.getByRole("button", { name: "Approve", exact: true }).filter({ visible: true }).click();
      await page.getByRole("dialog", { name: "Approve this request?", exact: true })
        .getByRole("button", { name: "Approve request", exact: true }).click();
      await page.getByRole("heading", { name: "Review Queue", exact: true }).waitFor();
      const decision = (await page.evaluate(() => window.calls)).find((call) => call.method === "setReviewDecision");
      assert.equal(decision.request.expectedSpecRevision, 1);
      assert.equal(decision.request.duration.type.hours, 1);
    });

    it("keeps the confirmation bound to the revision the reviewer decided on", async () => {
      await load("/reviewer/requests/queue-second");
      await page.getByRole("textbox", { name: /^Reason/ }).filter({ visible: true }).fill("Looks fine");
      await page.getByRole("button", { name: "Approve", exact: true }).filter({ visible: true }).click();
      const dialog = page.getByRole("dialog", { name: "Approve this request?", exact: true });
      await dialog.waitFor();
      await page.evaluate(async () => {
        const { queryClient } = await import("/src/utils/index.ts");
        const key = ["reviewer", "getReviewCase", "queue-second"];
        const value = structuredClone(queryClient.getQueryData(key));
        value.request.status.specRevision = 2;
        queryClient.setQueryData(key, value);
      });
      await dialog.getByText("The requester changed this request while you were deciding.", { exact: false }).waitFor();
      assert.equal(await dialog.getByRole("button", { name: "Approve request", exact: true }).isDisabled(), true);
      assert.equal((await page.evaluate(() => window.calls)).some((call) => call.method === "setReviewDecision"), false);
    });

    it("shows the current decision of the reviewer and withdraws it", async () => {
      await load("/reviewer/requests/queue-voted");
      const vote = page.getByLabel("Your current decision", { exact: true }).filter({ visible: true });
      await vote.getByText("You approved for 1 hour", { exact: true }).waitFor();
      await vote.getByText("Approved for the migration window", { exact: true }).waitFor();
      const shorten = page.getByRole("checkbox", { name: "Approve a shorter duration", exact: true }).filter({ visible: true });
      assert.equal(await shorten.isChecked(), true);
      await vote.getByRole("button", { name: "Withdraw", exact: true }).click();
      await page.getByText("Your decision was withdrawn", { exact: true }).waitFor();
      const decision = (await page.evaluate(() => window.calls)).find((call) => call.method === "setReviewDecision");
      assert.equal(decision.request.decision ?? 0, 0);
      assert.equal(decision.request.expectedSpecRevision, 1);
      assert.equal(decision.request.expectedStepName, "team-lead");
    });

    it("does not offer approval while the requester owes an answer", async () => {
      await load("/reviewer/requests/queue-asked");
      await page.getByText("This request is waiting for the requester to answer a question.", { exact: false })
        .filter({ visible: true }).waitFor();
      assert.equal(await page.getByRole("button", { name: "Approve", exact: true }).filter({ visible: true }).isDisabled(), true);
      assert.equal(await page.getByRole("button", { name: "Reject", exact: true }).filter({ visible: true }).isDisabled(), false);
    });

    it("asks the requester a question from the review page", async () => {
      await load("/reviewer/requests/queue-second");
      await page.getByRole("button", { name: "Ask the requester a question", exact: true }).filter({ visible: true }).click();
      const dialog = page.getByRole("dialog", { name: "Ask the requester a question", exact: true });
      await dialog.getByRole("textbox", { name: /Question/ }).fill("Which incident is this for?");
      await dialog.getByRole("button", { name: "Send question", exact: true }).click();
      await page.getByText("Question sent to the requester", { exact: true }).waitFor();
      const ask = (await page.evaluate(() => window.calls)).find((call) => call.method === "requestInformation");
      assert.equal(ask.request.requestRef.name, "queue-second");
      assert.equal(ask.request.message, "Which incident is this for?");
    });

    it("lists the requests waiting on other reviewers", async () => {
      await load("/reviewer/requests");
      await page.getByText("Waiting on others", { exact: true }).click();
      await page.waitForFunction(() =>
        window.calls.some((call) => call.method === "listRequest" && call.request.filter === 2));
    });

    it("hides the review navigation from users who review nothing", async () => {
      await load("/user/requests", { notReviewer: "1" });
      await page.getByRole("link", { name: "New Request", exact: true }).waitFor();
      assert.equal(await page.getByRole("link", { name: /Review Queue/ }).count(), 0);
    });

    it("filters pending and active requests on the server", async () => {
      await load("/user/requests?group=pending");
      await page.getByRole("radio", { name: "Pending (2)" }).waitFor({ state: "attached" });
      const states = (await page.evaluate(() => window.calls))
        .filter((call) => call.method === "listRequest" && call.request.common?.itemsPerPage !== 500)
        .map((call) => call.request.state ?? 0);
      assert.ok(states.includes(1));
      assert.deepEqual(
        (await page.locator('a[href^="/user/requests/"]').evaluateAll((links) =>
          links.map((link) => link.getAttribute("href")))).sort(),
        ["/user/requests/behalf-pending", "/user/requests/own-pending"],
      );
      assert.equal(await page.getByText("Search and filters apply", { exact: false }).count(), 0);
    });

    it("reloads once and offers a reload when a page chunk of an older build is gone", async () => {
      let loads = 0;
      page.on("load", () => loads++);
      await page.goto(`${origin}?${new URLSearchParams({ path: "/broken", chunkError: "1" })}`);
      await page.getByText("A newer version of the access portal is available", { exact: true }).waitFor();
      assert.equal(loads, 2);
      assert.ok(await page.evaluate(() => sessionStorage.getItem("octelium-accessportal:chunk-reload-at")));
      await page.getByRole("button", { name: "Reload", exact: true }).waitFor();
      assert.equal(await page.getByText("This page hit an unexpected error", { exact: true }).count(), 0);
    });

    it("shows unknown pages and missing requests without retrying", async () => {
      await load("/nope");
      assert.equal(await page.getByRole("heading", { level: 1 }).textContent(), "Page not found");
      await load("/user/requests/missing");
      assert.equal(await page.getByRole("heading", { level: 1 }).textContent(), "Request not found");
      assert.ok(
        (await page.evaluate(() => window.calls)).filter(
          (call) => call.method === "getRequest" && call.request.name === "missing",
        ).length <= 2,
      );
    });

    it("loads every page of the review queue", async () => {
      await load("/reviewer/requests");
      await page.getByText("2 requests awaiting you", { exact: true }).waitFor();
      assert.deepEqual(
        [...new Set((await page.evaluate(() => window.calls))
          .filter((call) => call.method === "listRequest" && call.request.common?.itemsPerPage === 500)
          .map((call) => call.request.common.page))],
        [0, 1],
      );
    });

    it("binds review decisions to the displayed step", async () => {
      await load("/reviewer/requests/queue-first");
      await page.getByRole("button", { name: "Reject", exact: true }).filter({ visible: true }).click();
      await page.getByText("Add a reason before rejecting this request", { exact: true }).filter({ visible: true }).waitFor();
      assert.equal(await page.getByRole("dialog").count(), 0);
      await page.getByRole("button", { name: "Approve", exact: true }).filter({ visible: true }).click();
      const dialog = page.getByRole("dialog", { name: "Approve this request?", exact: true });
      await dialog.getByRole("button", { name: "Approve request", exact: true }).click();
      await page.getByRole("heading", { name: "Review Queue", exact: true }).waitFor();
      const calls = await page.evaluate(() => window.calls);
      const decision = calls.find((call) => call.method === "setReviewDecision");
      assert.equal(decision.request.requestRef.name, "queue-first");
      assert.equal(decision.request.expectedStepName, "security");
      assert.equal(decision.request.decision, 1);
    });

    it("shows the grant summary before the decision controls on narrow screens", async () => {
      await page.setViewportSize({ width: 390, height: 844 });
      await load("/reviewer/requests/queue-first");
      const grant = await page.getByText("Access if approved", { exact: true }).boundingBox();
      const approve = await page.getByRole("button", { name: "Approve", exact: true }).filter({ visible: true }).boundingBox();
      assert.ok(grant.y < approve.y);
    });

    it("requires an explicit decision when editing a reset review", async () => {
      await load("/reviewer/reviews/rv1.queue-second");
      await page.getByRole("button", { name: "Set decision", exact: true }).click();
      const save = page.getByRole("button", { name: "Save", exact: true });
      assert.equal(await save.isDisabled(), true);
      await page.getByText("Approve", { exact: true }).click();
      await save.click();
      await page.waitForFunction(() => window.calls.some((call) => call.method === "setReviewDecision"));
      const update = (await page.evaluate(() => window.calls)).find((call) => call.method === "setReviewDecision");
      assert.equal(update.request.decision, 1);
      assert.equal(update.request.requestRef.name, "queue-second");
      assert.ok(update.request.expectedStepName);
      assert.ok(update.request.expectedSpecRevision > 0);
    });

    for (const [change, update] of [
      ["is edited", { specRevision: 2 }],
      ["moves to its next step", { currentStep: 1 }],
    ]) {
      it(`stops saving an edited decision once its request ${change}`, async () => {
        await load("/reviewer/reviews/rv1.queue-second");
        await page.getByRole("button", { name: "Set decision", exact: true }).click();
        await page.getByText("Approve", { exact: true }).click();
        await page.getByRole("textbox", { name: /^Reason/ }).fill("Written for the first revision");
        await page.evaluate(async ({ specRevision, currentStep }) => {
          const { queryClient } = await import("/src/utils/index.ts");
          const key = ["reviewer", "getRequest", "queue-second"];
          const value = structuredClone(queryClient.getQueryData(key));
          value.status.specRevision = specRevision ?? value.status.specRevision;
          value.status.review.currentStep = currentStep ?? value.status.review.currentStep;
          queryClient.setQueryData(key, value);
        }, update);
        await page.getByText("The request changed after you started editing this decision.", { exact: false }).waitFor();
        assert.equal(await page.getByRole("button", { name: "Save", exact: true }).isDisabled(), true);
        assert.equal((await page.evaluate(() => window.calls)).some((call) => call.method === "setReviewDecision"), false);
      });
    }

    it("offers no changes for reviews applied to an earlier step", async () => {
      await load("/reviewer/reviews/rv2.queue-first");
      await page.getByText(/applied to an earlier step/).waitFor();
      assert.equal(await page.getByRole("button", { name: "Change decision", exact: true }).count(), 0);
      assert.equal(await page.getByRole("button", { name: "Reset decision", exact: true }).count(), 0);
    });

    it("keeps the topbar account icon without displaying the user's name", async () => {
      await load("/settings");
      const account = page.getByRole("navigation", { name: "Account", exact: true });
      await account.getByRole("link", { name: "Account settings for Alice Morgan", exact: true }).waitFor();
      assert.equal(await account.getByText("Alice Morgan", { exact: true }).count(), 0);
      assert.equal(await account.getByText("alice", { exact: true }).count(), 0);
    });

    it("keeps a new request draft until navigation is confirmed", async () => {
      await load();
      assert.equal(await warnsBeforeUnload(), false);
      const reason = page.getByRole("textbox", { name: /Justification/ });
      await reason.fill("Investigating a database incident");
      assert.equal(await warnsBeforeUnload(), true);
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      assert.equal(await reason.inputValue(), "Investigating a database incident");
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await discardDialog().getByRole("button", { name: "Discard changes", exact: true }).click();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      assert.equal(await warnsBeforeUnload(), false);
    });

    it("does not warn after new request fields are restored", async () => {
      await load();
      const reason = page.getByRole("textbox", { name: /Justification/ });
      await reason.fill("Temporary draft");
      await page.getByRole("button", { name: "4 hours", exact: true }).click();
      assert.equal(await warnsBeforeUnload(), true);
      await reason.fill("");
      assert.equal(await warnsBeforeUnload(), true);
      await page.getByRole("button", { name: "1 hour", exact: true }).click();
      assert.equal(await warnsBeforeUnload(), false);
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      assert.equal(await discardDialog().count(), 0);
    });

    it("does not treat a prefilled resource as an unsaved change", async () => {
      await load("/user/new?serviceRef.name=default.database");
      await page.getByRole("button", { name: "Submit Request", exact: true }).waitFor();
      assert.equal(await warnsBeforeUnload(), false);
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      assert.equal(await discardDialog().count(), 0);
    });

    it("preserves nested routes and search parameters through browser history", async () => {
      const path = "/user/requests?group=pending&q=CHG-1234";
      await load(path, { browserHistory: "1" });
      const search = page.getByPlaceholder("Search by resource, request ID, recipient or reason");
      await search.waitFor();
      assert.equal(await search.inputValue(), "CHG-1234");
      await page.locator('a[href="/user/requests/own-pending"]').click();
      await page.waitForURL(`${origin}user/requests/own-pending`);
      await page.getByRole("heading", { name: "Primary storage", exact: true }).waitFor();
      await page.goBack();
      await page.waitForURL(new URL(path, origin).href);
      await page.getByRole("radio", { name: "Pending (2)", exact: true }).waitFor({ state: "attached" });
      assert.equal(await search.inputValue(), "CHG-1234");
      await page.goForward();
      await page.waitForURL(`${origin}user/requests/own-pending`);
      await page.getByRole("heading", { name: "Primary storage", exact: true }).waitFor();
    });

    it("preserves redirects into nested request routes", async () => {
      const path = "/user/requests/own-pending?group=pending";
      await load(`/?${new URLSearchParams({ redirect: path })}`, { browserHistory: "1" });
      await page.waitForURL(new URL(path, origin).href);
      await page.getByRole("heading", { name: "Primary storage", exact: true }).waitFor();
      assert.equal(await page.getByRole("alert").count(), 0);
    });

    it("protects new request drafts when going back", async () => {
      await load("/settings", { browserHistory: "1" });
      await page.getByRole("link", { name: "New Request", exact: true }).click();
      await page.getByRole("textbox", { name: /Justification/ }).fill("Unsaved reason");
      await page.goBack();
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      assert.equal(await page.getByRole("textbox", { name: /Justification/ }).inputValue(), "Unsaved reason");
      await page.goBack();
      await discardDialog().getByRole("button", { name: "Discard changes", exact: true }).click();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
    });

    it("warns before reloading a new request draft", async () => {
      await load();
      const reason = page.getByRole("textbox", { name: /Justification/ });
      await reason.fill("Keep this draft when reload is canceled");
      const dialogPromise = page.waitForEvent("dialog");
      const reload = page.evaluate(() => window.location.reload());
      const dialog = await dialogPromise;
      assert.equal(dialog.type(), "beforeunload");
      await dialog.dismiss();
      await reload;
      assert.equal(await reason.inputValue(), "Keep this draft when reload is canceled");
    });

    it("submits a new request without a discard prompt", async () => {
      await load();
      await page.getByRole("button", { name: /Database/ }).click();
      await page.getByRole("button", { name: "30 minutes", exact: true }).click();
      await page.getByRole("textbox", { name: /Justification/ }).fill("Investigating an incident");
      await page.getByRole("button", { name: "Submit Request", exact: true }).click();
      await page.getByRole("dialog", { name: "Submit this access request?", exact: true })
        .getByRole("button", { name: "Submit request", exact: true }).click();
      await page.getByText("Access request submitted", { exact: true }).waitFor();
      await page.getByRole("heading", { name: "default.database", exact: true }).waitFor();
      assert.equal(await discardDialog().count(), 0);
      assert.equal(await warnsBeforeUnload(), false);
      const create = (await page.evaluate(() => window.calls)).find((call) => call.method === "createRequest");
      assert.equal(create.request.spec.duration.type.oneofKind, "minutes");
      assert.equal(create.request.spec.duration.type.minutes, 30);
    });

    it("asks for an Authenticator without losing the denied submission", async () => {
      const path = "/authenticators/authenticate?octelium_step_up=FIDO";
      await context.route("**/authenticators/**", (route) =>
        route.fulfill({ contentType: "text/html", body: "Authenticate" }),
      );
      await load("/user/new", { authenticate: path });
      await page.getByRole("button", { name: /Database/ }).click();
      await page.getByRole("textbox", { name: /Justification/ }).fill("Retry this request");
      await page.getByRole("button", { name: "Submit Request", exact: true }).click();
      const submit = page.getByRole("dialog", { name: "Submit this access request?", exact: true });
      const identity = page.getByRole("dialog", { name: "Verify your identity", exact: true });
      const send = submit.getByRole("button", { name: "Submit request", exact: true });

      await send.click();
      await identity.waitFor();
      await page.keyboard.press("Escape");
      await identity.waitFor({ state: "detached" });
      assert.equal(await submit.isVisible(), true);

      await send.click();
      await identity.getByText(/You need to use one of your Authenticators/).click();
      await page.keyboard.press("Escape");
      await identity.waitFor({ state: "detached" });
      assert.equal(await submit.isVisible(), true);

      await send.click();
      const [popup] = await Promise.all([
        context.waitForEvent("page"),
        identity.getByRole("button", { name: "Continue", exact: true }).click(),
      ]);
      await popup.waitForURL(`**${path}`);
      await identity.waitFor({ state: "detached" });
      assert.equal(await submit.isVisible(), true);
      assert.equal(await page.getByRole("textbox", { name: /Justification/, includeHidden: true }).inputValue(), "Retry this request");
    });

    it("keeps a failed submission protected", async () => {
      await load("/user/new", { failCreate: "1" });
      await page.getByRole("button", { name: /Database/ }).click();
      await page.getByRole("textbox", { name: /Justification/ }).fill("Retry this request");
      await page.getByRole("button", { name: "Submit Request", exact: true }).click();
      const submit = page.getByRole("dialog", { name: "Submit this access request?", exact: true });
      await submit.getByRole("button", { name: "Submit request", exact: true }).click();
      await page.getByText("Submission failed", { exact: true }).waitFor();
      await submit.getByRole("button", { name: "Cancel", exact: true }).click();
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      assert.equal(await page.getByRole("textbox", { name: /Justification/ }).inputValue(), "Retry this request");
      assert.equal(await warnsBeforeUnload(), true);
    });

    it("confirms closing a changed request edit and resets discarded fields", async () => {
      await load("/user/requests/own-pending");
      await page.getByRole("button", { name: "Edit", exact: true }).click();
      const edit = page.getByRole("dialog", { name: "Edit pending request", exact: true });
      assert.equal(await warnsBeforeUnload(), false);
      await edit.getByRole("textbox", { name: /Justification/ }).fill("Changed reason");
      await page.keyboard.press("Escape");
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      assert.equal(await edit.getByRole("textbox", { name: /Justification/ }).inputValue(), "Changed reason");
      await edit.getByRole("button", { name: "Discard", exact: true }).click();
      await discardDialog().getByRole("button", { name: "Discard changes", exact: true }).click();
      await edit.waitFor({ state: "hidden" });
      assert.equal(await warnsBeforeUnload(), false);
      await page.getByRole("button", { name: "Edit", exact: true }).click();
      assert.equal(await edit.getByRole("textbox", { name: /Justification/ }).inputValue(), "");
      await edit.getByRole("button", { name: "Discard", exact: true }).click();
      await edit.waitFor({ state: "hidden" });
      assert.equal(await discardDialog().count(), 0);
    });

    it("protects request edits on navigation and clears the guard after saving", async () => {
      await load("/user/requests/own-pending");
      await page.getByRole("button", { name: "Edit", exact: true }).click();
      const edit = page.getByRole("dialog", { name: "Edit pending request", exact: true });
      await edit.getByRole("textbox", { name: /Justification/ }).fill("Save this reason");
      await page.evaluate(() => window.portalRouter.navigate("/settings"));
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      await edit.getByRole("button", { name: "Save changes", exact: true }).click();
      await edit.waitFor({ state: "hidden" });
      assert.equal(await warnsBeforeUnload(), false);
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      assert.equal(await discardDialog().count(), 0);
    });

    it("keeps review reasons on canceled navigation and submits without a discard prompt", async () => {
      await load("/reviewer/requests/queue-first");
      const reason = page.getByRole("textbox", { name: /Reason/ }).filter({ visible: true });
      await reason.fill("Approved for the incident response");
      await page.locator("#portal-main").getByRole("link", { name: "Review Queue", exact: true }).click();
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      assert.equal(await reason.inputValue(), "Approved for the incident response");
      assert.equal(await warnsBeforeUnload(), true);
      await page.getByRole("button", { name: "Approve", exact: true }).filter({ visible: true }).click();
      await page.getByRole("dialog", { name: "Approve this request?", exact: true })
        .getByRole("button", { name: "Approve request", exact: true }).click();
      await page.getByRole("heading", { name: "Review Queue", exact: true }).waitFor();
      assert.equal(await discardDialog().count(), 0);
      assert.equal(await warnsBeforeUnload(), false);
    });

    it("protects changed review decisions and clears the guard after saving", async () => {
      await load("/reviewer/reviews/rv1.queue-second");
      await page.getByRole("button", { name: "Set decision", exact: true }).click();
      assert.equal(await warnsBeforeUnload(), false);
      await page.getByText("Approve", { exact: true }).click();
      assert.equal(await warnsBeforeUnload(), true);
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      await page.getByRole("button", { name: "Discard", exact: true }).click();
      await discardDialog().getByRole("button", { name: "Keep editing", exact: true }).click();
      await page.getByRole("button", { name: "Save", exact: true }).click();
      await page.getByText("Review updated", { exact: true }).waitFor();
      assert.equal(await warnsBeforeUnload(), false);
      await page.getByRole("link", { name: "Settings", exact: true }).click();
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      assert.equal(await discardDialog().count(), 0);
    });

    it("uses the navigation drawer below 1024px and restores the desktop sidebar", async () => {
      await page.setViewportSize({ width: 820, height: 1000 });
      await load("/user/requests");
      const open = page.getByRole("button", { name: "Open navigation", exact: true });
      const sidebar = page.getByRole("navigation", { name: "Portal sidebar", exact: true });
      await open.waitFor();
      const main = await page.locator("#portal-main").boundingBox();
      assert.ok(main.x < 40);
      await open.click();
      const drawer = page.getByRole("dialog", { name: "Portal navigation", exact: true });
      await drawer.getByRole("link", { name: "Settings", exact: true }).click();
      await drawer.waitFor({ state: "hidden" });
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      await page.setViewportSize({ width: 1023, height: 1000 });
      await open.waitFor();
      await open.click();
      await drawer.waitFor();
      await page.setViewportSize({ width: 1024, height: 1000 });
      await open.waitFor({ state: "hidden" });
      await drawer.waitFor({ state: "hidden" });
      await sidebar.waitFor();
      await page.setViewportSize({ width: 820, height: 1000 });
      await open.waitFor();
      assert.equal(await open.getAttribute("aria-expanded"), "false");
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    });

    it("closes mobile navigation after routing and avoids horizontal overflow", async () => {
      await page.setViewportSize({ width: 390, height: 844 });
      await load();
      const open = page.getByRole("button", { name: "Open navigation", exact: true });
      await open.click();
      const drawer = page.getByRole("dialog", { name: "Portal navigation", exact: true });
      await drawer.waitFor();
      await drawer.getByRole("link", { name: "Settings", exact: true }).click();
      await drawer.waitFor({ state: "hidden" });
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      await open.click();
      await drawer.getByRole("link", { name: "New Request", exact: true }).click();
      await drawer.waitFor({ state: "hidden" });
      await page.getByRole("combobox", { name: "Namespace", exact: true }).waitFor();
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
      await open.click();
      await page.keyboard.press("Escape");
      await drawer.waitFor({ state: "hidden" });
      assert.equal(await open.getAttribute("aria-expanded"), "false");
    });
  });
}
