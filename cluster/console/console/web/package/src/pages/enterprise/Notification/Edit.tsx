import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import { looksComplete } from "@/components/Condition/cel";
import { CELEditor } from "@/components/Condition/Editor";
import { durationSeconds } from "@/components/ResourceLayout/overview";
import { onError } from "@/utils";
import { getClientEnterprise } from "@/utils/client";
import {
  Alert,
  Button,
  Checkbox,
  CopyButton,
  Modal,
  NumberInput,
  PasswordInput,
  Textarea,
  TextInput,
} from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  Check,
  Copy,
  FileJson,
  KeyRound,
  ListFilter,
  Send,
  ShieldCheck,
  Sparkles,
  X,
} from "lucide-react";
import * as React from "react";
import { Link } from "react-router";
import {
  Advanced,
  AdvancedGroup,
  Callout,
  ChoiceGroup,
  countSet,
  DurationField,
  FormSection,
  Grid,
  KeyValueList,
  SecretField,
  secretName,
  toSecret,
  ToggleList,
  ToggleRow,
} from "../CollectorExporter/fields";
import {
  describeNode,
  filterIssues,
  getResourceKinds,
  parseFilter,
} from "./filter";
import FilterBuilder from "./FilterBuilder";
import {
  DEFAULT_MAX_ATTEMPTS,
  DEFAULT_MAX_CONCURRENT_REQUESTS,
  DEFAULT_TIMEOUT_SECONDS,
  getEndpointSecret,
  getEndpointURL,
  getPayloadKind,
  PayloadMode,
  useEventTypes,
} from "./state";
import {
  caPEMError,
  DEFAULT_PAYLOAD_EVAL,
  generateHMACSecret,
  getURLReach,
  headerNameError,
  headerValueError,
  MAX_ATTEMPTS,
  MAX_CONCURRENT_REQUESTS,
  MAX_HEADERS,
  MAX_TIMEOUT_SECONDS,
  MIN_TIMEOUT_SECONDS,
  payloadEvalError,
  secretNameError,
  secretNameFor,
  usernameError,
  webhookURLError,
} from "./webhook";

type Webhook = EnterpriseP.Notification_Spec_Webhook;

type Update = () => void;

type AuthKind = "none" | "bearer" | "basic" | "custom";

const cloneForEdit = (item: EnterpriseP.Notification) => {
  const next = EnterpriseP.Notification.clone(item);
  if (!next.spec) next.spec = EnterpriseP.Notification_Spec.create();
  if (next.spec.type.oneofKind !== "webhook") {
    next.spec.type = {
      oneofKind: "webhook",
      webhook: EnterpriseP.Notification_Spec_Webhook.create(),
    };
  }
  return next;
};

const useNotificationConfig = () => {
  const query = useQuery({
    queryKey: ["enterprise", "clusterconfig"],
    queryFn: async () => getClientEnterprise().getClusterConfig({}),
    retry: false,
  });
  return query.data?.response.spec?.notification;
};

const ClusterConfigLink = () => (
  <Link to="/enterprise/clusterconfig" className="font-semibold underline">
    enterprise ClusterConfig
  </Link>
);

