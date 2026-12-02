import {
  SecretStore,
  SecretStore_Spec,
  SecretStore_Spec_AWSKeyManagementService,
  SecretStore_Spec_AzureKeyVault,
  SecretStore_Spec_GoogleCloudKeyManagementService,
  SecretStore_Spec_HashicorpVault,
  SecretStore_Spec_Kubernetes,
  SecretStore_Status_State,
  SecretStore_Status_Synchronization,
  SecretStore_Status_Synchronization_State,
  SecretStore_Status_Type,
} from "@/apis/enterprisev1/enterprisev1";
import type { Timestamp } from "@/apis/google/protobuf/timestamp";
import { getBackend, StoreKind } from "./backends";

export type Tone = "neutral" | "success" | "warning" | "danger" | "info";

export type StoreType = SecretStore_Spec["type"];

export const KIND_STATUS_TYPE: Record<StoreKind, SecretStore_Status_Type> = {
  kubernetes: SecretStore_Status_Type.KUBERNETES,
  hashicorpVault: SecretStore_Status_Type.TYPE_HASHICORP_VAULT,
  awsKeyManagementService: SecretStore_Status_Type.TYPE_AWS_KMS,
  googleCloudKeyManagementService: SecretStore_Status_Type.TYPE_GCP_KMS,
  azureKeyVault: SecretStore_Status_Type.TYPE_AZURE_KEY_VAULT,
};

export const getKindFromStatusType = (type?: SecretStore_Status_Type) =>
  (Object.keys(KIND_STATUS_TYPE) as StoreKind[]).find(
    (kind) => KIND_STATUS_TYPE[kind] === type,
  );

export const getTypeFilter = (kind: StoreKind) =>
  SecretStore_Status_Type[KIND_STATUS_TYPE[kind]];

export const getStoreKind = (item?: SecretStore): StoreKind | undefined =>
  item?.spec?.type.oneofKind;

export const getSecretStoreType = (item: SecretStore): string =>
  getBackend(getStoreKind(item))?.label ?? "Not configured";

export const createStoreType = (kind: StoreKind): StoreType => {
  switch (kind) {
    case "kubernetes":
      return {
        oneofKind: "kubernetes",
        kubernetes: SecretStore_Spec_Kubernetes.create(),
      };
    case "hashicorpVault":
      return {
        oneofKind: "hashicorpVault",
        hashicorpVault: SecretStore_Spec_HashicorpVault.create(),
      };
    case "awsKeyManagementService":
      return {
        oneofKind: "awsKeyManagementService",
        awsKeyManagementService:
          SecretStore_Spec_AWSKeyManagementService.create(),
      };
    case "azureKeyVault":
      return {
        oneofKind: "azureKeyVault",
        azureKeyVault: SecretStore_Spec_AzureKeyVault.create(),
      };
    case "googleCloudKeyManagementService":
      return {
        oneofKind: "googleCloudKeyManagementService",
        googleCloudKeyManagementService:
          SecretStore_Spec_GoogleCloudKeyManagementService.create(),
      };
  }
};

export const getSecretStoreState = (state?: SecretStore_Status_State) =>
  state === SecretStore_Status_State.OK
    ? { label: "Ready", tone: "success" as Tone }
    : state === SecretStore_Status_State.LOADING
      ? { label: "Loading", tone: "info" as Tone }
      : { label: "Unknown", tone: "neutral" as Tone };

export const getSecretStoreSyncState = (
  state?: SecretStore_Status_Synchronization_State,
) => {
  switch (state) {
    case SecretStore_Status_Synchronization_State.SYNC_REQUESTED:
      return { label: "Requested", tone: "info" as Tone };
    case SecretStore_Status_Synchronization_State.SYNCING:
      return { label: "Synchronizing", tone: "info" as Tone };
    case SecretStore_Status_Synchronization_State.SUCCESS:
      return { label: "Successful", tone: "success" as Tone };
    case SecretStore_Status_Synchronization_State.FAILED:
      return { label: "Failed", tone: "danger" as Tone };
    default:
      return { label: "Unknown", tone: "neutral" as Tone };
  }
};

export const isSyncRunning = (
  state?: SecretStore_Status_Synchronization_State,
) =>
  state === SecretStore_Status_Synchronization_State.SYNC_REQUESTED ||
  state === SecretStore_Status_Synchronization_State.SYNCING;

export const toMillis = (value?: Timestamp) =>
  value
    ? Number(value.seconds) * 1000 + Math.floor(value.nanos / 1e6)
    : undefined;

export const SYNC_SETTLE_MS = 10_000;

