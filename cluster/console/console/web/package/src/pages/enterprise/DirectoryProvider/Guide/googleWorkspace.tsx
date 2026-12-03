import {
  Aside,
  Code,
  CodeBlock,
  P,
  Step,
  Steps,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import {
  Clock3,
  KeyRound,
  RefreshCw,
  ShieldAlert,
  UsersRound,
} from "lucide-react";
import { BrandMark } from "../sources";
import type {
  GuideContext,
  GuideDefinition,
  GuideStep,
  GuideStepStatus,
} from ".";
import {
  ExternalLink,
  Fields,
  pullFaq,
  pullSyncStep,
  secretStep,
} from "./shared";

export const GOOGLE_WORKSPACE_SCOPES = [
  "https://www.googleapis.com/auth/admin.directory.user.readonly",
  "https://www.googleapis.com/auth/admin.directory.group.readonly",
  "https://www.googleapis.com/auth/admin.directory.group.member.readonly",
];

const configureStep = (ctx: GuideContext): GuideStep => {
  const spec =
    ctx.type?.oneofKind === "googleWorkspace"
      ? ctx.type.googleWorkspace
      : undefined;
  const values = [spec?.customer, spec?.impersonateSubject, ctx.secret.name];
  const missing = values.filter((value) => !value).length;
  const status: GuideStepStatus = !spec
    ? "todo"
    : missing > 0
      ? "attention"
      : "done";

  return {
    id: "configure",
    title: "Configure the DirectoryProvider",
    summary:
      "The Cluster reads the directory as the impersonated administrator.",
    status,
    statusLabel: !spec
      ? "Not selected"
      : missing > 0
        ? `${missing} to fill`
        : "Saved",
    body: (
      <>
        <Steps>
          <Step>
            Open the <Strong>Configure</Strong> tab of this DirectoryProvider,
            select <Strong>Google Workspace</Strong> and fill these fields:
          </Step>
        </Steps>
        <Fields
          fields={[
            {
              label: "Customer ID",
              value: spec?.customer,
              placeholder: "Your Customer ID, or my_customer",
              hint: (
                <>
                  In the Google Admin console, go to Menu → Account → Account
                  settings → Profile. The alias <Code>my_customer</Code> stands
                  for the account of the impersonated administrator.
                </>
              ),
            },
            {
              label: "Impersonated administrator",
              value: spec?.impersonateSubject,
              placeholder: "admin@example.com",
              hint: "An administrator who can read the users and groups to synchronize.",
            },
            {
              label: "Service account Secret",
              value: ctx.secret.name,
              placeholder: "The Secret from the previous step",
            },
          ]}
        />
      </>
    ),
  };
};

export const getGoogleWorkspaceGuide = (
  ctx: GuideContext,
): GuideDefinition => ({
  title: "Synchronize Google Workspace",
  intro: (
    <>
      The Cluster reads Users, Groups and their direct members with the Admin
      SDK Directory API. It signs in as a Google Cloud service account that
      impersonates a Workspace administrator through domain-wide delegation,
      with read-only scopes.
    </>
  ),
  duration: "About 20 minutes",
  requirements: [
    "Google Workspace super administrator",
    "Google Cloud project",
  ],
  docs: [
    {
      label: "Domain-wide delegation",
      href: "https://developers.google.com/identity/protocols/oauth2/service-account",
    },
    {
      label: "Directory API scopes",
      href: "https://developers.google.com/workspace/admin/directory/v1/guides/authorizing",
    },
    {
      label: "Find your Customer ID",
      href: "https://knowledge.workspace.google.com/admin/getting-started/find-your-customer-id",
    },
  ],
  flow: [
    {
      icon: <RefreshCw size={15} className="text-slate-600" />,
      title: "A synchronization starts",
      caption:
        "On demand, or on the polling interval of this DirectoryProvider.",
    },
    {
      icon: <KeyRound size={15} className="text-slate-600" />,
      title: "It signs in as the service account",
      caption:
        "With its JSON key, impersonating the administrator through domain-wide delegation.",
    },
    {
      icon: <BrandMark kind="googleWorkspace" size={16} />,
      title: "The Directory API lists the directory",
      caption:
        "Users, groups and the direct members of each group, with read-only scopes.",
    },
    {
      icon: <UsersRound size={15} className="text-slate-600" />,
      title: "Octelium reconciles",
      caption:
        "Users and Groups are created, updated, disabled or deleted to match.",
    },
  ],
  steps: [
    {
      id: "service-account",
      title: "Create a service account and its key",
      summary:
        "The Cluster signs in with a JSON key of a service account in a Google Cloud project.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              In the Google Cloud console, open{" "}
              <Strong>IAM & Admin → Service accounts</Strong> and create a
              service account.
            </Step>
            <Step>
              Create a JSON key: open the service account, select the{" "}
              <Strong>Keys</Strong> tab, choose{" "}
              <Strong>Add key → Create new key</Strong> and select{" "}
              <Strong>Create</Strong>. The key file is downloaded.
            </Step>
            <Step>
              Expand <Strong>Advanced settings</Strong> and copy the numeric{" "}
              <Strong>Client ID</Strong> for the next step.
            </Step>
            <Step>Turn on the Admin SDK API in the same project:</Step>
          </Steps>
          <CodeBlock
            language="shell"
            code="gcloud services enable admin.googleapis.com --project <PROJECT_ID>"
          />
          <Aside
            icon={ShieldAlert}
            title="Key creation may be blocked by an organization policy"
            tone="warning"
          >
            If key creation fails with{" "}
            <Code>Key creation is not allowed on this service account</Code>,
            the constraint{" "}
            <Code>iam.managed.disableServiceAccountKeyCreation</Code> or{" "}
            <Code>iam.disableServiceAccountKeyCreation</Code> is enforced. The
            latter is enforced by default in organizations created on or after
            May 3, 2024. See{" "}
            <ExternalLink href="https://docs.cloud.google.com/resource-manager/docs/organization-policy/restricting-service-accounts">
              restricting service accounts
            </ExternalLink>
            .
          </Aside>
        </>
      ),
    },
    {
      id: "delegation",
      title: "Authorize domain-wide delegation",
      summary:
        "A super administrator allows the service account to use three read-only scopes.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              In the Google Admin console, go to{" "}
              <Strong>
                Menu → Security → Access and data control → API controls →
                Manage Domain Wide Delegation
              </Strong>{" "}
              and select <Strong>Add new</Strong>.
            </Step>
            <Step>
              Enter the numeric <Strong>Client ID</Strong> of the service
              account, add these scopes and select <Strong>Authorize</Strong>:
            </Step>
          </Steps>
          <CodeBlock
            language="text"
            code={GOOGLE_WORKSPACE_SCOPES.join(",\n")}
          />
          <P>
            Point to the new client ID, select <Strong>View details</Strong> and
            check that the three scopes are listed. If multi-party approval is
            on, another super administrator has to approve it.
          </P>
          <Aside icon={Clock3} title="Delegation can take time">
            Access is usually granted within a few minutes, but in some cases it
            takes up to 24 hours to propagate.
          </Aside>
        </>
      ),
    },
    secretStep(ctx, {
      title: "Store the key in a Secret",
      summary:
        "The DirectoryProvider reads the key from a Secret of the Cluster.",
      content: "the whole content of the JSON key file",
      body: (
        <P>
          Delete the downloaded file once the Secret exists, and keep the key
          only in the Cluster.
        </P>
      ),
    }),
    configureStep(ctx),
    pullSyncStep(ctx, {
      source: "Google Workspace",
      checks: [
        <>
          Compare a known user&apos;s primary email, suspended status and direct
          groups with the Google Admin console.
        </>,
      ],
    }),
  ],
  faq: [
    {
      question: "Are members of nested groups included?",
      answer: (
        <P>
          No. Octelium reads the direct members of each group and keeps those of
          type <Code>USER</Code>; a group inside a group is not expanded.
        </P>
      ),
    },
    {
      question: "The first synchronization fails right after the setup",
      answer: (
        <P>
          Delegation can take up to 24 hours to propagate. Check that the
          numeric client ID, not the email of the service account, has the three
          scopes, and that the impersonated administrator can read the
          directory: the service account can&apos;t access data that the
          impersonated user can&apos;t.
        </P>
      ),
    },
    ...pullFaq("Google Workspace"),
  ],
});
