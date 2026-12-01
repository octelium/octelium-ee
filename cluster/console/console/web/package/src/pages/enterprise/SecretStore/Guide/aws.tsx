import {
  Aside,
  Bullet,
  Bullets,
  Code,
  CodeBlock,
  P,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { BadgeCheck, Info, OctagonAlert } from "lucide-react";
import { BackendMark } from "../backends";
import { AWS_KMS_ARN_PATTERN } from "../state";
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
  const keyARN =
    keyID && AWS_KMS_ARN_PATTERN.test(keyID) && keyID.includes(":key/")
      ? keyID
      : "<KEY_ARN>";
  const roleName = roleARN?.split("/").pop() ?? "octelium-secretman";
  const roleArnValue =
    roleARN ?? `arn:aws:iam::<ACCOUNT_ID>:role/${roleName}`;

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
    requirements: ["IAM and KMS administrator", "kubectl access to the Cluster"],
    flow: [
      flowNodes.secretman(
        "It looks for AWS credentials: EKS Pod Identity or IRSA first, then the role ARN.",
      ),
      {
        icon: <BadgeCheck size={15} className="text-slate-600" />,
        title: "AWS trusts it",
        caption:
          "The IAM role trusts secretman's service account, and AWS returns temporary credentials for it.",
      },
      {
        icon: <BackendMark kind="awsKeyManagementService" size={16} />,
        title: "KMS wraps the keys",
        caption:
          "Encrypt and Decrypt with the KMS key and an Octelium encryption context.",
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
        summary: `Trust the ${SECRETMAN_SERVICE_ACCOUNT} service account of the ${SECRETMAN_NAMESPACE} namespace.`,
        status: "manual",
        body: (
          <OptionTabs
            label="How secretman gets AWS credentials"
            options={[
              {
                value: "pod-identity",
                label: "EKS Pod Identity",
                badge: "Recommended",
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
                      agent: skip <Code>create-addon</Code> there.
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
                      Register the cluster&apos;s OIDC issuer once, then save
                      this trust policy as <Code>trust.json</Code>.{" "}
                      <Code>&lt;OIDC_PROVIDER&gt;</Code> is the issuer URL
                      without <Code>https://</Code>.
                    </P>
                    <CodeBlock
                      language="shell"
                      code={`eksctl utils associate-iam-oidc-provider --cluster <CLUSTER> --approve
aws eks describe-cluster --name <CLUSTER> \\
  --query "cluster.identity.oidc.issuer" --output text`}
                    />
                    <CodeBlock
                      language="json"
                      title="Trust policy"
                      code={`{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": {
        "Federated": "arn:aws:iam::<ACCOUNT_ID>:oidc-provider/<OIDC_PROVIDER>"
      },
      "Action": "sts:AssumeRoleWithWebIdentity",
      "Condition": {
        "StringEquals": {
          "<OIDC_PROVIDER>:sub": "${SECRETMAN_SUBJECT}",
          "<OIDC_PROVIDER>:aud": "sts.amazonaws.com"
        }
      }
    }
  ]
}`}
                    />
                    <CodeBlock
                      language="shell"
                      code={`${createRole("trust.json")}

kubectl annotate serviceaccount ${SECRETMAN_SERVICE_ACCOUNT} -n ${SECRETMAN_NAMESPACE} \\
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
              {
                value: "role-arn",
                label: "Role ARN",
                content: (
                  <>
                    <P>
                      secretman assumes the role itself with its regular
                      service account token. Use it on clusters without EKS
                      Pod Identity or IRSA whose service account issuer is
                      publicly reachable. Read the token&apos;s issuer and
                      audience:
                    </P>
                    <CodeBlock
                      language="shell"
                      code={`kubectl create token ${SECRETMAN_SERVICE_ACCOUNT} -n ${SECRETMAN_NAMESPACE} | python3 -c '
import base64, json, sys
p = sys.stdin.read().strip().split(".")[1]
c = json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))
print(json.dumps({k: c.get(k) for k in ("iss", "aud", "sub")}, indent=2))'`}
                    />
                    <P>
                      Register the issuer with that audience as its client ID
                      (or add the audience to an existing provider with{" "}
                      <Code>aws iam add-client-id-to-open-id-connect-provider</Code>
                      ), then trust it:
                    </P>
                    <CodeBlock
                      language="shell"
                      code={`aws iam create-open-id-connect-provider \\
  --url <ISSUER> --client-id-list <AUDIENCE>`}
                    />
                    <CodeBlock
                      language="json"
                      title="Trust policy"
                      code={`{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": {
        "Federated": "arn:aws:iam::<ACCOUNT_ID>:oidc-provider/<ISSUER_WITHOUT_HTTPS>"
      },
      "Action": "sts:AssumeRoleWithWebIdentity",
      "Condition": {
        "StringEquals": {
          "<ISSUER_WITHOUT_HTTPS>:sub": "${SECRETMAN_SUBJECT}",
          "<ISSUER_WITHOUT_HTTPS>:aud": "<AUDIENCE>"
        }
      }
    }
  ]
}`}
                    />
                    <CodeBlock language="shell" code={createRole("trust.json")} />
                    <Aside icon={OctagonAlert} title="Other credentials take precedence" tone="warning">
                      secretman only uses the role ARN when it finds no other
                      AWS credentials. On EC2 nodes, a node instance profile
                      reachable from pods wins and the role ARN is ignored.
                      Require IMDSv2 with a hop limit of 1 on those nodes.
                    </Aside>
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
          </>
        ),
      }),
    ],
    faq: [
      {
        question: "The synchronization fails with AccessDeniedException",
        answer: (
          <P>
            Find the failed <Code>Encrypt</Code> event in CloudTrail and check
            which principal made it. If it is a node role, secretman found the
            node&apos;s credentials first. Otherwise compare the key ARN in the
            policy, the key policy and the encryption context condition.
          </P>
        ),
      },
      {
        question: "“no roleARN is configured” in secretman's logs",
        answer: (
          <P>
            secretman found no AWS credentials at all. Check the Pod Identity
            association or the service account annotation, and restart
            secretman so that its pods receive them.
          </P>
        ),
      },
      {
        question: "InvalidIdentityToken or “incorrect token audience”",
        answer: (
          <P>
            With a role ARN, the IAM OIDC provider must list the token&apos;s{" "}
            <Code>aud</Code> as a client ID, and the trust policy must match
            its issuer, audience and subject exactly.
          </P>
        ),
      },
      {
        question: "Does it work with several Regions?",
        answer: (
          <>
            <P>
              Yes. Each Region runs its own secretman, so give each
              Region&apos;s cluster the same identity: one Pod Identity
              association per EKS cluster, or one more OIDC provider in the
              trust policy. The KMS key can stay in one AWS Region.
            </P>
            <Aside icon={Info} title="Learn more">
              <ExternalLink href="https://docs.aws.amazon.com/eks/latest/userguide/pod-id-association.html">
                EKS Pod Identity
              </ExternalLink>{" "}
              ·{" "}
              <ExternalLink href="https://docs.aws.amazon.com/eks/latest/userguide/associate-service-account-role.html">
                IRSA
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
