import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import DurationPicker from "@/components/DurationPicker";
import EditItem from "@/components/EditItem";
import SelectResource from "@/components/ResourceLayout/SelectResource";
import { twMerge } from "@/lib/utils";
import { Alert, Switch, TextInput } from "@mantine/core";
import { AlertTriangle, Check, Network } from "lucide-react";
import * as React from "react";
import { BrandMark, BrandTile, isSourceKind, SourceKind, SOURCES } from "./sources";

type ProviderType = EnterpriseP.DirectoryProvider_Spec["type"];

const createType = (kind: ProviderType["oneofKind"]): ProviderType => {
  if (kind === "googleWorkspace") {
    return {
      oneofKind: "googleWorkspace",
      googleWorkspace:
        EnterpriseP.DirectoryProvider_Spec_GoogleWorkspace.create({
          serviceAccount: {
            type: { oneofKind: "fromSecret", fromSecret: "" },
          },
        }),
    };
  }
  if (kind === "keycloak") {
    return {
      oneofKind: "keycloak",
      keycloak: EnterpriseP.DirectoryProvider_Spec_Keycloak.create({
        clientSecret: {
          type: { oneofKind: "fromSecret", fromSecret: "" },
        },
      }),
    };
  }
  return {
    oneofKind: "scim",
    scim: EnterpriseP.DirectoryProvider_Spec_SCIM.create(),
  };
};

const cloneForEdit = (item: EnterpriseP.DirectoryProvider) => {
  const next = EnterpriseP.DirectoryProvider.clone(item);
  if (!next.spec) {
    next.spec = EnterpriseP.DirectoryProvider_Spec.create();
  }
  if (!next.spec.type.oneofKind) {
    next.spec.type = createType("scim");
  }
  return next;
};

const isValidURL = (value: string) => {
  if (!value) return true;
  try {
    const url = new URL(value);
    return url.protocol === "https:" || url.protocol === "http:";
  } catch {
    return false;
  }
};

const isValidEmail = (value: string) =>
  !value || /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value);

const POLLING_NOTE =
  "Without polling, the directory is only synchronized on demand. Intervals under 5 minutes are raised to 5 minutes.";

