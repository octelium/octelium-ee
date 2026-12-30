import { formatCount } from "@/utils/format";

const UPPER_CASE_WORDS = new Set([
  "opa",
  "json",
  "api",
  "cpu",
  "dns",
  "http",
  "ip",
  "llm",
  "mcp",
  "oidc",
  "quic",
  "saml",
  "ssh",
  "tcp",
  "tls",
  "totp",
  "tpm",
  "fido",
  "udp",
]);

const LABELS: Record<string, string> = {
  NO_POLICY_MATCH: "No Policy allowed it",
  POLICY_MATCH: "Denied by a Policy",
  SCOPE_UNAUTHORIZED: "Outside the Session scope",
  STEP_UP_REQUIRED: "Step-up authentication required",
  STEP_UP_UNSUPPORTED: "Step-up authentication not supported",
  AUTHENTICATOR_AUTHENTICATION_REQUIRED: "Authenticator required",
  AUTHENTICATOR_REGISTRATION_REQUIRED: "Authenticator registration required",
  SESSION_CLIENT_TYPE_INVALID: "Client type not allowed",
  UNAUTHENTICATED: "Not signed in",
  AUTHORIZATION_UNAVAILABLE: "Authorization unavailable",
  AUTHORIZATION_ERROR: "Authorization failed",
  POST_AUTHORIZE: "Post-authorization rule",
  UNKNOWN_REASON: "Unknown reason",
  WIREGUARD: "WireGuard",
  QUICV0: "QUIC",
  CLIENTLESS: "Clientless",
  GITHUB: "GitHub",
  OAUTH2: "OAuth2",
  AUTH_TOKEN: "Authentication token",
  OIDC_IDENTITY_TOKEN: "OIDC identity token",
  NONE: "No error",
  OK: "OK",
  ERROR_ALLOWED: "Failed, request allowed",
  ERROR_DENIED: "Failed, request refused",
  RESPONDED: "Answered by the Plugin",
  EXT_PROC: "External processor",
  OTHER_REASONS: "Other reasons",
  HANDSHAKE: "Failed handshake",
  BODY_BUDGET: "Too many large requests",
  LOG_STORE: "LogStore",
  METRIC_STORE: "MetricStore",
  AWS_S3: "AWS S3",
  AZURE_DATA_EXPLORER: "Azure Data Explorer",
  AZURE_MONITOR: "Azure Monitor",
  CLICKHOUSE: "ClickHouse",
  INFLUXDB: "InfluxDB",
  LOGZIO: "Logz.io",
  OTLP: "OTLP",
  OTLP_HTTP: "OTLP over HTTP",
  SUMO_LOGIC: "Sumo Logic",
  COUNT_LIMIT: "Too many records",
  STORAGE_PRESSURE: "Storage is full",
  INLINE_CONFIG_IGNORED: "The inline configuration is not used",
  EXPORTER_IGNORED: "A CollectorExporter is not used",
  INTERNAL_ONLY: "No CollectorExporter is used",
  MEMORY_QUEUE: "Records are queued in memory only",
  PROTECTED: "Protected User",
  ALREADY_RESPONDED: "Already responded",
  CROWDSTRIKE: "CrowdStrike",
  SENTINELONE: "SentinelOne",
  MICROSOFT_INTUNE: "Microsoft Intune",
  JAMF_PRO: "Jamf Pro",
  ONEPASSWORD: "1Password",
  FLEETDM: "Fleet",
  receive: "Received",
  transmit: "Sent",
  other: "Other",
};

export const humanizeValue = (value: string): string => {
  if (value === "") return "Not set";
  if (LABELS[value]) return LABELS[value];
  if (!/^[A-Z][A-Z0-9_]*$/.test(value)) return value;
  return value
    .toLowerCase()
    .split("_")
    .map((word) => (UPPER_CASE_WORDS.has(word) ? word.toUpperCase() : word))
    .join(" ")
    .replace(/^./, (character) => character.toUpperCase());
};

const significant = (value: number, digits = 3) =>
  value.toLocaleString(undefined, { maximumSignificantDigits: digits });

export const formatSeconds = (value: number): string => {
  if (!Number.isFinite(value)) return "—";
  if (value === 0) return "0 s";
  if (value < 0.001) return `${significant(value * 1_000_000)} µs`;
  if (value < 1) return `${significant(value * 1_000)} ms`;
  if (value < 120) return `${significant(value)} s`;
  if (value < 7_200) return `${significant(value / 60, 2)} min`;
  if (value < 172_800) return `${significant(value / 3_600, 2)} h`;
  return `${Math.round(value / 86_400).toLocaleString()} d`;
};

export const formatBytes = (value: number): string => {
  if (!Number.isFinite(value)) return "—";
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let scaled = value;
  let index = 0;
  while (scaled >= 1024 && index < units.length - 1) {
    scaled /= 1024;
    index++;
  }
  return `${scaled.toLocaleString(undefined, {
    maximumFractionDigits: index === 0 || scaled >= 100 ? 0 : 1,
  })} ${units[index]}`;
};

export type MetricFormat =
  "count" | "seconds" | "bytes" | "bytesPerSecond" | "cores";

export const formatMetric = (value: number, format: MetricFormat): string => {
  switch (format) {
    case "seconds":
      return formatSeconds(value);
    case "bytes":
      return formatBytes(value);
    case "bytesPerSecond":
      return `${formatBytes(value)}/s`;
    case "cores":
      return value.toLocaleString(undefined, {
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
      });
    default:
      return value < 10_000
        ? Math.round(value).toLocaleString()
        : formatCount(value);
  }
};

const axisUnit = (largest: number, format: MetricFormat): number => {
  if (format === "bytes" || format === "bytesPerSecond") {
    return 1024 ** Math.max(Math.floor(Math.log2(largest) / 10), 0);
  }
  if (format === "seconds" && largest >= 120) {
    return largest < 5_400 ? 60 : largest < 172_800 ? 3_600 : 86_400;
  }
  return 1;
};

export const axisInterval = (
  largest: number,
  format: MetricFormat,
): number | undefined => {
  if (!Number.isFinite(largest) || largest <= 0) return undefined;
  const unit = axisUnit(largest, format);
  if (unit === 1) return undefined;
  const rough = largest / unit / 4;
  const magnitude = 10 ** Math.floor(Math.log10(rough));
  const step = [1, 2, 5, 10].find((item) => item * magnitude >= rough) ?? 10;
  return step * magnitude * unit;
};

export const formatShare = (value: number, total: number): string => {
  if (total <= 0) return "0%";
  const share = (value / total) * 100;
  if (share > 0 && share < 0.01) return "<0.01%";
  if (share > 99.99 && share < 100) return ">99.99%";
  return `${share.toLocaleString(undefined, {
    maximumFractionDigits: share < 1 || share > 99 ? 2 : 1,
  })}%`;
};

export const formatQuantile = (value: number) => `p${Math.round(value * 100)}`;