export type SyncHealthKey =
  "initial" | "synced" | "required" | "running" | "failed";

export interface SyncHealth {
  key: SyncHealthKey;
  tone: Tone;
  label: string;
  short: string;
  title: string;
  detail: string;
}

export const getSyncHealth = (item: SecretStore): SyncHealth => {
  const current = item.status?.synchronization;
  const kind = getStoreKind(item);
  const label = getBackend(kind)?.label ?? "the configured backend";

  if (isSyncRunning(current?.state)) {
    return {
      key: "running",
      tone: "info",
      label: "Synchronizing",
      short: "Running",
      title: "A synchronization is in progress.",
      detail: `The Cluster is wrapping every data encryption key with ${label}. Keep secretman running until it completes.`,
    };
  }

  if (current?.state === SecretStore_Status_Synchronization_State.FAILED) {
    return {
      key: "failed",
      tone: "danger",
      label: "Synchronization failed",
      short: "Failed",
      title: "The last synchronization failed.",
      detail: `Some keys may still be wrapped by the previous backend. Fix access to ${label} and synchronize again, or switch back to the previous backend and synchronize. Do not restart secretman before a synchronization succeeds.`,
    };
  }

  if (current?.state === SecretStore_Status_Synchronization_State.SUCCESS) {
    const updatedAt = toMillis(item.metadata?.updatedAt);
    const completedAt = toMillis(current.completedAt);
    if (updatedAt && completedAt && updatedAt - completedAt > SYNC_SETTLE_MS) {
      return {
        key: "required",
        tone: "warning",
        label: "Synchronization needed",
        short: "Needed",
        title: "This SecretStore changed after its last synchronization.",
        detail: `Synchronize now so that every data encryption key is wrapped by ${label}. Until then, secretman cannot restart if the backend or its key changed.`,
      };
    }
    return {
      key: "synced",
      tone: "success",
      label: "In sync",
      short: "In sync",
      title: `Every data encryption key is wrapped by ${label}.`,
      detail: "The last synchronization succeeded after the latest change.",
    };
  }

  if (!kind || kind === "kubernetes") {
    return {
      key: "initial",
      tone: "neutral",
      label: "Initial key",
      short: "Initial key",
      title: "The Cluster uses the key created at installation.",
      detail:
        "No synchronization is needed until you switch to another backend.",
    };
  }

  return {
    key: "required",
    tone: "warning",
    label: "Synchronization needed",
    short: "Needed",
    title: "This SecretStore has never been synchronized.",
    detail: `The data encryption keys are still wrapped by the initial Kubernetes key. Synchronize now to wrap them with ${label}. Until then, secretman cannot restart.`,
  };
};

const syncTime = (entry: SecretStore_Status_Synchronization) =>
  toMillis(entry.completedAt ?? entry.createdAt) ?? 0;

const isSameSync = (
  a: SecretStore_Status_Synchronization,
  b: SecretStore_Status_Synchronization,
) =>
  a.state === b.state &&
  toMillis(a.createdAt) === toMillis(b.createdAt) &&
  toMillis(a.completedAt) === toMillis(b.completedAt);

export const getSyncHistory = (item: SecretStore) => {
  const current = item.status?.synchronization;
  const previous = item.status?.lastSynchronizations ?? [];
  return current && !previous.some((entry) => isSameSync(entry, current))
    ? [current, ...previous]
    : previous;
};

export const getSecretStorePresentation = (item: SecretStore) => {
  const kind = getStoreKind(item);
  const currentSync = item.status?.synchronization;
  const history = getSyncHistory(item);
  const lastSuccessfulSync = history
    .filter(
      (entry) =>
        entry.state === SecretStore_Status_Synchronization_State.SUCCESS,
    )
    .sort((a, b) => syncTime(b) - syncTime(a))[0];

  return {
    kind,
    backend: getBackend(kind),
    type: getSecretStoreType(item),
    runtimeKind: getKindFromStatusType(item.status?.type),
    runtimeState: getSecretStoreState(item.status?.state),
    currentSync,
    history,
    failures: history.filter(
      (entry) =>
        entry.state === SecretStore_Status_Synchronization_State.FAILED,
    ).length,
    lastSuccessfulSync,
    syncState: getSecretStoreSyncState(currentSync?.state),
    health: getSyncHealth(item),
  };
};

