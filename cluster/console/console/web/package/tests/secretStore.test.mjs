import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));

describe("SecretStore state and validation", () => {
  let modules, enterprise, state;
  const ts = (date) => ({
    seconds: Math.floor(date.getTime() / 1000),
    nanos: (date.getTime() % 1000) * 1e6,
  });
  const ago = (seconds) => ts(new Date(Date.now() - seconds * 1000));
  const store = (type, status = {}, updatedAt = ago(3600)) =>
    enterprise.SecretStore.create({
      metadata: { name: "default", updatedAt },
      spec: { type },
      status,
    });
  const kubernetes = () => ({ oneofKind: "kubernetes", kubernetes: {} });
  const vault = (config = {}) => ({
    oneofKind: "hashicorpVault",
    hashicorpVault: {
      address: "https://vault.example.com:8200",
      role: "octelium-secretman",
      key: "octelium-kek",
      ...config,
    },
  });
  const sync = (name, createdAt, completedAt) => ({
    state: enterprise.SecretStore_Status_Synchronization_State[name],
    createdAt,
    completedAt,
  });
  const messages = (type) => state.getSpecIssues(type).map((issue) => issue.message);

  before(async () => {
    modules = await createConsoleModules();
    [enterprise, state] = await Promise.all([
      modules.load("apis/enterprisev1/enterprisev1.ts"),
      modules.load("pages/enterprise/SecretStore/state.ts"),
    ]);
  });
  after(async () => modules?.close());

  it("keeps the initial Kubernetes key without asking for a synchronization", () => {
    assert.equal(state.getSyncHealth(store(kubernetes())).key, "initial");
  });

  it("asks to synchronize an external backend that never was", () => {
    const health = state.getSyncHealth(store(vault()));
    assert.equal(health.key, "required");
    assert.equal(health.title, "This SecretStore has never been synchronized.");
  });

  it("is in sync when the last successful synchronization is the latest change", () => {
    const completedAt = ago(600);
    const item = store(
      vault(),
      { synchronization: sync("SUCCESS", ago(610), completedAt) },
      ago(598),
    );
    assert.equal(state.getSyncHealth(item).key, "synced");
  });

  it("asks to synchronize again after a later change", () => {
    const item = store(
      vault(),
      { synchronization: sync("SUCCESS", ago(7200), ago(7190)) },
      ago(60),
    );
    const health = state.getSyncHealth(item);
    assert.equal(health.key, "required");
    assert.equal(health.short, "Needed");
  });

  for (const [name, key] of [
    ["SYNC_REQUESTED", "running"],
    ["SYNCING", "running"],
    ["FAILED", "failed"],
  ]) {
    it(`reports a ${name} synchronization as ${key}`, () => {
      const item = store(vault(), { synchronization: sync(name, ago(30)) });
      assert.equal(state.getSyncHealth(item).key, key);
    });
  }

  it("does not list the current synchronization twice in the history", () => {
    const done = sync("SUCCESS", ago(100), ago(90));
    const failed = sync("FAILED", ago(9000), ago(8990));
    assert.equal(
      state.getSyncHistory(store(vault(), {
        synchronization: done,
        lastSynchronizations: [done, failed],
      })).length,
      2,
    );
    const running = sync("SYNCING", ago(5));
    const history = state.getSyncHistory(store(vault(), {
      synchronization: running,
      lastSynchronizations: [done, failed],
    }));
    assert.equal(history.length, 3);
    assert.equal(history[0].state, running.state);
    const p = state.getSecretStorePresentation(store(vault(), {
      synchronization: running,
      lastSynchronizations: [done, failed],
    }));
    assert.equal(p.failures, 1);
    assert.deepEqual(p.lastSuccessfulSync.completedAt, done.completedAt);
  });

  it("maps every backend to the status type used by the list filters", () => {
    assert.deepEqual(
      Object.fromEntries(
        ["kubernetes", "hashicorpVault", "awsKeyManagementService", "googleCloudKeyManagementService", "azureKeyVault"].map(
          (kind) => [kind, state.getTypeFilter(kind)],
        ),
      ),
      {
        kubernetes: "KUBERNETES",
        hashicorpVault: "TYPE_HASHICORP_VAULT",
        awsKeyManagementService: "TYPE_AWS_KMS",
        googleCloudKeyManagementService: "TYPE_GCP_KMS",
        azureKeyVault: "TYPE_AZURE_KEY_VAULT",
      },
    );
    assert.equal(
      state.getKindFromStatusType(enterprise.SecretStore_Status_Type.TYPE_GCP_KMS),
      "googleCloudKeyManagementService",
    );
  });

  it("requires every field the API server requires", () => {
    assert.deepEqual(messages(kubernetes()), []);
    assert.deepEqual(messages(state.createStoreType("hashicorpVault")), [
      "Enter the Vault address",
      "Enter the Kubernetes auth role",
      "Enter the Transit key",
    ]);
    assert.deepEqual(messages(state.createStoreType("awsKeyManagementService")), [
      "Enter the KMS key",
      "Enter the Region",
    ]);
    assert.deepEqual(messages(state.createStoreType("googleCloudKeyManagementService")), [
      "Enter the project ID",
      "Enter the location",
      "Enter the key ring",
      "Enter the key",
    ]);
    assert.deepEqual(messages(state.createStoreType("azureKeyVault")), [
      "Enter the client ID",
      "Enter the tenant ID",
      "Enter the vault URL",
      "Enter the key name",
    ]);
  });

  it("rejects values that the backend could never use", () => {
    assert.deepEqual(messages(vault({ address: "vault.example.com", key: "transit/keys/octelium" })), [
      "Enter a full http:// or https:// URL",
      "Enter the key name only, e.g. octelium-kek, not its path",
    ]);
    assert.deepEqual(
      messages({
        oneofKind: "awsKeyManagementService",
        awsKeyManagementService: {
          keyID: "arn:aws:kms:eu-west-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
          region: "us-east-1",
          roleARN: "octelium-secretman",
        },
      }),
      [
        "This key is in eu-west-1, not in us-east-1",
        "Enter an IAM role ARN such as arn:aws:iam::111122223333:role/octelium-secretman",
      ],
    );
    assert.deepEqual(
      messages({
        oneofKind: "googleCloudKeyManagementService",
        googleCloudKeyManagementService: {
          project: "projects/acme",
          location: "global",
          keyRing: "octelium",
          key: "octelium kek",
        },
      }),
      ["Enter the ID only, not a path", "Enter the ID only, not a path"],
    );
    assert.deepEqual(
      messages({
        oneofKind: "azureKeyVault",
        azureKeyVault: {
          clientID: "octelium",
          tenantID: "contoso.onmicrosoft.com",
          vaultURL: "http://acme.vault.azure.net",
          key: "octelium_kek",
        },
      }),
      [
        "Enter the identity's client ID, a GUID",
        "Use an https:// URL",
        "Use letters, digits and dashes only",
      ],
    );
  });

  it("accepts every documented way to name an AWS KMS key", () => {
    for (const keyID of [
      "1234abcd-12ab-34cd-56ef-1234567890ab",
      "mrk-1234abcd12ab34cd56ef1234567890ab",
      "alias/octelium-kek",
      "arn:aws:kms:us-east-1:111122223333:alias/octelium-kek",
      "arn:aws-us-gov:kms:us-gov-west-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
    ]) {
      const region = keyID.includes("us-gov-west-1") ? "us-gov-west-1" : "us-east-1";
      assert.deepEqual(
        messages({
          oneofKind: "awsKeyManagementService",
          awsKeyManagementService: { keyID, region, roleARN: "" },
        }),
        [],
        keyID,
      );
    }
  });

  it("names the key compactly in lists and fully elsewhere", () => {
    const aws = store({
      oneofKind: "awsKeyManagementService",
      awsKeyManagementService: {
        keyID: "arn:aws:kms:eu-west-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
        region: "eu-west-1",
        roleARN: "",
      },
    });
    assert.equal(state.getKeyLabel(aws), "key/1234abcd-12ab-34cd-56ef-1234567890ab");
    const gcp = store({
      oneofKind: "googleCloudKeyManagementService",
      googleCloudKeyManagementService: {
        project: "acme",
        location: "global",
        keyRing: "octelium",
        key: "octelium-kek",
      },
    });
    assert.equal(state.getKeyLabel(gcp), "octelium/octelium-kek");
    assert.equal(
      state.getKeyReference(gcp),
      "projects/acme/locations/global/keyRings/octelium/cryptoKeys/octelium-kek",
    );
    const azure = store({
      oneofKind: "azureKeyVault",
      azureKeyVault: {
        clientID: "",
        tenantID: "",
        vaultURL: "https://acme.vault.azure.net/",
        key: "octelium-kek",
      },
    });
    assert.equal(state.getKeyLabel(azure), "acme/octelium-kek");
    assert.equal(state.getKeyReference(azure), "https://acme.vault.azure.net/keys/octelium-kek");
    assert.equal(state.getKeyReference(store(kubernetes())), "octelium/sys-init-kek");
  });

  it("rejects AWS KMS keys and roles that KMS and STS would refuse", () => {
    const aws = (keyID, region = "us-east-1", roleARN = "") => ({
      oneofKind: "awsKeyManagementService",
      awsKeyManagementService: { keyID, region, roleARN },
    });
    for (const [keyID, message] of [
      ["alias/aws/ebs", "AWS managed keys can't be used: create a customer managed key"],
      ["arn:aws:kms:us-east-1:111122223333:alias/aws/ebs", "AWS managed keys can't be used: create a customer managed key"],
      ["arn:aws:kms:us-east-1:111122223333:key/octelium", "Enter a KMS key or alias ARN"],
      ["arn:aws:kms:us-east-1:111122223333:key/alias/octelium", "Enter a KMS key or alias ARN"],
      ["alias/octelium kek", "Enter an alias such as alias/octelium-kek"],
      [`alias/${"a".repeat(251)}`, "Enter an alias such as alias/octelium-kek"],
      ["octelium-kek", "Enter a key ID, a key ARN or an alias such as alias/octelium-kek"],
    ]) {
      assert.deepEqual(messages(aws(keyID)), [message], keyID);
    }
    assert.deepEqual(messages(aws("alias/octelium-kek", "us-east-1.example.com")), [
      "Enter a Region code such as us-east-1",
    ]);
    assert.deepEqual(
      messages(aws("alias/octelium-kek", "us-east-1", "arn:aws:iam::111122223333:role/octelium secretman")),
      ["Enter an IAM role ARN such as arn:aws:iam::111122223333:role/octelium-secretman"],
    );
    assert.deepEqual(messages(aws("alias/octelium-kek", "eusc-de-east-1")), []);
    assert.deepEqual(messages(aws(`alias/${"a".repeat(250)}`)), []);
  });

  it("rejects Google Cloud KMS names that Cloud KMS would refuse", () => {
    const gcp = (project, location = "global", keyRing = "octelium", key = "octelium-kek") => ({
      oneofKind: "googleCloudKeyManagementService",
      googleCloudKeyManagementService: { project, location, keyRing, key },
    });
    for (const project of ["123456789012", "Acme-Security", "acme", "acme-security-", "1acme-security", "a".repeat(31)]) {
      assert.deepEqual(
        messages(gcp(project)),
        ["Enter the project ID, such as my-project, not its number or name"],
        project,
      );
    }
    for (const location of ["Europe-West1", "europe-west1-", "-global"]) {
      assert.deepEqual(messages(gcp("acme-security", location)), ["Enter a location such as global or europe-west1"], location);
    }
    assert.deepEqual(messages(gcp("acme-security", "global", "octelium.ring", "k".repeat(64))), [
      "Use letters, digits, dashes and underscores only",
      "Use letters, digits, dashes and underscores only",
    ]);
    for (const location of ["global", "us", "asia1", "nam-eur-asia1", "europe-west1"]) {
      assert.deepEqual(messages(gcp("acme-security", location, "Octelium_Ring", "k".repeat(63))), [], location);
    }
    assert.deepEqual(messages(gcp("a".repeat(30))), []);
  });

  it("rejects HashiCorp Vault values that Vault would refuse", () => {
    const pem = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUb2N0ZWxpdW0=\n-----END CERTIFICATE-----";
    const path = "Enter a mount path such as kubernetes or security/transit";
    const namespace =
      "Enter a namespace path such as admin or admin/team, or leave it empty for the root namespace";
    assert.deepEqual(
      messages(
        vault({
          address: "https://user@vault.example.com:8200",
          role: "auth/kubernetes/role/octelium-secretman",
          key: "-octelium-kek",
          namespace: "root",
          authMount: "/",
          transitMount: "security/../transit",
          trustedCAs: ["not a certificate"],
        }),
      ),
      [
        "Enter the URL of the Vault server only, e.g. https://vault.example.com:8200",
        "Enter the role name only, using letters, digits, dashes, dots and underscores",
        "Use letters, digits, dashes, dots and underscores, starting and ending with a letter or digit",
        namespace,
        path,
        path,
        "Paste PEM-encoded CA certificates only",
      ],
    );
    for (const address of ["https://vault.example.com:8200?namespace=admin", "https://vault.example.com#v1"]) {
      assert.deepEqual(
        messages(vault({ address })),
        ["Enter the URL of the Vault server only, e.g. https://vault.example.com:8200"],
        address,
      );
    }
    for (const value of ["admin//team", "admin/sys", "/admin", "admin/..", "ad min"]) {
      assert.deepEqual(messages(vault({ namespace: value })), [namespace], value);
    }
    for (const value of ["octelium-", ".octelium", "octelium kek", "kék"]) {
      assert.equal(messages(vault({ key: value })).length, 1, value);
      assert.equal(messages(vault({ role: value })).length, 1, value);
    }
    assert.deepEqual(messages(vault({ trustedCAs: Array(17).fill(pem) })), [
      "Add at most 16 CA certificates",
    ]);
    assert.deepEqual(
      messages(
        vault({
          address: "http://vault.vault.svc:8200",
          role: "octelium_role.v2",
          key: "A",
          namespace: "admin/team-1/",
          authMount: "/jwt/",
          transitMount: "security/transit",
          trustedCAs: [pem, pem],
        }),
      ),
      [],
    );
  });

  it("splits pasted CA certificates and keeps what is not one", () => {
    const pem = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUb2N0ZWxpdW0=\n-----END CERTIFICATE-----";
    assert.deepEqual(state.splitTrustedCAs(`${pem}\n\n${pem}\n`), [pem, pem]);
    assert.deepEqual(state.splitTrustedCAs(`${pem}\n-----BEGIN CERT`), [pem, "-----BEGIN CERT"]);
    assert.deepEqual(state.splitTrustedCAs(" \n"), []);
  });

  it("shows the Vault key under its Transit mount", () => {
    assert.equal(state.getKeyReference(store(vault())), "transit/keys/octelium-kek");
    assert.equal(
      state.getKeyReference(store(vault({ transitMount: "/security/transit/" }))),
      "security/transit/keys/octelium-kek",
    );
  });

  it("accepts only the vault itself as the Azure Key Vault URL", () => {
    const azure = (vaultURL) => ({
      oneofKind: "azureKeyVault",
      azureKeyVault: {
        clientID: "6f1d2b9c-7a51-4c4e-9a0f-2d8f2f4f8b11",
        tenantID: "0b3f1e7a-24c4-4a42-8e0e-7c1c2f9e5d21",
        vaultURL,
        key: "octelium-kek",
      },
    });
    for (const vaultURL of [
      "https://acme.vault.azure.net/keys/octelium-kek",
      "https://acme.vault.azure.net:443",
      "https://acme.vault.azure.net?api-version=7.5",
      "https://acme.vault.azure.net#keys",
      "https://user@acme.vault.azure.net",
    ]) {
      assert.deepEqual(
        messages(azure(vaultURL)),
        ["Enter the vault URL only, e.g. https://my-vault.vault.azure.net"],
        vaultURL,
      );
    }
    for (const vaultURL of [
      "https://acme.vault.azure.net",
      "https://acme.vault.azure.net/",
      "https://acme.managedhsm.azure.net",
    ]) {
      assert.deepEqual(messages(azure(vaultURL)), [], vaultURL);
    }
  });

  it("names the AWS partition and KMS endpoint of the key's Region", () => {
    const endpoint = (region) =>
      state.getEndpoint(store({
        oneofKind: "awsKeyManagementService",
        awsKeyManagementService: { keyID: "alias/octelium-kek", region, roleARN: "" },
      }));
    assert.equal(endpoint("eu-west-1"), "kms.eu-west-1.amazonaws.com");
    assert.equal(endpoint("us-gov-west-1"), "kms.us-gov-west-1.amazonaws.com");
    assert.equal(endpoint("cn-north-1"), "kms.cn-north-1.amazonaws.com.cn");
    assert.equal(state.getAWSPartition("us-east-1").partition, "aws");
    assert.equal(state.getAWSPartition("us-gov-east-1").partition, "aws-us-gov");
    assert.equal(state.getAWSPartition("cn-northwest-1").partition, "aws-cn");
    assert.equal(state.getAWSPartition(undefined).partition, "aws");
  });

  it("trims the identifiers it submits and nothing else", () => {
    const pem = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUb2N0ZWxpdW0=\n-----END CERTIFICATE-----";
    const aws = enterprise.SecretStore_Spec.create({
      type: {
        oneofKind: "awsKeyManagementService",
        awsKeyManagementService: {
          keyID: " alias/octelium-kek ",
          region: "\tus-east-1 ",
          roleARN: " arn:aws:iam::111122223333:role/octelium-secretman",
        },
      },
    });
    assert.deepEqual(state.trimSpec(aws).type.awsKeyManagementService, {
      keyID: "alias/octelium-kek",
      region: "us-east-1",
      roleARN: "arn:aws:iam::111122223333:role/octelium-secretman",
    });
    assert.equal(aws.type.awsKeyManagementService.region, "\tus-east-1 ");
    assert.deepEqual(messages(state.trimSpec(aws).type), []);

    const trimmed = state.trimSpec(enterprise.SecretStore_Spec.create({
      type: vault({
        address: " https://vault.example.com:8200 ",
        namespace: " admin/team ",
        transitMount: " security/transit",
        trustedCAs: [pem],
      }),
    })).type.hashicorpVault;
    assert.equal(trimmed.address, "https://vault.example.com:8200");
    assert.equal(trimmed.namespace, "admin/team");
    assert.equal(trimmed.transitMount, "security/transit");
    assert.deepEqual(trimmed.trustedCAs, [pem]);
    assert.deepEqual(
      state.trimSpec(enterprise.SecretStore_Spec.create({ type: kubernetes() })).type,
      kubernetes(),
    );
  });
});