const DestinationSection = (props: {
  spec: EnterpriseP.Notification_Spec;
  webhook: Webhook;
  update: Update;
}) => {
  const { spec, webhook, update } = props;
  const config = useNotificationConfig();
  const networks = config?.allowedPrivateNetworks ?? [];
  const type = webhook.endpoint?.type;
  const isSecret = type?.oneofKind === "fromSecret";
  const url = getEndpointURL(webhook.endpoint) ?? "";
  const urlSecret = getEndpointSecret(webhook.endpoint) ?? "";
  const reach = getURLReach(url);
  const lastURL = React.useRef(url);
  const lastSecret = React.useRef(urlSecret);
  const setURL = (next: string) => {
    lastURL.current = next;
    webhook.endpoint = { type: { oneofKind: "url", url: next } };
    update();
  };
  const setSecret = (next: string) => {
    lastSecret.current = next;
    webhook.endpoint = { type: { oneofKind: "fromSecret", fromSecret: next } };
    update();
  };

  return (
    <FormSection
      icon={Send}
      title="Destination"
      description="The HTTP endpoint that receives a POST request for every matching event."
    >
      {config?.isDisabled && (
        <Callout title="Notifications are disabled for the Cluster">
          Nothing is delivered until they are enabled again in the{" "}
          <ClusterConfigLink />.
        </Callout>
      )}
      <ToggleList>
        <ToggleRow
          label="Deliver events"
          description="A disabled Notification keeps its configuration and history, but ignores the new events and stops retrying the pending ones."
          checked={!spec.isDisabled}
          onChange={(checked) => {
            spec.isDisabled = !checked;
            update();
          }}
        />
      </ToggleList>
      <ChoiceGroup<"url" | "fromSecret">
        label="URL source"
        value={isSecret ? "fromSecret" : "url"}
        options={[
          {
            value: "url",
            label: "Plain URL",
            hint: "Stored in the Notification. Everyone who can read it sees the URL.",
          },
          {
            value: "fromSecret",
            label: "From a Secret",
            hint: "For the URLs that contain a token, such as the ones of Slack, Discord, Microsoft Teams and Google Chat.",
          },
        ]}
        onChange={(next) =>
          next === "fromSecret"
            ? setSecret(lastSecret.current)
            : setURL(lastURL.current)
        }
      />
      {isSecret ? (
        <SecretField
          required
          label="URL Secret"
          description="An enterprise Secret whose value is the full https:// URL. It is checked when a request is sent. Redirects are never followed, and a 410 Gone response suspends the Notification."
          value={urlSecret}
          onChange={setSecret}
        />
      ) : (
        <TextInput
          required
          label="Webhook URL"
          description="Redirects are never followed. A 410 Gone response suspends the Notification."
          placeholder="https://hooks.example.com/octelium"
          value={url}
          error={webhookURLError(url)}
          onChange={(event) => setURL(event.currentTarget.value)}
        />
      )}
      {reach === "http" &&
        (networks.length > 0 ? (
          <Callout title="The events are sent unencrypted">
            http:// URLs are only accepted for the addresses inside the{" "}
            <ClusterConfigLink />
            {"'s allowed private networks: "}
            {networks.join(", ")}.
          </Callout>
        ) : (
          <Callout title="http:// URLs are rejected">
            Use https://, or allow your private networks in the{" "}
            <ClusterConfigLink /> first.
          </Callout>
        ))}
      {reach === "private" && (
        <Callout title="Private address">
          The Cluster only delivers to private addresses that are inside the{" "}
          <ClusterConfigLink />
          {"'s allowed private networks"}
          {networks.length > 0
            ? `: ${networks.join(", ")}`
            : ", and none is allowed yet"}
          .
        </Callout>
      )}
    </FormSection>
  );
};

const getAuthKind = (webhook: Webhook): AuthKind =>
  (webhook.auth?.type.oneofKind as AuthKind | undefined) ?? "none";

const createAuth = (
  kind: AuthKind,
): EnterpriseP.Notification_Spec_Webhook_Auth | undefined => {
  switch (kind) {
    case "bearer":
      return {
        type: {
          oneofKind: "bearer",
          bearer: EnterpriseP.Notification_Spec_Webhook_Auth_Bearer.create(),
        },
      };
    case "basic":
      return {
        type: {
          oneofKind: "basic",
          basic: EnterpriseP.Notification_Spec_Webhook_Auth_Basic.create(),
        },
      };
    case "custom":
      return {
        type: {
          oneofKind: "custom",
          custom: EnterpriseP.Notification_Spec_Webhook_Auth_Custom.create(),
        },
      };
    default:
      return undefined;
  }
};

export const customHeaderError = (value: string) => {
  if (!value) return undefined;
  if (value.trim().toLowerCase() === "authorization") {
    return "Use the bearer or basic authentication instead";
  }
  return headerNameError(value);
};