export const getKeyReference = (item: SecretStore): string | undefined => {
  const type = item.spec?.type;
  switch (type?.oneofKind) {
    case "kubernetes":
      return "octelium/sys-init-kek";
    case "hashicorpVault":
      return type.hashicorpVault.key
        ? `${getVaultMount(type.hashicorpVault.transitMount, "transit")}/keys/${type.hashicorpVault.key}`
        : undefined;
    case "awsKeyManagementService":
      return type.awsKeyManagementService.keyID || undefined;
    case "googleCloudKeyManagementService": {
      const gcp = type.googleCloudKeyManagementService;
      return gcp.project && gcp.location && gcp.keyRing && gcp.key
        ? `projects/${gcp.project}/locations/${gcp.location}/keyRings/${gcp.keyRing}/cryptoKeys/${gcp.key}`
        : undefined;
    }
    case "azureKeyVault":
      return type.azureKeyVault.vaultURL && type.azureKeyVault.key
        ? `${type.azureKeyVault.vaultURL.replace(/\/+$/, "")}/keys/${type.azureKeyVault.key}`
        : undefined;
    default:
      return undefined;
  }
};

export const getKeyLabel = (item: SecretStore): string | undefined => {
  const type = item.spec?.type;
  switch (type?.oneofKind) {
    case "kubernetes":
      return "sys-init-kek";
    case "hashicorpVault":
      return type.hashicorpVault.key || undefined;
    case "awsKeyManagementService": {
      const keyID = type.awsKeyManagementService.keyID;
      return AWS_KMS_ARN_PATTERN.test(keyID)
        ? keyID.split(":").slice(5).join(":")
        : keyID || undefined;
    }
    case "googleCloudKeyManagementService": {
      const gcp = type.googleCloudKeyManagementService;
      return gcp.keyRing && gcp.key ? `${gcp.keyRing}/${gcp.key}` : undefined;
    }
    case "azureKeyVault": {
      const azure = type.azureKeyVault;
      if (!azure.key) return undefined;
      try {
        return `${new URL(azure.vaultURL).hostname.split(".")[0]}/${azure.key}`;
      } catch {
        return azure.key;
      }
    }
    default:
      return undefined;
  }
};

export const getAWSPartition = (region?: string) =>
  region?.startsWith("cn-")
    ? { partition: "aws-cn", domain: "amazonaws.com.cn" }
    : region?.startsWith("us-gov-")
      ? { partition: "aws-us-gov", domain: "amazonaws.com" }
      : { partition: "aws", domain: "amazonaws.com" };

export const getEndpoint = (item: SecretStore): string | undefined => {
  const type = item.spec?.type;
  switch (type?.oneofKind) {
    case "hashicorpVault":
      return type.hashicorpVault.address || undefined;
    case "awsKeyManagementService": {
      const region = type.awsKeyManagementService.region;
      return region
        ? `kms.${region}.${getAWSPartition(region).domain}`
        : undefined;
    }
    case "googleCloudKeyManagementService":
      return type.googleCloudKeyManagementService.location
        ? `cloudkms.googleapis.com · ${type.googleCloudKeyManagementService.location}`
        : undefined;
    case "azureKeyVault":
      return type.azureKeyVault.vaultURL || undefined;
    default:
      return undefined;
  }
};

const MAX_FIELD_BYTES = 512;

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const httpURLError = (value: string, opts?: { httpsOnly?: boolean }) => {
  try {
    const url = new URL(value);
    if (!url.host || (url.protocol !== "https:" && url.protocol !== "http:"))
      return "Enter a full http:// or https:// URL";
    if (opts?.httpsOnly && url.protocol !== "https:")
      return "Use an https:// URL";
    return undefined;
  } catch {
    return "Enter a full http:// or https:// URL";
  }
};

export const AWS_REGION_PATTERN = /^[a-z]+(-[a-z]+)+-\d+$/;
export const AWS_KMS_ARN_PATTERN =
  /^arn:aws[a-z-]*:kms:([a-z0-9-]+):\d{12}:(key|alias)\/.+$/;
export const AWS_KMS_KEY_ID_PATTERN =
  /^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|mrk-[0-9a-f]{32})$/i;
export const AWS_KMS_ALIAS_PATTERN = /^alias\/[A-Za-z0-9/_-]{1,250}$/;
export const AWS_ROLE_ARN_PATTERN = /^arn:aws[a-z-]*:iam::\d{12}:role\/\S+$/;
export const GCP_NAME_PATTERN = /^[A-Za-z0-9_-]{1,63}$/;
export const GCP_PROJECT_ID_PATTERN = /^[a-z][a-z0-9-]{4,28}[a-z0-9]$/;
export const GCP_LOCATION_PATTERN = /^[a-z][a-z0-9-]*[a-z0-9]$/;
export const AZURE_KEY_PATTERN = /^[0-9A-Za-z-]{1,127}$/;

