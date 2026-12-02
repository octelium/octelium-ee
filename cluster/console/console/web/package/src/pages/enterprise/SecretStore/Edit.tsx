import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import {
  ActionConfirmModal,
  OverviewNotice,
} from "@/components/ResourceLayout/overview";
import { useContextResource } from "@/components/ResourceLayout/utils";
import { twMerge } from "@/lib/utils";
import { FormSection, Grid } from "@/pages/enterprise/CollectorExporter/fields";
import { useFormIssues } from "@/utils/forms";
import { Autocomplete, Textarea, TextInput } from "@mantine/core";
import {
  ArrowLeftRight,
  ArrowRight,
  Check,
  KeyRound,
  OctagonAlert,
  RefreshCw,
  ShieldAlert,
} from "lucide-react";
import * as React from "react";
import { BACKENDS, BackendTile, getBackend, StoreKind } from "./backends";
import {
  AZURE_KEY_ID_PATTERN,
  createStoreType,
  GCP_KEY_NAME_PATTERN,
  getSpecIssues,
  getStoreKind,
  splitTrustedCAs,
  StoreType,
} from "./state";

const AWS_REGIONS = [
  "us-east-1",
  "us-east-2",
  "us-west-1",
  "us-west-2",
  "ca-central-1",
  "sa-east-1",
  "eu-west-1",
  "eu-west-2",
  "eu-west-3",
  "eu-central-1",
  "eu-central-2",
  "eu-north-1",
  "eu-south-1",
  "eu-south-2",
  "me-south-1",
  "me-central-1",
  "il-central-1",
  "af-south-1",
  "ap-south-1",
  "ap-south-2",
  "ap-east-1",
  "ap-southeast-1",
  "ap-southeast-2",
  "ap-southeast-3",
  "ap-southeast-4",
  "ap-northeast-1",
  "ap-northeast-2",
  "ap-northeast-3",
];

const GCP_LOCATIONS = [
  "global",
  "us",
  "europe",
  "asia",
  "us-central1",
  "us-east1",
  "us-east4",
  "us-west1",
  "europe-west1",
  "europe-west2",
  "europe-west3",
  "europe-west4",
  "asia-east1",
  "asia-northeast1",
  "asia-southeast1",
  "australia-southeast1",
];

const READY: Record<StoreKind, string> = {
  kubernetes:
    "The sys-init-kek Kubernetes Secret still exists in the octelium namespace.",
  hashicorpVault:
    "The Transit key exists and an auth role for the audience vault gives secretman a policy that can use it.",
  awsKeyManagementService:
    "The KMS key exists and the IAM role allowed to use it trusts every Region's cluster.",
  googleCloudKeyManagementService:
    "Workload Identity Federation for GKE is on and secretman's principal can use the key.",
  azureKeyVault:
    "The managed identity can use the key and trusts the OIDC issuer of every Region's cluster.",
};

const cloneForEdit = (item: EnterpriseP.SecretStore) => {
  const next = EnterpriseP.SecretStore.clone(item);
  if (!next.spec) next.spec = EnterpriseP.SecretStore_Spec.create();
  if (!next.spec.type.oneofKind) next.spec.type = createStoreType("kubernetes");
  return next;
};

const useSavedStore = (item: EnterpriseP.SecretStore) => {
  const ctx = useContextResource();
  const [initial] = React.useState(item);
  return ctx?.data?.kind === "SecretStore"
    ? (ctx.data as EnterpriseP.SecretStore)
    : initial;
};

const initEdit = (item: EnterpriseP.SecretStore) => {
  const req = cloneForEdit(item);
  const configurations: Partial<Record<StoreKind, StoreType>> = {
    [req.spec!.type.oneofKind as StoreKind]: structuredClone(req.spec!.type),
  };
  return { req, configurations };
};

const Badge = (props: {
  tone: "success" | "warning";
  children: React.ReactNode;
}) => (
  <span
    className={twMerge(
      "rounded-full border px-1.5 text-[10px] font-semibold leading-4",
      props.tone === "success"
        ? "border-emerald-200 bg-emerald-50 text-emerald-700"
        : "border-amber-200 bg-amber-50 text-amber-700",
    )}
  >
    {props.children}
  </span>
);