const AuthenticationSection = (props: { webhook: Webhook; update: Update }) => {
  const { webhook, update } = props;
  const kind = getAuthKind(webhook);
  const saved = React.useRef<
    Partial<Record<AuthKind, EnterpriseP.Notification_Spec_Webhook_Auth>>
  >({});
  const type = webhook.auth?.type;

  return (
    <FormSection
      icon={KeyRound}
      title="Authentication"
      description="Credentials sent with every request, for receivers behind an API gateway or a reverse proxy. The signatures already prove the origin."
    >
      <ChoiceGroup<AuthKind>
        label="Method"
        value={kind}
        options={[
          { value: "none", label: "None", hint: "Rely on the signatures." },
          {
            value: "bearer",
            label: "Bearer token",
            hint: "Authorization: Bearer <token>",
          },
          {
            value: "basic",
            label: "Basic",
            hint: "A username and a password.",
          },
          {
            value: "custom",
            label: "Custom header",
            hint: "e.g. X-API-Key: <value>",
          },
        ]}
        onChange={(next) => {
          if (webhook.auth) saved.current[kind] = webhook.auth;
          webhook.auth = saved.current[next] ?? createAuth(next);
          update();
        }}
      />
      {type?.oneofKind === "bearer" && (
        <SecretField
          required
          label="Token"
          description="The enterprise Secret holding the bearer token."
          value={secretName(type.bearer)}
          onChange={(name) => {
            type.bearer = toSecret(name);
            update();
          }}
        />
      )}
      {type?.oneofKind === "basic" && (
        <Grid>
          <TextInput
            required
            label="Username"
            placeholder="octelium"
            value={type.basic.username}
            error={
              type.basic.username
                ? usernameError(type.basic.username)
                : undefined
            }
            onChange={(event) => {
              type.basic.username = event.currentTarget.value;
              update();
            }}
          />
          <SecretField
            required
            label="Password"
            description="The enterprise Secret holding the password."
            value={secretName(type.basic.password)}
            onChange={(name) => {
              type.basic.password = toSecret(name);
              update();
            }}
          />
        </Grid>
      )}
      {type?.oneofKind === "custom" && (
        <Grid>
          <TextInput
            required
            label="Header"
            placeholder="X-API-Key"
            value={type.custom.header}
            error={customHeaderError(type.custom.header)}
            onChange={(event) => {
              type.custom.header = event.currentTarget.value;
              update();
            }}
          />
          <SecretField
            required
            label="Value"
            description="The enterprise Secret holding the header value."
            value={secretName(type.custom.value)}
            onChange={(name) => {
              type.custom.value = toSecret(name);
              update();
            }}
          />
        </Grid>
      )}
    </FormSection>
  );
};

