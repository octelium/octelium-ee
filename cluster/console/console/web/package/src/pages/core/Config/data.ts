import * as CoreP from "@/apis/corev1/corev1";
import { Struct } from "@/apis/google/protobuf/struct";
import { base64decode, base64encode, JsonObject } from "@protobuf-ts/runtime";

export type ConfigDataFormat = "value" | "valueBytes" | "dataMap" | "attrs";

export const MAX_CONFIG_BYTES = 3 * 1024 * 1024;

const validAttrs = (value: object): boolean =>
  Object.entries(value).every(([key, value]) =>
    new TextEncoder().encode(key).length <= 100 &&
    /^\p{Ll}[\p{L}\p{N}]*$/u.test(key) &&
    (!value || typeof value !== "object" || Array.isArray(value) || validAttrs(value)),
  );

export const configDataDraft = (data?: CoreP.Config_Data): string => {
  const type = data?.type;
  switch (type?.oneofKind) {
    case "value":
      return type.value;
    case "valueBytes":
      return base64encode(type.valueBytes);
    case "dataMap":
      return JSON.stringify(
        Object.fromEntries(Object.entries(type.dataMap.map).map(([key, value]) => [key, base64encode(value)])),
        null,
        2,
      );
    case "attrs":
      return JSON.stringify(Struct.toJson(type.attrs), null, 2);
    default:
      return "";
  }
};

export const parseConfigData = (
  format: ConfigDataFormat,
  draft: string,
): { data?: CoreP.Config_Data; error?: string } => {
  if (format === "value") {
    if (!draft) return { error: "Enter or load a Config value." };
    if (new TextEncoder().encode(draft).length > MAX_CONFIG_BYTES)
      return { error: "Config data cannot exceed 3 MiB." };
    return { data: CoreP.Config_Data.create({ type: { oneofKind: "value", value: draft } }) };
  }

  if (format === "valueBytes") {
    let bytes: Uint8Array;
    try {
      bytes = base64decode(draft);
    } catch {
      return { error: "Enter valid Base64 content." };
    }
    if (!bytes.length) return { error: "Load a file or enter its Base64 content." };
    if (bytes.length > MAX_CONFIG_BYTES) return { error: "Config data cannot exceed 3 MiB." };
    return { data: CoreP.Config_Data.create({ type: { oneofKind: "valueBytes", valueBytes: bytes } }) };
  }

  let value: unknown;
  try {
    value = JSON.parse(draft);
  } catch {
    return { error: "Enter a valid JSON object." };
  }
  if (!value || typeof value !== "object" || Array.isArray(value))
    return { error: "Enter a JSON object." };
  const entries = Object.entries(value);
  if (!entries.length) return { error: "Enter at least one entry." };

  if (format === "attrs") {
    if (!validAttrs(value)) return { error: "Attribute keys must use camelCase and cannot exceed 100 UTF-8 bytes." };
    try {
      const attrs = Struct.fromJson(value as JsonObject);
      if (Struct.toBinary(attrs).length > 20000)
        return { error: "Config attributes cannot exceed 20,000 encoded bytes." };
      return { data: CoreP.Config_Data.create({ type: { oneofKind: "attrs", attrs } }) };
    } catch {
      return { error: "Enter valid JSON configuration attributes." };
    }
  }

  if (entries.length > 256) return { error: "A Config data map cannot contain more than 256 entries." };
  const map: Record<string, Uint8Array> = Object.create(null);
  let size = 0;
  for (const [key, value] of entries) {
    const keyBytes = new TextEncoder().encode(key).length;
    if (!keyBytes || keyBytes > 256)
      return { error: "Data map keys must contain between 1 and 256 UTF-8 bytes." };
    if (typeof value !== "string")
      return { error: `The value of “${key}” must be a Base64 string.` };
    try {
      map[key] = base64decode(value);
    } catch {
      return { error: `Enter valid Base64 content for “${key}”.` };
    }
    if (!map[key].length) return { error: `The value of “${key}” cannot be empty.` };
    size += keyBytes + map[key].length;
  }
  if (size > MAX_CONFIG_BYTES) return { error: "Config data cannot exceed 3 MiB." };
  return { data: CoreP.Config_Data.create({ type: { oneofKind: "dataMap", dataMap: { map } } }) };
};
