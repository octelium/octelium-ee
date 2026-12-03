import {
  Aside,
  Bullet,
  Bullets,
  Code,
  P,
  Step,
  Steps,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import { UsersRound } from "lucide-react";
import type { GuideContext } from ".";
import {
  ENDPOINT_PLACEHOLDER,
  ScimClientGuide,
  TOKEN_PLACEHOLDER,
} from "./scim";
import { Fields } from "./shared";

export const getAuthentikGuide = (ctx: GuideContext): ScimClientGuide => ({
  intro: (
    <>
      authentik sends every change of a user or group to its SCIM providers as
      it happens, and fully synchronizes each provider once an hour.
    </>
  ),
  duration: "About 15 minutes",
  requirements: ["authentik administrator"],
  docs: [
    {
      label: "SCIM provider",
      href: "https://docs.goauthentik.io/add-secure-apps/providers/scim/",
    },
    {
      label: "Create a SCIM provider",
      href: "https://docs.goauthentik.io/add-secure-apps/providers/scim/create-scim-provider/",
    },
  ],
  steps: [
    {
      id: "authentik-provider",
      title: "Create a SCIM provider",
      summary: "The provider holds the endpoint and the token.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              In the Admin interface, go to{" "}
              <Strong>Applications → Providers</Strong> and select{" "}
              <Strong>New Provider</Strong>.
            </Step>
            <Step>
              Select <Strong>SCIM</Strong> as the provider type and select{" "}
              <Strong>Next</Strong>. Enter the SCIM endpoint as the base URL of
              the provider and the bearer token as its token:
            </Step>
          </Steps>
          <Fields
            fields={[
              {
                label: "Base URL",
                value: ctx.endpoint,
                placeholder: ENDPOINT_PLACEHOLDER,
              },
              { label: "Token", placeholder: TOKEN_PLACEHOLDER },
              {
                label: "SCIM Compatibility Mode",
                value: "Default",
                placeholder: "",
                copy: false,
              },
            ]}
          />
          <Bullets>
            <Bullet>
              Keep the default static token authentication: authentik sends it
              as a bearer token.
            </Bullet>
            <Bullet>
              Select <Strong>Exclude service accounts</Strong> so that service
              accounts are not provisioned.
            </Bullet>
            <Bullet>
              Use group filters to limit the groups that are synchronized. They
              don&apos;t limit the users.
            </Bullet>
          </Bullets>
        </>
      ),
    },
    {
      id: "authentik-backchannel",
      title: "Attach it to an application",
      summary:
        "The users bound to the application are the users that are provisioned.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              In <Strong>Applications → Applications</Strong>, edit the
              application whose users Octelium should receive.
            </Step>
            <Step>
              Select the plus icon next to{" "}
              <Strong>Backchannel Providers</Strong>, select the SCIM provider,
              select <Strong>Confirm</Strong> and then{" "}
              <Strong>Save changes</Strong>.
            </Step>
          </Steps>
          <Aside
            icon={UsersRound}
            title="Bind users before you attach the provider"
            tone="warning"
          >
            Only users bound to the application are synchronized, but if no user
            is bound to it, the SCIM provider synchronizes all users.
          </Aside>
        </>
      ),
    },
  ],
  pilot: (
    <>
      Bind a single test user to the application, or a group that contains only
      them.
    </>
  ),
  faq: [
    {
      question: "How does authentik update users and groups?",
      answer: (
        <P>
          It updates users with PUT requests. Because Octelium advertises PATCH
          support at <Code>/ServiceProviderConfig</Code>, it adds and removes
          group members with PATCH requests and updates other group attributes
          with a PATCH replace.
        </P>
      ),
    },
    {
      question: "Where can I see what authentik sent?",
      answer: (
        <P>
          The sync tasks and their logs are on the page of the provider in the
          Admin interface.
        </P>
      ),
    },
    {
      question: "Which email does the Octelium User get?",
      answer: (
        <P>
          authentik sends the user&apos;s email marked primary, with the type{" "}
          <Code>other</Code>. Octelium uses the primary email whatever its type.
        </P>
      ),
    },
  ],
});
