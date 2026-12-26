import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));

const paths = [
  "/core/sessions/alice-browser-k3x9",
  "/core/sessions/bob-client-q7m2",
  "/core/services/ssh-k8s-2.default",
  "/core/services/grafana.monitoring",
  "/core/users/alice",
  "/core/groups/engineering",
  "/core/namespaces/default",
  "/core/credentials/bob-auth-token-w8k2",
  "/core/devices/alice-macbook",
  "/core/authenticators/alice-yubikey",
  "/core/identityproviders/github",
  "/core/policies/allow-engineering",
  "/core/regions/default",
  "/core/gateways/default-0",
  "/core/secrets/db-password",
  "/enterprise/certificates/cluster-wildcard",
  "/enterprise/certificates/partner-api",
  "/enterprise/certificateissuers/letsencrypt",
  "/enterprise/secretstores/vault",
  "/enterprise/devicemanagers/crowdstrike",
  "/enterprise/devicemanagers/intune",
  "/enterprise/devicemanagers/jamf",
  "/enterprise/devicemanagers/sentinelone",
  "/enterprise/devicemanagers/fleet",
  "/enterprise/devicemanagers/onepassword",
  "/enterprise/devicemanagers/huntress",
  "/enterprise/devicemanagers/iru",
  "/enterprise/directoryproviders/google",
  "/enterprise/directoryproviders/okta",
  "/enterprise/dnsproviders/cloudflare",
  "/enterprise/collectorexporters/datadog",
  "/enterprise/secrets/crt-cluster-wildcard",
  "/access/requests/req-dba-live",
  "/access/integrations/slack-access",
  "/cordium/workspaces/aoo",
  "/cordium/templates/default.default.alice",
  "/cordium/spaces/default.alice",
  "/cordium/memberships/default.alice.bob",
  "/cordium/gitproviders/github.default.alice",
  "/cordium/usersecrets/alice-ssh",
  "/cordium/regions/default",
];