export const GCP_KEY_NAME_PATTERN =
  /^projects\/([^/]+)\/locations\/([^/]+)\/keyRings\/([^/]+)\/cryptoKeys\/([^/]+?)(\/cryptoKeyVersions\/\d+)?$/;
export const AZURE_KEY_ID_PATTERN =
  /^(https:\/\/[^/]+)\/keys\/([^/]+)(\/[^/]*)?\/?$/;
export const AZURE_VAULT_URL_PATTERN = /^https:\/\/[^/?#@:]+\/?$/;
export const VAULT_NAME_PATTERN = /^\w([\w.-]*\w)?$/;
export const MAX_VAULT_TRUSTED_CAS = 16;

const VAULT_RESERVED_NAMESPACES = [
  "root",
  "sys",
  "audit",
  "auth",
  "cubbyhole",
  "identity",
];
const PEM_CERTIFICATE_PATTERN =
  /-----BEGIN CERTIFICATE-----[\s\S]*?-----END CERTIFICATE-----/g;
const PEM_CERTIFICATE_BODY_PATTERN =
  /^-----BEGIN CERTIFICATE-----\s+[A-Za-z0-9+/=\s]+-----END CERTIFICATE-----$/;

export const getVaultMount = (value: string | undefined, defaultValue: string) =>
  (value ?? "").trim().replace(/^\/+|\/+$/g, "") || defaultValue;

export const splitTrustedCAs = (value: string) => {
  const certificates = value.match(PEM_CERTIFICATE_PATTERN) ?? [];
  const rest = value.replace(PEM_CERTIFICATE_PATTERN, "").trim();
  return rest ? [...certificates, rest] : certificates;
};

export const trimSpec = (spec: SecretStore_Spec) => {
  const ret = SecretStore_Spec.clone(spec);
  const type = ret.type as { oneofKind?: string; [key: string]: unknown };
  const config = type.oneofKind ? type[type.oneofKind] : undefined;
  if (config && typeof config === "object") {
    for (const [key, value] of Object.entries(config)) {
      if (typeof value === "string")
        (config as Record<string, unknown>)[key] = value.trim();
    }
  }
  return ret;
};

export type FieldIssue = { field: string; label: string; message: string };

export const getSpecIssues = (type: StoreType): FieldIssue[] => {
  const issues: FieldIssue[] = [];
  const check = (
    field: string,
    label: string,
    value: string,
    validate?: (value: string) => string | undefined,
    required = true,
  ) => {
    const trimmed = value.trim();
    if (!trimmed) {
      if (required) issues.push({ field, label, message: `Enter the ${label}` });
      return;
    }
    if (new TextEncoder().encode(value).length > MAX_FIELD_BYTES) {
      issues.push({ field, label, message: `The ${label} is too long` });
      return;
    }
    const message = validate?.(trimmed);
    if (message) issues.push({ field, label, message });
  };

  switch (type.oneofKind) {
    case "hashicorpVault": {
      const spec = SecretStore_Spec_HashicorpVault.create(type.hashicorpVault);
      check("address", "Vault address", spec.address, (value) =>
        httpURLError(value) ??
        (/[?#]/.test(value) || /^[a-z]+:\/\/[^/]*@/i.test(value)
          ? "Enter the URL of the Vault server only, e.g. https://vault.example.com:8200"
          : undefined),
      );
      check("role", "Kubernetes auth role", spec.role, (value) =>
        VAULT_NAME_PATTERN.test(value)
          ? undefined
          : "Enter the role name only, using letters, digits, dashes, dots and underscores",
      );
      check("key", "Transit key", spec.key, (value) =>
        value.includes("/")
          ? "Enter the key name only, e.g. octelium-kek, not its path"
          : VAULT_NAME_PATTERN.test(value)
            ? undefined
            : "Use letters, digits, dashes, dots and underscores, starting and ending with a letter or digit",
      );
      check(
        "namespace",
        "namespace",
        spec.namespace,
        (value) =>
          value
            .replace(/\/$/, "")
            .split("/")
            .every(
              (segment) =>
                segment !== "" &&
                segment !== "." &&
                segment !== ".." &&
                !VAULT_RESERVED_NAMESPACES.includes(segment) &&
                !/\s/.test(segment) &&
                ![...segment].some((c) => c < " " || c === "\u007f"),
            )
            ? undefined
            : "Enter a namespace path such as admin or admin/team, or leave it empty for the root namespace",
        false,
      );
      const mount = (value: string) =>
        value
          .replace(/^\/+|\/+$/g, "")
          .split("/")
          .every((segment) => segment !== "" && segment !== "." && segment !== "..")
          ? undefined
          : "Enter a mount path such as kubernetes or security/transit";
      check("authMount", "auth mount", spec.authMount, mount, false);
      check("transitMount", "Transit mount", spec.transitMount, mount, false);
      if (spec.trustedCAs.length > MAX_VAULT_TRUSTED_CAS) {
        issues.push({
          field: "trustedCAs",
          label: "trusted CA certificates",
          message: `Add at most ${MAX_VAULT_TRUSTED_CAS} CA certificates`,
        });
      } else if (
        spec.trustedCAs.some((ca) => !PEM_CERTIFICATE_BODY_PATTERN.test(ca.trim()))
      ) {
        issues.push({
          field: "trustedCAs",
          label: "trusted CA certificates",
          message: "Paste PEM-encoded CA certificates only",
        });
      }
      break;
    }
    case "awsKeyManagementService": {
      const spec = type.awsKeyManagementService;
      check("keyID", "KMS key", spec.keyID, (value) => {
        let resource = value;
        if (value.startsWith("arn:")) {
          const match = AWS_KMS_ARN_PATTERN.exec(value);
          if (!match) return "Enter a KMS key or alias ARN";
          if (
            spec.region.trim() &&
            AWS_REGION_PATTERN.test(spec.region.trim()) &&
            match[1] !== spec.region.trim()
          )
            return `This key is in ${match[1]}, not in ${spec.region.trim()}`;
          resource = value.split(":").slice(5).join(":");
          if (resource.startsWith("key/"))
            return AWS_KMS_KEY_ID_PATTERN.test(resource.slice(4))
              ? undefined
              : "Enter a KMS key or alias ARN";
        }
        if (resource.startsWith("alias/aws/"))
          return "AWS managed keys can't be used: create a customer managed key";
        if (resource.startsWith("alias/"))
          return AWS_KMS_ALIAS_PATTERN.test(resource)
            ? undefined
            : "Enter an alias such as alias/octelium-kek";
        return AWS_KMS_KEY_ID_PATTERN.test(value)
          ? undefined
          : "Enter a key ID, a key ARN or an alias such as alias/octelium-kek";
      });
      check("region", "Region", spec.region, (value) =>
        AWS_REGION_PATTERN.test(value)
          ? undefined
          : "Enter a Region code such as us-east-1",
      );
      check(
        "roleARN",
        "role ARN",
        spec.roleARN,
        (value) =>
          AWS_ROLE_ARN_PATTERN.test(value)
            ? undefined
            : "Enter an IAM role ARN such as arn:aws:iam::111122223333:role/octelium-secretman",
        false,
      );
      break;
    }
    case "googleCloudKeyManagementService": {
      const spec = type.googleCloudKeyManagementService;
      const noPath = (value: string) =>
        /[/\s]/.test(value) ? "Enter the ID only, not a path" : undefined;
      check("project", "project ID", spec.project, (value) =>
        noPath(value) ??
        (GCP_PROJECT_ID_PATTERN.test(value)
          ? undefined
          : "Enter the project ID, such as my-project, not its number or name"),
      );
      check("location", "location", spec.location, (value) =>
        noPath(value) ??
        (GCP_LOCATION_PATTERN.test(value)
          ? undefined
          : "Enter a location such as global or europe-west1"),
      );
      const name = (value: string) =>
        noPath(value) ??
        (GCP_NAME_PATTERN.test(value)
          ? undefined
          : "Use letters, digits, dashes and underscores only");
      check("keyRing", "key ring", spec.keyRing, name);
      check("key", "key", spec.key, name);
      break;
    }
    case "azureKeyVault": {
      const spec = type.azureKeyVault;
      check("clientID", "client ID", spec.clientID, (value) =>
        UUID_PATTERN.test(value)
          ? undefined
          : "Enter the identity's client ID, a GUID",
      );
      check("tenantID", "tenant ID", spec.tenantID, (value) =>
        UUID_PATTERN.test(value) || /^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$/.test(value)
          ? undefined
          : "Enter the directory (tenant) ID, a GUID",
      );
      check("vaultURL", "vault URL", spec.vaultURL, (value) =>
        httpURLError(value, { httpsOnly: true }) ??
        (AZURE_VAULT_URL_PATTERN.test(value)
          ? undefined
          : "Enter the vault URL only, e.g. https://my-vault.vault.azure.net"),
      );
      check("key", "key name", spec.key, (value) =>
        AZURE_KEY_PATTERN.test(value)
          ? undefined
          : "Use letters, digits and dashes only",
      );
      break;
    }
  }

  return issues;
};

export const isConfigured = (type?: StoreType) =>
  !!type?.oneofKind && getSpecIssues(type).length === 0;
