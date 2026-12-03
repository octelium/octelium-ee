import {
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
import { ExternalLink, Fields } from "./shared";

export const getPingOneGuide = (ctx: GuideContext): ScimClientGuide => ({
  intro: (
    <>
      PingOne provisions users and groups through a SCIM outbound connection,
      and a provisioning rule decides who is provisioned.
    </>
  ),
  duration: "About 25 minutes",
  requirements: ["PingOne admin console access"],
  docs: [
    {
      label: "SCIM outbound connection",
      href: "https://docs.pingidentity.com/pingone/integrations/p1_create_scim_connection.html",
    },
    {
      label: "Outbound provisioning rule",
      href: "https://docs.pingidentity.com/pingone/integrations/p1_create_provisioning_rule_outbound.html",
    },
  ],
  steps: [
    {
      id: "pingone-connection",
      title: "Create a SCIM outbound connection",
      summary: "The connection holds the endpoint and the token.",
      status: "manual",
      body: (
        <>
          <Steps>
            <Step>
              In the PingOne admin console, go to{" "}
              <Strong>Integrations → Provisioning</Strong>, select the plus icon
              and <Strong>New Connection</Strong>.
            </Step>
            <Step>
              On the <Strong>Identity Store</Strong> line, select{" "}
              <Strong>Select</Strong>, then the <Strong>SCIM Outbound</Strong>{" "}
              tile, and select <Strong>Next</Strong>.
            </Step>
            <Step>
              Enter these values and select <Strong>Test connection</Strong>:
            </Step>
          </Steps>
          <Fields
            fields={[
              {
                label: "SCIM Base URL",
                value: ctx.endpoint,
                placeholder: ENDPOINT_PLACEHOLDER,
              },
              { label: "Users Resource", value: "/Users", placeholder: "" },
              { label: "Groups Resource", value: "/Groups", placeholder: "" },
              {
                label: "Authentication Method",
                value: "OAuth 2 Bearer Token",
                placeholder: "",
                copy: false,
              },
              { label: "OAuth Access Token", placeholder: TOKEN_PLACEHOLDER },
              {
                label: "Auth Type Header",
                value: "Bearer",
                placeholder: "",
                copy: false,
              },
            ]}
          />
        </>
      ),
    },
    {
      id: "pingone-preferences",
      title: "Configure the user actions",
      summary:
        "PingOne finds an existing user with the user filter expression.",
      status: "manual",
      body: (
        <>
          <Fields
            fields={[
              {
                label: "User filter expression",
                value: 'userName eq "%s"',
                placeholder: "",
              },
              {
                label: "User Identifier",
                placeholder: "The PingOne attribute that you map to userName",
              },
            ]}
          />
          <Steps>
            <Step>
              Select <Strong>Enable users creation</Strong>,{" "}
              <Strong>Enable users updation</Strong>,{" "}
              <Strong>Enable users disable</Strong> and{" "}
              <Strong>Enable users deprovision</Strong>. Choose{" "}
              <Strong>Disable</Strong> or <Strong>Delete</Strong> as the{" "}
              <Strong>Remove Action</Strong>.
            </Step>
            <Step>
              Save, then turn the connection on with the toggle at the top of
              its details panel.
            </Step>
          </Steps>
          <P>
            In the filter, <Code>%s</Code> is replaced with the value of the
            User Identifier.
          </P>
        </>
      ),
    },
    {
      id: "pingone-rule",
      title: "Create an outbound provisioning rule",
      summary: "The rule selects the users and groups that PingOne sends.",
      status: "manual",
      body: (
        <Steps>
          <Step>
            In <Strong>Integrations → Provisioning</Strong>, select the plus
            icon and <Strong>New Rule</Strong>, with PingOne as the source. Add
            the connection, continue and name the rule.
          </Step>
          <Step>
            Under <Strong>User Filter</Strong>, select{" "}
            <Strong>Add Condition</Strong> to choose who is provisioned.
          </Step>
          <Step>
            Review the attribute mapping: map <Code>userName</Code>, and map the
            email so that Octelium receives it.
          </Step>
          <Step>
            To provision groups, add them to the rule. They must already exist
            in PingOne. See{" "}
            <ExternalLink href="https://docs.pingidentity.com/pingone/integrations/p1_provisioning_configuring_outbound_group_provisioning.html">
              outbound group provisioning
            </ExternalLink>
            .
          </Step>
          <Step>
            Turn the rule on with the toggle at the top of its details panel.
          </Step>
        </Steps>
      ),
    },
  ],
  pilot: (
    <>Start with a user filter condition that matches a single test user.</>
  ),
  faq: [
    {
      question: "Why does a provisioned User have no email?",
      answer: (
        <P>
          Octelium uses the email marked primary. PingOne doesn&apos;t support
          multivalue attributes and uses the first value, so check the email
          mapping of the rule.
        </P>
      ),
    },
    {
      question: "Can PingOne clear an attribute?",
      answer: (
        <P>
          No. PingOne can&apos;t clear a user attribute after it is set, so a
          value removed in PingOne stays in Octelium.
        </P>
      ),
    },
  ],
});