describe("Resource overview details", () => {
  let cacheDir, server, browser, context, page, origin, errors;

  before(async () => {
    cacheDir = await mkdtemp(join(root, "node_modules/.vite-overview-"));
    server = await createServer({
      root,
      cacheDir,
      server: { host: "localhost", port: 0, watch: null },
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
      timezoneId: "UTC",
      viewport: { width: 1440, height: 1000 },
    });
    page = await context.newPage();
    page.setDefaultTimeout(30_000);
    errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
  });

  afterEach(async () => {
    await context?.close();
    assert.deepEqual(errors, []);
  });

  const load = async (path, extra = {}) => {
    await page.goto(
      `${origin}tests/fixtures/resourceOverview.html?${new URLSearchParams({ path, ...extra })}`,
    );
    await page.waitForFunction(() => window.overview);
    assert.deepEqual(await page.evaluate(() => window.overview.errors), []);
    await page.getByRole("radiogroup", { name: "Overview content" }).waitFor();
  };

  const calls = (method) =>
    page.evaluate(
      (name) => window.overview.calls.filter((call) => call.method === name),
      method,
    );

  const toolbar = (name) =>
    page.getByRole("toolbar", { name: `Actions for ${name}` });

  const sectionTitles = () =>
    page.locator("#resource-item-drawer section h3").allTextContents();

  const overflow = () =>
    page.evaluate(() => {
      const card = document
        .querySelector('[role="radiogroup"][aria-label="Overview content"]')
        ?.closest("section");
      if (!card) return ["missing overview"];
      const limit = card.getBoundingClientRect().right + 0.5;
      const scrolls = (element) => {
        for (let node = element.parentElement; node && node !== card; node = node.parentElement) {
          if (["auto", "scroll"].includes(getComputedStyle(node).overflowX)) return true;
        }
        return false;
      };
      return [...card.querySelectorAll("*")]
        .filter((element) => {
          if (element.ownerSVGElement) return false;
          const box = element.getBoundingClientRect();
          return box.width > 0 && box.right > limit && !scrolls(element);
        })
        .map((element) => `${element.tagName}.${element.className}`)
        .slice(0, 3);
    });

  for (const [width, theme] of [
    [1440, "light"],
    [390, "dark"],
  ]) {
    it(`keeps every overview inside the drawer at ${width}px in the ${theme} theme`, async () => {
      await page.setViewportSize({ width, height: 900 });
      for (const path of paths) {
        await load(path, { theme });
        assert.deepEqual(await overflow(), [], path);
      }
    });
  }

  const editIdentityProvider = async () => {
    await page.goto(`${origin}tests/fixtures/resourceOverview.html?path=/core/identityproviders/github/edit`);
    const section = (title) =>
      page.locator("section").filter({ has: page.getByText(title, { exact: true }) }).last();
    const aal = section("AAL Rules");
    const post = section("Post-Authentication Rules");
    await aal.getByText("Rule 1", { exact: true }).waitFor();
    return { aal, post, save: page.getByRole("button", { name: "Save changes", exact: true }) };
  };

  const saveIdentityProvider = async (save) => {
    await save.click();
    await page.waitForFunction(() => window.overview.calls.some((call) => call.method === "updateIdentityProvider"));
    return (await calls("updateIdentityProvider"))[0].request.spec;
  };

  it("preserves IdentityProvider rules when switching provider types", async () => {
    const { aal, save } = await editIdentityProvider();
    for (const [provider, field] of [
      ["OpenID Connect", "Identifier Claim"],
      ["SAML 2.0", "Metadata URL"],
      ["OIDC Identity Token", "Issuer URL"],
    ]) {
      await page.getByText(provider, { exact: true }).click();
      await page.getByRole("textbox", { name: field }).first().waitFor();
      assert.equal(await aal.getByLabel(/^Assurance level/).inputValue(), "AAL2");
    }
    await page.getByRole("textbox", { name: "Issuer URL" }).fill("https://issuer.example.com");
    const spec = await saveIdentityProvider(save);
    assert.equal(spec.type.oidcIdentityToken.type.issuerURL, "https://issuer.example.com");
    assert.equal(spec.aalRules[0].condition.type.match, 'ctx.assertionMap.login == "alice"');
  });

  it("completes IdentityProvider conditions with the inputs of each rule type", async () => {
    const { aal, post, save } = await editIdentityProvider();
    await post.getByRole("button", { name: "Add", exact: true }).click();
    await post.getByLabel(/^Effect/).click();
    await page.getByRole("option", { name: "Deny", exact: true }).click();
    const menu = page.locator(".cm-tooltip-autocomplete");
    for (const [rules, expected, expression] of [
      [post, ["authenticationInfo", "identityProvider", "user"], 'ctx.authenticationInfo.aal == "AAL1"'],
      [aal, ["assertion", "assertionMap"], 'ctx.assertionMap.login == "bob"'],
    ]) {
      const id = await rules.getByRole("radio", { name: "CEL", exact: true }).getAttribute("id");
      await page.locator(`label[for="${id}"]`).click();
      const editor = rules.getByRole("textbox", { name: "Condition as CEL", exact: true });
      await editor.fill("ctx.");
      await editor.press("Control+Space");
      await menu.getByText(expected[0], { exact: true }).waitFor();
      assert.deepEqual((await menu.locator(".cm-completionLabel").allTextContents()).sort(), expected);
      assert.equal(await save.isDisabled(), true);
      await editor.press("Escape");
      await editor.fill(expression);
    }
    const spec = await saveIdentityProvider(save);
    assert.deepEqual(spec.aalRules, [
      { aal: 2, condition: { type: { oneofKind: "match", match: 'ctx.assertionMap.login == "bob"' } } },
    ]);
    assert.deepEqual(spec.postAuthenticationRules, [
      { effect: 2, condition: { type: { oneofKind: "match", match: 'ctx.authenticationInfo.aal == "AAL1"' } } },
    ]);
    assert.equal(spec.type.github.clientSecret.type.fromSecret, "github-client-secret");
  });

  it("keeps IdentityProvider conditions with their rules when adding, reordering and removing", async () => {
    const { aal, post, save } = await editIdentityProvider();
    const add = async (rules, label, value) => {
      await rules.getByRole("button", { name: "Add", exact: true }).click();
      await rules.getByRole("button", { name: "Match every request", exact: true }).click();
      assert.equal(await save.isDisabled(), true);
      await rules.getByLabel(label).last().click();
      await page.getByRole("option", { name: value, exact: true }).click();
    };
    await add(aal, /^Assurance level/, "AAL1");
    await aal.getByRole("button", { name: "Move rule 2 up" }).click();
    await add(aal, /^Assurance level/, "AAL3");
    await aal.getByRole("button", { name: "Remove rule 1" }).click();
    await add(post, /^Effect/, "Allow");
    await add(post, /^Effect/, "Deny");
    await post.getByRole("button", { name: "Move rule 1 down" }).click();
    await post.getByRole("button", { name: "Remove rule 2" }).click();
    const spec = await saveIdentityProvider(save);
    const every = { type: { oneofKind: "matchAny", matchAny: true } };
    assert.deepEqual(spec.aalRules, [
      { aal: 2, condition: { type: { oneofKind: "match", match: 'ctx.assertionMap.login == "alice"' } } },
      { aal: 3, condition: every },
    ]);
    assert.deepEqual(spec.postAuthenticationRules, [{ effect: 2, condition: every }]);
  });

  const policiesButton = () =>
    page.getByRole("toolbar").getByRole("button", { name: "Policies", exact: true });

  it("offers policy editing only on core resources with authorization", async () => {
    for (const path of [
      "/core/sessions/alice-browser-k3x9",
      "/core/services/grafana.monitoring",
      "/core/users/alice",
      "/core/groups/engineering",
      "/core/namespaces/default",
      "/core/credentials/bob-auth-token-w8k2",
      "/core/devices/alice-macbook",
    ]) {
      await load(path);
      assert.equal(await policiesButton().getAttribute("aria-expanded"), "false", path);
    }
    for (const path of ["/core/policies/allow-engineering", "/enterprise/collectorexporters/datadog"]) {
      await load(path);
      assert.equal(await policiesButton().count(), 0, path);
    }
  });

  it("keeps attached policies outside the picker results and saves inline rules", async () => {
    await load("/core/namespaces/default");
    await policiesButton().click();
    const panel = page.getByRole("region", { name: "Edit policies" });
    await panel.getByRole("button", { name: /Select one or more Policy/ }).click();
    await page.getByRole("option", { name: /allow-engineering/ }).click();
    await page.getByRole("button", { name: "Done" }).click();
    await policiesButton().click();
    await panel.waitFor({ state: "hidden" });
    await policiesButton().click();
    await panel.getByRole("button", { name: "Remove allow-engineering" }).waitFor();
    await panel.getByRole("button", { name: /^Inline Policies/ }).click();
    const save = panel.getByRole("button", { name: "Save policies" });
    const recipe = panel.getByRole("button", { name: /^Business hours/ }).first();
    await recipe.waitFor();
    assert.equal(await save.isDisabled(), true);
    await recipe.click();
    await save.click();
    await panel.waitFor({ state: "hidden" });
    const [call] = await calls("updateNamespace");
    assert.deepEqual(call.request.spec.authorization.policies, [
      "allow-platform",
      "allow-engineering",
    ]);
    const [policy] = call.request.spec.authorization.inlinePolicies;
    assert.equal(policy.name, "inline-policy-1");
    assert.equal(policy.spec.rules[0].name, "business-hours");
  });

  it("discards policy changes on Cancel and preserves the rest of the Service on save", async () => {
    await load("/core/services/ssh-k8s-2.default");
    const panel = page.getByRole("region", { name: "Edit policies" });
    const remove = panel.getByRole("button", { name: "Remove allow-platform" });
    await policiesButton().click();
    await remove.click();
    await panel.getByRole("button", { name: "Cancel" }).click();
    assert.equal((await calls("updateService")).length, 0);
    await policiesButton().click();
    await remove.click();
    await panel.getByRole("button", { name: /^Remove inline Policy/ }).click();
    await panel.getByRole("button", { name: "Save policies" }).click();
    await panel.waitFor({ state: "hidden" });
    const [call] = await calls("updateService");
    assert.equal(call.request.spec.authorization, undefined);
    assert.equal(call.request.spec.port, 22);
    assert.equal(call.request.spec.config.upstream.type.url, "ssh://10.0.12.4:22");
  });

  it("shows the status edit button before hover and updates either kind of status", async () => {
    await load("/enterprise/collectorexporters/datadog");
    const edit = page.getByRole("button", { name: "Edit status" });
    assert.equal(await edit.evaluate((el) => getComputedStyle(el).opacity), "1");
    await edit.getByText("Active").click();
    await page.getByRole("switch", { name: "Enabled" }).press("Space");
    await page.getByText("Saved", { exact: true }).waitFor();
    assert.equal((await calls("updateCollectorExporter"))[0].request.spec.isDisabled, true);
    await load("/core/sessions/alice-browser-k3x9");
    await edit.click();
    await page.getByRole("combobox", { name: "Status" }).click();
    await page.getByRole("option", { name: "Pending" }).click();
    await page.getByText("Saved", { exact: true }).waitFor();
    assert.equal((await calls("updateSession"))[0].request.spec.state, 2);
  });

  it("edits Service criticality directly in a narrow drawer", async () => {
    await page.setViewportSize({ width: 390, height: 900 });
    await load("/core/services/grafana.monitoring");
    await page.getByRole("button", { name: "Edit criticality" }).click();
    await page.getByRole("combobox", { name: "Criticality" }).click();
    await page.getByRole("option", { name: /^High/ }).click();
    await page.getByText("Saved", { exact: true }).waitFor();
    const [call] = await calls("updateService");
    assert.equal(call.request.spec.criticality, 3);
    assert.equal(call.request.spec.isPublic, true);
    assert.deepEqual(await overflow(), []);
  });

  it("shows who, where and how a browser Session signed in above the details", async () => {
    await load("/core/sessions/alice-browser-k3x9");
    await page.getByText("Chrome 130 on macOS", { exact: true }).waitFor();
    await page.getByText(/Signed in via github/).first().waitFor();
    await page
      .getByRole("progressbar", { name: "Session lifetime left" })
      .waitFor();
    await page
      .getByText("Authenticator authentication recommended.", { exact: true })
      .waitFor();
    for (const label of ["User", "Device", "Authentication", "Location"]) {
      await page.getByText(label, { exact: true }).first().waitFor();
    }
    assert.equal(
      await page.getByRole("link", { name: /^User\s*alice$/ }).first().getAttribute("href"),
      "/core/users/alice",
    );
    assert.deepEqual(await sectionTitles(), [
      "Authentication",
      "Client & location",
      "Authorization",
    ]);
    assert.equal(
      await page.getByText("Previous authentications", { exact: true }).count(),
      1,
    );
  });

  it("shows the connection and the served Services of a client Session", async () => {
    await load("/core/sessions/bob-client-q7m2");
    await page.getByText("Connected via WireGuard", { exact: true }).waitFor();
    await page.getByText("Proved by hardware key", { exact: true }).waitFor();
    assert.deepEqual(await sectionTitles(), [
      "Authentication",
      "Client & location",
      "Connection",
      "Served Services",
      "Authorization",
    ]);
    assert.equal(
      await page
        .getByRole("link", { name: /^Service\s*postgres-dev\.default$/ })
        .first()
        .getAttribute("href"),
      "/core/services/postgres-dev.default",
    );
    await page
      .getByText("q2v7m9c3Zr4P1aYh0uQe6Hn8Kx5Wb2Ts7Lf3Ji9Dg1E=", { exact: true })
      .waitFor();
  });

  it("shows how a Service is reached and where it proxies to", async () => {
    await load("/core/services/ssh-k8s-2.default");
    await page.getByText("SSH Service", { exact: true }).waitFor();
    assert.equal(await page.getByText(/Private SSH Service/).count(), 0);
    await page.getByText("ssh://10.0.12.4:22", { exact: true }).first().waitFor();
    await page
      .getByText("SSH access to the second Kubernetes control-plane node.", {
        exact: true,
      })
      .waitFor();
    assert.deepEqual(await sectionTitles(), [
      "Endpoints",
      "Upstream",
      "Authorization",
      "Attributes",
    ]);
  });

  it("links public Web Services from the header", async () => {
    await load("/core/services/grafana.monitoring");
    await page.getByText("Public Web Service", { exact: true }).waitFor();
    const open = toolbar("grafana.monitoring").getByRole("link", {
      name: "Open",
    });
    assert.match(await open.getAttribute("href"), /^https:\/\/grafana\.monitoring\./);
    assert.equal(await open.getAttribute("target"), "_blank");
  });

  for (const [path, name, label] of [
    ["/core/credentials/bob-auth-token-w8k2", "bob-auth-token-w8k2", "Rotate token"],
    ["/core/users/alice", "alice", "Create credential"],
    ["/core/devices/alice-macbook", "alice-macbook", "Reset binding"],
    ["/enterprise/certificates/cluster-wildcard", "cluster-wildcard", "Re-issue"],
    ["/enterprise/certificates/partner-api", "partner-api", "Set certificate"],
    ["/enterprise/secretstores/vault", "vault", "Synchronize now"],
    ["/enterprise/directoryproviders/google", "google", "Synchronize now"],
    ["/enterprise/directoryproviders/okta", "okta", "Generate token"],
    ["/access/integrations/slack-access", "slack-access", "Synchronize now"],
  ]) {
    it(`offers ${label} in the header of ${name} with the shared action style`, async () => {
      await load(path);
      const actions = toolbar(name);
      const action = actions.getByRole("button", { name: label, exact: true });
      await action.waitFor();
      const heights = await actions
        .locator("button, a")
        .evaluateAll((elements) =>
          elements.map((element) => Math.round(element.getBoundingClientRect().height)),
        );
      assert.ok(heights.length > 0);
      assert.equal(new Set(heights).size, 1, `${heights}`);
    });
  }

  it("only offers the issuance that matches the Certificate mode", async () => {
    await load("/enterprise/certificates/cluster-wildcard");
    assert.equal(
      await toolbar("cluster-wildcard")
        .getByRole("button", { name: "Set certificate" })
        .count(),
      0,
    );
    await load("/enterprise/certificates/partner-api");
    assert.equal(
      await toolbar("partner-api").getByRole("button", { name: /issue/i }).count(),
      0,
    );
    await page.getByText("Expiring soon.", { exact: true }).waitFor();
  });

  it("shows the health and the linking of a DeviceManager", async () => {
    await load("/enterprise/devicemanagers/crowdstrike");
    await page.getByText("1,180 of 1,240 managed devices are linked to a Device").waitFor();
    await page.getByText("7 issues").waitFor();
    assert.deepEqual(await sectionTitles(), [
      "Connection",
      "Inventory scope",
      "Collection",
      "Device linking",
    ]);
    await page.getByText("1 of 2").waitFor();
    assert.equal(
      await page.getByRole("link", { name: /Conflicts/ }).getAttribute("href"),
      "/core/devices?bindingState=CONFLICT&deviceManagerRef.name=crowdstrike",
    );
    assert.equal(
      await page.getByRole("link", { name: /^Linked/ }).getAttribute("href"),
      "/core/devices?bindingState=ACCEPTED&deviceManagerRef.name=crowdstrike",
    );
    assert.equal(await page.getByRole("link", { name: /Ambiguous/ }).count(), 1);
    await toolbar("crowdstrike").getByRole("button", { name: "View Devices" }).click();
    await page.waitForFunction(
      () => document.querySelector('[data-testid="location"]')?.textContent === "/core/devices",
    );
  });

  it("explains why a DeviceManager needs attention", async () => {
    await load("/enterprise/devicemanagers/jamf");
    await page.getByText("The last collection failed.").waitFor();
    await page.getByText("401 Unauthorized: the API client secret was rejected").waitFor();
    await page.getByText("The inventory is stale.").waitFor();
    await page.getByText("This manager is not selected for any Device.").waitFor();
    await page.getByText("Not listed", { exact: true }).waitFor();

    await load("/enterprise/devicemanagers/intune");
    await page.getByText("The last collection is incomplete.").waitFor();
    await page.getByText("compliance states could not be read").waitFor();

    await load("/enterprise/devicemanagers/fleet");
    await page.getByText("Polling is disabled.").waitFor();
    await page.getByText("Hosts without a team").waitFor();
  });

  it("links a Device to its DeviceManager", async () => {
    await load("/core/devices/alice-macbook");
    const link = page.getByRole("link", { name: /kandji/ }).first();
    assert.equal(await link.getAttribute("href"), "/enterprise/devicemanagers/kandji");
  });

  it("requests a SecretStore synchronization", async () => {
    await load("/enterprise/secretstores/vault");
    await toolbar("vault")
      .getByRole("button", { name: "Synchronize now" })
      .click();
    await page
      .getByRole("dialog")
      .filter({ hasText: "Synchronize with HashiCorp Vault?" })
      .getByRole("button", { name: "Synchronize", exact: true })
      .click();
    await page.waitForFunction(() =>
      window.overview.calls.some((call) => call.method === "synchronizeSecretStore"),
    );
    const [call] = await calls("synchronizeSecretStore");
    assert.equal(call.request.secretStoreRef.name, "vault");
  });

  it("resets a Device binding only after a confirmation", async () => {
    await load("/core/devices/alice-macbook");
    await toolbar("alice-macbook")
      .getByRole("button", { name: "Reset binding" })
      .click();
    const dialog = page
      .getByRole("dialog")
      .filter({ hasText: "Reset device binding" });
    await dialog.getByText("Reset device binding", { exact: true }).waitFor();
    assert.deepEqual(await calls("resetDeviceBinding"), []);
    await dialog.getByRole("button", { name: "Reset binding" }).click();
    await page.waitForFunction(() =>
      window.overview.calls.some((call) => call.method === "resetDeviceBinding"),
    );
    const [call] = await calls("resetDeviceBinding");
    assert.equal(call.request.deviceRef.name, "alice-macbook");
    assert.equal(call.request.bindingUID, "bnd-2c4e6a");
  });

  it("shows every reported posture check of a Device", async () => {
    await load("/core/devices/alice-macbook");
    await page.getByText("5 of 8 checks passing", { exact: true }).waitFor();
    for (const check of ["Disk encryption", "Firewall", "Secure boot", "OS integrity"]) {
      await page.getByText(check, { exact: true }).first().waitFor();
    }
    assert.deepEqual(await sectionTitles(), [
      "Posture",
      "Device manager",
      "Hardware",
      "Authorization",
    ]);
  });

  it("counts a grace period as not passing and shows the numeric posture", async () => {
    await load("/core/devices/alice-macbook");
    await page.getByText("Compliant (grace period)", { exact: true }).first().waitFor();
    for (const [label, value] of [
      ["Score", "85 / 100"],
      ["Failing checks", "0"],
      ["Active threats", "0"],
      ["Reported OS version", "14.5.1"],
      ["Ownership", "Company"],
      ["Device class", "Workstation"],
    ]) {
      await page.getByText(label, { exact: true }).first().waitFor();
      await page.getByText(value, { exact: true }).first().waitFor();
    }
  });

  it("shows the assurance, owner and evidence of a Device binding", async () => {
    await load("/core/devices/alice-macbook");
    await page.getByText("Assurance", { exact: true }).waitFor();
    for (const label of ["Provider ID", "Confirmed by provider", "Owner email", "Probe", "Serial number"]) {
      await page.getByText(label, { exact: true }).first().waitFor();
    }
    assert.equal(await page.getByText("Machine ID", { exact: true }).count(), 0);
    assert.equal(await page.getByText("Confidence", { exact: true }).count(), 0);
  });

  it("shows a vendor-signed Device binding and the proof of its Session", async () => {
    await load("/core/devices/carol-windows");
    for (const label of ["Signed", "Not reported", "Probe", "Serial number", "Vendor signed"]) {
      await page.getByText(label, { exact: true }).first().waitFor();
    }

    await load("/core/sessions/carol-client-z4n1");
    await page.getByText("Proved by vendor-signed token", { exact: true }).waitFor();
  });

  for (const [name, client] of [
    ["dave-client-g8v4", "Octelium client"],
    ["erin-client-h2c6", "Octelium client 0.22.1"],
  ]) {
    it(`reads the client version of ${name} from the octelium-cli user agent only`, async () => {
      await load(`/core/sessions/${name}`);
      await page.getByText(client, { exact: true }).first().waitFor();
      assert.equal(await page.getByText(/Octelium client 1\.84/).count(), 0);
    });
  }

  it("lists the Policy rules by priority", async () => {
    await load("/core/policies/allow-engineering");
    const rules = await page
      .locator("li code")
      .allTextContents();
    assert.deepEqual(rules.slice(0, 2), [
      "ctx.service.metadata.labels.env == 'production'",
      "ctx.user.spec.groups.exists(g, g == 'engineering')",
    ]);
    const stepUp = page.locator("li").filter({ hasText: "Deny with step-up" });
    assert.match(
      await stepUp.innerText(),
      /Unless authenticated via\s+FIDO or TPM within the last 1h/,
    );
  });

  it("shows the current risk of a Session and ignores an expired one", async () => {
    await load("/core/sessions/alice-browser-k3x9");
    await page.getByTitle("High risk").getByText("62").waitFor();
    await load("/core/users/alice");
    assert.equal(await page.getByTitle("Critical risk").count(), 0);
  });

  it("shows what requires an Authenticator authentication of a Session", async () => {
    await load("/core/sessions/alice-isolated-p2r7");
    const notice = page
      .getByRole("status")
      .filter({ hasText: "Authenticator authentication required." });
    await notice.getByText("isolate-high-risk").waitFor();
    assert.match(await notice.innerText(), /Required\s+by/);
  });

  it("explains that Secret values are write-only", async () => {
    for (const path of [
      "/core/secrets/db-password",
      "/enterprise/secrets/crt-cluster-wildcard",
    ]) {
      await load(path);
      await page.getByText("Write-only", { exact: true }).waitFor();
      assert.equal(
        await page
          .getByText("No kind-specific details are available for this resource.")
          .count(),
        0,
      );
    }
  });
});
