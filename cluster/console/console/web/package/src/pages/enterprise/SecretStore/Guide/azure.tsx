import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  P,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { Info, OctagonAlert, ShieldCheck } from "lucide-react";
import { BackendMark } from "../backends";
import type { GuideContext, GuideDefinition } from ".";
import {
  backupStep,
  configStep,
  currentValue,
  ExternalLink,
  flowNodes,
  rotateStep,
  SECRETMAN_DEPLOYMENT,
  SECRETMAN_NAMESPACE,
  SECRETMAN_SUBJECT,
  syncStep,
} from "./shared";

const vaultNameFromURL = (value?: string) => {
  if (!value) return undefined;
  try {
    return new URL(value).hostname.split(".")[0] || undefined;
  } catch {
    return undefined;
  }
};

export const getAzureGuide = (ctx: GuideContext): GuideDefinition => {
  const azure = (type: NonNullable<GuideContext["type"]>) =>
    type.oneofKind === "azureKeyVault" ? type.azureKeyVault : undefined;
  const clientID = currentValue(ctx, (type) => azure(type)?.clientID);
  const tenantID = currentValue(ctx, (type) => azure(type)?.tenantID);
  const vaultURL = currentValue(ctx, (type) => azure(type)?.vaultURL);
  const key = currentValue(ctx, (type) => azure(type)?.key);
  const vaultName = vaultNameFromURL(vaultURL) ?? "<VAULT_NAME>";
  const keyName = key ?? "octelium-kek";
  const identity = "octelium-secretman";

  return {
    title: "Wrap the keys with Azure Key Vault",
    intro: (
      <>
        The Cluster asks Azure Key Vault to wrap and unwrap its keys with an
        RSA key (RSA-OAEP-256) that never leaves the vault. secretman
        authenticates with Microsoft Entra Workload ID: a managed identity
        trusts its Kubernetes service account, so no client secret is stored
        in the Cluster.
      </>
    ),
    duration: "About 25 minutes",
    requirements: [
      "AKS with workload identity",
      "Role assignment rights",
      "kubectl access to the Cluster",
    ],
    flow: [
      flowNodes.secretman(
        "The workload identity webhook projects a service account token into its pod.",
      ),
      {
        icon: <ShieldCheck size={15} className="text-slate-600" />,
        title: "Entra ID trusts it",
        caption:
          "A federated credential of the managed identity matches secretman's service account.",
      },
      {
        icon: <BackendMark kind="azureKeyVault" size={16} />,
        title: "Key Vault wraps the keys",
        caption:
          "wrapKey and unwrapKey with RSA-OAEP-256. Each wrapped key records the key version.",
      },
      flowNodes.memory,
    ],
    steps: [
      backupStep(ctx),
      {
        id: "workload-identity",
        title: "Turn on workload identity in AKS",
        summary:
          "The OIDC issuer and the mutating webhook that projects the federated token.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`az aks update --resource-group <RESOURCE_GROUP> --name <CLUSTER> \\
  --enable-oidc-issuer --enable-workload-identity`}
            />
            <P>
              Other clusters need a publicly reachable OIDC issuer and the{" "}
              <ExternalLink href="https://azure.github.io/azure-workload-identity/docs/">
                Azure Workload Identity webhook
              </ExternalLink>
              .
            </P>
          </>
        ),
      },
      {
        id: "key",
        title: "Create the vault and the key",
        summary:
          "An RSA key allowed to wrap and unwrap, in a vault with purge protection.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`az keyvault create --resource-group <RESOURCE_GROUP> --name ${vaultName} \\
  --location <LOCATION> --enable-rbac-authorization true \\
  --enable-purge-protection true

az keyvault key create --vault-name ${vaultName} --name ${keyName} \\
  --kty RSA --size 3072 --ops wrapKey unwrapKey`}
            />
            <Bullets>
              <Bullet>
                Use <Code>--kty RSA-HSM</Code> in a Premium vault for an
                HSM-protected key.
              </Bullet>
              <Bullet>
                Purge protection cannot be turned off again, and it is what
                you want: a purged key makes every Secret unrecoverable.
              </Bullet>
            </Bullets>
          </>
        ),
      },
      {
        id: "identity",
        title: "Create a managed identity for secretman",
        summary:
          "Grant it the key only, then let it trust secretman's service account.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`az identity create --resource-group <RESOURCE_GROUP> --name ${identity}

az role assignment create \\
  --assignee-object-id "$(az identity show -g <RESOURCE_GROUP> -n ${identity} --query principalId -o tsv)" \\
  --assignee-principal-type ServicePrincipal \\
  --role "Key Vault Crypto Service Encryption User" \\
  --scope "$(az keyvault show -n ${vaultName} --query id -o tsv)/keys/${keyName}"

az identity federated-credential create --resource-group <RESOURCE_GROUP> \\
  --identity-name ${identity} --name ${identity} \\
  --issuer "$(az aks show -g <RESOURCE_GROUP> -n <CLUSTER> --query oidcIssuerProfile.issuerUrl -o tsv)" \\
  --subject ${SECRETMAN_SUBJECT} \\
  --audiences api://AzureADTokenExchange`}
            />
            <P>
              The role reads the key&apos;s metadata and wraps and unwraps
              with it. The audience <Code>api://AzureADTokenExchange</Code> is
              the default and recommended one.
            </P>
          </>
        ),
      },
      {
        id: "label",
        title: "Give secretman the federated token",
        summary:
          "The webhook only injects the token into pods that carry its label.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`kubectl patch deployment ${SECRETMAN_DEPLOYMENT} -n ${SECRETMAN_NAMESPACE} --type merge -p \\
  '{"spec":{"template":{"metadata":{"labels":{"azure.workload.identity/use":"true"}}}}}'

kubectl rollout status deployment/${SECRETMAN_DEPLOYMENT} -n ${SECRETMAN_NAMESPACE}
kubectl get pods -n ${SECRETMAN_NAMESPACE} -l octelium.com/component=secretman \\
  -o jsonpath='{.items[0].spec.containers[0].env[*].name}'`}
            />
            <P>
              The output must list <Code>AZURE_FEDERATED_TOKEN_FILE</Code>.
              The patch restarts secretman, so apply it while the SecretStore
              is in sync.
            </P>
            <Aside icon={OctagonAlert} title="Re-apply the label after every Cluster upgrade" tone="warning">
              Upgrades reset secretman&apos;s pod template and remove the
              label. Without the token, secretman cannot unwrap the keys and
              does not start. Re-apply the patch right after each upgrade, or
              add the label with an admission policy such as a Kyverno mutate
              rule.
            </Aside>
          </>
        ),
      },
      configStep(ctx, {
        intro: (
          <>
            Enter these values and save. Pasting a key identifier such as{" "}
            <Code>https://…/keys/{keyName}</Code> into{" "}
            <Strong>Vault URL</Strong> fills the key name too.
          </>
        ),
        fields: [
          {
            label: "Client ID",
            value: clientID,
            placeholder: "00000000-0000-0000-0000-000000000000",
            hint: (
              <Code>
                az identity show -g &lt;RESOURCE_GROUP&gt; -n {identity} --query
                clientId -o tsv
              </Code>
            ),
          },
          {
            label: "Tenant ID",
            value: tenantID,
            placeholder: "00000000-0000-0000-0000-000000000000",
            hint: <Code>az account show --query tenantId -o tsv</Code>,
          },
          {
            label: "Vault URL",
            value: vaultURL,
            placeholder: `https://${vaultName}.vault.azure.net`,
          },
          { label: "Key", value: key, placeholder: keyName },
        ],
      }),
      syncStep(ctx),
      rotateStep({
        summary:
          "A new version wraps keys from the next synchronization. Older versions must stay enabled.",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`az keyvault key rotate --vault-name ${vaultName} --name ${keyName}`}
            />
            <P>
              Then select <Strong>Synchronize now</Strong>. Each wrapped key
              names the version that wrapped it, so keep older versions
              enabled until a synchronization succeeds and no database backup
              needs them.
            </P>
          </>
        ),
      }),
    ],
    faq: [
      {
        question: "“no token file specified” in secretman's logs",
        answer: (
          <P>
            The webhook did not inject the federated token. Check that
            workload identity is enabled and that secretman&apos;s pod
            template has the <Code>azure.workload.identity/use</Code> label,
            then restart it.
          </P>
        ),
      },
      {
        question: "AADSTS70021: no matching federated identity record",
        answer: (
          <P>
            A federated credential takes a few minutes to propagate after it
            is created: wait and synchronize again. If it persists, its issuer
            must be the cluster&apos;s OIDC issuer URL exactly, its subject{" "}
            <Code>{SECRETMAN_SUBJECT}</Code> and its audience{" "}
            <Code>api://AzureADTokenExchange</Code>.
          </P>
        ),
      },
      {
        question: "403 Forbidden from Key Vault",
        answer: (
          <P>
            The identity lacks the role on the key, or the vault firewall
            blocks the control-plane nodes. Role assignments can take a few
            minutes to apply.
          </P>
        ),
      },
      {
        question: "Does it work with several Regions?",
        answer: (
          <>
            <P>
              Yes. Add one federated credential per Region&apos;s cluster
              issuer, with the same subject, and label secretman in every
              Region. A managed identity accepts up to 20 federated
              credentials.
            </P>
            <Aside icon={Info} title="Learn more">
              <ExternalLink href="https://learn.microsoft.com/en-us/azure/aks/workload-identity-deploy-cluster">
                AKS workload identity
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://learn.microsoft.com/en-us/entra/workload-id/workload-identity-federation-considerations">
                Federated credentials
              </ExternalLink>
            </Aside>
          </>
        ),
      },
    ],
  };
};
