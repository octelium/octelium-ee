import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { build, createServer, preview } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));

for (const mode of ["development", "production"]) {
  describe(`Console dependencies in ${mode}`, () => {
    let directory, server, browser, origin;

    before(async () => {
      directory = await mkdtemp(join(tmpdir(), "console-dependencies-"));
      if (mode === "production") {
        await build({
          root,
          logLevel: "silent",
          build: {
            outDir: directory,
            rolldownOptions: {
              input: join(root, "tests/fixtures/consolePerf.html"),
            },
          },
        });
        server = await preview({ root, logLevel: "silent", build: { outDir: directory }, preview: { host: "127.0.0.1", port: 0 } });
      } else {
        server = await createServer({ root, logLevel: "silent", cacheDir: directory, server: { host: "127.0.0.1", port: 0, watch: null } });
        await server.listen();
      }
      origin = server.resolvedUrls.local[0];
      browser = await chromium.launch();
    });

    after(async () => {
      await browser?.close();
      if (server) {
        if (mode === "production") await new Promise((resolve) => server.httpServer.close(resolve));
        else await server.close();
      }
      if (directory) await rm(directory, { recursive: true, force: true });
    });

    it("dereferences JSON and YAML schemas with the browser Buffer", async () => {
      const page = await browser.newPage();
      const errors = [];
      page.on("pageerror", (error) => errors.push(error.message));
      await page.route("**/remote-schema.json", (route) => route.fulfill({
        contentType: "application/json",
        body: JSON.stringify({ type: "object", properties: { name: { $ref: "./remote-schema.yaml" } } }),
      }));
      await page.route("**/remote-schema.yaml", (route) => route.fulfill({
        contentType: "application/yaml",
        body: "type: string\ndescription: Resource café\n",
      }));
      await page.goto(`${origin}tests/fixtures/consolePerf.html?mode=schema`);
      await page.getByPlaceholder("Search fields or descriptions").waitFor();
      const schema = await page.evaluate(() => window.dereference());
      assert.deepEqual(schema.properties.remote, {
        type: "object",
        properties: { name: { type: "string", description: "Resource café" } },
      });
      assert.equal(await page.evaluate(() => typeof window.process), "undefined");
      assert.equal(await page.evaluate(() => typeof window.global), "undefined");
      assert.deepEqual(errors, []);
      await page.close();
    });
  });
}