const BackendPicker = (props: {
  value: StoreKind;
  saved?: StoreKind;
  onChange: (kind: StoreKind) => void;
}) => (
  <section className="flex min-w-0 flex-col gap-2.5">
    <div>
      <h3
        id="secretstore-backend"
        className="text-body font-semibold text-slate-900"
      >
        Backend
      </h3>
      <p className="text-xs font-normal text-slate-500">
        Where the key that wraps the Cluster&apos;s data encryption keys
        lives.
      </p>
    </div>
    <div
      role="radiogroup"
      aria-labelledby="secretstore-backend"
      className="grid grid-cols-1 gap-2 @lg:grid-cols-2 @4xl:grid-cols-3"
    >
      {BACKENDS.map((backend) => {
        const active = backend.kind === props.value;
        return (
          <button
            key={backend.kind}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => !active && props.onChange(backend.kind)}
            className={twMerge(
              "flex min-w-0 cursor-pointer items-start gap-3 rounded-xl border bg-white px-3 py-2.5 text-left outline-none transition-[border-color,box-shadow] duration-150 focus-visible:ring-2 focus-visible:ring-slate-400",
              active
                ? "border-slate-800 shadow-sm ring-1 ring-slate-800"
                : "border-slate-200 hover:border-slate-300",
            )}
          >
            <BackendTile kind={backend.kind} />
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="flex min-w-0 flex-wrap items-center gap-1.5">
                <span className="text-body font-semibold text-slate-900">
                  {backend.label}
                </span>
                {backend.kind === props.saved && (
                  <Badge tone="success">Current</Badge>
                )}
                {!backend.production && (
                  <Badge tone="warning">Not for production</Badge>
                )}
              </span>
              <span className="text-xs font-normal leading-5 text-slate-500">
                {backend.description}
              </span>
            </span>
            <span
              aria-hidden="true"
              className={twMerge(
                "mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full border",
                active
                  ? "border-slate-800 bg-slate-800 text-white"
                  : "border-slate-300",
              )}
            >
              {active && <Check size={10} strokeWidth={3} />}
            </span>
          </button>
        );
      })}
    </div>
  </section>
);

const SwitchPath = (props: { from?: StoreKind; to: StoreKind }) => (
  <div className="flex min-w-0 flex-wrap items-center gap-2">
    {props.from && (
      <span className="inline-flex min-w-0 items-center gap-1.5 text-xs font-semibold text-slate-700">
        <BackendTile kind={props.from} size="sm" />
        {getBackend(props.from)?.label}
      </span>
    )}
    <ArrowRight size={14} strokeWidth={2.4} className="shrink-0 text-slate-400" />
    <span className="inline-flex min-w-0 items-center gap-1.5 text-xs font-semibold text-slate-900">
      <BackendTile kind={props.to} size="sm" />
      {getBackend(props.to)?.label}
    </span>
  </div>
);

const SwitchNotice = (props: { from?: StoreKind; to: StoreKind }) => (
  <section
    role="status"
    aria-label="Backend switch"
    className="flex min-w-0 flex-col gap-2.5 rounded-xl border border-amber-200 bg-amber-50/70 px-4 py-3"
  >
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
      <span className="text-body font-semibold text-amber-800">
        Saving switches the backend
      </span>
      <SwitchPath from={props.from} to={props.to} />
    </div>
    <ol className="flex list-decimal flex-col gap-1 pl-5 text-xs leading-5 text-slate-700">
      <li>Save. The keys stay wrapped by {getBackend(props.from)?.label ?? "the current backend"} for now.</li>
      <li>
        Select <strong className="font-semibold">Synchronize now</strong> on
        the Overview and wait until it shows Successful.
      </li>
      <li>
        Keep secretman running until then: after a restart it could not
        unwrap the keys with the new backend.
      </li>
    </ol>
  </section>
);

