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
import { getVaultMount } from "../state";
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
  SECRETMAN_SUBJECT,
  syncStep,
} from "./shared";

export const getVaultGuide = (ctx: GuideContext): GuideDefinition => {
  const vault = (type: NonNullable<GuideContext["type"]>) =>
    type.oneofKind === "hashicorpVault" ? type.hashicorpVault : undefined;
  const address = currentValue(ctx, (type) => vault(type)?.address);
  const role = currentValue(ctx, (type) => vault(type)?.role);
  const key = currentValue(ctx, (type) => vault(type)?.key);
  const namespace = currentValue(ctx, (type) => vault(type)?.namespace);
  const authMount = currentValue(ctx, (type) => vault(type)?.authMount);
  const transitMount = currentValue(ctx, (type) => vault(type)?.transitMount);
  const keyName = key ?? "octelium-kek";
  const roleName = role ?? "octelium-secretman";
  const transit = getVaultMount(transitMount ?? "", "transit");
  const kubernetesAuth = getVaultMount(authMount ?? "", "kubernetes");
  const jwtAuth = getVaultMount(authMount ?? "", "jwt");
  const enable = (type: string, path: string) =>
    path === type
      ? `vault auth enable ${type}`
      : `vault auth enable -path=${path} ${type}`;
  const namespaceLine = namespace ? `export VAULT_NAMESPACE=${namespace}\n` : "";
  const kubernetesRole = `vault write auth/${kubernetesAuth}/role/${roleName} \\
  bound_service_account_names=${SECRETMAN_SERVICE_ACCOUNT} \\
  bound_service_account_namespaces=${SECRETMAN_NAMESPACE} \\
  audience=vault \\
  token_policies=${roleName} \\
  token_ttl=1h`;

  return {
    title: "Wrap the keys with HashiCorp Vault",
    intro: (
      <>
        The Cluster asks Vault&apos;s Transit secrets engine to wrap and unwrap
        its data encryption keys with a key that never leaves Vault. secretman
        signs in with a Kubernetes service account token issued for Vault,
        through Vault&apos;s Kubernetes or JWT auth method, so no Vault token
        is stored in the Cluster.
      </>
    ),
    duration: "About 20 minutes",
    requirements: ["Vault administrator", "kubectl access to the Cluster"],
    flow: [
      flowNodes.secretman(
        "It presents a service account token with the audience vault, which the Kubernetes API itself does not accept.",
      ),
      {
        icon: <Fingerprint size={15} className="text-slate-600" />,
        title: "Vault checks the token",
        caption:
          "The Kubernetes auth method asks the Kubernetes API to confirm it, or the JWT auth method checks its signature. Vault then issues a short-lived Vault token.",
      },
      {
        icon: <BackendMark kind="hashicorpVault" size={16} />,
        title: "Transit wraps the keys",
        caption: `secretman calls ${transit}/encrypt and ${transit}/decrypt with ${keyName}.`,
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
              code={`${namespaceLine}${
                transit === "transit"
                  ? "vault secrets enable transit"
                  : `vault secrets enable -path=${transit} transit`
              }
vault write -f ${transit}/keys/${keyName}`}
            />
            <Bullets>
              <Bullet>
                Any mount path works: enter it as the Transit mount if it is
                not <Code>transit</Code>.
              </Bullet>
              <Bullet>
                With Vault Enterprise or HCP Vault Dedicated, run every command
                of this guide in the namespace you enter in Octelium, e.g.{" "}
                <Code>export VAULT_NAMESPACE=admin</Code>. HCP Vault Dedicated
                reserves the root namespace.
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
path "${transit}/keys/${keyName}" {
  capabilities = ["read"]
}
path "${transit}/encrypt/${keyName}" {
  capabilities = ["update"]
}
path "${transit}/decrypt/${keyName}" {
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
        summary: `Bind a role to the ${SECRETMAN_SERVICE_ACCOUNT} service account of the ${SECRETMAN_NAMESPACE} namespace and the audience vault.`,
        status: "manual",
        body: (
          <>
            <P>
              The Cluster mounts a service account token with the audience{" "}
              <Code>vault</Code> into secretman. The Kubernetes API itself does
              not accept it, so the token cannot call the TokenReview API.
              Where does Vault run?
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
                        code={`${enable("kubernetes", kubernetesAuth)}
vault write auth/${kubernetesAuth}/config \\
  kubernetes_host="https://$KUBERNETES_SERVICE_HOST:$KUBERNETES_SERVICE_PORT"
${kubernetesRole}`}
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
                        Vault reviews each login with the token of a reviewer
                        service account that may call the TokenReview API.
                        Vault must reach the Kubernetes API server.
                      </P>
                      <CodeBlock
                        language="shell"
                        code={`kubectl create serviceaccount vault-token-reviewer -n default
kubectl create clusterrolebinding vault-token-reviewer \\
  --clusterrole=system:auth-delegator \\
  --serviceaccount=default:vault-token-reviewer
kubectl apply -f - <<EOF
apiVersion: v1
kind: Secret
metadata:
  name: vault-token-reviewer
  namespace: default
  annotations:
    kubernetes.io/service-account.name: vault-token-reviewer
type: kubernetes.io/service-account-token
EOF

kubectl config view --raw --minify --flatten \\
  -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' \\
  | base64 -d > cluster-ca.crt

${enable("kubernetes", kubernetesAuth)}
vault write auth/${kubernetesAuth}/config \\
  token_reviewer_jwt="$(kubectl get secret vault-token-reviewer -n default -o jsonpath='{.data.token}' | base64 -d)" \\
  kubernetes_host="$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')" \\
  kubernetes_ca_cert=@cluster-ca.crt
${kubernetesRole}`}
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
                {
                  value: "regions",
                  label: "Several Regions",
                  content: (
                    <>
                      <P>
                        A Kubernetes auth mount verifies the tokens of a single
                        Kubernetes cluster. When the Cluster&apos;s Regions run
                        in several Kubernetes clusters, use one JWT auth mount
                        that trusts the service account signing key of each.
                        Fetch the keys from every Region&apos;s cluster:
                      </P>
                      <CodeBlock
                        language="shell"
                        code={`kubectl get --raw "$(kubectl get --raw /.well-known/openid-configuration | jq -r '.jwks_uri' | sed -r 's/.*\\.[^/]+(.*)/\\1/')"`}
                      />
                      <P>
                        Convert each key to PEM, then configure the mount with
                        all of them and create the role:
                      </P>
                      <CodeBlock
                        language="shell"
                        code={`${enable("jwt", jwtAuth)}
vault write auth/${jwtAuth}/config \\
  jwt_validation_pubkeys="<REGION_1_PUBLIC_KEY_PEM>","<REGION_2_PUBLIC_KEY_PEM>"
vault write auth/${jwtAuth}/role/${roleName} \\
  role_type=jwt \\
  bound_audiences=vault \\
  user_claim=sub \\
  bound_subject=${SECRETMAN_SUBJECT} \\
  token_policies=${roleName} \\
  token_ttl=1h`}
                      />
                      <Bullets>
                        <Bullet>
                          Enter <Code>{jwtAuth}</Code> as the auth mount.
                        </Bullet>
                        <Bullet>
                          On kubeadm clusters, <Code>/etc/kubernetes/pki/sa.pub</Code>{" "}
                          on a control-plane node is already the PEM key.
                        </Bullet>
                        <Bullet>
                          Vault does not ask Kubernetes about these tokens, so
                          a token stays valid until it expires after 10
                          minutes. Update the keys when you add a Region or a
                          cluster rotates its signing key.
                        </Bullet>
                      </Bullets>
                    </>
                  ),
                },
              ]}
            />
            <Bullets>
              <Bullet>
                secretman renews its Vault token and signs in again with a
                fresh service account token when it can no longer renew it, so
                a short TTL is fine.
              </Bullet>
              <Bullet>
                secretman revokes the Vault tokens it no longer needs, which
                Vault&apos;s default policy allows.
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
            hint: "Reachable from the control-plane nodes of every Region. Add its CA under Trusted CA certificates if its certificate is not publicly trusted. http:// sends the tokens and the keys unencrypted.",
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
          {
            label: "Auth mount",
            value: authMount,
            placeholder: "kubernetes",
            hint: "Only if the auth method is not at auth/kubernetes, e.g. jwt for several Regions.",
          },
          {
            label: "Transit mount",
            value: transitMount,
            placeholder: "transit",
            hint: "Only if Transit is not mounted at transit/.",
          },
          {
            label: "Namespace",
            value: namespace,
            placeholder: "Root namespace",
            hint: "Vault Enterprise or HCP Vault Dedicated only, e.g. admin.",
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
              code={`vault write -f ${transit}/keys/${keyName}/rotate
vault write ${transit}/keys/${keyName}/config auto_rotate_period=2160h`}
            />
            <P>
              After a rotation, select <Strong>Synchronize now</Strong> to
              re-wrap every key with the latest version. Only then, and once no
              database backup needs the older versions, raise{" "}
              <Code>min_decryption_version</Code>.
            </P>
            <P>
              To move to another Transit key or mount in the same Vault, add it
              to secretman&apos;s policy, enter it in Octelium and select{" "}
              <Strong>Synchronize now</Strong>. Each wrapped key names the
              Transit mount and key that wrapped it and is decrypted with that
              key, so keep the previous key in the policy until a
              synchronization succeeds and no database backup needs it.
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
              with the Transit mount and key name exactly, and check the role:
            </P>
            <CodeBlock
              language="shell"
              code={`vault read auth/${kubernetesAuth}/role/${roleName}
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
              Vault could not verify secretman&apos;s token. Check that the
              role is bound to <Code>{SECRETMAN_SERVICE_ACCOUNT}</Code> in{" "}
              <Code>{SECRETMAN_NAMESPACE}</Code> and to the audience{" "}
              <Code>vault</Code>, that the auth mount and namespace match, and,
              for the Kubernetes auth method, that the reviewer has{" "}
              <Code>system:auth-delegator</Code> and that Vault can reach the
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
        question: "“certificate signed by unknown authority”",
        answer: (
          <P>
            Vault&apos;s certificate is not publicly trusted. Paste the PEM
            certificate of the CA that issued it under{" "}
            <Strong>Trusted CA certificates</Strong>, save and synchronize.
          </P>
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
        question: "What is not supported?",
        answer: (
          <Table
            head={["Setting", "Current behavior"]}
            rows={[
              [
                "Auth methods",
                "Kubernetes or JWT with secretman's service account token. AppRole, Vault tokens and TLS certificates cannot be used.",
              ],
              [
                "TLS client certificates",
                "A Vault listener that requires client certificates cannot be used.",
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
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://developer.hashicorp.com/vault/docs/auth/jwt/oidc-providers/kubernetes">
                JWT auth with Kubernetes
              </ExternalLink>
            </Aside>
          </>
        ),
      },
    ],
  };
};
