import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  P,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { BadgeCheck, Info } from "lucide-react";
import { BackendMark } from "../backends";
import { AWS_KMS_ARN_PATTERN, getAWSPartition } from "../state";
import type { GuideContext, GuideDefinition } from ".";
import {
  backupStep,
  configStep,
  currentValue,
  ExternalLink,
  flowNodes,
  OptionTabs,
  restartNote,
  rotateStep,
  SECRETMAN_NAMESPACE,
  SECRETMAN_SERVICE_ACCOUNT,
  SECRETMAN_SUBJECT,
  syncStep,
} from "./shared";

export const getAWSGuide = (ctx: GuideContext): GuideDefinition => {
  const aws = (type: NonNullable<GuideContext["type"]>) =>
    type.oneofKind === "awsKeyManagementService"
      ? type.awsKeyManagementService
      : undefined;
  const keyID = currentValue(ctx, (type) => aws(type)?.keyID);
  const region = currentValue(ctx, (type) => aws(type)?.region);
  const roleARN = currentValue(ctx, (type) => aws(type)?.roleARN);
  const regionName = region ?? "us-east-1";
  const { partition } = getAWSPartition(regionName);
  const keyARN =
    keyID && AWS_KMS_ARN_PATTERN.test(keyID) && keyID.includes(":key/")
      ? keyID
      : "<KEY_ARN>";
  const roleName = roleARN?.split("/").pop() ?? "octelium-secretman";
  const roleArnValue =
    roleARN ?? `arn:${partition}:iam::<ACCOUNT_ID>:role/${roleName}`;

  const policy = `{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "OcteliumSecretStore",
      "Effect": "Allow",
      "Action": ["kms:Encrypt", "kms:Decrypt"],
      "Resource": "${keyARN}"
    }
  ]
}`;

  const createRole = (trust: string) => `aws iam create-role --role-name ${roleName} \\
  --assume-role-policy-document file://${trust}
aws iam put-role-policy --role-name ${roleName} \\
  --policy-name octelium-secretstore \\
  --policy-document file://octelium-secretstore-kms.json`;

  const oidcTrust = `{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": {
        "Federated": "arn:${partition}:iam::<ACCOUNT_ID>:oidc-provider/<ISSUER_WITHOUT_HTTPS>"
      },
      "Action": "sts:AssumeRoleWithWebIdentity",
      "Condition": {
        "StringEquals": {
          "<ISSUER_WITHOUT_HTTPS>:sub": "${SECRETMAN_SUBJECT}",
          "<ISSUER_WITHOUT_HTTPS>:aud": "sts.amazonaws.com"
        }
      }
    }
  ]
}`;

  return {
    title: "Wrap the keys with AWS KMS",
    intro: (
      <>
        The Cluster asks AWS KMS to encrypt and decrypt its data encryption
        keys with a symmetric KMS key that never leaves AWS. secretman gets
        short-lived AWS credentials for its Kubernetes service account, so no
        access key is stored in the Cluster.
      </>
    ),
    duration: "About 20 minutes",
    requirements: [
      "IAM and KMS administrator",
      "A public OIDC issuer for each Region's cluster, or EKS Pod Identity",
      "kubectl access to the Cluster",
    ],
    flow: [
      flowNodes.secretman(
        "With a role ARN, it presents its own service account token for sts.amazonaws.com. Without one, it uses EKS Pod Identity.",
      ),
      {
        icon: <BadgeCheck size={15} className="text-slate-600" />,
        title: "AWS trusts it",
        caption:
          "The IAM role trusts each Region's cluster issuer, or EKS Pod Identity, and AWS returns temporary credentials.",
      },
      {
        icon: <BackendMark kind="awsKeyManagementService" size={16} />,
        title: "KMS wraps the keys",
        caption:
          "Encrypt and Decrypt with an Octelium encryption context. Each wrapped key records the ARN of the KMS key that wrapped it.",
      },
      flowNodes.memory,
    ],
    steps: [
      backupStep(ctx),
      {
        id: "key",
        title: "Create a KMS key",
        summary:
          "A symmetric encryption key in the AWS Region closest to the Cluster.",
        status: "manual",
        body: (
          <>
            <CodeBlock
              language="shell"
              code={`aws kms create-key --region ${regionName} \\
  --description "Octelium SecretStore key" \\
  --key-spec SYMMETRIC_DEFAULT --key-usage ENCRYPT_DECRYPT \\
  --query KeyMetadata.Arn --output text

aws kms create-alias --region ${regionName} \\
  --alias-name alias/octelium-kek --target-key-id <KEY_ARN>

aws kms enable-key-rotation --region ${regionName} --key-id <KEY_ARN>`}
            />
            <Bullets>
              <Bullet>
                The default key policy lets IAM policies grant access. If you
                use a custom key policy, allow the role there too.
              </Bullet>
              <Bullet>
                Scheduling the key for deletion destroys every Secret once the
                waiting period ends. Restrict <Code>kms:ScheduleKeyDeletion</Code>.
              </Bullet>
              <Bullet>
                AWS managed keys (<Code>alias/aws/…</Code>) can&apos;t be used:
                AWS services use them on your behalf only.
              </Bullet>
            </Bullets>
          </>
        ),
      },
      {
        id: "policy",
        title: "Write the permissions policy",
        summary: "Encrypt and Decrypt on this key, nothing else.",
        status: "manual",
        body: (
          <>
            <P>
              Save it as <Code>octelium-secretstore-kms.json</Code>. The
              resource must be the key ARN, not an alias.
            </P>
            <CodeBlock language="json" title="IAM policy" code={policy} />
          </>
        ),
      },
      {
        id: "identity",
        title: "Give secretman an AWS identity",
        summary: `Trust the ${SECRETMAN_SERVICE_ACCOUNT} service account of the ${SECRETMAN_NAMESPACE} namespace in every Region.`,
        status: "manual",
        body: (
          <OptionTabs
            label="How secretman gets AWS credentials"
            options={[
              {
                value: "role-arn",
                label: "Role ARN",
                badge: "Any cluster",
                content: (
                  <>
                    <P>
                      The Cluster mounts a service account token for the
                      audience <Code>sts.amazonaws.com</Code> in secretman&apos;s
                      Pods, and secretman exchanges it for the role. Register
                      the OIDC issuer of each Region&apos;s cluster with IAM.
                      The issuer must be a public https URL that serves the
                      cluster&apos;s OpenID discovery document and signing
                      keys (JWKS). Find it with:
                    </P>
                    <CodeBlock
                      language="shell"
                      code={`# EKS
aws eks describe-cluster --name <CLUSTER> \\
  --query "cluster.identity.oidc.issuer" --output text

# Other clusters: the "issuer" field of
kubectl get --raw /.well-known/openid-configuration`}
                    />
                    <CodeBlock
                      language="shell"
                      code={`aws iam create-open-id-connect-provider \\
  --url <ISSUER_URL> --client-id-list sts.amazonaws.com`}
                    />
                    <P>
                      Skip it if IAM already has a provider for that issuer,
                      e.g. for IRSA: it must list{" "}
                      <Code>sts.amazonaws.com</Code> as an audience. Then save
                      this trust policy as <Code>trust.json</Code>, with one
                      statement per Region&apos;s issuer.{" "}
                      <Code>&lt;ISSUER_WITHOUT_HTTPS&gt;</Code> is the issuer
                      URL without <Code>https://</Code>.
                    </P>
                    <CodeBlock
                      language="json"
                      title="Trust policy"
                      code={oidcTrust}
                    />
                    <CodeBlock language="shell" code={createRole("trust.json")} />
                    <P>
                      Enter the role ARN in Octelium. secretman then uses this
                      role only, whatever other AWS credentials its Pods have.
                    </P>
                  </>
                ),
              },
              {
                value: "pod-identity",
                label: "EKS Pod Identity",
                badge: "EKS only",
                content: (
                  <>
                    <P>Save this trust policy as <Code>trust.json</Code>:</P>
                    <CodeBlock
                      language="json"
                      title="Trust policy"
                      code={`{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": { "Service": "pods.eks.amazonaws.com" },
      "Action": ["sts:AssumeRole", "sts:TagSession"]
    }
  ]
}`}
                    />
                    <CodeBlock
                      language="shell"
                      code={`${createRole("trust.json")}

aws eks create-addon --cluster-name <CLUSTER> \\
  --addon-name eks-pod-identity-agent

aws eks create-pod-identity-association --cluster-name <CLUSTER> \\
  --namespace ${SECRETMAN_NAMESPACE} --service-account ${SECRETMAN_SERVICE_ACCOUNT} \\
  --role-arn ${roleArnValue}`}
                    />
                    <P>
                      EKS Auto Mode clusters already run the Pod Identity
                      agent: skip <Code>create-addon</Code> there. With
                      several Regions, create the same association in each
                      Region&apos;s EKS cluster: the trust policy stays the
                      same.
                    </P>
                    {restartNote}
                    <P>
                      Leave <Strong>Role ARN</Strong> empty in Octelium.
                    </P>
                  </>
                ),
              },
              {
                value: "irsa",
                label: "IRSA",
                content: (
                  <>
                    <P>
                      Set up the issuer and the role as in{" "}
                      <Strong>Role ARN</Strong>: entering the role ARN in
                      Octelium is simpler and needs no annotation. To keep
                      IRSA instead, annotate the service account in each
                      Region&apos;s EKS cluster:
                    </P>
                    <CodeBlock
                      language="shell"
                      code={`kubectl annotate serviceaccount ${SECRETMAN_SERVICE_ACCOUNT} -n ${SECRETMAN_NAMESPACE} \\
  eks.amazonaws.com/role-arn=${roleArnValue}`}
                    />
                    {restartNote}
                    <P>
                      Cluster upgrades keep the annotation. Leave{" "}
                      <Strong>Role ARN</Strong> empty in Octelium.
                    </P>
                  </>
                ),
              },
            ]}
          />
        ),
      },
      configStep(ctx, {
        fields: [
          {
            label: "Key ID",
            value: keyID,
            placeholder: "alias/octelium-kek or the key ARN",
            hint: "Use the key ARN for a key in another AWS account.",
          },
          {
            label: "Region",
            value: region,
            placeholder: regionName,
          },
          {
            label: "Role ARN",
            value: roleARN,
            placeholder: "Empty with EKS Pod Identity or IRSA",
          },
        ],
      }),
      syncStep(ctx),
      rotateStep({
        summary:
          "KMS keeps every key material version and decrypts with the right one by itself.",
        body: (
          <>
            <P>
              With automatic rotation enabled, nothing else is needed: keys
              wrapped before a rotation keep decrypting. To rotate now:
            </P>
            <CodeBlock
              language="shell"
              code={`aws kms rotate-key-on-demand --region ${regionName} --key-id ${keyARN}`}
            />
            <P>
              Then select <Strong>Synchronize now</Strong> if you want every
              key wrapped by the new material right away.
            </P>
            <P>
              To move to another KMS key, point the alias at it or enter it in
              Octelium, allow it in the permissions policy and select{" "}
              <Strong>Synchronize now</Strong>. Each wrapped key names the KMS
              key that wrapped it, so keep the previous key enabled and allowed
              until a synchronization succeeds and no database backup needs
              it. Keys wrapped by Octelium Enterprise v0.41.0 or earlier
              don&apos;t name their KMS key: synchronize once before you move
              to another key.
            </P>
          </>
        ),
      }),
    ],
    faq: [
      {
        question: "The synchronization fails with AccessDeniedException",
        answer: (
          <P>
            Find the failed <Code>Encrypt</Code> event in CloudTrail. With a
            role ARN, its role session is named{" "}
            <Code>octelium-secretman-&lt;REGION&gt;</Code> after the Octelium
            Region. Compare the key ARN in the permissions policy, the key
            policy and any encryption context condition.
          </P>
        ),
      },
      {
        question: "InvalidIdentityToken or “Incorrect token audience”",
        answer: (
          <P>
            IAM needs a provider whose URL is exactly the OIDC issuer of the
            cluster whose secretman failed, with the audience{" "}
            <Code>sts.amazonaws.com</Code>, and must reach its discovery
            document and keys from the internet. The trust policy must have a
            statement for that provider with the subject{" "}
            <Code>{SECRETMAN_SUBJECT}</Code>.
          </P>
        ),
      },
      {
        question: "Which credentials does secretman use?",
        answer: (
          <P>
            With a role ARN, that role only: node instance profiles, EKS Pod
            Identity and IRSA are ignored. Without one, the AWS SDK&apos;s
            default credentials, such as EKS Pod Identity or IRSA.
          </P>
        ),
      },
      {
        question: "Does it work with several Regions?",
        answer: (
          <>
            <P>
              Yes. Each Region runs its own secretman. With a role ARN,
              register each Region&apos;s cluster issuer and add a trust policy
              statement for it. A role trust policy holds 2,048 characters by
              default and up to 8,192 after a quota increase. With EKS Pod
              Identity, create the same association in each Region&apos;s EKS
              cluster. The KMS key can stay in one AWS Region.
            </P>
            <Aside icon={Info} title="Learn more">
              <ExternalLink href="https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_providers_create_oidc.html">
                IAM OIDC identity providers
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://docs.aws.amazon.com/eks/latest/userguide/pod-id-association.html">
                EKS Pod Identity
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://docs.aws.amazon.com/kms/latest/developerguide/rotate-keys.html">
                KMS key rotation
              </ExternalLink>
            </Aside>
          </>
        ),
      },
    ],
  };
};
