import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { createConsoleModules } from "./helpers/consoleModules.mjs";

describe("Config data formats", () => {
  let modules, config, core;
  before(async () => {
    modules = await createConsoleModules();
    [config, core] = await Promise.all([
      modules.load("pages/core/Config/data.ts"),
      modules.load("apis/corev1/corev1.ts"),
    ]);
  });
  after(async () => modules?.close());

  for (const [format, value] of [
    ["value", "<svg>é</svg>"],
    ["valueBytes", Buffer.from([0, 255, 254, 128, 65]).toString("base64")],
    ["dataMap", JSON.stringify({ "logo.svg": Buffer.from("<svg/>").toString("base64"), "country.mmdb": "AP/+gEE=" })],
    ["attrs", JSON.stringify({ theme: "dark", nested: { enabled: true, count: 2, unset: null }, list: ["one", false, 3] })],
  ]) {
    it(`round-trips ${format} through Config JSON and its editor draft`, () => {
      const parsed = config.parseConfigData(format, value);
      assert.equal(parsed.error, undefined);
      assert.equal(parsed.data.type.oneofKind, format);
      const item = core.Config.create({ apiVersion: "core/v1", kind: "Config", spec: {}, data: parsed.data });
      const copy = core.Config.fromJson(core.Config.toJson(item));
      const draft = config.configDataDraft(copy.data);
      assert.deepEqual(config.parseConfigData(format, draft).data, parsed.data);
      if (format === "dataMap" || format === "attrs") assert.deepEqual(JSON.parse(draft), JSON.parse(value));
      else assert.equal(draft, value);
    });
  }

  it("counts UTF-8 bytes for text and decoded bytes for binary limits", () => {
    const size = config.MAX_CONFIG_BYTES;
    assert.ok(config.parseConfigData("value", "é".repeat(size / 2)).data);
    assert.match(config.parseConfigData("value", "é".repeat(size / 2 + 1)).error, /3 MiB/);
    assert.ok(config.parseConfigData("valueBytes", Buffer.alloc(size, 255).toString("base64")).data);
    assert.match(config.parseConfigData("valueBytes", Buffer.alloc(size + 1, 255).toString("base64")).error, /3 MiB/);
  });

  for (const [format, draft] of [
    ["value", ""], ["valueBytes", ""], ["valueBytes", "not valid!"],
    ["dataMap", "{"], ["dataMap", "null"], ["dataMap", "[]"], ["dataMap", "{}"],
    ["dataMap", '{"empty":""}'], ["dataMap", '{"invalid":"!"}'], ["dataMap", '{"number":3}'],
    ["dataMap", '{"":"YQ=="}'], ["dataMap", JSON.stringify({ ["é".repeat(129)]: "YQ==" })],
    ["attrs", "{"], ["attrs", "false"], ["attrs", "[]"], ["attrs", "{}"],
    ["attrs", '{"not_camel_case":true}'], ["attrs", '{"nested":{"Invalid":true}}'],
  ]) {
    it(`rejects invalid ${format} content ${draft.slice(0, 30)}`, () => {
      const parsed = config.parseConfigData(format, draft);
      assert.ok(parsed.error);
      assert.equal(parsed.data, undefined);
    });
  }

  it("bounds data map entry count and the combined key and value size", () => {
    const entries = Array.from({ length: 256 }, (_, index) => [`key${index}`, "YQ=="]);
    assert.ok(config.parseConfigData("dataMap", JSON.stringify(Object.fromEntries(entries))).data);
    assert.match(config.parseConfigData("dataMap", JSON.stringify(Object.fromEntries([...entries, ["extra", "YQ=="]]))).error, /256 entries/);
    const bytes = Buffer.alloc(config.MAX_CONFIG_BYTES - 1, 65);
    assert.ok(config.parseConfigData("dataMap", JSON.stringify({ k: bytes.toString("base64") })).data);
    assert.match(config.parseConfigData("dataMap", JSON.stringify({ key: bytes.toString("base64") })).error, /3 MiB/);
  });

  it("bounds encoded attribute size and preserves JSON scalar types", () => {
    assert.match(config.parseConfigData("attrs", JSON.stringify({ value: "a".repeat(20000) })).error, /20,000/);
    assert.equal(config.configDataDraft(), "");
  });
});
