import {
  Aside,
  Code,
  P,
  Step,
  Steps,
  Strong,
  Table,
} from "@/pages/access/Integration/Guide/blocks";
import { TriangleAlert } from "lucide-react";
import type { GuideContext } from ".";
import {
  ENDPOINT_PLACEHOLDER,
  ScimClientGuide,
  TOKEN_PLACEHOLDER,
} from "./scim";
import { Fields } from "./shared";

export const getJumpCloudGuide = (ctx: GuideContext): ScimClientGuide => ({
  intro: (
    <>
      JumpCloud provisions the members of the user groups bound to an
      application through its custom SCIM integration.
    </>
  ),
  duration: "About 20 minutes",
  requirements: ["JumpCloud administrator"],
  docs: [
    {
      label: "Integrate with Custom SCIM",
      href: "https://jumpcloud.com/support/provision-and-manage-users-and-groups-in-apps-using-custom-scim-identity-management-integration",
    },
  ],
  steps: [
    {
      id: "jumpcloud-app",
      title: "Create the application",
      summary:
        "The application holds the SCIM integration and the bound user groups.",
      status: "manual",
      body: (
        <Steps>
          <Step>
            Go to <Strong>Access → SSO Applications</Strong> and select{" "}
            <Strong>+ Add New Application</Strong>.
          </Step>
          <Step>
            At the bottom of the list, choose <Strong>Custom SAML App</Strong>{" "}
            or <Strong>URL Bookmark</Strong>, and finish creating the
            application.
          </Step>
        </Steps>
      ),
    },
    {
      id: "jumpcloud-connect",
      title: "Configure the custom SCIM integration",
      summary: "The test user email must not belong to any Octelium User.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              Open the <Strong>Provisioning</Strong> tab of the application and
              select the custom SCIM integration.
            </Step>
            <Step>Enter these values:</Step>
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
                label: "Test User Email",
                placeholder: "An email that no Octelium User has",
              },
            ]}
          />
          <Steps>
            <Step>
              Keep{" "}
              <Strong>
                Enable management of User Groups and Group Membership in this
                application
              </Strong>{" "}
              on to provision groups.
            </Step>
            <Step>
              Select <Strong>Test Connection</Strong>, then{" "}
              <Strong>Activate</Strong>.
            </Step>
          </Steps>
          <Aside
            icon={TriangleAlert}
            title="Activate, don't save"
            tone="warning"
          >
            JumpCloud&apos;s documentation warns that selecting{" "}
            <Strong>Save</Strong> at this point loses the configuration.
          </Aside>
        </>
      ),
    },
    {
      id: "jumpcloud-groups",
      title: "Bind user groups",
      summary: "All user groups bound to the application are synchronized.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              On the <Strong>User Groups</Strong> tab of the application, select
              the user groups to provision and save.
            </Step>
          </Steps>
          <P>
            <Strong>Show In App As</Strong> sets the name that JumpCloud sends
            for a group.
          </P>
        </>
      ),
    },
  ],
  pilot: <>Bind a user group that contains a single test user.</>,
  faq: [
    {
      question: "Which attributes does JumpCloud send?",
      answer: (
        <Table
          head={["JumpCloud", "SCIM attribute"]}
          rows={[
            ["Email", <Code>userName</Code>],
            ["Email, marked work and primary", <Code>emails</Code>],
            ["First name", <Code>name.givenName</Code>],
            ["Last name", <Code>name.familyName</Code>],
            ["Display name", <Code>displayName</Code>],
            ["Group name", <Code>displayName</Code>],
          ]}
        />
      ),
    },
    {
      question:
        "What happens when a user group is removed from the application?",
      answer: (
        <P>
          JumpCloud stops synchronizing it and leaves the group as it is, so the
          Octelium Group keeps its last members.
        </P>
      ),
    },
  ],
});
