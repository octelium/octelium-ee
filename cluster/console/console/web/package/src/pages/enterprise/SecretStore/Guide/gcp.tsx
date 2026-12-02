import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  P,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { Info, Network, OctagonAlert } from "lucide-react";
import { BackendMark } from "../backends";
import type { GuideContext, GuideDefinition } from ".";
import {
  backupStep,
  configStep,
  currentValue,
  ExternalLink,
  flowNodes,
  rotateStep,
  SECRETMAN_NAMESPACE,
  SECRETMAN_SERVICE_ACCOUNT,
  syncStep,
} from "./shared";

export const getGCPGuide = (ctx: GuideContext): GuideDefinition => {
  const gcp = (type: NonNullable<GuideContext["type"]>) =>
    type.oneofKind === "googleCloudKeyManagementService"
      ? type.googleCloudKeyManagementService
      : undefined;
  const project = currentValue(ctx, (type) => gcp(type)?.project);
  const location = currentValue(ctx, (type) => gcp(type)?.location);
  const keyRing = currentValue(ctx, (type) => gcp(type)?.keyRing);
  const key = currentValue(ctx, (type) => gcp(type)?.key);
  const projectID = project ?? "<PROJECT_ID>";
  const locationName = location ?? "global";
  const keyRingName = keyRing ?? "octelium";
  const keyName = key ?? "octelium-kek";
  const keyFlags = `--keyring ${keyRingName} --location ${locationName} --project ${projectID}`;
  const principal = `principal://iam.googleapis.com/projects/<CLUSTER_PROJECT_NUMBER>/locations/global/workloadIdentityPools/<CLUSTER_PROJECT_ID>.svc.id.goog/subject/ns/${SECRETMAN_NAMESPACE}/sa/${SECRETMAN_SERVICE_ACCOUNT}`;

  return {
    title: "Wrap the keys with Google Cloud KMS",
    intro: (
      <>
        The Cluster asks Cloud KMS to encrypt and decrypt its data encryption
        keys with a symmetric key that never leaves Google Cloud. secretman
        authenticates with Workload Identity Federation for GKE, so no service
        account key is stored in the Cluster.
      </>
    ),
    duration: "About 15 minutes",
    requirements: ["GKE cluster", "Cloud KMS administrator", "kubectl access to the Cluster"],
    flow: [
      flowNodes.secretman(
        "Application Default Credentials ask the GKE metadata server for a token.",
      ),
      {
        icon: <Network size={15} className="text-slate-600" />,
        title: "GKE federates it",
        caption: `Its Kubernetes service account becomes an IAM principal of the cluster's workload pool.`,
      },
      {
        icon: <BackendMark kind="googleCloudKeyManagementService" size={16} />,
        title: "Cloud KMS wraps the keys",
        caption:
          "Encrypt and Decrypt with additional authenticated data and CRC32C checks. Each wrapped key records its key version.",
      },
      flowNodes.memory,
    ],
    steps: [
      backupStep(ctx),
      {
        id: "workload-identity",
        title: "Turn on Workload Identity Federation for GKE",
        summary:
          "secretman runs on the control-plane nodes, so their node pool needs the GKE metadata server.",
        status: "manual",
        body: (
          <>
            <P>
              It is always on in Autopilot clusters. On Standard clusters,
              find the node pool of the nodes labeled{" "}
              <Code>octelium.com/node-mode-controlplane</Code>, then enable
              it:
            </P>
            <CodeBlock
              language="shell"
              code={`kubectl get nodes -l octelium.com/node-mode-controlplane \\
  -L cloud.google.com/gke-nodepool

gcloud container clusters update <CLUSTER> --location <CLUSTER_LOCATION> \\
  --workload-pool=<CLUSTER_PROJECT_ID>.svc.id.goog

gcloud container node-pools update <NODE_POOL> --cluster <CLUSTER> \\
  --location <CLUSTER_LOCATION> --workload-metadata=GKE_METADATA`}
            />
            <Aside icon={OctagonAlert} title="Workloads on that node pool change identity" tone="warning">
              The node pool update takes effect immediately: its workloads can
              no longer use the nodes&apos; service account. Check the other
              workloads of that pool first.
            </Aside>
          </>
        ),
      },
      {
        id: "key",
        title: "Create the key ring and the key",
        summary:
          "A symmetric encryption key. Pick the location closest to the Cluster.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`gcloud services enable cloudkms.googleapis.com --project ${projectID}

gcloud kms keyrings create ${keyRingName} \\
  --location ${locationName} --project ${projectID}

gcloud kms keys create ${keyName} ${keyFlags} \\
  --purpose encryption`}
            />
            <Bullets>
              <Bullet>
                Add <Code>--protection-level hsm</Code> for a key that lives
                in a Cloud HSM.
              </Bullet>
              <Bullet>
                Destroying a key version permanently deletes its key material,
                and every Secret whose keys it wrapped. Restrict who can
                destroy or disable versions of this key.
              </Bullet>
            </Bullets>
          </>
        ),
      },
      {
        id: "grant",
        title: "Let secretman use the key",
        summary:
          "Grant Encrypter/Decrypter on this key only, directly to secretman's federated principal.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`gcloud projects describe <CLUSTER_PROJECT_ID> --format='value(projectNumber)'

gcloud kms keys add-iam-policy-binding ${keyName} ${keyFlags} \\
  --role roles/cloudkms.cryptoKeyEncrypterDecrypter \\
  --member "${principal}"`}
            />
            <P>
              No Google service account and no JSON key are involved. The
              cluster project can differ from the key&apos;s project.
            </P>
          </>
        ),
      },
      configStep(ctx, {
        intro: (
          <>
            Enter these values and save. Pasting a full key name such as{" "}
            <Code>projects/…/cryptoKeys/…</Code> into <Strong>Key</Strong>{" "}
            fills all four fields.
          </>
        ),
        fields: [
          { label: "Project", value: project, placeholder: "my-project-id" },
          { label: "Location", value: location, placeholder: locationName },
          { label: "Key ring", value: keyRing, placeholder: keyRingName },
          { label: "Key", value: key, placeholder: keyName },
        ],
      }),
      syncStep(ctx),
      rotateStep({
        summary:
          "A rotation adds a primary version. Older versions keep decrypting.",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`gcloud kms keys update ${keyName} ${keyFlags} \\
  --rotation-period 90d`}
            />
            <P>
              After a rotation, select <Strong>Synchronize now</Strong> to
              re-wrap every key with the new primary version. Older versions
              only decrypt while they are enabled: keep them enabled while any
              database backup needs them.
            </P>
            <P>
              To move to another key, grant secretman&apos;s principal
              Encrypter/Decrypter on it, enter it in Octelium and select{" "}
              <Strong>Synchronize now</Strong>. Each wrapped key names the key
              version that wrapped it and is decrypted with that version&apos;s
              key, so keep the previous key enabled and granted until a
              synchronization succeeds and no database backup needs it.
            </P>
          </>
        ),
      }),
    ],
    faq: [
      {
        question: "PERMISSION_DENIED on cloudkms.cryptoKeyVersions.useToEncrypt",
        answer: (
          <P>
            Either the binding does not match secretman&apos;s principal (check
            the cluster&apos;s project number and ID in the member, the
            namespace <Code>{SECRETMAN_NAMESPACE}</Code> and the service
            account <Code>{SECRETMAN_SERVICE_ACCOUNT}</Code>), or the node pool
            that runs secretman does not use <Code>GKE_METADATA</Code>, so it
            calls Cloud KMS as the nodes&apos; service account. IAM changes can
            take a few minutes to apply.
          </P>
        ),
      },
      {
        question: "Can I use Cloud KMS outside GKE?",
        answer: (
          <P>
            Not yet. secretman uses Application Default Credentials, and its
            pod cannot be given a workload identity credential file. On
            Compute Engine nodes without workload identity it would act as the
            node&apos;s service account, which every pod on the node shares.
          </P>
        ),
      },
      {
        question: "Does it work with several Regions?",
        answer: (
          <>
            <P>
              Yes. GKE clusters in the same project share one workload pool,
              so the binding covers every Region&apos;s secretman. Add one
              binding per project for clusters in other projects. The same
              sharing applies to any cluster of the project with an{" "}
              <Code>{SECRETMAN_NAMESPACE}</Code> namespace and a service
              account of that name, so keep untrusted clusters in other
              projects.
            </P>
            <Aside icon={Info} title="Learn more">
              <ExternalLink href="https://docs.cloud.google.com/kubernetes-engine/docs/how-to/workload-identity">
                Workload Identity Federation for GKE
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://docs.cloud.google.com/kms/docs/rotate-key">
                Cloud KMS key rotation
              </ExternalLink>
            </Aside>
          </>
        ),
      },
    ],
  };
};
