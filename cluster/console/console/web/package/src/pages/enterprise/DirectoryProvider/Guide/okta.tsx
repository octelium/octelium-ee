import {
  Aside,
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

export const getOktaGuide = (ctx: GuideContext): ScimClientGuide => ({
  intro: (
    <>
      Okta provisions the users assigned to an app integration and pushes the
      groups you choose with Group Push. Custom app integrations send user and
      group updates as PUT requests, which Octelium applies as complete
      replacements.
    </>
  ),
  duration: "About 20 minutes",
  requirements: ["Okta Admin Console access"],
  docs: [
    {
      label: "SCIM provisioning",
      href: "https://help.okta.com/oie/en-us/content/topics/apps/apps_app_integration_wizard_scim.htm",
    },
    {
      label: "SCIM 2.0 protocol",
      href: "https://developer.okta.com/docs/api/openapi/okta-scim/guides/scim-20/",
    },
    {
      label: "Group Push",
      href: "https://help.okta.com/en-us/content/topics/users-groups-profiles/app-assignments-group-push.htm",
    },
  ],
  steps: [
    {
      id: "okta-app",
      title: "Create an app integration with SCIM",
      summary:
        "SCIM provisioning is turned on in a custom SAML or SWA app integration.",
      status: "manual",
      body: (
        <Steps>
          <Step>
            In the Okta Admin Console, create a custom app integration that
            signs in with <Strong>SAML</Strong> or <Strong>SWA</Strong>.
          </Step>
          <Step>
            Open its <Strong>General</Strong> tab, select <Strong>Edit</Strong>{" "}
            in <Strong>App Settings</Strong>, set <Strong>Provisioning</Strong>{" "}
            to <Strong>SCIM</Strong> and save.
          </Step>
        </Steps>
      ),
    },
    {
      id: "okta-connect",
      title: "Connect Okta to the Cluster",
      summary: "Okta looks up every user by userName before it creates one.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              Open the <Strong>Provisioning</Strong> tab, then{" "}
              <Strong>Settings → Integration</Strong>, and select{" "}
              <Strong>Edit</Strong>.
            </Step>
            <Step>Enter these values, test the connection and save:</Step>
          </Steps>
          <Fields
            fields={[
              {
                label: "SCIM connector base URL",
                value: ctx.endpoint,
                placeholder: ENDPOINT_PLACEHOLDER,
              },
              {
                label: "Unique identifier field for users",
                value: "userName",
                placeholder: "",
              },
              {
                label: "Supported provisioning actions",
                value: "Push New Users, Push Profile Updates, Push Groups",
                placeholder: "",
                copy: false,
              },
              {
                label: "Authentication Mode",
                value: "HTTP Header",
                placeholder: "",
                copy: false,
              },
              {
                label: "Authorization",
                placeholder: TOKEN_PLACEHOLDER,
              },
            ]}
          />
        </>
      ),
    },
    {
      id: "okta-to-app",
      title: "Choose what Okta changes",
      summary: "Okta never deletes users over SCIM: it deactivates them.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              Open <Strong>Provisioning → To App</Strong> and select{" "}
              <Strong>Edit</Strong>.
            </Step>
            <Step>
              Enable <Strong>Create Users</Strong>,{" "}
              <Strong>Update User Attributes</Strong> and{" "}
              <Strong>Deactivate Users</Strong>, then save.
            </Step>
          </Steps>
          <P>
            A user who is deactivated or unassigned in Okta is sent with{" "}
            <Code>active</Code> set to false, so the Octelium User is disabled
            rather than deleted.
          </P>
        </>
      ),
    },
    {
      id: "okta-assign",
      title: "Assign users and push groups",
      summary:
        "Assignments decide who is provisioned; Group Push decides which memberships follow.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              Assign the users, or the groups whose members Octelium should
              receive, to the app integration.
            </Step>
            <Step>
              On the <Strong>Push Groups</Strong> tab, push the groups whose
              membership your Octelium Policies rely on.
            </Step>
          </Steps>
          <Aside
            icon={UsersRound}
            title="Use different groups for assignment and Group Push"
            tone="warning"
          >
            Okta doesn&apos;t support using the same group for app assignment
            and Group Push.
          </Aside>
        </>
      ),
    },
  ],
  pilot: (
    <>
      In Okta, assign a single test user and push one group that contains them.
    </>
  ),
  faq: [
    {
      question: "How are Okta's PUT requests applied?",
      answer: (
        <P>
          Custom app integrations send profile updates, deactivations, group
          renames and membership changes as PUT requests with the whole object.
          Octelium replaces the user, and replaces the membership of the group
          with the members in the request: members missing from it lose the
          Group.
        </P>
      ),
    },
    {
      question: "What happens when a pushed group is unlinked?",
      answer: (
        <P>
          If you choose <Strong>Delete the group in the target app</Strong> when
          you unlink it, Okta sends a DELETE request and Octelium deletes the
          Group. With <Strong>Leave the group in the target app</Strong>, the
          Group stays as it is.
        </P>
      ),
    },
  ],
});
