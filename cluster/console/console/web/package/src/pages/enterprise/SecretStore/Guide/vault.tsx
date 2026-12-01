import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  P,
  Strong,
  Table,
} from "@/pages/access/Integration/Guide/blocks";
import { Fingerprint, Info } from "lucide-react";
import { BackendMark } from "../backends";
import type { GuideContext, GuideDefinition } from ".";
import {
  backupStep,
  configStep,
  currentValue,
  ExternalLink,
  flowNodes,
  OptionTabs,
  rotateStep,
  SECRETMAN_DEPLOYMENT,
  SECRETMAN_NAMESPACE,
  SECRETMAN_SERVICE_ACCOUNT,
  syncStep,
} from "./shared";

export const getVaultGuide = (ctx: GuideContext): GuideDefinition => {
  const vault = (type: NonNullable<GuideContext["type"]>) =>
    type.oneofKind === "hashicorpVault" ? type.hashicorpVault : undefined;
  const address = currentValue(ctx, (type) => vault(type)?.address);
  const role = currentValue(ctx, (type) => vault(type)?.role);
  const key = currentValue(ctx, (type) => vault(type)?.key);
  const keyName = key ?? "octelium-kek";
  const roleName = role ?? "octelium-secretman";

  return {
    title: "Wrap the keys with HashiCorp Vault",
    intro: (
      <>
        The Cluster asks Vault&apos;s Transit secrets engine to wrap and unwrap
        its data encryption keys with a key that never leaves Vault. secretman
        signs in with its Kubernetes service account through Vault&apos;s
        Kubernetes auth method, so no Vault token is stored in the Cluster.
      </>
    ),
    duration: "About 20 minutes",
    requirements: ["Vault administrator", "kubectl access to the Cluster"],
    flow: [
      flowNodes.secretman(
        "It presents its Kubernetes service account token to Vault.",
      ),
      {
        icon: <Fingerprint size={15} className="text-slate-600" />,
        title: "Vault checks the token",
        caption:
          "The Kubernetes auth method asks the Kubernetes API to confirm it, then issues a short-lived Vault token.",
      },
      {
        icon: <BackendMark kind="hashicorpVault" size={16} />,
        title: "Transit wraps the keys",
        caption: `secretman calls transit/encrypt and transit/decrypt with ${keyName}.`,
      },
      flowNodes.memory,
    ],
    steps: [
      backupStep(ctx),
      {
        id: "transit",
        title: "Enable Transit and create the key",
        summary:
          "The key encrypts and decrypts inside Vault and is never exported.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`vault secrets enable transit
vault write -f transit/keys/${keyName}`}
            />
            <Bullets>
              <Bullet>
                Mount Transit at <Code>transit/</Code>: the Cluster uses the
                default mount paths.
              </Bullet>
              <Bullet>
                New keys are <Code>aes256-gcm96</Code> by default.{" "}
                <Code>aes128-gcm96</Code> and <Code>chacha20-poly1305</Code>{" "}
                keys work too. Derived and convergent keys are rejected.
              </Bullet>
              <Bullet>
                Keep the defaults <Code>deletion_allowed=false</Code> and{" "}
                <Code>exportable=false</Code>: deleting the key destroys every
                Secret.
              </Bullet>
            </Bullets>
          </>
        ),
      },
      {
        id: "policy",
        title: "Write a policy for secretman",
        summary:
          "secretman reads the key's type, then encrypts and decrypts with it. Nothing else.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`vault policy write ${roleName} - <<'EOF'
path "transit/keys/${keyName}" {
  capabilities = ["read"]
}
path "transit/encrypt/${keyName}" {
  capabilities = ["update"]
}
path "transit/decrypt/${keyName}" {
  capabilities = ["update"]
}
EOF`}
            />
          </>
        ),
      },
      {
        id: "auth",
        title: "Let Vault verify secretman",
        summary: `Bind a Kubernetes auth role to the ${SECRETMAN_SERVICE_ACCOUNT} service account of the ${SECRETMAN_NAMESPACE} namespace.`,
        status: "manual",
        body: (
          <>
            <P>
              Configure the <Code>kubernetes</Code> auth method for the
              Cluster&apos;s Kubernetes API. Where does Vault run?
            </P>
            <OptionTabs
              label="Where Vault runs"
              options={[
                {
                  value: "inside",
                  label: "In this Kubernetes cluster",
                  content: (
                    <>
                      <P>
                        Run this in a Vault pod, for example{" "}
                        <Code>kubectl exec -it vault-0 -n vault -- sh</Code>.
                        Vault uses its own service account token and CA to
                        review tokens.
                      </P>
                      <CodeBlock
                        language="shell"
                        code={`vault auth enable kubernetes
vault write auth/kubernetes/config \\
  kubernetes_host="https://$KUBERNETES_SERVICE_HOST:$KUBERNETES_SERVICE_PORT"`}
                      />
                      <P>
                        Vault&apos;s service account must be allowed to call
                        the TokenReview API. The official Helm chart binds it
                        by default (<Code>server.authDelegator.enabled</Code>
                        ). This needs Vault 1.9.3 or later.
                      </P>
                    </>
                  ),
                },
                {
                  value: "outside",
                  label: "Outside the cluster",
                  content: (
                    <>
                      <P>
                        Vault reviews each login with the token secretman
                        presents, so that service account may call the
                        TokenReview API. Vault must reach the Kubernetes API
                        server.
                      </P>
                      <CodeBlock
                        language="shell"
                        code={`kubectl create clusterrolebinding octelium-secretman-tokenreview \\
  --clusterrole=system:auth-delegator \\
  --serviceaccount=${SECRETMAN_NAMESPACE}:${SECRETMAN_SERVICE_ACCOUNT}

kubectl config view --raw --minify --flatten \\
  -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' \\
  | base64 -d > cluster-ca.crt

vault auth enable kubernetes
vault write auth/kubernetes/config \\
  kubernetes_host="$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')" \\
  kubernetes_ca_cert=@cluster-ca.crt`}
                      />
                      <P>
                        Leave out <Code>kubernetes_ca_cert</Code> if the API
                        server has a publicly trusted certificate. If Vault
                        runs in another Kubernetes cluster, also set{" "}
                        <Code>disable_local_ca_jwt=true</Code>.
                      </P>
                    </>
                  ),
                },
              ]}
            />
            <P>Then create the role:</P>
            <CodeBlock
              language="shell"
              code={`vault write auth/kubernetes/role/${roleName} \\
  bound_service_account_names=${SECRETMAN_SERVICE_ACCOUNT} \\
  bound_service_account_namespaces=${SECRETMAN_NAMESPACE} \\
  token_policies=${roleName} \\
  token_ttl=1h`}
            />
            <Bullets>
              <Bullet>
                secretman renews its Vault token and signs in again when it
                expires, so a short TTL is fine.
              </Bullet>
              <Bullet>
                If you set <Code>audience</Code> on the role, use the
                Kubernetes API server&apos;s default audience: secretman
                presents its regular service account token.
              </Bullet>
            </Bullets>
          </>
        ),
      },
      configStep(ctx, {
        fields: [
          {
            label: "Vault address",
            value: address,
            placeholder: "https://vault.example.com:8200",
            hint: "Reachable from every control-plane node, with a publicly trusted certificate.",
          },
          {
            label: "Kubernetes auth role",
            value: role,
            placeholder: roleName,
          },
          {
            label: "Transit key",
            value: key,
            placeholder: keyName,
          },
        ],
      }),
      syncStep(ctx),
      rotateStep({
        summary:
          "Vault keeps every key version, so rotating never breaks the keys wrapped before.",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`vault write -f transit/keys/${keyName}/rotate
vault write transit/keys/${keyName}/config auto_rotate_period=2160h`}
            />
            <P>
              After a rotation, select <Strong>Synchronize now</Strong> to
              re-wrap every key with the latest version. Only then, and once no
              database backup needs the older versions, raise{" "}
              <Code>min_decryption_version</Code>.
            </P>
          </>
        ),
      }),
    ],
    faq: [
      {
        question: "The synchronization fails with “permission denied”",
        answer: (
          <>
            <P>
              The role&apos;s policies do not cover the key. Compare the paths
              with the key name exactly, and check the role:
            </P>
            <CodeBlock
              language="shell"
              code={`vault read auth/kubernetes/role/${roleName}
vault policy read ${roleName}`}
            />
          </>
        ),
      },
      {
        question: "The login fails or the service account is not authorized",
        answer: (
          <>
            <P>
              Vault could not review secretman&apos;s token. Check that the
              role is bound to <Code>{SECRETMAN_SERVICE_ACCOUNT}</Code> in{" "}
              <Code>{SECRETMAN_NAMESPACE}</Code>, that the reviewer has{" "}
              <Code>system:auth-delegator</Code>, and that Vault can reach the
              API server. Vault&apos;s audit log shows the reason.
            </P>
            <CodeBlock
              language="shell"
              code={`kubectl logs -n ${SECRETMAN_NAMESPACE} deployment/${SECRETMAN_DEPLOYMENT} --since=30m | grep -i vault`}
            />
          </>
        ),
      },
      {
        question: "“unsupported type” or “derived” key errors",
        answer: (
          <P>
            The Transit key is not a plain AEAD key. Create a new{" "}
            <Code>aes256-gcm96</Code> key, enter its name and synchronize.
          </P>
        ),
      },
      {
        question: "What is not supported yet?",
        answer: (
          <Table
            head={["Setting", "Current behavior"]}
            rows={[
              [
                "Mount paths",
                <>
                  Transit at <Code>transit/</Code> and Kubernetes auth at{" "}
                  <Code>auth/kubernetes/</Code>.
                </>,
              ],
              [
                "Namespaces",
                "The root namespace. Vault Enterprise and HCP Vault Dedicated namespaces cannot be selected.",
              ],
              [
                "TLS",
                "The certificate must chain to a public CA. A private CA cannot be added. http:// works but is not encrypted.",
              ],
              [
                "Regions",
                "One Region. Each Region signs in with its own Kubernetes API, and one auth mount verifies a single API server.",
              ],
            ]}
          />
        ),
      },
      {
        question: "What if Vault is unavailable?",
        answer: (
          <>
            <P>
              A running secretman keeps working: it holds the unwrapped keys
              in memory. A secretman that restarts cannot start until Vault is
              reachable, and Octelium components cannot read Secrets meanwhile.
              Run Vault highly available and monitor it.
            </P>
            <Aside icon={Info} title="Learn more">
              <ExternalLink href="https://developer.hashicorp.com/vault/docs/secrets/transit">
                Transit secrets engine
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://developer.hashicorp.com/vault/docs/auth/kubernetes">
                Kubernetes auth method
              </ExternalLink>
            </Aside>
          </>
        ),
      },
    ],
  };
};
