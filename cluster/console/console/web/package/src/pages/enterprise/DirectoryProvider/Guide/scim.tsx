import { Timestamp } from "@/apis/google/protobuf/timestamp";
import TimeAgo from "@/components/TimeAgo";
import {
  Aside,
  Bullet,
  Bullets,
  Code,
  P,
  Step,
  Steps,
  Strong,
  Table,
} from "@/pages/access/Integration/Guide/blocks";
import {
  CalendarClock,
  Fingerprint,
  KeyRound,
  Send,
  ShieldCheck,
  UsersRound,
} from "lucide-react";
import * as React from "react";
import { BrandMark, getScimClient, ScimClientKind } from "../sources";
import type {
  GuideContext,
  GuideDefinition,
  GuideFaq,
  GuideStep,
  GuideStepStatus,
} from ".";
import { getAuthentikGuide } from "./authentik";
import { getEntraGuide } from "./entra";
import { getJumpCloudGuide } from "./jumpcloud";
import { getOktaGuide } from "./okta";
import { getOneLoginGuide } from "./onelogin";
import { getPingOneGuide } from "./pingone";
import {
  ConsoleLink,
  Fields,
  formatDate,
  InventoryTiles,
  StatusTile,
} from "./shared";

export type ScimClientGuide = {
  intro: React.ReactNode;
  duration: string;
  requirements: string[];
  docs: { label: string; href: string }[];
  steps: GuideStep[];
  pilot: React.ReactNode;
  faq: GuideFaq[];
};

export const ENDPOINT_PLACEHOLDER = "The SCIM endpoint from step 1";
export const TOKEN_PLACEHOLDER = "The bearer token from step 2";

const getGenericGuide = (ctx: GuideContext): ScimClientGuide => ({
  intro: (
    <>
      Any SCIM 2.0 client that authenticates with a bearer token can provision
      Users and Groups. Configure it with the values below and check its
      requests against what Octelium supports.
    </>
  ),
  duration: "About 15 minutes",
  requirements: ["SCIM 2.0 client with bearer token authentication"],
  docs: [
    {
      label: "RFC 7643: SCIM core schema",
      href: "https://www.rfc-editor.org/rfc/rfc7643",
    },
    {
      label: "RFC 7644: SCIM protocol",
      href: "https://www.rfc-editor.org/rfc/rfc7644",
    },
  ],
  steps: [
    {
      id: "generic-connect",
      title: "Configure the SCIM client",
      summary:
        "The client finds existing objects with equality filters before it creates them.",
      status: "manual",
      body: (
        <>
          <Fields
            fields={[
              {
                label: "Base URL",
                value: ctx.endpoint,
                placeholder: ENDPOINT_PLACEHOLDER,
              },
              {
                label: "Authorization header",
                value: "Bearer <token>",
                placeholder: "",
                copy: false,
              },
              {
                label: "User matching attribute",
                value: "userName",
                placeholder: "",
              },
              {
                label: "Group matching attribute",
                value: "displayName",
                placeholder: "",
              },
            ]}
          />
          <Table
            head={["Resource", "Requests"]}
            rows={[
              [
                <Code>/Users</Code>,
                <>
                  GET with <Code>userName eq</Code> or{" "}
                  <Code>externalId eq</Code> filters, POST, and GET, PUT, PATCH
                  and DELETE of one user
                </>,
              ],
              [
                <Code>/Groups</Code>,
                <>
                  GET with a <Code>displayName eq</Code> filter, POST, and GET,
                  PUT, PATCH and DELETE of one group
                </>,
              ],
              [
                <Code>/ServiceProviderConfig</Code>,
                <>
                  Advertises PATCH and filters; bulk, sorting, ETags and
                  password changes are not supported
                </>,
              ],
            ]}
          />
          <Bullets>
            <Bullet>
              PATCH accepts <Code>add</Code>, <Code>replace</Code> (with or
              without a <Code>path</Code>) and <Code>remove</Code>, in any
              letter case.
            </Bullet>
            <Bullet>
              A PUT of a group replaces its membership: members missing from the
              request lose the Group.
            </Bullet>
            <Bullet>
              Group members are referenced by the <Code>id</Code> that Octelium
              returned for each user.
            </Bullet>
          </Bullets>
        </>
      ),
    },
  ],
  pilot: <>Provision a single test user and a group that contains them.</>,
  faq: [],
});

const CLIENT_GUIDES: Record<
  ScimClientKind,
  (ctx: GuideContext) => ScimClientGuide
> = {
  okta: getOktaGuide,
  entra: getEntraGuide,
  onelogin: getOneLoginGuide,
  pingone: getPingOneGuide,
  jumpcloud: getJumpCloudGuide,
  authentik: getAuthentikGuide,
  generic: getGenericGuide,
};

