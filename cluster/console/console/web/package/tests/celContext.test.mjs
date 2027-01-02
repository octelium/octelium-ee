import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { CompletionContext } from "@codemirror/autocomplete";
import { EditorState } from "@codemirror/state";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

const requestContext = ["device", "groups", "namespace", "request", "service", "session", "user"];

const variables = {
  policy: requestContext,
  service: requestContext,
  authenticatorEnforcement: ["authenticatorList", "identityProvider", "session", "user"],
  authenticatorPostAuthentication: ["authenticator", "info", "session", "user"],
  loginDefaultService: ["session", "user"],
  identityProviderAAL: ["assertion", "assertionMap"],
  identityProviderPostAuthentication: ["authenticationInfo", "identityProvider", "user"],
  deviceManager: ["device", "user"],
  accessPolicy: ["accessLevel", "catalog", "namespaces", "request", "requester", "services", "subject", "user"],
  catalogAudience: ["user"],
  spaceOwnership: ["space", "user"],
  workspaceStorageClass: ["workspace"],
  volumeSnapshotClass: ["template", "workspace"],
  volumeStorageClass: ["volume"],
  notification: ["event"],
  notificationPayload: ["event"],
  responsePolicy: ["detection", "session", "user"],
  detectionRule: ["accessLog", "auditLog", "authenticationLog"],
  collectorExporter: ["accessLog", "auditLog", "authenticationLog", "componentLog"],
};