const GenerateSecretModal = (props: {
  opened: boolean;
  notificationName?: string;
  current?: string;
  onClose: () => void;
  onCreated: (name: string, keepPrevious: boolean) => void;
}) => {
  const [name, setName] = React.useState(() =>
    secretNameFor(props.notificationName),
  );
  const [keepPrevious, setKeepPrevious] = React.useState(true);
  const [secret, setSecret] = React.useState("");

  const mutation = useMutation({
    mutationFn: async () => {
      const value = generateHMACSecret();
      await getClientEnterprise().createSecret(
        EnterpriseP.Secret.create({
          apiVersion: "enterprise/v1",
          kind: "Secret",
          metadata: { name },
          spec: {},
          data: { type: { oneofKind: "value", value } },
        }),
      );
      return value;
    },
    onSuccess: (value) => {
      setSecret(value);
      props.onCreated(name, !!props.current && keepPrevious);
    },
    onError,
  });

  const close = () => {
    if (!mutation.isPending) props.onClose();
  };
  const nameError = name ? secretNameError(name) : "Required";

  return (
    <Modal
      opened={props.opened}
      onClose={close}
      centered
      size="lg"
      withCloseButton={false}
      padding={0}
      closeOnClickOutside={!secret}
      styles={{ content: { borderRadius: 14, overflow: "hidden" } }}
    >
      <div className="bg-white">
        <header className="flex items-center justify-between gap-3 border-b border-slate-200 px-5 py-4">
          <div className="flex min-w-0 items-center gap-2.5">
            <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-slate-900 text-white">
              <KeyRound size={15} />
            </span>
            <div className="min-w-0">
              <h2 className="text-sm font-bold text-slate-900">
                Generate an HMAC secret
              </h2>
              <p className="truncate text-xs font-normal text-slate-500">
                Stored in a new enterprise Secret
              </p>
            </div>
          </div>
          <Button
            type="button"
            variant="subtle"
            color="gray"
            size="compact-xs"
            aria-label="Close"
            disabled={mutation.isPending}
            onClick={close}
          >
            <X size={14} />
          </Button>
        </header>
        <div className="space-y-4 px-5 py-5">
          {secret ? (
            <>
              <Alert color="green" title="Copy this secret now">
                Configure it in your receiver before closing. It is stored in
                the enterprise Secret {name} and is never shown again.
              </Alert>
              <div className="flex items-end gap-2">
                <PasswordInput
                  className="flex-1"
                  label="Signing secret"
                  value={secret}
                  readOnly
                />
                <CopyButton value={secret}>
                  {({ copied, copy }) => (
                    <Button
                      type="button"
                      variant="default"
                      leftSection={
                        copied ? <Check size={13} /> : <Copy size={13} />
                      }
                      onClick={copy}
                    >
                      {copied ? "Copied" : "Copy"}
                    </Button>
                  )}
                </CopyButton>
              </div>
              {props.current && keepPrevious && (
                <p className="text-xs leading-5 text-slate-600">
                  The deliveries are signed with both secrets until you remove
                  the previous one ({props.current}), so that your receivers can
                  switch without failures.
                </p>
              )}
            </>
          ) : (
            <>
              <p className="text-body leading-6 text-slate-600">
                Your browser generates a random 256-bit key (whsec_ followed by
                its base64 encoding) and saves it in a new enterprise Secret.
                You see it once, to configure your receiver.
              </p>
              <TextInput
                required
                label="Secret name"
                value={name}
                error={nameError}
                onChange={(event) => setName(event.currentTarget.value.trim())}
              />
              {props.current && (
                <Checkbox
                  label={`Keep signing with ${props.current} during the rotation`}
                  description="Your receivers keep accepting the deliveries until they all use the new secret."
                  checked={keepPrevious}
                  onChange={(event) =>
                    setKeepPrevious(event.currentTarget.checked)
                  }
                />
              )}
            </>
          )}
        </div>
        <footer className="flex justify-end gap-2 border-t border-slate-200 bg-slate-50/60 px-5 py-3.5">
          {secret ? (
            <Button type="button" color="ink" size="sm" onClick={close}>
              Done
            </Button>
          ) : (
            <>
              <Button
                type="button"
                variant="default"
                size="sm"
                disabled={mutation.isPending}
                onClick={close}
              >
                Cancel
              </Button>
              <Button
                type="button"
                color="ink"
                size="sm"
                loading={mutation.isPending}
                disabled={!!nameError}
                leftSection={<Sparkles size={13} />}
                onClick={() => mutation.mutate()}
              >
                Generate and save
              </Button>
            </>
          )}
        </footer>
      </div>
    </Modal>
  );
};