describe("SecretStore pages", () => {
  let cacheDir, server, browser, context, page, origin, errors;

  before(async () => {
    cacheDir = await mkdtemp(join(root, "node_modules/.vite-secretstore-"));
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
      `${origin}tests/fixtures/secretStore.html?${new URLSearchParams({ path, ...extra })}`,
    );
  };
  const editOnly = async (name, extra = {}) => {
    await open("/edit-only", { name, ...extra });
    await page.getByRole("radiogroup", { name: "Backend" }).waitFor();
  };
  const value = () => page.evaluate(() => window.secretStore.value);
  const calls = (method) =>
    page.evaluate(
      (name) => window.secretStore.calls.filter((call) => call.method === name),
      method,
    );
  const keyField = () => page.getByRole("textbox", { name: /^Key\s*\*?$/ });
  const confirm = async (label) => {
    await page.getByRole("button", { name: `Switch to ${label}` }).click();
    await page.getByText(`Switch to ${label}?`).waitFor({ state: "hidden" });
  };
  const backend = (name) =>
    page
      .getByRole("radiogroup", { name: "Backend" })
      .getByRole("radio", { name: new RegExp(`^${name}`) });
  const overviewTab = (label) =>
    page
      .getByRole("radiogroup", { name: "Overview content" })
      .locator(`label:has-text("${label}")`)
      .click();
  const overflow = () =>
    page.evaluate(() => {
      const root =
        document.querySelector("#resource-item-drawer .mantine-Drawer-body") ??
        document.body;
      const right = root.getBoundingClientRect().right + 0.5;
      const scrolls = (element) => {
        for (let node = element.parentElement; node && node !== root; node = node.parentElement) {
          if (["auto", "scroll"].includes(getComputedStyle(node).overflowX)) return true;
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
      for (const name of ["default", "vault", "aws", "gcp", "azure"]) {
        await open(`/enterprise/secretstores/${name}`, { theme, names: name });
        await page.getByRole("radiogroup", { name: "Overview content" }).waitFor();
        assert.deepEqual(await overflow(), [], `${name} details`);
        await overviewTab("Setup guide");
        await page.getByRole("radiogroup", { name: "Show the guide for" }).waitFor();
        assert.deepEqual(await overflow(), [], `${name} guide`);
        assert.equal(
          await page.evaluate(() => document.documentElement.scrollWidth),
          width,
        );
      }
      await open("/enterprise/secretstores/azure/edit", { theme, names: "azure" });
      await page.getByRole("radiogroup", { name: "Backend" }).waitFor();
      assert.deepEqual(await overflow(), []);
    });
  }

  it("lets the backend be edited from the drawer", async () => {
    await open("/enterprise/secretstores/vault/edit", { names: "vault" });
    await page.getByLabel("Transit key").waitFor();
    assert.equal(await page.getByText("This resource is read-only").count(), 0);
    assert.equal(await page.locator("fieldset[disabled]").count(), 0);
    await page.getByLabel("Transit key").fill("octelium-kek-2");
    await page.getByText("Synchronize after saving.").waitFor();
    await page.getByRole("button", { name: "Save changes" }).click();
    await page.waitForFunction(() =>
      window.secretStore.calls.some((call) => call.method === "updateSecretStore"),
    );
    const [call] = await calls("updateSecretStore");
    assert.equal(call.request.spec.type.oneofKind, "hashicorpVault");
    assert.equal(call.request.spec.type.hashicorpVault.key, "octelium-kek-2");
  });

  it("switches the backend only after a confirmation", async () => {
    await editOnly("default");
    assert.equal(await backend("Kubernetes").getAttribute("aria-checked"), "true");

    await backend("HashiCorp Vault").click();
    const dialog = page.getByRole("dialog").filter({ hasText: "Switch to HashiCorp Vault?" });
    await dialog.getByText("Before you switch").waitFor();
    await dialog.getByText("Synchronize right after saving.").waitFor();
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(await backend("Kubernetes").getAttribute("aria-checked"), "true");
    assert.equal(await value(), undefined);

    await backend("HashiCorp Vault").click();
    await confirm("HashiCorp Vault");
    await page.getByRole("status", { name: "Backend switch" }).waitFor();
    assert.equal(await backend("HashiCorp Vault").getAttribute("aria-checked"), "true");
    assert.deepEqual((await value()).spec, { hashicorpVault: {} });

    await page.getByLabel("Vault address").fill("https://vault.example.com:8200");
    await backend("AWS KMS").click();
    await confirm("AWS KMS");
    await backend("HashiCorp Vault").click();
    await confirm("HashiCorp Vault");
    assert.equal(
      await page.getByLabel("Vault address").inputValue(),
      "https://vault.example.com:8200",
    );

    await backend("Kubernetes").click();
    assert.equal(await page.getByText("Switch to Kubernetes?").count(), 0);
    assert.deepEqual((await value()).spec, { kubernetes: {} });
    assert.equal(await page.getByRole("status", { name: "Backend switch" }).count(), 0);
  });

  it("warns before switching back to Kubernetes", async () => {
    await editOnly("vault");
    await backend("Kubernetes").click();
    const dialog = page.getByRole("dialog").filter({ hasText: "Switch to Kubernetes?" });
    await dialog.getByText("Kubernetes is not recommended for production.").waitFor();
    await dialog
      .getByText("The sys-init-kek Kubernetes Secret still exists in the octelium namespace.")
      .waitFor();
    assert.equal(
      await dialog.getByText(/Every Region's secretman can reach/).count(),
      0,
    );
  });

  it("blocks saving an incomplete backend from the drawer", async () => {
    await open("/enterprise/secretstores/default/edit", { names: "default" });
    await backend("Azure Key Vault").click();
    await confirm("Azure Key Vault");
    const save = page.getByRole("button", { name: "Save changes" });
    await page.getByText(/4 things to fix before saving · Enter the client ID/).waitFor();
    assert.equal(await save.isDisabled(), true);

    await page.getByLabel("Vault URL").fill(
      "https://acme-octelium.vault.azure.net/keys/octelium-kek/0123456789abcdef",
    );
    assert.equal(await keyField().inputValue(), "octelium-kek");
    assert.equal(
      await page.getByLabel("Vault URL").inputValue(),
      "https://acme-octelium.vault.azure.net",
    );
    await page.getByLabel("Client ID").fill("octelium");
    await page.getByText("Enter the identity's client ID, a GUID").first().waitFor();
    await page.getByLabel("Client ID").fill("6f1d2b9c-7a51-4c4e-9a0f-2d8f2f4f8b11");
    await page.getByLabel("Tenant ID").fill("0b3f1e7a-24c4-4a42-8e0e-7c1c2f9e5d21");
    await save.click();
    await page.waitForFunction(() =>
      window.secretStore.calls.some((call) => call.method === "updateSecretStore"),
    );
    const [call] = await calls("updateSecretStore");
    assert.deepEqual(call.request.spec.type.azureKeyVault, {
      clientID: "6f1d2b9c-7a51-4c4e-9a0f-2d8f2f4f8b11",
      tenantID: "0b3f1e7a-24c4-4a42-8e0e-7c1c2f9e5d21",
      vaultURL: "https://acme-octelium.vault.azure.net",
      key: "octelium-kek",
    });
  });

  it("fills every Google Cloud KMS field from a pasted key name", async () => {
    await editOnly("gcp");
    await keyField().fill(
        "projects/acme-prod/locations/us-east1/keyRings/platform/cryptoKeys/kek/cryptoKeyVersions/3",
      );
    assert.deepEqual((await value()).spec.googleCloudKeyManagementService, {
      project: "acme-prod",
      location: "us-east1",
      keyRing: "platform",
      key: "kek",
    });
  });

  it("explains the synchronization state in the overview", async () => {
    await open("/enterprise/secretstores/aws", { names: "aws" });
    await page.getByText("This SecretStore changed after its last synchronization.").waitFor();
    await open("/enterprise/secretstores/gcp", { names: "gcp" });
    await page.getByText("The last synchronization failed.").waitFor();
    await open("/enterprise/secretstores/default", { names: "default" });
    await page.getByText("The key is kept inside the Cluster.").waitFor();
    await page.getByText("Not for production").first().waitFor();
    await page.getByRole("toolbar", { name: "Actions for default" })
      .getByRole("button", { name: "Synchronize now" })
      .click();
    await page.getByRole("dialog").getByRole("button", { name: "Synchronize", exact: true }).click();
    await page.waitForFunction(() =>
      window.secretStore.calls.some((call) => call.method === "synchronizeSecretStore"),
    );
    const [call] = await calls("synchronizeSecretStore");
    assert.equal(call.request.secretStoreRef.name, "default");
  });

  it("opens the guide of the current backend and the others on demand", async () => {
    await open("/enterprise/secretstores/default", { names: "default" });
    await overviewTab("Setup guide");
    const switcher = page.getByRole("radiogroup", { name: "Show the guide for" });
    await page.getByRole("heading", { name: "Keep the key in Kubernetes" }).waitFor();
    assert.equal(
      await switcher.getByRole("radio", { name: /^Kubernetes/ }).getAttribute("aria-checked"),
      "true",
    );
    await page.getByRole("row", { name: /Google Cloud KMS/ }).getByRole("button", { name: "Guide" }).click();
    await page.getByRole("heading", { name: "Wrap the keys with Google Cloud KMS" }).waitFor();
    await page
      .getByText(
        "principal://iam.googleapis.com/projects/<CLUSTER_PROJECT_NUMBER>/locations/global/workloadIdentityPools/<CLUSTER_PROJECT_ID>.svc.id.goog/subject/ns/octelium/sa/octeliumee-secretman",
        { exact: false },
      )
      .waitFor();
    const configure = page.locator("#secretstore-guide-configure");
    assert.match(await configure.textContent(), /Not selected/);

    await switcher.getByRole("radio", { name: /^HashiCorp Vault/ }).click();
    await page.getByRole("heading", { name: "Wrap the keys with HashiCorp Vault" }).waitFor();
    await page.getByRole("tab", { name: "Outside the cluster" }).click();
    await page.getByText(/disable_local_ca_jwt=true/).waitFor();
  });

  it("personalizes the guide with the saved configuration", async () => {
    await open("/enterprise/secretstores/aws", { names: "aws" });
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Wrap the keys with AWS KMS" }).waitFor();
    const configure = page.locator("#secretstore-guide-configure");
    assert.match(await configure.textContent(), /Saved/);
    assert.match(await configure.textContent(), /arn:aws:kms:eu-west-1:111122223333:key\/1234abcd/);
    assert.match(
      await page.locator("#secretstore-guide-synchronize").textContent(),
      /Needed/,
    );
    await page.getByRole("tab", { name: "IRSA" }).click();
    await page.getByText(/eks\.amazonaws\.com\/role-arn=arn:aws:iam::<ACCOUNT_ID>:role\/octelium-secretman/).waitFor();
    assert.match(
      await page.locator("#secretstore-guide-policy").textContent(),
      /"Resource": "arn:aws:kms:eu-west-1:111122223333:key\/1234abcd-12ab-34cd-56ef-1234567890ab"/,
    );
  });

  it("labels each SecretStore with its backend and synchronization in the list", async () => {
    await open("/enterprise/secretstores", { names: "default,aws,gcp" });
    await page.getByText("Synchronization").first().waitFor();
    const text = await page.locator("main, #root").first().textContent();
    assert.match(text, /BackendKubernetes/);
    assert.match(text, /SynchronizationInitial key/);
    assert.match(text, /SynchronizationNeeded/);
    assert.match(text, /SynchronizationFailed/);
    assert.match(text, /Keykey\/1234abcd-12ab-34cd-56ef-1234567890ab/);
    assert.equal(
      await page.getByRole("link", { name: /Kubernetes/ }).first().getAttribute("href"),
      "/enterprise/secretstores?type=KUBERNETES",
    );
  });

  it("sets up AWS KMS with the Cluster's own service account token", async () => {
    await open("/enterprise/secretstores/aws", { names: "aws" });
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Wrap the keys with AWS KMS" }).waitFor();
    const identity = page.locator("#secretstore-guide-identity");
    assert.equal(
      await identity.getByRole("tab", { selected: true }).textContent(),
      "Role ARNAny cluster",
    );
    assert.match(await identity.textContent(), /--url <ISSUER_URL> --client-id-list sts\.amazonaws\.com/);
    assert.match(
      await identity.textContent(),
      /"<ISSUER_WITHOUT_HTTPS>:sub": "system:serviceaccount:octelium:octeliumee-secretman",\s*"<ISSUER_WITHOUT_HTTPS>:aud": "sts\.amazonaws\.com"/,
    );
    assert.doesNotMatch(await identity.textContent(), /Other credentials take precedence/);
    await identity.getByRole("tab", { name: "EKS Pod Identity" }).click();
    await identity.getByText(/create the same association in each\s+Region's EKS cluster/).waitFor();
    assert.doesNotMatch(await page.locator("body").textContent(), /no roleARN is configured/);
    assert.match(
      await page.locator("#secretstore-guide-rotate").textContent(),
      /Keys wrapped by Octelium Enterprise v0\.41\.0 or earlier/,
    );
  });

  it("keeps the previous Google Cloud KMS key usable until a synchronization", async () => {
    await open("/enterprise/secretstores/gcp", { names: "gcp" });
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Wrap the keys with Google Cloud KMS" }).waitFor();
    assert.match(
      await page.locator("#secretstore-guide-rotate").textContent(),
      /Each wrapped key names the key\s+version that wrapped it and is decrypted with that version's\s+key, so keep the previous key enabled and granted until a\s+synchronization succeeds/,
    );
    assert.match(
      await page.locator("#secretstore-guide-grant").textContent(),
      /--member "principal:\/\/iam\.googleapis\.com\/projects\/<CLUSTER_PROJECT_NUMBER>\/locations\/global\/workloadIdentityPools\/<CLUSTER_PROJECT_ID>\.svc\.id\.goog\/subject\/ns\/octelium\/sa\/octeliumee-secretman"/,
    );
  });

  it("sets up HashiCorp Vault with a service account token for the audience vault", async () => {
    await open("/enterprise/secretstores/vault", { names: "vault" });
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Wrap the keys with HashiCorp Vault" }).waitFor();
    const auth = page.locator("#secretstore-guide-auth");
    assert.match(
      await auth.textContent(),
      /vault write auth\/kubernetes\/role\/octelium-secretman[\s\S]*bound_service_account_namespaces=octelium[\s\S]*audience=vault/,
    );
    await auth.getByRole("tab", { name: "Outside the cluster" }).click();
    assert.match(await auth.textContent(), /--clusterrole=system:auth-delegator[\s\S]*token_reviewer_jwt=/);
    await auth.getByRole("tab", { name: "Several Regions" }).click();
    assert.match(
      await auth.textContent(),
      /role_type=jwt[\s\S]*bound_audiences=vault[\s\S]*bound_subject=system:serviceaccount:octelium:octeliumee-secretman/,
    );
    assert.match(
      await page.locator("#secretstore-guide-rotate").textContent(),
      /Each wrapped key names the\s+Transit mount and key that wrapped it and is decrypted with that\s+key/,
    );
  });

  it("saves the Vault namespace, mounts and trusted CAs", async () => {
    const pem = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUb2N0ZWxpdW0=\n-----END CERTIFICATE-----";
    await editOnly("vault");
    await page.getByLabel("Namespace", { exact: true }).fill("admin/team");
    await page.getByLabel("Auth mount", { exact: true }).fill("jwt");
    await page.getByLabel("Transit mount", { exact: true }).fill("security/transit");
    const trustedCAs = page.getByLabel("Trusted CA certificates", { exact: true });
    await trustedCAs.fill(`${pem}\n${pem}\n`);
    const spec = (await value()).spec.hashicorpVault;
    assert.equal(spec.namespace, "admin/team");
    assert.equal(spec.authMount, "jwt");
    assert.equal(spec.transitMount, "security/transit");
    assert.deepEqual(spec.trustedCAs, [pem, pem]);
    assert.equal(await trustedCAs.inputValue(), `${pem}\n${pem}\n`);

    await trustedCAs.fill("not a certificate");
    await page.getByText("Paste PEM-encoded CA certificates only").waitFor();
    assert.deepEqual((await value()).spec.hashicorpVault.trustedCAs, ["not a certificate"]);
  });

  it("sets up Azure Key Vault without the workload identity webhook", async () => {
    await open("/enterprise/secretstores/azure", { names: "azure" });
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Wrap the keys with Azure Key Vault" }).waitFor();
    const issuer = page.locator("#secretstore-guide-issuer");
    assert.match(await issuer.textContent(), /--enable-oidc-issuer/);
    assert.doesNotMatch(await issuer.textContent(), /--enable-workload-identity/);
    await page.getByRole("tab", { name: "Other clusters" }).click();
    await page.getByText("--service-account-issuer", { exact: true }).waitFor();
    assert.match(
      await page.locator("#secretstore-guide-identity").textContent(),
      /--issuer <ISSUER_URL>[\s\S]*--subject system:serviceaccount:octelium:octeliumee-secretman[\s\S]*--audiences api:\/\/AzureADTokenExchange/,
    );
    assert.equal(await page.locator("#secretstore-guide-label").count(), 0);
    assert.doesNotMatch(await page.locator("main, #root").first().textContent(), /kubectl patch deployment/);
  });

  it("asks before synchronizing", async () => {
    await open("/enterprise/secretstores/vault", { names: "vault" });
    const button = page
      .getByRole("toolbar", { name: "Actions for vault" })
      .getByRole("button", { name: "Synchronize now" });
    await button.click();
    const dialog = page.getByRole("dialog").filter({ hasText: "Synchronize with HashiCorp Vault?" });
    await dialog.getByText("transit/keys/octelium-kek").waitFor();
    await dialog
      .getByText("The Transit key exists and an auth role for the audience vault gives secretman a policy that can use it.")
      .waitFor();
    await dialog.getByText(/Only the default Region synchronizes/).waitFor();
    await dialog.getByText("A key is replaced only after it checks out.").waitFor();
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(await calls("synchronizeSecretStore"), []);

    await button.click();
    await dialog.getByRole("button", { name: "Synchronize", exact: true }).click();
    await dialog.waitFor({ state: "hidden" });
    const [call] = await calls("synchronizeSecretStore");
    assert.equal(call.request.secretStoreRef.name, "vault");
  });

  it("fetches each Region's signing keys from its Kubernetes API server", async () => {
    await open("/enterprise/secretstores/vault", { names: "vault" });
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Wrap the keys with HashiCorp Vault" }).waitFor();
    const auth = page.locator("#secretstore-guide-auth");
    await auth.getByRole("tab", { name: "Several Regions" }).click();
    const text = await auth.textContent();
    assert.match(text, /kubectl get --raw \/openid\/v1\/jwks/);
    assert.doesNotMatch(text, /jwks_uri|sed -r/);
    assert.match(text, /EKS rotates its key\s+every seven days/);
  });

  it("compares the external backends as they are set up now", async () => {
    await open("/enterprise/secretstores/default", { names: "default" });
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Keep the key in Kubernetes" }).waitFor();
    const vaultRow = await page.getByRole("row", { name: /HashiCorp Vault/ }).textContent();
    assert.match(vaultRow, /Kubernetes or JWT auth role/);
    assert.doesNotMatch(vaultRow, /One Region only/);
    const azureRow = await page.getByRole("row", { name: /Azure Key Vault/ }).textContent();
    assert.match(azureRow, /AKS, or a cluster with a public OIDC issuer/);
    assert.match(azureRow, /Azure public cloud only/);
    assert.doesNotMatch(azureRow, /webhook|pod label/);
  });

  it("uses the AWS partition of the key's Region", async () => {
    await open("/enterprise/secretstores/aws-china", { names: "aws-china" });
    await page.getByText("kms.cn-north-1.amazonaws.com.cn").waitFor();
    await overviewTab("Setup guide");
    await page.getByRole("heading", { name: "Wrap the keys with AWS KMS" }).waitFor();
    const identity = page.locator("#secretstore-guide-identity");
    assert.match(
      await identity.textContent(),
      /"Federated": "arn:aws-cn:iam::<ACCOUNT_ID>:oidc-provider\/<ISSUER_WITHOUT_HTTPS>"/,
    );
    await identity.getByRole("tab", { name: "IRSA" }).click();
    await page
      .getByText(/eks\.amazonaws\.com\/role-arn=arn:aws-cn:iam::<ACCOUNT_ID>:role\/octelium-secretman/)
      .waitFor();
  });

  it("saves identifiers without the spaces pasted around them", async () => {
    await open("/enterprise/secretstores/aws/edit", { names: "aws" });
    await page.getByLabel("Key ID").fill(" alias/octelium-kek ");
    await page.getByRole("combobox", { name: "Region" }).fill(" us-east-1 ");
    await page.keyboard.press("Escape");
    await page.getByLabel("Role ARN").fill("arn:aws:iam::111122223333:role/octelium-secretman  ");
    assert.equal(await page.getByLabel("Key ID").inputValue(), " alias/octelium-kek ");
    await page.getByRole("button", { name: "Save changes" }).click();
    await page.waitForFunction(() =>
      window.secretStore.calls.some((call) => call.method === "updateSecretStore"),
    );
    const [call] = await calls("updateSecretStore");
    assert.deepEqual(call.request.spec.type.awsKeyManagementService, {
      keyID: "alias/octelium-kek",
      region: "us-east-1",
      roleARN: "arn:aws:iam::111122223333:role/octelium-secretman",
    });
  });
});