const SourcePicker = (props: {
  value: SourceKind;
  onChange: (kind: SourceKind) => void;
}) => (
  <section className="flex min-w-0 flex-col gap-2.5">
    <div>
      <h3
        id="directoryprovider-source"
        className="text-body font-semibold text-slate-900"
      >
        Directory source
      </h3>
      <p className="text-xs font-normal text-slate-500">
        Where the Users and Groups of this DirectoryProvider come from.
      </p>
    </div>
    <div
      role="radiogroup"
      aria-labelledby="directoryprovider-source"
      className="grid grid-cols-1 gap-2 @2xl:grid-cols-3"
    >
      {SOURCES.map((source) => {
        const active = source.kind === props.value;
        return (
          <button
            key={source.kind}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => !active && props.onChange(source.kind)}
            className={twMerge(
              "flex min-w-0 cursor-pointer items-start gap-3 rounded-xl border bg-white px-3 py-2.5 text-left outline-none transition-[border-color,box-shadow] duration-150 focus-visible:ring-2 focus-visible:ring-slate-400",
              active
                ? "border-slate-800 shadow-sm ring-1 ring-slate-800"
                : "border-slate-200 hover:border-slate-300",
            )}
          >
            <BrandTile kind={source.kind} />
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="text-body font-semibold text-slate-900">
                {source.label}
              </span>
              <span className="text-xs font-normal leading-5 text-slate-500">
                {source.description}
              </span>
              <span className="text-micro font-semibold text-slate-500">
                {source.delivery}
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

const Edit = (props: {
  item: EnterpriseP.DirectoryProvider;
  onUpdate: (item: EnterpriseP.DirectoryProvider) => void;
}) => {
  const [req, setReq] = React.useState(() => cloneForEdit(props.item));
  const configurations = React.useRef<Partial<Record<string, ProviderType>>>({
    [req.spec!.type.oneofKind!]: structuredClone(req.spec!.type),
  });
  const itemKey =
    props.item.metadata?.uid || props.item.apiVersion || props.item.kind;

  React.useEffect(() => {
    const next = cloneForEdit(props.item);
    setReq(next);
    configurations.current = {
      [next.spec?.type?.oneofKind ?? "scim"]: structuredClone(
        next.spec?.type ?? createType("scim"),
      ),
    };
  }, [itemKey]);

  const updateReq = () => {
    const next = EnterpriseP.DirectoryProvider.clone(req);
    setReq(next);
    props.onUpdate(EnterpriseP.DirectoryProvider.clone(next));
  };

  if (!req.spec) return null;
  const type = req.spec.type;

  const changeType = (value: string) => {
    if (!req.spec || !isSourceKind(value)) return;
    const currentKind = req.spec.type.oneofKind;
    if (currentKind) {
      configurations.current[currentKind] = structuredClone(req.spec.type);
    }
    req.spec.type = structuredClone(
      configurations.current[value] ??
        createType(value as ProviderType["oneofKind"]),
    );
    updateReq();
  };

  return (
    <div className="@container space-y-4">
      <div className="flex flex-col gap-3 rounded-xl border border-slate-200 bg-white p-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <div className="text-xs font-semibold text-slate-700">Provider status</div>
          <div className="mt-0.5 text-xs font-normal text-slate-500">
            Disabled providers cannot synchronize users or groups.
          </div>
        </div>
        <Switch
          label="Disabled"
          description="Disable synchronization for this provider."
          checked={req.spec.isDisabled}
          onChange={(event) => {
            req.spec!.isDisabled = event.currentTarget.checked;
            updateReq();
          }}
        />
      </div>

      <SourcePicker value={type.oneofKind ?? "scim"} onChange={changeType} />

      {type.oneofKind === "scim" && (
        <Alert color="blue" icon={<Network size={15} />} title="SCIM push provisioning">
          After saving, generate a bearer token in the header of this
          provider and follow its Setup guide to configure your identity
          provider with the SCIM endpoint and the token.
        </Alert>
      )}

      {type.oneofKind === "googleWorkspace" && (
        <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-4">
          <div className="flex items-center gap-2 text-body font-semibold text-slate-800">
            <BrandMark kind="googleWorkspace" size={16} /> Google Workspace
          </div>
          <div className="grid gap-4 @xl:grid-cols-2">
            <TextInput
              required
              label="Customer ID"
              description="Your Google Workspace Customer ID, or my_customer for the account of the impersonated administrator."
              placeholder="C01abc234"
              value={type.googleWorkspace.customer}
              onChange={(event) => {
                type.googleWorkspace.customer = event.target.value;
                updateReq();
              }}
            />
            <TextInput
              required
              type="email"
              label="Impersonated administrator"
              description="Administrator used for domain-wide delegation."
              placeholder="admin@example.com"
              value={type.googleWorkspace.impersonateSubject}
              error={
                isValidEmail(type.googleWorkspace.impersonateSubject)
                  ? undefined
                  : "Enter a valid email address"
              }
              onChange={(event) => {
                type.googleWorkspace.impersonateSubject = event.target.value;
                updateReq();
              }}
            />
            <div className="@xl:col-span-2">
              <SelectResource
                api="enterprise"
                kind="Secret"
                required
                label="Service account Secret"
                description="Secret containing the Google service-account JSON credentials."
                defaultValue={
                  type.googleWorkspace.serviceAccount?.type.oneofKind ===
                  "fromSecret"
                    ? type.googleWorkspace.serviceAccount.type.fromSecret
                    : undefined
                }
                onChange={(secret) => {
                  type.googleWorkspace.serviceAccount = {
                    type: {
                      oneofKind: "fromSecret",
                      fromSecret: secret?.metadata?.name ?? "",
                    },
                  };
                  updateReq();
                }}
              />
            </div>
          </div>
          <EditItem
            title="Polling"
            description={`Periodically synchronize the Google directory. ${POLLING_NOTE}`}
            obj={type.googleWorkspace.polling}
            onUnset={() => {
              type.googleWorkspace.polling = undefined;
              updateReq();
            }}
            onSet={() => {
              type.googleWorkspace.polling =
                EnterpriseP.DirectoryProvider_Spec_GoogleWorkspace_Polling.create();
              updateReq();
            }}
          >
            {type.googleWorkspace.polling && (
              <DurationPicker
                value={type.googleWorkspace.polling.interval}
                title="Polling interval"
                description="How often the Google Workspace directory is synchronized."
                onChange={(value) => {
                  type.googleWorkspace.polling!.interval = value;
                  updateReq();
                }}
              />
            )}
          </EditItem>
        </section>
      )}

      {type.oneofKind === "keycloak" && (
        <section className="space-y-4 rounded-xl border border-slate-200 bg-white p-4">
          <div className="flex items-center gap-2 text-body font-semibold text-slate-800">
            <BrandMark kind="keycloak" size={16} /> Keycloak
          </div>
          <div className="grid gap-4 @xl:grid-cols-2">
            <TextInput
              required
              type="url"
              label="Server URL"
              description="Base URL of the Keycloak deployment, with its path prefix if it has one."
              placeholder="https://keycloak.example.com"
              value={type.keycloak.url}
              error={isValidURL(type.keycloak.url) ? undefined : "Enter a valid HTTP or HTTPS URL"}
              onChange={(event) => {
                type.keycloak.url = event.target.value;
                updateReq();
              }}
            />
            <TextInput
              required
              label="Realm"
              description="Keycloak realm whose users and groups are synchronized."
              placeholder="master"
              value={type.keycloak.realm}
              onChange={(event) => {
                type.keycloak.realm = event.target.value;
                updateReq();
              }}
            />
            <TextInput
              required
              label="Client ID"
              description="Keycloak client used to access the Admin API."
              placeholder="octelium-dirsync"
              value={type.keycloak.clientID}
              onChange={(event) => {
                type.keycloak.clientID = event.target.value;
                updateReq();
              }}
            />
            <SelectResource
              api="enterprise"
              kind="Secret"
              required
              label="Client Secret"
              description="Secret containing the Keycloak OAuth client secret."
              defaultValue={
                type.keycloak.clientSecret?.type.oneofKind === "fromSecret"
                  ? type.keycloak.clientSecret.type.fromSecret
                  : undefined
              }
              onChange={(secret) => {
                type.keycloak.clientSecret = {
                  type: {
                    oneofKind: "fromSecret",
                    fromSecret: secret?.metadata?.name ?? "",
                  },
                };
                updateReq();
              }}
            />
          </div>

          {type.keycloak.insecureSkipVerify && (
            <Alert color="red" icon={<AlertTriangle size={15} />} title="TLS verification is disabled">
              The Keycloak server certificate will not be verified. Use this
              only for temporary diagnostics in a trusted environment.
            </Alert>
          )}
          <Switch
            label="Skip TLS verification"
            description="Skip Keycloak certificate-chain and hostname verification. Avoid this in production."
            checked={type.keycloak.insecureSkipVerify}
            onChange={(event) => {
              type.keycloak.insecureSkipVerify = event.currentTarget.checked;
              updateReq();
            }}
          />

          <EditItem
            title="Polling"
            description={`Periodically synchronize the Keycloak directory. ${POLLING_NOTE}`}
            obj={type.keycloak.polling}
            onUnset={() => {
              type.keycloak.polling = undefined;
              updateReq();
            }}
            onSet={() => {
              type.keycloak.polling =
                EnterpriseP.DirectoryProvider_Spec_Keycloak_Polling.create();
              updateReq();
            }}
          >
            {type.keycloak.polling && (
              <DurationPicker
                value={type.keycloak.polling.interval}
                title="Polling interval"
                description="How often the Keycloak directory is synchronized."
                onChange={(value) => {
                  type.keycloak.polling!.interval = value;
                  updateReq();
                }}
              />
            )}
          </EditItem>
        </section>
      )}
    </div>
  );
};

export default Edit;