const SignatureSection = (props: {
  webhook: Webhook;
  name?: string;
  update: Update;
}) => {
  const { webhook, update } = props;
  const hmac = webhook.signature?.hmac;
  const [opened, { open, close }] = useDisclosure(false);
  const [generation, setGeneration] = React.useState(0);
  const current = secretName(hmac?.secret);

  const setHMAC = (
    next?: EnterpriseP.Notification_Spec_Webhook_Signature_HMAC,
  ) => {
    webhook.signature = next ? { hmac: next } : undefined;
    update();
  };

  return (
    <FormSection
      icon={ShieldCheck}
      title="Signatures"
      description="Every request follows the Standard Webhooks specification, so that your receiver can prove it comes from this Cluster."
    >
      <ToggleList>
        <ToggleRow
          label="Ed25519 signature"
          description="Always on. Verified with the Cluster's public keys, published at the JWKS URL. Nothing to share or rotate."
          checked
          disabled
          onChange={() => {}}
        />
        <ToggleRow
          label="HMAC signature"
          description="Also signs with a shared secret, for receivers that only support the symmetric Standard Webhooks signature."
          checked={!!hmac}
          onChange={(checked) =>
            setHMAC(
              checked
                ? EnterpriseP.Notification_Spec_Webhook_Signature_HMAC.create()
                : undefined,
            )
          }
        >
          {hmac && (
            <div className="flex flex-col gap-3">
              <div className="flex flex-col gap-2 @xl:flex-row @xl:items-end">
                <div className="min-w-0 flex-1">
                  <SecretField
                    required
                    label="Secret"
                    description="An enterprise Secret holding whsec_ followed by 24 to 64 base64-encoded bytes."
                    value={current}
                    onChange={(name) => {
                      hmac.secret = name ? toSecret(name) : undefined;
                      update();
                    }}
                  />
                </div>
                <Button
                  type="button"
                  variant="default"
                  className="shrink-0"
                  leftSection={<Sparkles size={13} />}
                  onClick={() => {
                    setGeneration((value) => value + 1);
                    open();
                  }}
                >
                  Generate secret
                </Button>
              </div>
              <SecretField
                label="Previous secret"
                description="Also signs with this secret during a rotation. Remove it once every receiver uses the new one."
                value={secretName(hmac.previousSecret)}
                onChange={(name) => {
                  hmac.previousSecret = name ? toSecret(name) : undefined;
                  update();
                }}
              />
            </div>
          )}
        </ToggleRow>
      </ToggleList>
      <GenerateSecretModal
        key={generation}
        opened={opened}
        notificationName={props.name}
        current={current || undefined}
        onClose={close}
        onCreated={(name, keepPrevious) => {
          const next =
            hmac ??
            EnterpriseP.Notification_Spec_Webhook_Signature_HMAC.create();
          if (keepPrevious && next.secret) next.previousSecret = next.secret;
          next.secret = toSecret(name);
          setHMAC(next);
        }}
      />
    </FormSection>
  );
};

const EventsSection = (props: {
  spec: EnterpriseP.Notification_Spec;
  update: Update;
}) => {
  const { spec, update } = props;
  const eventTypes = useEventTypes();
  const items = eventTypes.data?.items ?? [];
  const node = parseFilter(spec.filter);
  const issues = node ? filterIssues(node, getResourceKinds(items)) : [];

  return (
    <FormSection
      icon={ListFilter}
      title="Events"
      description="The resource changes to deliver. Test events and the notices about dropped events are always delivered."
    >
      <FilterBuilder
        value={spec.filter}
        eventTypes={items}
        onChange={(filter) => {
          spec.filter = filter;
          update();
        }}
      />
      {node && issues.length === 0 && (
        <div className="flex items-start gap-2 rounded-lg border border-slate-200 bg-slate-50 px-3 py-2">
          <ListFilter size={13} className="mt-0.5 shrink-0 text-slate-500" />
          <p className="min-w-0 text-xs leading-5 text-slate-600 [overflow-wrap:anywhere]">
            <span className="font-semibold text-slate-800">Delivers </span>
            {describeNode(node)}
          </p>
        </div>
      )}
    </FormSection>
  );
};

