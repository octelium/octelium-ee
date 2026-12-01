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
import { Button } from "@mantine/core";
import { ArrowRight, FileLock2, KeyRound, ShieldAlert } from "lucide-react";
import { BackendMark, BACKENDS, StoreKind } from "../backends";
import type { GuideContext, GuideDefinition } from ".";
import {
  ExternalLink,
  flowNodes,
  KEK_BACKUP,
  KEK_RESTORE,
  SECRETMAN_NAMESPACE,
  SyncOverview,
  syncStatus,
} from "./shared";

const PLATFORMS: Record<Exclude<StoreKind, "kubernetes">, {
  where: string;
  identity: string;
  note?: string;
}> = {
  hashicorpVault: {
    where: "Any cluster that Vault can verify",
    identity: "Kubernetes auth role",
    note: "One Region only",
  },
  awsKeyManagementService: {
    where: "EKS, or a cluster with a public OIDC issuer",
    identity: "EKS Pod Identity, IRSA or a role ARN",
  },
  googleCloudKeyManagementService: {
    where: "GKE",
    identity: "Workload Identity Federation for GKE",
  },
  azureKeyVault: {
    where: "AKS, or a cluster with the Workload ID webhook",
    identity: "Managed identity, federated",
    note: "Re-apply a pod label after upgrades",
  },
};

