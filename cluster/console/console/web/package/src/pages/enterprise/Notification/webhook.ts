export const MAX_URL_BYTES = 2048;
export const MAX_HEADERS = 10;
export const MAX_HEADER_VALUE_BYTES = 1024;
export const MAX_CA_PEM_BYTES = 64 * 1024;
export const MAX_ATTEMPTS = 10;
export const MAX_CONCURRENT_REQUESTS = 16;
export const MIN_TIMEOUT_SECONDS = 1;
export const MAX_TIMEOUT_SECONDS = 30;
export const MAX_USERNAME_LENGTH = 256;

const RESERVED_HEADERS = [
  "content-type",
  "content-length",
  "content-encoding",
  "host",
  "user-agent",
  "authorization",
  "cookie",
  "connection",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
  "keep-alive",
];

const RESERVED_HEADER_PREFIXES = ["proxy-", "webhook-", "ce-", "octelium-"];

const byteLength = (value: string) => new TextEncoder().encode(value).length;

const hasControlCharacters = (value: string, allowTab = false) =>
  Array.from(value).some((char) => {
    const code = char.charCodeAt(0);
    return code === 0x7f || (code < 0x20 && !(allowTab && code === 0x09));
  });

export const isReservedHeader = (key: string) => {
  const value = key.toLowerCase();
  return (
    RESERVED_HEADERS.includes(value) ||
    RESERVED_HEADER_PREFIXES.some((prefix) => value.startsWith(prefix))
  );
};

export const headerNameError = (key: string) => {
  if (!key) return "Required";
  if (key !== key.trim()) return "Remove the surrounding spaces";
  if (key.length > 128) return "Use 128 characters at most";
  if (/[^\x21-\x7e]|[()<>@,;:\\"/[\]?={}]/.test(key)) {
    return "Invalid header name";
  }
  if (isReservedHeader(key)) return "This header is set by the Cluster";
  return undefined;
};

export const headerValueError = (value: string) => {
  if (byteLength(value) > MAX_HEADER_VALUE_BYTES) {
    return "Use 1 KiB at most";
  }
  return hasControlCharacters(value, true)
    ? "Remove the control characters"
    : undefined;
};

export const usernameError = (value: string) => {
  if (!value.trim()) return "Required";
  if (value.length > MAX_USERNAME_LENGTH) return "Use 256 characters at most";
  if (value.includes(":")) return "Remove the colon";
  return hasControlCharacters(value)
    ? "Remove the control characters"
    : undefined;
};

export const parseIPv4 = (host: string) => {
  const parts = host.split(".");
  if (parts.length !== 4 || parts.some((part) => !/^\d{1,3}$/.test(part))) {
    return undefined;
  }
  const octets = parts.map(Number);
  return octets.every((octet) => octet <= 255) ? octets : undefined;
};

export const isPrivateHost = (hostname: string) => {
  const host = hostname.toLowerCase().replace(/^\[|\]$/g, "");
  if (host === "localhost" || host.endsWith(".localhost")) return true;
  const ipv4 = parseIPv4(host.startsWith("::ffff:") ? host.slice(7) : host);
  if (ipv4) {
    const [a, b] = ipv4;
    return (
      a === 0 ||
      a === 10 ||
      a === 127 ||
      (a === 100 && b >= 64 && b <= 127) ||
      (a === 169 && b === 254) ||
      (a === 172 && b >= 16 && b <= 31) ||
      (a === 192 && b === 168) ||
      a >= 224
    );
  }
  if (!host.includes(":")) return false;
  return (
    host === "::" ||
    host === "::1" ||
    /^f[cd][0-9a-f]{0,2}:/.test(host) ||
    /^fe[89ab][0-9a-f]?:/.test(host) ||
    /^ff[0-9a-f]{0,2}:/.test(host)
  );
};

export const isIPLiteral = (hostname: string) => {
  const host = hostname.replace(/^\[|\]$/g, "");
  return !!parseIPv4(host) || host.includes(":");
};

export const webhookURLError = (value: string) => {
  if (!value) return undefined;
  if (value !== value.trim()) return "Remove the surrounding spaces";
  if (byteLength(value) > MAX_URL_BYTES) return "Use 2048 bytes at most";
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return "Enter a full https:// URL";
  }
  if (url.protocol !== "https:" && url.protocol !== "http:") {
    return "Use an https:// URL";
  }
  if (!url.hostname) return "Enter a full https:// URL";
  if (url.username || url.password) return "Remove the credentials";
  if (value.includes("#")) return "Remove the fragment";
  if (url.port === "0") return "Use a port between 1 and 65535";
  return undefined;
};

export type URLReach = "public" | "private" | "http" | "invalid";

export const getURLReach = (value: string): URLReach => {
  if (!value || webhookURLError(value)) return "invalid";
  const url = new URL(value);
  if (url.protocol === "http:") return "http";
  return isIPLiteral(url.hostname) || url.hostname.endsWith("localhost")
    ? isPrivateHost(url.hostname)
      ? "private"
      : "public"
    : "public";
};

export const caPEMError = (value: string) => {
  if (!value.trim()) return undefined;
  if (byteLength(value) > MAX_CA_PEM_BYTES) return "Use 64 KiB at most";
  return /-----BEGIN CERTIFICATE-----[\s\S]+?-----END CERTIFICATE-----/.test(
    value,
  )
    ? undefined
    : "Paste one or more PEM certificates";
};

export const encodeBase64 = (bytes: Uint8Array) => {
  let binary = "";
  bytes.forEach((byte) => (binary += String.fromCharCode(byte)));
  return btoa(binary);
};

export const generateHMACSecret = () => {
  const bytes = new Uint8Array(32);
  globalThis.crypto.getRandomValues(bytes);
  return `whsec_${encodeBase64(bytes)}`;
};

export const randomSuffix = (length = 6) => {
  const bytes = new Uint8Array(length);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(
    bytes,
    (byte) => "abcdefghijklmnopqrstuvwxyz0123456789"[byte % 36],
  ).join("");
};

export const secretNameError = (value: string) =>
  SECRET_NAME.test(value) && !value.includes("--")
    ? undefined
    : "Use lowercase letters, digits and single dashes, starting with a letter";

export const secretNameFor = (name?: string) => {
  const base = (name || "notification")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, 24)
    .replace(/-+$/, "");
  return `${base || "notification"}-hmac-${randomSuffix()}`;
};

const SECRET_NAME = /^[a-z][a-z0-9-]{0,38}[a-z0-9]$/;

export const MAX_PAYLOAD_EVAL_BYTES = 8192;

export const DEFAULT_PAYLOAD_EVAL = `{
  "text": ctx.event.type + " " + ctx.event.subject
}`;

export const payloadEvalError = (exp: string) => {
  if (!exp.trim()) return "Write an expression that returns a map";
  if (new TextEncoder().encode(exp).length > MAX_PAYLOAD_EVAL_BYTES)
    return "Use 8 KiB at most";
  return undefined;
};