const PayloadSection = (props: { webhook: Webhook; update: Update }) => {
  const { webhook, update } = props;
  const type = webhook.payload?.type;
  const exp = type?.oneofKind === "eval" ? type.eval : undefined;
  const lastExp = React.useRef(DEFAULT_PAYLOAD_EVAL);
  const error = exp === undefined ? undefined : payloadEvalError(exp);
  const setEval = (next: string) => {
    lastExp.current = next;
    webhook.payload = { type: { oneofKind: "eval", eval: next } };
    update();
  };

  return (
    <FormSection
      icon={FileJson}
      title="Payload"
      description={
        exp === undefined
          ? "Each request is a CloudEvents 1.0 JSON event."
          : "Each request is the JSON object that your expression returns."
      }
    >
      <ChoiceGroup<"full" | "thin" | "custom">
        label="Content"
        value={getPayloadKind(webhook.payload)}
        options={[
          {
            value: "full",
            label: "Full",
            hint: "The resource and, for updates, its previous version. Secrets only carry their metadata.",
          },
          {
            value: "thin",
            label: "Thin",
            hint: "The reference, the actor and the changed fields only. Your receiver reads the resource when it needs it.",
          },
          {
            value: "custom",
            label: "Custom",
            hint: "A JSON object that you build from the event with a CEL expression, for receivers that expect their own schema.",
          },
        ]}
        onChange={(next) => {
          if (next === "custom") {
            setEval(lastExp.current);
            return;
          }
          if (exp !== undefined) lastExp.current = exp;
          webhook.payload =
            next === "thin"
              ? { type: { oneofKind: "mode", mode: PayloadMode.THIN } }
              : undefined;
          update();
        }}
      />
      {exp !== undefined && (
        <div className="flex min-w-0 flex-col gap-1.5">
          <CELEditor
            label="Payload expression"
            context="notificationPayload"
            invalid={!!error || !looksComplete(exp)}
            exp={exp}
            placeholder="Return a map, or type ctx.event. to browse fields"
            onChange={setEval}
          />
          {error && (
            <span role="alert" className="text-xs text-red-700">
              {error}
            </span>
          )}
          <p className="text-xs leading-5 text-slate-500">
            The expression must return a map. Reading a field that the event
            does not have fails the delivery, so check it with{" "}
            <code className="font-mono">has()</code> first. The test events and
            the notices about dropped events use the same expression, and their
            data has no resource.
          </p>
        </div>
      )}
    </FormSection>
  );
};

const timeoutError = (seconds: number) =>
  seconds && (seconds < MIN_TIMEOUT_SECONDS || seconds > MAX_TIMEOUT_SECONDS)
    ? "Use 1 to 30 seconds"
    : undefined;

