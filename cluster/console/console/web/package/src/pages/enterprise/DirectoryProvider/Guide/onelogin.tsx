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

export const getOneLoginGuide = (ctx: GuideContext): ScimClientGuide => ({
  intro: (
    <>
      OneLogin provisions the users who get access to a SCIM connector app, and
      the groups you map to them with provisioning rules.
    </>
  ),
  duration: "About 25 minutes",
  requirements: ["OneLogin administrator"],
  docs: [
    {
      label: "Create a SCIM app",
      href: "https://developers.onelogin.com/scim/create-app",
    },
    {
      label: "Test provisioning",
      href: "https://developers.onelogin.com/scim/test-your-scim",
    },
    {
      label: "User schema",
      href: "https://developers.onelogin.com/docs/scim/define-user-schema/",
    },
  ],
  steps: [
    {
      id: "onelogin-app",
      title: "Add the SCIM connector app",
      summary:
        "The Enterprise Schema connector sends the user's email, which Octelium needs.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              In OneLogin, go to <Strong>Apps → Add Apps</Strong>.
            </Step>
            <Step>
              Add{" "}
              <Strong>SCIM Provisioner with SAML (Enterprise Schema)</Strong>.
            </Step>
          </Steps>
          <P>
            Its default template sends the email as the primary work email,
            which becomes the email of the Octelium User. The Core Schema
            template sends no email.
          </P>
        </>
      ),
    },
    {
      id: "onelogin-connect",
      title: "Connect it to the Cluster",
      summary:
        "Enabling the API makes OneLogin look up a user that doesn't exist.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              On the <Strong>Configuration</Strong> tab, enter these values and
              save:
            </Step>
          </Steps>
          <Fields
            fields={[
              {
                label: "SCIM Base URL",
                value: ctx.endpoint,
                placeholder: ENDPOINT_PLACEHOLDER,
              },
              { label: "SCIM Bearer Token", placeholder: TOKEN_PLACEHOLDER },
              {
                label: "SCIM JSON Template",
                placeholder: "Leave empty to use the default template",
              },
            ]}
          />
          <Steps>
            <Step>
              Select <Strong>Enable</Strong> to connect the app.
            </Step>
            <Step>
              The template takes <Code>userName</Code> from the app&apos;s{" "}
              <Code>scimusername</Code> parameter. On the{" "}
              <Strong>Parameters</Strong> tab, check that it gives every user a
              unique value, such as their email.
            </Step>
          </Steps>
        </>
      ),
    },
    {
      id: "onelogin-provisioning",
      title: "Turn on provisioning",
      summary: "Choose whether OneLogin suspends or deletes the Octelium User.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              On the <Strong>Provisioning</Strong> tab, select{" "}
              <Strong>Enable provisioning for</Strong> the app.
            </Step>
            <Step>
              Under the admin approval options, clear{" "}
              <Strong>Create user</Strong>, <Strong>Delete user</Strong> and{" "}
              <Strong>Update user</Strong> to provision without an approval.
            </Step>
            <Step>
              In <Strong>When users are deleted in OneLogin</Strong>, choose{" "}
              <Strong>Suspend</Strong> or <Strong>Delete</Strong>, then save.
            </Step>
          </Steps>
          <Bullets>
            <Bullet>
              Suspend sends the user with <Code>active</Code> set to false, so
              the Octelium User is disabled.
            </Bullet>
            <Bullet>Delete sends a DELETE request for the user.</Bullet>
          </Bullets>
        </>
      ),
    },
    {
      id: "onelogin-groups",
      title: "Provision groups",
      summary: "Provisioning rules set the groups of each user in the app.",
      status: "manual",
      optional: true,
      body: (
        <>
          <Steps>
            <Step>
              On the <Strong>Parameters</Strong> tab, select{" "}
              <Strong>Groups</Strong>. Once the entitlements are refreshed on
              the <Strong>Provisioning</Strong> tab, move the groups to{" "}
              <Strong>Selected values</Strong>, select{" "}
              <Strong>Include in User Provisioning</Strong> and save.
            </Step>
            <Step>
              On the <Strong>Rules</Strong> tab, create a rule whose action sets
              the groups of the app, then select{" "}
              <Strong>More Actions → Reapply Provisioning Mappings</Strong>.
              Reapply the mappings each time you create or change a rule.
            </Step>
          </Steps>
          <Aside
            icon={UsersRound}
            title="Check group membership with a pilot user"
            tone="warning"
          >
            OneLogin&apos;s developer documentation describes the group
            membership request in two different ways. Confirm that the Octelium
            Group lists the pilot user before you roll out.
          </Aside>
        </>
      ),
    },
    {
      id: "onelogin-access",
      title: "Give users access to the app",
      summary:
        "OneLogin provisions the users of the roles that have access to the app.",
      status: "manual",
      body: (
        <Steps>
          <Step>
            Note a role on the <Strong>Access</Strong> tab of the app.
          </Step>
          <Step>
            In <Strong>Users</Strong>, open a user, select the role on their{" "}
            <Strong>Applications</Strong> tab and save.
          </Step>
          <Step>
            If you kept the admin approval, approve the task in{" "}
            <Strong>Users → Provisioning</Strong>.
          </Step>
        </Steps>
      ),
    },
  ],
  pilot: <>Add a single test user to a role that has access to the app.</>,
  faq: [],
});