export const getKubernetesGuide = (ctx: GuideContext): GuideDefinition => {
  const state = syncStatus(ctx);

  return {
    title: "Keep the key in Kubernetes",
    intro: (
      <>
        Every Cluster starts with this backend. A random 256-bit key in the{" "}
        <Code>sys-init-kek</Code> Kubernetes Secret wraps the keys that encrypt
        your Octelium Secrets. It needs no setup, but anyone who can read both
        that Kubernetes Secret and the database can decrypt every Octelium
        Secret. Harden it, back it up, and move to an external key management
        service for production.
      </>
    ),
    duration: "About 10 minutes",
    requirements: ["kubectl access to the Cluster"],
    flow: [
      {
        icon: <KeyRound size={15} className="text-slate-600" />,
        title: "Secrets are encrypted",
        caption:
          "Each Secret value is encrypted with AES-256-GCM by a data encryption key.",
      },
      {
        icon: <FileLock2 size={15} className="text-slate-600" />,
        title: "Data keys are wrapped",
        caption:
          "secretman wraps every data encryption key with the key encryption key.",
      },
      {
        icon: <BackendMark kind="kubernetes" size={16} />,
        title: "Kubernetes holds the key",
        caption: `The key encryption key is the sys-init-kek Secret, mounted into secretman.`,
      },
      flowNodes.memory,
    ],
    steps: [
      {
        id: "restrict",
        title: "Restrict who can read the key",
        summary:
          "With this backend, reading one Kubernetes Secret is enough to decrypt the database.",
        status: "manual",
        body: (
          <>
            <Bullets>
              <Bullet>
                Only Cluster administrators should be able to{" "}
                <Code>get</Code>, <Code>list</Code> or <Code>watch</Code>{" "}
                Secrets in the <Code>{SECRETMAN_NAMESPACE}</Code> namespace.
                Check a user or a service account (this needs impersonation
                rights) with:
              </Bullet>
            </Bullets>
            <CodeBlock
              language="shell"
              code={`kubectl auth can-i get secret/sys-init-kek -n ${SECRETMAN_NAMESPACE} --as=<USER>`}
            />
            <Bullets>
              <Bullet>
                Encrypt Kubernetes Secrets at rest in etcd: EKS does it by
                default from Kubernetes 1.28, GKE with application-layer
                secrets encryption, AKS with KMS data encryption, and
                self-managed clusters with an{" "}
                <ExternalLink href="https://kubernetes.io/docs/tasks/administer-cluster/encrypt-data/">
                  EncryptionConfiguration
                </ExternalLink>{" "}
                on self-managed clusters.
              </Bullet>
              <Bullet>
                Keep etcd snapshots and node disks as protected as the
                database backups.
              </Bullet>
            </Bullets>
          </>
        ),
      },
      {
        id: "backup",
        title: "Back up the key with the database",
        summary:
          "A database backup cannot be decrypted without this exact key.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={KEK_BACKUP}
            />
            <Bullets>
              <Bullet>
                Store the file encrypted, away from the database backups, and
                test that you can restore both together.
              </Bullet>
              <Bullet>
                Never delete or replace the <Code>sys-init-kek</Code> Secret:
                secretman could not start and every Secret would be lost. Keep
                it even after moving to another backend, so that you can switch
                back.
              </Bullet>
              <Bullet>
                Regions that join the Cluster receive a copy of this Secret.
              </Bullet>
            </Bullets>
          </>
        ),
      },
      {
        id: "status",
        title: "Check the current state",
        summary: ctx.isCurrent
          ? ctx.health.title
          : "This SecretStore uses another backend at the moment.",
        status: state.status,
        statusLabel: state.label,
        body: ctx.isCurrent ? (
          <>
            <SyncOverview ctx={ctx} />
            <P>{ctx.health.detail}</P>
            {ctx.health.key !== "initial" && ctx.health.key !== "synced" && (
              <Aside icon={ShieldAlert} title="Synchronize after switching back" tone="warning">
                If you switched back to Kubernetes from another backend, select{" "}
                <Strong>Synchronize now</Strong> so that every key is wrapped
                by <Code>sys-init-kek</Code> again.
              </Aside>
            )}
          </>
        ) : (
          <P>
            To switch back to Kubernetes, select it in the{" "}
            <Strong>Configure</Strong> tab, save, then select{" "}
            <Strong>Synchronize now</Strong>. The <Code>sys-init-kek</Code>{" "}
            Secret must still exist.
          </P>
        ),
      },
      {
        id: "production",
        title: "Choose a backend for production",
        summary:
          "An external service keeps the key outside the Cluster, audits every use and can revoke access.",
        status: "manual",
        optional: true,
        body: (
          <>
            <Table
              head={["Backend", "Runs on", "secretman signs in with", ""]}
              rows={BACKENDS.filter((backend) => backend.kind !== "kubernetes").map(
                (backend) => {
                  const info =
                    PLATFORMS[backend.kind as Exclude<StoreKind, "kubernetes">];
                  return [
                    <span className="inline-flex items-center gap-1.5 font-semibold text-slate-800">
                      <BackendMark kind={backend.kind} size={14} />
                      {backend.label}
                    </span>,
                    <>
                      {info.where}
                      {info.note && (
                        <span className="block text-micro text-amber-700">
                          {info.note}
                        </span>
                      )}
                    </>,
                    info.identity,
                    <Button
                      size="compact-xs"
                      variant="default"
                      rightSection={<ArrowRight size={12} strokeWidth={2.4} />}
                      onClick={() => ctx.select(backend.kind)}
                    >
                      Guide
                    </Button>,
                  ];
                },
              )}
            />
            <P>
              Each guide prepares the key and the identity first. Switching
              then takes one save and one synchronization, without downtime.
            </P>
          </>
        ),
      },
    ],
    faq: [
      {
        question: "Is the Kubernetes backend safe for production?",
        answer: (
          <P>
            It encrypts Secrets at rest in the database, but the key sits in
            the same Cluster. Anyone with read access to Kubernetes Secrets in
            the <Code>{SECRETMAN_NAMESPACE}</Code> namespace and to the
            database, or to their backups, can decrypt everything. An external
            backend adds a separate access control, an audit trail and the
            ability to revoke the key.
          </P>
        ),
      },
      {
        question: "Do I need to synchronize?",
        answer: (
          <P>
            Not while the Cluster uses the key created at installation. You
            synchronize after switching to another backend or back to this one.
          </P>
        ),
      },
      {
        question: "What happens if sys-init-kek is lost?",
        answer: (
          <>
            <P>
              secretman cannot unwrap the data encryption keys and does not
              start, so Octelium components cannot read any Secret. Recreate
              the Secret from your backup, then restart secretman:
            </P>
            <CodeBlock language="shell" code={KEK_RESTORE} />
          </>
        ),
      },
    ],
  };
};