const AdvancedSection = (props: {
  spec: EnterpriseP.Notification_Spec;
  webhook: Webhook;
  update: Update;
}) => {
  const { spec, webhook, update } = props;
  const delivery = spec.delivery;
  const custom =
    webhook.auth?.type.oneofKind === "custom"
      ? webhook.auth.type.custom.header.trim().toLowerCase()
      : "";
  const caPEM = webhook.tls?.caPEM ?? "";
  const timeout = durationSeconds(delivery?.timeout);

  const editDelivery = (
    mutate: (next: EnterpriseP.Notification_Spec_Delivery) => void,
  ) => {
    const next =
      spec.delivery ?? EnterpriseP.Notification_Spec_Delivery.create();
    mutate(next);
    if (next.retry && !next.retry.maxAttempts) next.retry = undefined;
    spec.delivery =
      next.timeout || next.retry || next.maxConcurrentRequests
        ? next
        : undefined;
    update();
  };

  const headerError = (key: string, index: number) => {
    const error = headerNameError(key);
    if (error) return error;
    if (custom && key.toLowerCase() === custom) {
      return "Already set by the authentication";
    }
    if (
      webhook.headers.findIndex(
        (item) => item.key.toLowerCase() === key.toLowerCase(),
      ) !== index
    ) {
      return "Duplicate";
    }
    return headerValueError(webhook.headers[index]?.value ?? "");
  };

  return (
    <Advanced
      count={countSet(
        delivery?.timeout,
        delivery?.retry?.maxAttempts,
        delivery?.maxConcurrentRequests,
        webhook.headers,
        caPEM,
      )}
      summary="Timeout, retries, concurrency, static headers and a private CA."
    >
      <AdvancedGroup
        title="Delivery"
        description="A failed delivery is retried after 5s, 5m, 30m, 2h, 5h, 10h, 14h, 20h and 24h, until the attempts run out."
      >
        <Grid cols={3}>
          <DurationField
            label="Timeout"
            description={`Of each request, from 1 to 30 seconds. ${DEFAULT_TIMEOUT_SECONDS} seconds by default.`}
            value={delivery?.timeout}
            onChange={(value) => editDelivery((next) => (next.timeout = value))}
          />
          <NumberInput
            label="Maximum attempts"
            description={`Up to ${MAX_ATTEMPTS}, which is the default.`}
            placeholder={String(DEFAULT_MAX_ATTEMPTS)}
            min={1}
            max={MAX_ATTEMPTS}
            allowDecimal={false}
            allowNegative={false}
            clampBehavior="strict"
            value={delivery?.retry?.maxAttempts || ""}
            onChange={(value) =>
              editDelivery(
                (next) => (next.retry = { maxAttempts: Number(value) || 0 }),
              )
            }
          />
          <NumberInput
            label="Concurrent requests"
            description={`Up to ${MAX_CONCURRENT_REQUESTS}. ${DEFAULT_MAX_CONCURRENT_REQUESTS} by default.`}
            placeholder={String(DEFAULT_MAX_CONCURRENT_REQUESTS)}
            min={1}
            max={MAX_CONCURRENT_REQUESTS}
            allowDecimal={false}
            allowNegative={false}
            clampBehavior="strict"
            value={delivery?.maxConcurrentRequests || ""}
            onChange={(value) =>
              editDelivery(
                (next) => (next.maxConcurrentRequests = Number(value) || 0),
              )
            }
          />
        </Grid>
        {timeoutError(timeout) && (
          <Callout title="The timeout must be between 1 and 30 seconds" />
        )}
      </AdvancedGroup>
      <AdvancedGroup title="Headers">
        <KeyValueList
          label="Static headers"
          description={`Up to ${MAX_HEADERS} headers sent with every request. The Content-Type, Authorization, webhook-* and other protocol headers are set by the Cluster.`}
          addLabel="Add header"
          keyPlaceholder="X-Team"
          valuePlaceholder="platform"
          items={webhook.headers}
          make={() => EnterpriseP.Notification_Spec_Webhook_Header.create()}
          keyError={headerError}
          onUpdate={update}
        />
        {webhook.headers.length > MAX_HEADERS && (
          <Callout title={`Use ${MAX_HEADERS} headers at most`} />
        )}
      </AdvancedGroup>
      <AdvancedGroup
        title="TLS"
        description="The receiver's certificate is verified with the system roots, or with this CA."
      >
        <Textarea
          label="CA certificates"
          description="PEM certificates of a private CA that issued the receiver's certificate."
          placeholder="-----BEGIN CERTIFICATE-----"
          autosize
          minRows={3}
          maxRows={10}
          styles={{
            input: { fontFamily: "var(--mantine-font-family-monospace)" },
          }}
          value={caPEM}
          error={caPEMError(caPEM)}
          onChange={(event) => {
            const value = event.currentTarget.value;
            webhook.tls = value ? { caPEM: value } : undefined;
            update();
          }}
        />
      </AdvancedGroup>
    </Advanced>
  );
};

const Edit = (props: {
  item: EnterpriseP.Notification;
  onUpdate: (item: EnterpriseP.Notification) => void;
}) => {
  const [req, setReq] = React.useState(() => cloneForEdit(props.item));
  const itemKey =
    props.item.metadata?.uid || props.item.apiVersion || props.item.kind;

  React.useEffect(() => {
    setReq(cloneForEdit(props.item));
  }, [itemKey]);

  const updateReq = () => {
    const next = EnterpriseP.Notification.clone(req);
    setReq(next);
    props.onUpdate(EnterpriseP.Notification.clone(next));
  };

  if (!req.spec || req.spec.type.oneofKind !== "webhook") return null;
  const spec = req.spec;
  const webhook = req.spec.type.webhook;

  return (
    <div className="@container flex min-w-0 flex-col gap-4">
      <DestinationSection spec={spec} webhook={webhook} update={updateReq} />
      <EventsSection spec={spec} update={updateReq} />
      <SignatureSection
        webhook={webhook}
        name={req.metadata?.name}
        update={updateReq}
      />
      <AuthenticationSection webhook={webhook} update={updateReq} />
      <PayloadSection webhook={webhook} update={updateReq} />
      <AdvancedSection spec={spec} webhook={webhook} update={updateReq} />
    </div>
  );
};

export default Edit;
