import {
  Bullet,
  Bullets,
  Code,
  P,
  Step,
  Steps,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { KeyRound, RefreshCw, UsersRound } from "lucide-react";
import { BrandMark } from "../sources";
import type {
  GuideContext,
  GuideDefinition,
  GuideStep,
  GuideStepStatus,
} from ".";
import { Fields, pullFaq, pullSyncStep, secretStep } from "./shared";

const configureStep = (ctx: GuideContext): GuideStep => {
  const spec =
    ctx.type?.oneofKind === "keycloak" ? ctx.type.keycloak : undefined;
  const values = [spec?.url, spec?.realm, spec?.clientID, ctx.secret.name];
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
      "The Cluster gets a token with the client credentials grant, then reads the realm.",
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
            select <Strong>Keycloak</Strong> and fill these fields:
          </Step>
        </Steps>
        <Fields
          fields={[
            {
              label: "Server URL",
              value: spec?.url,
              placeholder: "https://keycloak.example.com",
              hint: (
                <>
                  The base URL that Keycloak is served at, with its path prefix
                  if it has one. Octelium adds{" "}
                  <Code>/realms/&lt;realm&gt;/…</Code> and{" "}
                  <Code>/admin/realms/&lt;realm&gt;/…</Code>.
                </>
              ),
            },
            {
              label: "Realm",
              value: spec?.realm,
              placeholder: "The realm to synchronize",
            },
            {
              label: "Client ID",
              value: spec?.clientID,
              placeholder: "octelium-dirsync",
            },
            {
              label: "Client Secret",
              value: ctx.secret.name,
              placeholder: "The Secret from the previous step",
            },
          ]}
        />
        <P>
          The Cluster must trust the certificate of Keycloak. Skip TLS
          verification only to diagnose a problem.
        </P>
      </>
    ),
  };
};

export const getKeycloakGuide = (ctx: GuideContext): GuideDefinition => ({
  title: "Synchronize Keycloak",
  intro: (
    <>
      The Cluster reads the Users, Groups, subgroups and group members of a
      realm with the Admin REST API, as the service account of a confidential
      client that needs only the <Code>view-users</Code> role.
    </>
  ),
  duration: "About 10 minutes",
  requirements: ["Keycloak 23 or later", "Realm administrator"],
  docs: [
    {
      label: "Server Administration Guide",
      href: "https://www.keycloak.org/docs/latest/server_admin/index.html",
    },
    {
      label: "Admin REST API",
      href: "https://www.keycloak.org/docs-api/latest/rest-api/index.html",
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
      title: "It gets a token",
      caption:
        "From the token endpoint of the realm, with the client credentials grant.",
    },
    {
      icon: <BrandMark kind="keycloak" size={16} />,
      title: "The Admin REST API lists the realm",
      caption: "Users, groups, subgroups and the members of each group.",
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
      id: "client",
      title: "Create a confidential client",
      summary: "Its service account is the identity that reads the realm.",
      status: "manual",
      body: (
        <Steps>
          <Step>
            In the realm to synchronize, open <Strong>Clients</Strong> and
            create a client. Leave <Strong>Client type</Strong> set to{" "}
            <Strong>OpenID Connect</Strong> and enter a{" "}
            <Strong>Client ID</Strong>, such as <Code>octelium-dirsync</Code>.
          </Step>
          <Step>
            Turn <Strong>Client authentication</Strong> on and select{" "}
            <Strong>Service account roles</Strong>, then save.
          </Step>
          <Step>
            Copy the client secret from the <Strong>Credentials</Strong> tab.
          </Step>
        </Steps>
      ),
    },
    {
      id: "roles",
      title: "Let the service account read users",
      summary: "view-users includes query-users and query-groups.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              On the <Strong>Service Account Roles</Strong> tab of the client,
              assign the <Code>view-users</Code> role of the{" "}
              <Code>realm-management</Code> client.
            </Step>
          </Steps>
          <P>
            Listing groups, their subgroups and their members needs{" "}
            <Code>view-users</Code> or <Code>manage-users</Code>;{" "}
            <Code>view-users</Code> is the read-only choice.
          </P>
        </>
      ),
    },
    secretStep(ctx, {
      title: "Store the client secret in a Secret",
      summary:
        "The DirectoryProvider reads the client secret from a Secret of the Cluster.",
      content: "the client secret",
      body: null,
    }),
    configureStep(ctx),
    pullSyncStep(ctx, {
      source: "Keycloak",
      checks: [
        <>
          Compare a known user&apos;s email, enabled status and groups with
          Keycloak.
        </>,
      ],
    }),
  ],
  faq: [
    {
      question: "The synchronization fails with 403 Forbidden",
      answer: (
        <P>
          The token was issued, but it doesn&apos;t carry{" "}
          <Code>view-users</Code>. The roles in the token of a service account
          are the intersection of the client&apos;s role scope mappings and the
          service account roles, so check both.
        </P>
      ),
    },
    {
      question: "The token request fails",
      answer: (
        <Bullets>
          <Bullet>
            Check that <Strong>Client authentication</Strong> and{" "}
            <Strong>Service account roles</Strong> are on.
          </Bullet>
          <Bullet>
            Check the realm, and that the Secret holds the current client
            secret. If you regenerated it in Keycloak, update the Secret.
          </Bullet>
        </Bullets>
      ),
    },
    {
      question: "How are subgroups synchronized?",
      answer: (
        <P>
          Every subgroup becomes an Octelium Group of its own, with the members
          that Keycloak returns for it.
        </P>
      ),
    },
    ...pullFaq("Keycloak"),
  ],
});
