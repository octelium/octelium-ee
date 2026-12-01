import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  P,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { Info, ShieldCheck } from "lucide-react";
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
        authenticates with Microsoft Entra Workload ID: its Pods in every
        Region receive a Kubernetes service account token that a managed
        identity trusts, so no client secret is stored in the Cluster.
      </>
    ),
    duration: "About 25 minutes",
    requirements: [
      "A public OIDC issuer for each Region's cluster",
      "Role assignment rights",
      "kubectl access to the Cluster",
    ],
    flow: [
      flowNodes.secretman(
        "Its Pods have a service account token for the audience api://AzureADTokenExchange.",
      ),
      {
        icon: <ShieldCheck size={15} className="text-slate-600" />,
        title: "Entra ID trusts it",
        caption:
          "A federated credential of the managed identity matches the cluster's issuer and secretman's service account.",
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
        id: "issuer",
        title: "Publish the cluster's OIDC issuer",
        summary:
          "Entra ID checks secretman's token with the public signing keys of the cluster that issued it.",
        status: "manual",
        body: (
          <>
            <P>
              The Cluster already gives secretman its token, so the workload
              identity webhook and its pod label aren&apos;t needed. With
              several Regions, do this for each Region&apos;s cluster. Where
              does it run?
            </P>
            <OptionTabs
              label="Where the cluster runs"
              options={[
                {
                  value: "aks",
                  label: "AKS",
                  content: (
                    <>
                      <CodeBlock
                        language="shell"
                        code={`az aks update --resource-group <RESOURCE_GROUP> --name <CLUSTER> \\
  --enable-oidc-issuer

az aks show --resource-group <RESOURCE_GROUP> --name <CLUSTER> \\
  --query oidcIssuerProfile.issuerUrl -o tsv`}
                      />
                      <P>
                        The second command prints the issuer URL for the
                        federated credential.
                      </P>
                    </>
                  ),
                },
                {
                  value: "other",
                  label: "Other clusters",
                  content: (
                    <>
                      <P>
                        The API server&apos;s{" "}
                        <Code>--service-account-issuer</Code> must be a public
                        https URL that serves the cluster&apos;s OpenID
                        discovery document and signing keys (JWKS). See{" "}
                        <ExternalLink href="https://azure.github.io/azure-workload-identity/docs/installation/self-managed-clusters.html">
                          Azure Workload Identity for self-managed clusters
                        </ExternalLink>
                        . The issuer URL is the <Code>issuer</Code> field of:
                      </P>
                      <CodeBlock
                        language="shell"
                        code={`kubectl get --raw /.well-known/openid-configuration`}
                      />
                    </>
                  ),
                },
              ]}
            />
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
  --identity-name ${identity} --name ${identity}-<REGION> \\
  --issuer <ISSUER_URL> \\
  --subject ${SECRETMAN_SUBJECT} \\
  --audiences api://AzureADTokenExchange`}
            />
            <P>
              The role reads the key&apos;s metadata and wraps and unwraps
              with it. Create one federated credential per Region, each with
              that Region&apos;s issuer URL, one at a time. The audience{" "}
              <Code>api://AzureADTokenExchange</Code> is the one the Cluster
              requests.
            </P>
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
        question: "AADSTS70021: no matching federated identity record",
        answer: (
          <P>
            A federated credential takes a few minutes to propagate after it
            is created: wait and synchronize again. If it persists, its issuer
            must be exactly the OIDC issuer URL of the cluster whose secretman
            failed, its subject <Code>{SECRETMAN_SUBJECT}</Code> and its
            audience <Code>api://AzureADTokenExchange</Code>.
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
              issuer, with the same subject. A managed identity accepts up to
              20 federated credentials.
            </P>
            <Aside icon={Info} title="Learn more">
              <ExternalLink href="https://learn.microsoft.com/en-us/azure/aks/workload-identity-overview">
                Microsoft Entra Workload ID on AKS
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://learn.microsoft.com/en-us/entra/workload-id/workload-identity-federation-considerations">
                Federated credentials
              </ExternalLink>
            </Aside>
          </>
        ),
      },
      {
        question: "Does secretman need the AKS workload identity webhook?",
        answer: (
          <P>
            No. Every Region&apos;s secretman Pods mount a service account token
            for <Code>api://AzureADTokenExchange</Code> that the Cluster keeps
            across upgrades. The <Code>azure.workload.identity/use</Code> pod
            label and the service account annotations aren&apos;t needed.
          </P>
        ),
      },
      {
        question: "Does it work with Azure Government or Azure China?",
        answer: (
          <P>
            Not yet: secretman signs in to Microsoft Entra ID in the Azure
            public cloud only.
          </P>
        ),
      },
    ],
  };
};