const fieldError = (
  issues: ReturnType<typeof getSpecIssues>,
  field: string,
  value: string,
) =>
  value.trim()
    ? issues.find((issue) => issue.field === field)?.message
    : undefined;

const TrustedCAsInput = (props: {
  value: string[];
  issues: ReturnType<typeof getSpecIssues>;
  onChange: (value: string[]) => void;
}) => {
  const joined = props.value.join("\n");
  const [text, setText] = React.useState(joined);
  const shown = splitTrustedCAs(text).join("\n") === joined ? text : joined;

  return (
    <Textarea
      label="Trusted CA certificates"
      description="Optional. The PEM certificates of the CAs that issued Vault's certificate when it is not publicly trusted. They replace the system's trusted CAs."
      placeholder="-----BEGIN CERTIFICATE-----"
      autosize
      minRows={2}
      maxRows={8}
      className="@xl:col-span-2"
      styles={{
        input: {
          fontFamily: "var(--mantine-font-family-monospace)",
          fontSize: "12px",
        },
      }}
      value={shown}
      error={fieldError(props.issues, "trustedCAs", shown)}
      onChange={(event) => {
        setText(event.currentTarget.value);
        props.onChange(splitTrustedCAs(event.currentTarget.value));
      }}
    />
  );
};

const Edit = (props: {
  item: EnterpriseP.SecretStore;
  onUpdate: (item: EnterpriseP.SecretStore) => void;
}) => {
  const saved = useSavedStore(props.item);
  const savedKind = getStoreKind(saved);
  const [edit, setEdit] = React.useState(() => initEdit(props.item));
  const [pending, setPending] = React.useState<StoreKind>();
  const [confirming, setConfirming] = React.useState(false);

  const req = edit.req;
  const type = req.spec!.type;
  const kind = type.oneofKind as StoreKind;
  const backend = getBackend(kind)!;
  const issues = getSpecIssues(type);
  useFormIssues(issues.map((issue) => issue.message));

  const update = (fn: (spec: EnterpriseP.SecretStore_Spec) => void) => {
    const next = EnterpriseP.SecretStore.clone(req);
    fn(next.spec!);
    setEdit({
      req: next,
      configurations: {
        ...edit.configurations,
        [next.spec!.type.oneofKind as StoreKind]: structuredClone(
          next.spec!.type,
        ),
      },
    });
    props.onUpdate(EnterpriseP.SecretStore.clone(next));
  };

  const applySwitch = (next: StoreKind) =>
    update((spec) => {
      spec.type = structuredClone(
        edit.configurations[next] ?? createStoreType(next),
      );
    });

  const requestSwitch = (next: StoreKind) => {
    if (next === kind) return;
    if (savedKind && next !== savedKind) {
      setPending(next);
      setConfirming(true);
    } else {
      applySwitch(next);
    }
  };

  const configChanged =
    kind === savedKind &&
    JSON.stringify(EnterpriseP.SecretStore_Spec.toJson(req.spec!)) !==
      JSON.stringify(
        EnterpriseP.SecretStore_Spec.toJson(
          saved.spec ?? EnterpriseP.SecretStore_Spec.create(),
        ),
      );

  const text = (
    field: string,
    value: string,
    set: (value: string) => void,
  ) => ({
    value,
    error: fieldError(issues, field, value),
    onChange: (event: React.ChangeEvent<HTMLInputElement>) =>
      set(event.currentTarget.value),
  });

  const splitGCPKeyName = (value: string) => {
    const match = GCP_KEY_NAME_PATTERN.exec(value.trim());
    if (!match) return false;
    update((spec) => {
      if (spec.type.oneofKind !== "googleCloudKeyManagementService") return;
      const gcp = spec.type.googleCloudKeyManagementService;
      [gcp.project, gcp.location, gcp.keyRing, gcp.key] = match.slice(1, 5);
    });
    return true;
  };

  return (
    <div className="@container flex min-w-0 flex-col gap-5">
      <BackendPicker value={kind} saved={savedKind} onChange={requestSwitch} />

      {savedKind && kind !== savedKind && (
        <SwitchNotice from={savedKind} to={kind} />
      )}
      {configChanged && (
        <OverviewNotice tone="info" icon={RefreshCw} title="Synchronize after saving.">
          A synchronization wraps every data encryption key with the changed
          {" "}key. Keep secretman running until it succeeds.
        </OverviewNotice>
      )}

      {type.oneofKind === "kubernetes" && (
        <FormSection
          icon={KeyRound}
          title="Kubernetes"
          description="Nothing to configure: the key was created at installation."
        >
          <p className="text-xs leading-5 text-slate-600">
            The key is the <code className="font-mono">sys-init-kek</code>{" "}
            Kubernetes Secret of the <code className="font-mono">octelium</code>{" "}
            namespace, mounted into secretman.
          </p>
          <OverviewNotice tone="warning" icon={ShieldAlert} title="Not recommended for production.">
            Anyone who can read that Kubernetes Secret and the database can
            decrypt every Octelium Secret. The Setup guide compares the
            external backends.
          </OverviewNotice>
        </FormSection>
      )}

      {type.oneofKind === "hashicorpVault" && (
        <FormSection
          icon={KeyRound}
          title="HashiCorp Vault"
          description="secretman signs in with Vault's Kubernetes or JWT auth method and uses a Transit key."
        >
          <Grid>
            <TextInput
              withAsterisk
              type="url"
              label="Vault address"
              description={
                type.hashicorpVault.address.trim().startsWith("http://")
                  ? "http:// sends the tokens and the keys unencrypted. Use it only on a network you protect, e.g. with network policies."
                  : "Reachable from the control-plane nodes of every Region."
              }
              placeholder="https://vault.example.com:8200"
              className="@xl:col-span-2"
              {...text("address", type.hashicorpVault.address, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "hashicorpVault")
                    spec.type.hashicorpVault.address = value;
                }),
              )}
            />
            <TextInput
              withAsterisk
              label="Kubernetes auth role"
              description="The role of the auth mount below, bound to octelium/octeliumee-secretman and the audience vault."
              placeholder="octelium-secretman"
              {...text("role", type.hashicorpVault.role, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "hashicorpVault")
                    spec.type.hashicorpVault.role = value;
                }),
              )}
            />
            <TextInput
              withAsterisk
              label="Transit key"
              description="The key name under the Transit mount's keys/."
              placeholder="octelium-kek"
              {...text("key", type.hashicorpVault.key, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "hashicorpVault")
                    spec.type.hashicorpVault.key = value;
                }),
              )}
            />
            <TextInput
              label="Auth mount"
              description="Optional. The path of the Kubernetes auth method, or of a JWT auth method for several Regions."
              placeholder="kubernetes"
              {...text("authMount", type.hashicorpVault.authMount, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "hashicorpVault")
                    spec.type.hashicorpVault.authMount = value;
                }),
              )}
            />
            <TextInput
              label="Transit mount"
              description="Optional. The path of the Transit secrets engine."
              placeholder="transit"
              {...text("transitMount", type.hashicorpVault.transitMount, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "hashicorpVault")
                    spec.type.hashicorpVault.transitMount = value;
                }),
              )}
            />
            <TextInput
              label="Namespace"
              description="Optional. Vault Enterprise or HCP Vault Dedicated only, e.g. admin. Empty means the root namespace."
              placeholder="admin"
              className="@xl:col-span-2"
              {...text("namespace", type.hashicorpVault.namespace, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "hashicorpVault")
                    spec.type.hashicorpVault.namespace = value;
                }),
              )}
            />
            <TrustedCAsInput
              value={type.hashicorpVault.trustedCAs}
              issues={issues}
              onChange={(value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "hashicorpVault")
                    spec.type.hashicorpVault.trustedCAs = value;
                })
              }
            />
          </Grid>
        </FormSection>
      )}

      {type.oneofKind === "awsKeyManagementService" && (
        <FormSection
          icon={KeyRound}
          title="AWS KMS"
          description="A symmetric encryption KMS key. secretman assumes the role below, or uses EKS Pod Identity when it is empty."
        >
          <Grid>
            <TextInput
              withAsterisk
              label="Key ID"
              description="A key ID, key ARN, alias name or alias ARN. Use an ARN for a key in another AWS account."
              placeholder="alias/octelium-kek"
              className="@xl:col-span-2"
              {...text("keyID", type.awsKeyManagementService.keyID, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "awsKeyManagementService")
                    spec.type.awsKeyManagementService.keyID = value;
                }),
              )}
            />
            <Autocomplete
              withAsterisk
              label="Region"
              description="The AWS Region of the key."
              placeholder="us-east-1"
              data={AWS_REGIONS}
              value={type.awsKeyManagementService.region}
              error={fieldError(
                issues,
                "region",
                type.awsKeyManagementService.region,
              )}
              onChange={(value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "awsKeyManagementService")
                    spec.type.awsKeyManagementService.region = value;
                })
              }
            />
            <TextInput
              label="Role ARN"
              description="Optional. secretman assumes it with its own service account token. Leave it empty for EKS Pod Identity."
              placeholder="arn:aws:iam::111122223333:role/octelium-secretman"
              {...text("roleARN", type.awsKeyManagementService.roleARN, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "awsKeyManagementService")
                    spec.type.awsKeyManagementService.roleARN = value;
                }),
              )}
            />
          </Grid>
        </FormSection>
      )}

      {type.oneofKind === "googleCloudKeyManagementService" && (
        <FormSection
          icon={KeyRound}
          title="Google Cloud KMS"
          description="A symmetric encryption key. secretman uses Workload Identity Federation for GKE."
        >
          <Grid>
            <TextInput
              withAsterisk
              label="Project ID"
              description="The ID of the project that holds the key ring, not its number."
              placeholder="my-project-id"
              {...text(
                "project",
                type.googleCloudKeyManagementService.project,
                (value) =>
                  splitGCPKeyName(value) ||
                  update((spec) => {
                    if (spec.type.oneofKind === "googleCloudKeyManagementService")
                      spec.type.googleCloudKeyManagementService.project = value;
                  }),
              )}
            />
            <Autocomplete
              withAsterisk
              label="Location"
              description="The location of the key ring."
              placeholder="global"
              data={GCP_LOCATIONS}
              value={type.googleCloudKeyManagementService.location}
              error={fieldError(
                issues,
                "location",
                type.googleCloudKeyManagementService.location,
              )}
              onChange={(value) =>
                splitGCPKeyName(value) ||
                update((spec) => {
                  if (spec.type.oneofKind === "googleCloudKeyManagementService")
                    spec.type.googleCloudKeyManagementService.location = value;
                })
              }
            />
            <TextInput
              withAsterisk
              label="Key ring"
              placeholder="octelium"
              {...text(
                "keyRing",
                type.googleCloudKeyManagementService.keyRing,
                (value) =>
                  splitGCPKeyName(value) ||
                  update((spec) => {
                    if (spec.type.oneofKind === "googleCloudKeyManagementService")
                      spec.type.googleCloudKeyManagementService.keyRing = value;
                  }),
              )}
            />
            <TextInput
              withAsterisk
              label="Key"
              description="Paste a full projects/…/cryptoKeys/… name to fill every field."
              placeholder="octelium-kek"
              {...text(
                "key",
                type.googleCloudKeyManagementService.key,
                (value) =>
                  splitGCPKeyName(value) ||
                  update((spec) => {
                    if (spec.type.oneofKind === "googleCloudKeyManagementService")
                      spec.type.googleCloudKeyManagementService.key = value;
                  }),
              )}
            />
          </Grid>
        </FormSection>
      )}

      {type.oneofKind === "azureKeyVault" && (
        <FormSection
          icon={KeyRound}
          title="Azure Key Vault"
          description="An RSA key that allows wrapKey and unwrapKey. secretman uses Microsoft Entra Workload ID."
        >
          <Grid>
            <TextInput
              withAsterisk
              type="url"
              label="Vault URL"
              description="Paste a key identifier to fill the key name too."
              placeholder="https://my-vault.vault.azure.net"
              className="@xl:col-span-2"
              {...text("vaultURL", type.azureKeyVault.vaultURL, (value) => {
                const match = AZURE_KEY_ID_PATTERN.exec(value.trim());
                update((spec) => {
                  if (spec.type.oneofKind !== "azureKeyVault") return;
                  if (match) {
                    spec.type.azureKeyVault.vaultURL = match[1];
                    spec.type.azureKeyVault.key = match[2];
                  } else {
                    spec.type.azureKeyVault.vaultURL = value;
                  }
                });
              })}
            />
            <TextInput
              withAsterisk
              label="Key"
              placeholder="octelium-kek"
              {...text("key", type.azureKeyVault.key, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "azureKeyVault")
                    spec.type.azureKeyVault.key = value;
                }),
              )}
            />
            <TextInput
              withAsterisk
              label="Client ID"
              description="The managed identity federated with octelium/octeliumee-secretman."
              placeholder="00000000-0000-0000-0000-000000000000"
              {...text("clientID", type.azureKeyVault.clientID, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "azureKeyVault")
                    spec.type.azureKeyVault.clientID = value;
                }),
              )}
            />
            <TextInput
              withAsterisk
              label="Tenant ID"
              description="The Microsoft Entra tenant of that identity."
              placeholder="00000000-0000-0000-0000-000000000000"
              {...text("tenantID", type.azureKeyVault.tenantID, (value) =>
                update((spec) => {
                  if (spec.type.oneofKind === "azureKeyVault")
                    spec.type.azureKeyVault.tenantID = value;
                }),
              )}
            />
          </Grid>
        </FormSection>
      )}

      {kind !== "kubernetes" && (
        <p className="text-xs font-normal leading-5 text-slate-500">
          secretman signs in on its own with its Kubernetes service account
          ({backend.identity}), so no credential is stored in this
          SecretStore. The Setup guide tab of the Overview has every command.
        </p>
      )}

      <ActionConfirmModal
        opened={confirming}
        onClose={() => setConfirming(false)}
        icon={ArrowLeftRight}
        title={`Switch to ${getBackend(pending)?.label ?? ""}?`}
        subtitle="Nothing changes until you save"
        confirmLabel={`Switch to ${getBackend(pending)?.label ?? ""}`}
        onConfirm={() => {
          if (pending) applySwitch(pending);
          setConfirming(false);
        }}
      >
        {pending && (
          <>
            <SwitchPath from={savedKind} to={pending} />
            <p className="text-body leading-6 text-slate-700">
              Saving points this SecretStore at {getBackend(pending)?.label}.
              The existing data encryption keys stay wrapped by{" "}
              {getBackend(savedKind)?.label} until a synchronization
              succeeds.
            </p>
            <div className="flex flex-col gap-1.5">
              <span className="text-micro font-semibold uppercase tracking-[0.06em] text-slate-500">
                Before you switch
              </span>
              <ul className="flex flex-col gap-1.5">
                {[
                  READY[pending],
                  ...(pending === "kubernetes"
                    ? []
                    : [`Every Region's secretman can reach ${getBackend(pending)?.label}.`]),
                  "You have a fresh backup of the database and of the sys-init-kek Kubernetes Secret.",
                ].map((entry) => (
                  <li
                    key={entry}
                    className="flex items-start gap-2 text-xs leading-5 text-slate-700"
                  >
                    <Check
                      size={13}
                      strokeWidth={2.6}
                      className="mt-0.5 shrink-0 text-emerald-600"
                    />
                    {entry}
                  </li>
                ))}
              </ul>
            </div>
            <OverviewNotice tone="warning" icon={OctagonAlert} title="Synchronize right after saving.">
              Until it succeeds, secretman cannot restart: it would try to
              unwrap the existing keys with the new backend.
            </OverviewNotice>
            {pending === "kubernetes" && (
              <OverviewNotice tone="warning" icon={ShieldAlert} title="Kubernetes is not recommended for production.">
                The key stays inside the Cluster.
              </OverviewNotice>
            )}
          </>
        )}
      </ActionConfirmModal>
    </div>
  );
};

export default Edit;