const endpointStep = (ctx: GuideContext): GuideStep => ({
  id: "endpoint",
  title: "Copy the SCIM endpoint",
  summary:
    "Every SCIM DirectoryProvider has its own base URL on the Cluster's public dirsync Service.",
  status: ctx.endpoint ? "done" : "todo",
  statusLabel: !ctx.isCurrent
    ? "Not selected"
    : ctx.endpoint
      ? "Ready"
      : undefined,
  body: (
    <>
      <Fields
        fields={[
          {
            label: "SCIM base URL",
            value: ctx.endpoint,
            placeholder: "Save a SCIM DirectoryProvider to get its endpoint",
          },
        ]}
      />
      <P>
        Use the whole URL as the base URL of the connection. The identity
        provider adds <Code>/Users</Code>, <Code>/Groups</Code> and{" "}
        <Code>/ServiceProviderConfig</Code> to it. A cloud identity provider
        must be able to reach <Code>dirsync.octelium.{ctx.domain}</Code> over
        HTTPS from the internet.
      </P>
    </>
  ),
});

const tokenStatus = (
  ctx: GuideContext,
): { status: GuideStepStatus; label?: string } => {
  if (!ctx.isCurrent) return { status: "todo", label: "Not selected" };
  switch (ctx.token.key) {
    case "valid":
      return { status: "done", label: "Valid" };
    case "expiring":
      return { status: "attention", label: "Expires soon" };
    case "expired":
      return { status: "attention", label: "Expired" };
    case "none":
      return { status: "todo", label: "No token yet" };
    default:
      return { status: "todo" };
  }
};

const tokenStep = (ctx: GuideContext): GuideStep => {
  const state = tokenStatus(ctx);
  return {
    id: "token",
    title: "Generate a bearer token",
    summary:
      "The identity provider authenticates every request with this token.",
    status: state.status,
    statusLabel: state.label,
    body: (
      <>
        <Steps>
          <Step>
            Select <Strong>Generate token</Strong> in the header of this
            DirectoryProvider and confirm.
          </Step>
          <Step>
            Paste the token into the identity provider right away. The Console
            shows it only once.
          </Step>
        </Steps>
        {ctx.isCurrent && ctx.token.key !== "none" && (
          <div className="grid max-w-3xl grid-cols-1 gap-2 @lg:grid-cols-2">
            <StatusTile
              label="Generated"
              caption={
                ctx.token.generatedAt ? (
                  <TimeAgo
                    rfc3339={Timestamp.fromDate(ctx.token.generatedAt)}
                  />
                ) : undefined
              }
            >
              <KeyRound size={14} className="shrink-0 text-slate-500" />
              {ctx.token.generatedAt
                ? formatDate(ctx.token.generatedAt)
                : "Unknown"}
            </StatusTile>
            <StatusTile
              label="Expires"
              caption={
                ctx.token.expiresAt ? (
                  <TimeAgo rfc3339={Timestamp.fromDate(ctx.token.expiresAt)} />
                ) : undefined
              }
            >
              <CalendarClock size={14} className="shrink-0 text-slate-500" />
              {ctx.token.expiresAt
                ? formatDate(ctx.token.expiresAt)
                : ctx.token.label}
            </StatusTile>
          </div>
        )}
        <Aside
          icon={CalendarClock}
          title="A token works for at most 6 months"
          tone="warning"
        >
          The token stops working when the Session of this DirectoryProvider
          expires, at most 6 months after the first token. Generating a token
          again replaces the current one at once but keeps that expiry. To renew
          it, delete the Runtime Session of this DirectoryProvider: the next
          token starts a new Session. Until the identity provider has the new
          token, its changes are rejected.
        </Aside>
      </>
    ),
  };
};