describe("CEL contexts", () => {
  let modules;
  let contexts;
  let completion;

  before(async () => {
    modules = await createConsoleModules();
    [contexts, completion] = await Promise.all([
      modules.load("components/Condition/celContext.ts"),
      modules.load("components/Condition/celCompletion.ts"),
    ]);
  });
  after(async () => modules?.close());

  const complete = (context, doc) =>
    completion.schemaCompletionSource(
      contexts.celContexts[context].schema,
      contexts.celContexts[context].excludedFunctions,
    )(
      new CompletionContext(EditorState.create({ doc }), doc.length, true),
    );
  const labels = async (context, doc) =>
    ((await complete(context, doc))?.options ?? []).map((option) => option.label).sort();

  const schemaAt = (context, path) => {
    const schema = contexts.celContexts[context].schema;
    const resolve = (node) => {
      let current = node;
      while (current?.$ref) current = schema.definitions[current.$ref.split("/").at(-1)];
      return current;
    };
    let node = resolve(schema);
    for (const key of path.split(".")) {
      if (node?.type === "array") node = resolve(node.items);
      if (!node) return undefined;
      if (node.properties?.[key]) {
        node = resolve(node.properties[key]);
      } else if (typeof node.additionalProperties === "object") {
        node = resolve(node.additionalProperties);
      } else if (node.type === "object" && (!node.properties || node.additionalProperties === true)) {
        return {};
      } else {
        return undefined;
      }
    }
    return node;
  };

  it("defines a context for every use case", () => {
    assert.deepEqual(Object.keys(contexts.celContexts).sort(), Object.keys(variables).sort());
  });

  for (const [context, expected] of Object.entries(variables)) {
    it(`completes ctx with the input of ${context}`, async () => {
      assert.deepEqual(await labels(context, "ctx."), expected);
    });
  }

  it("offers attrs to the core Policies only", async () => {
    for (const context of Object.keys(variables)) {
      assert.equal((await labels(context, "")).includes("attrs"), context === "policy", context);
    }
  });

  it("resolves the nested resources of each context", async () => {
    for (const [context, expression, label] of [
      ["policy", "ctx.request.", "http"],
      ["service", "ctx.request.llm.", "model"],
      ["responsePolicy", "ctx.detection.status.", "severity"],
      ["responsePolicy", "ctx.detection.status.", "score"],
      ["detectionRule", "ctx.accessLog.entry.info.kubernetes.", "verb"],
      ["detectionRule", "ctx.authenticationLog.entry.authentication.info.", "identityProvider"],
      ["detectionRule", "ctx.auditLog.entry.", "method"],
      ["collectorExporter", "ctx.accessLog.entry.common.", "serviceRef"],
      ["collectorExporter", 'ctx.accessLog.entry.common.mode == "', "SSH"],
      ["collectorExporter", "ctx.authenticationLog.entry.", "status"],
      ["collectorExporter", "ctx.auditLog.entry.", "method"],
      ["collectorExporter", "ctx.componentLog.entry.", "level"],
      ["authenticatorEnforcement", "ctx.identityProvider.spec.", "oidc"],
      ["authenticatorEnforcement", "ctx.authenticatorList.items[0].status.", "type"],
      ["authenticatorEnforcement", "ctx.session.status.", "isBrowser"],
      ["authenticatorPostAuthentication", "ctx.authenticator.status.", "type"],
      ["authenticatorPostAuthentication", "ctx.info.authenticator.info.fido.", "isPasskey"],
      ["loginDefaultService", "ctx.user.spec.", "groups"],
      ["loginDefaultService", "ctx.session.status.initialAuthentication.info.", "identityProvider"],
      ["identityProviderAAL", "ctx.assertion.", "contains"],
      ["identityProviderAAL", "ctx.assertionMap.", "amr"],
      ["identityProviderAAL", "ctx.assertionMap.amr.", "exists"],
      ["identityProviderAAL", "ctx.assertionMap.", "login"],
      ["identityProviderPostAuthentication", "ctx.user.spec.", "groups"],
      ["identityProviderPostAuthentication", "ctx.identityProvider.spec.", "oidc"],
      ["identityProviderPostAuthentication", "ctx.authenticationInfo.identityProvider.", "identifier"],
      ["identityProviderPostAuthentication", 'ctx.authenticationInfo.aal == "', "AAL2"],
      ["deviceManager", "ctx.device.status.", "osType"],
      ["deviceManager", "ctx.user.spec.", "email"],
      ["accessPolicy", "ctx.request.spec.", "urgency"],
      ["accessPolicy", "ctx.requester.spec.", "groups"],
      ["accessPolicy", "ctx.subject.spec.", "email"],
      ["accessPolicy", "ctx.catalog.spec.", "accessLevels"],
      ["accessPolicy", "ctx.accessLevel.", "maxDuration"],
      ["accessPolicy", "ctx.services[0].status.", "namespaceRef"],
      ["accessPolicy", "ctx.namespaces.exists(ns, ns.metadata.", "name"],
      ["catalogAudience", "ctx.user.spec.", "groups"],
      ["spaceOwnership", "ctx.space.status.", "type"],
      ["workspaceStorageClass", "ctx.workspace.spec.", "isEphemeral"],
      ["volumeSnapshotClass", "ctx.template.spec.", "image"],
      ["volumeStorageClass", "ctx.volume.spec.", "accessMode"],
      ["notificationPayload", "ctx.event.data.", "resourceRef"],
    ]) {
      assert.ok((await labels(context, expression)).includes(label), `${context}: ${expression}${label}`);
    }
  });

  it("only offers Detection fields available to Response Policies", async () => {
    const fields = await labels("responsePolicy", "ctx.detection.status.");
    for (const field of ["triage", "responses", "sourceIP"]) {
      assert.equal(fields.includes(field), false, field);
    }
  });

  it("does not offer the fields of other contexts", async () => {
    for (const [context, expression] of [
      ["service", "attrs."],
      ["authenticatorEnforcement", "ctx.request."],
      ["authenticatorEnforcement", "ctx.authenticator."],
      ["authenticatorPostAuthentication", "ctx.authenticatorList."],
      ["loginDefaultService", "ctx.identityProvider."],
      ["identityProviderAAL", "ctx.user."],
      ["identityProviderPostAuthentication", "ctx.info."],
      ["identityProviderPostAuthentication", "ctx.assertionMap."],
      ["deviceManager", "ctx.session."],
      ["accessPolicy", "ctx.request.http."],
      ["catalogAudience", "ctx.request."],
      ["spaceOwnership", "ctx.workspace."],
      ["workspaceStorageClass", "ctx.user."],
      ["volumeStorageClass", "ctx.workspace."],
      ["detectionRule", "ctx.request."],
      ["collectorExporter", "ctx.request."],
    ]) {
      assert.equal(await complete(context, expression), null, `${context}: ${expression}`);
    }
  });

  it("offers only the global CEL functions allowed in each context", async () => {
    for (const context of Object.keys(variables)) {
      const root = await labels(context, "");
      assert.equal(root.includes("now"), context !== "detectionRule", context);
      for (const label of ["base64", "cel", "duration", "has", "json", "math", "net", "size", "strings", "time", "timestamp"]) {
        assert.ok(root.includes(label), `${context}: ${label}`);
      }
      assert.deepEqual(await labels(context, "json."), ["encode", "marshal", "parse"]);
      assert.deepEqual(await labels(context, "time."), ["isWeekday", "isWeekdayInTZ", "isWeekend", "isWeekendInTZ"]);
      assert.deepEqual(await labels(context, "net."), ["isIP", "isIPInRange", "isIPv4", "isIPv6", "isPrivateIP"]);
      assert.deepEqual(await labels(context, "base64."), ["decode", "encode"]);
      assert.deepEqual(await labels(context, "cel."), ["bind"]);
      assert.ok((await labels(context, "math.")).includes("greatest"), context);
    }
  });

  it("offers the Octelium and extension methods of strings and lists", async () => {
    const text = await labels("catalogAudience", "ctx.user.spec.email.");
    for (const label of ["toLower", "toUpper", "lowerAscii", "trim", "replace", "split", "substring", "indexOf", "format", "matches"]) {
      assert.ok(text.includes(label), label);
    }
    const list = await labels("catalogAudience", "ctx.user.spec.groups.");
    for (const label of ["hasAny", "hasAll", "min", "max", "join", "exists", "all"]) {
      assert.ok(list.includes(label), label);
    }
  });

  it("offers the visual request blocks to the request contexts only", () => {
    for (const context of Object.keys(variables)) {
      assert.equal(contexts.celContexts[context].blocks, context === "policy" || context === "service", context);
    }
  });

  it("writes every example against the fields and enum values of its own context", () => {
    for (const [context, definition] of Object.entries(contexts.celContexts)) {
      assert.ok(definition.examples.length > 0, context);
      for (const { title, expr } of definition.examples) {
        for (const match of expr.matchAll(/\b(?:ctx|attrs)(?:\.\w+)+/g)) {
          const path = expr[match.index + match[0].length] === "("
            ? match[0].split(".").slice(0, -1).join(".")
            : match[0];
          if (path.startsWith("attrs")) {
            assert.ok(schemaAt(context, "attrs"), `${context} ${title}: attrs`);
            continue;
          }
          assert.ok(schemaAt(context, path), `${context} ${title}: ${path}`);
        }
        for (const match of expr.matchAll(/\b(ctx(?:\.\w+)+)\s*(?:==|!=)\s*"([^"]*)"/g)) {
          const values = schemaAt(context, match[1])?.enum;
          if (values) assert.ok(values.includes(match[2]), `${context} ${title}: ${match[2]}`);
        }
        for (const match of expr.matchAll(/\b(ctx(?:\.\w+)+)\s+in\s+\[([^\]]*)\]/g)) {
          const values = schemaAt(context, match[1])?.enum;
          if (!values) continue;
          for (const value of match[2].matchAll(/"([^"]*)"/g)) {
            assert.ok(values.includes(value[1]), `${context} ${title}: ${value[1]}`);
          }
        }
      }
    }
  });
});
