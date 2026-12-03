import {
  Bullet,
  Bullets,
  Code,
  P,
  Step,
  Steps,
  Strong,
} from "@/pages/access/Integration/Guide/blocks";
import type { GuideContext } from ".";
import {
  ENDPOINT_PLACEHOLDER,
  ScimClientGuide,
  TOKEN_PLACEHOLDER,
} from "./scim";
import { Fields } from "./shared";

export const getEntraGuide = (ctx: GuideContext): ScimClientGuide => ({
  intro: (
    <>
      The Microsoft Entra provisioning service creates, updates and disables the
      users and groups assigned to an enterprise application. After the initial
      cycle, it synchronizes every 40 minutes.
    </>
  ),
  duration: "About 20 minutes",
  requirements: ["Microsoft Entra admin center access"],
  docs: [
    {
      label: "Provisioning with SCIM",
      href: "https://learn.microsoft.com/en-us/entra/identity/app-provisioning/use-scim-to-provision-users-and-groups",
    },
    {
      label: "Configure provisioning",
      href: "https://learn.microsoft.com/en-us/entra/identity/app-provisioning/configure-automatic-user-provisioning-portal",
    },
    {
      label: "How provisioning works",
      href: "https://learn.microsoft.com/en-us/entra/identity/app-provisioning/how-provisioning-works",
    },
  ],
  steps: [
    {
      id: "entra-app",
      title: "Create an enterprise application",
      summary:
        "A non-gallery application holds the provisioning configuration.",
      status: "manual",
      body: (
        <Steps>
          <Step>
            In the Microsoft Entra admin center, browse to{" "}
            <Strong>Entra ID → Enterprise apps</Strong>.
          </Step>
          <Step>
            Select <Strong>New application</Strong>, then{" "}
            <Strong>Create your own application</Strong>, choose to integrate an
            application you don&apos;t find in the gallery, and create it.
          </Step>
        </Steps>
      ),
    },
    {
      id: "entra-connect",
      title: "Connect provisioning to the Cluster",
      summary:
        "Test Connection fetches a random user and group to check the endpoint and the token.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              Open <Strong>Provisioning</Strong> in the application. Select{" "}
              <Strong>New configuration</Strong>, or, on the page with a{" "}
              <Strong>Mode</Strong> menu, select <Strong>Automatic</Strong> and
              expand <Strong>Admin Credentials</Strong>.
            </Step>
            <Step>
              Enter these values, select <Strong>Test Connection</Strong> and
              save:
            </Step>
          </Steps>
          <Fields
            fields={[
              {
                label: "Tenant URL",
                value: ctx.endpoint,
                placeholder: ENDPOINT_PLACEHOLDER,
              },
              { label: "Secret Token", placeholder: TOKEN_PLACEHOLDER },
            ]}
          />
        </>
      ),
    },
    {
      id: "entra-scope",
      title: "Review the mappings and the scope",
      summary: "Only immediate members of assigned groups are provisioned.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              Review the attribute mappings for users and groups. Octelium uses{" "}
              <Code>userName</Code>, the primary email,{" "}
              <Code>name.givenName</Code>, <Code>name.familyName</Code>,{" "}
              <Code>displayName</Code> and <Code>active</Code>.
            </Step>
            <Step>
              Set the scope to{" "}
              <Strong>Sync only assigned users and groups</Strong> and assign
              the users and groups to the application under{" "}
              <Strong>Users and groups</Strong>.
            </Step>
          </Steps>
          <P>
            Microsoft Entra can&apos;t provision users in nested groups: only
            immediate members of an assigned group are provisioned.
          </P>
        </>
      ),
    },
    {
      id: "entra-start",
      title: "Start provisioning",
      summary: "The first cycle takes longer than the following ones.",
      status: "manual",
      body: (
        <Steps>
          <Step>
            Select <Strong>Start provisioning</Strong>, or set the{" "}
            <Strong>Provisioning Status</Strong> to <Strong>On</Strong> and
            save.
          </Step>
          <Step>
            Follow the cycles in the provisioning logs of the application.
          </Step>
        </Steps>
      ),
    },
  ],
  pilot: (
    <>
      Assign a single test user and a group to the application, then use{" "}
      <Strong>Provision on demand</Strong> or wait for a provisioning cycle.
    </>
  ),
  faq: [
    {
      question: "When do changes arrive?",
      answer: (
        <P>
          After the initial cycle, Microsoft Entra synchronizes every 40
          minutes. While the application is in quarantine, the cycles slow down
          gradually to once per day.
        </P>
      ),
    },
    {
      question: "What happens when a user is unassigned or deleted?",
      answer: (
        <Bullets>
          <Bullet>
            By default, a user who goes out of scope is disabled, so the
            Octelium User is disabled.
          </Bullet>
          <Bullet>
            Thirty days after a user is deleted in Microsoft Entra ID, the
            provisioning service sends a DELETE request.
          </Bullet>
        </Bullets>
      ),
    },
    {
      question: "Do I need the aadOptscim062020 flag in the Tenant URL?",
      answer: (
        <P>
          No. Without it, Microsoft Entra sends some values in a non-standard
          form, such as <Code>active</Code> as the string <Code>"False"</Code>,
          and Octelium accepts both forms. Microsoft notes that the flag
          doesn&apos;t work with on-demand provisioning.
        </P>
      ),
    },
  ],
});