const pilotStep = (ctx: GuideContext, pilot: React.ReactNode): GuideStep => {
  const users = ctx.inventory.users ?? 0;
  const status: GuideStepStatus = !ctx.isCurrent
    ? "todo"
    : ctx.item.spec?.isDisabled
      ? "attention"
      : users > 0
        ? "done"
        : "todo";

  return {
    id: "verify",
    title: "Provision a pilot user",
    summary:
      "Start with one person and check what arrives before you widen the scope.",
    status,
    statusLabel: !ctx.isCurrent
      ? "Not selected"
      : ctx.item.spec?.isDisabled
        ? "Disabled"
        : users > 0
          ? `${users.toLocaleString()} user${users === 1 ? "" : "s"}`
          : "Nothing yet",
    body: (
      <>
        <Steps>
          <Step>{pilot}</Step>
          <Step>
            In <ConsoleLink to="/core/users">Core → Users</ConsoleLink>, check
            the user's email, name and Groups. Check the group in{" "}
            <ConsoleLink to="/core/groups">Core → Groups</ConsoleLink>.
          </Step>
          <Step>
            Deactivate the test user in the identity provider and check that the
            Octelium User becomes disabled. Then widen the scope.
          </Step>
        </Steps>
        {ctx.isCurrent && <InventoryTiles ctx={ctx} />}
        <Aside
          icon={Fingerprint}
          title="Users are matched by their primary email"
          tone="warning"
        >
          When the primary email of a provisioned user matches an existing
          Octelium User, Octelium links to that User. The identity provider then
          manages its name, email, status and membership in the Groups that it
          provisions. The User keeps its other Groups, its Policies and the rest
          of its settings. Check existing Users before you widen the scope.
        </Aside>
      </>
    ),
  };
};

const scimFaq = (ctx: GuideContext): GuideFaq[] => [
  {
    question: "The connection test fails with 401 or 403",
    answer: (
      <Bullets>
        <Bullet>
          Octelium accepts the token only as{" "}
          <Code>Authorization: Bearer &lt;token&gt;</Code>. Check that the whole
          token was pasted and that the Bearer prefix is sent once.
        </Bullet>
        <Bullet>
          A token is rejected after another one was generated, after its Session
          expired, and while this DirectoryProvider is disabled.
        </Bullet>
      </Bullets>
    ),
  },
  {
    question: "Which attributes does Octelium use?",
    answer: (
      <Table
        head={["SCIM attribute", "Octelium"]}
        rows={[
          [
            <Code>userName</Code>,
            "Finds the user when the identity provider looks it up",
          ],
          [
            <Code>emails</Code>,
            "The value marked primary becomes the User's email",
          ],
          [<Code>name.givenName</Code>, "First name"],
          [<Code>name.familyName</Code>, "Last name"],
          [<Code>displayName</Code>, "Display name of the User or Group"],
          [<Code>active</Code>, "false disables the User"],
          [<Code>locale</Code>, "Locale"],
          [<Code>photos</Code>, "The primary photo URL becomes the picture"],
          [<Code>members</Code>, "Group membership"],
        ]}
      />
    ),
  },
  {
    question: "What happens when a user or group is deleted?",
    answer: (
      <Bullets>
        <Bullet>
          A deleted user is unlinked. If this DirectoryProvider created the
          Octelium User, the User is deleted too; a User that existed before and
          was linked by email is kept.
        </Bullet>
        <Bullet>A deleted group deletes the Octelium Group.</Bullet>
      </Bullets>
    ),
  },
  {
    question: "How do I rotate the token?",
    answer: (
      <P>
        Select <Strong>Generate token</Strong> and update{" "}
        {getScimClient(ctx.client)?.kind === "generic"
          ? "the client"
          : getScimClient(ctx.client)?.label}{" "}
        right away: the previous token stops working immediately. The new token
        keeps the expiry of the current Session.
      </P>
    ),
  },
];

export const getScimGuide = (ctx: GuideContext): GuideDefinition => {
  const client = getScimClient(ctx.client)!;
  const guide = CLIENT_GUIDES[ctx.client](ctx);
  const name =
    client.kind === "generic" ? "your identity provider" : client.label;

  return {
    title:
      client.kind === "generic"
        ? "Provision with any SCIM 2.0 client"
        : `Provision from ${client.label}`,
    intro: guide.intro,
    duration: guide.duration,
    requirements: guide.requirements,
    docs: guide.docs,
    flow: [
      {
        icon: <BrandMark kind={client.kind} size={16} />,
        title: `${client.kind === "generic" ? "The client" : client.label} sees a change`,
        caption:
          "A user or group is assigned, updated, deactivated or removed.",
      },
      {
        icon: <Send size={15} className="text-slate-600" />,
        title: "It calls the SCIM endpoint",
        caption: "Over HTTPS, with the bearer token of this DirectoryProvider.",
      },
      {
        icon: <ShieldCheck size={15} className="text-slate-600" />,
        title: "The Cluster authenticates it",
        caption:
          "The token belongs to a Session of this DirectoryProvider that may only reach the dirsync Service.",
      },
      {
        icon: <UsersRound size={15} className="text-slate-600" />,
        title: "Users and Groups follow",
        caption: `Octelium creates, updates or disables Users and Groups as ${name} sends them.`,
      },
    ],
    steps: [
      endpointStep(ctx),
      tokenStep(ctx),
      ...guide.steps,
      pilotStep(ctx, guide.pilot),
    ],
    faq: [...guide.faq, ...scimFaq(ctx)],
  };
};
