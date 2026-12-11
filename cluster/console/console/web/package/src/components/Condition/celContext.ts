import type { JSONSchema7 } from "json-schema";
import AccessCatalog from "@/jsonschema/access/Catalog.json";
import AccessRequest from "@/jsonschema/access/Request.json";
import Space from "@/jsonschema/cordium/Space.json";
import Template from "@/jsonschema/cordium/Template.json";
import Volume from "@/jsonschema/cordium/Volume.json";
import Workspace from "@/jsonschema/cordium/Workspace.json";
import AuthenticatorList from "@/jsonschema/core/AuthenticatorList.json";
import IdentityProvider from "@/jsonschema/core/IdentityProvider.json";
import RequestContext from "@/jsonschema/core/RequestContext.json";

export type CELContext =
  | "policy"
  | "service"
  | "authenticatorEnforcement"
  | "authenticatorPostAuthentication"
  | "deviceManager"
  | "accessPolicy"
  | "catalogAudience"
  | "spaceOwnership"
  | "workspaceStorageClass"
  | "volumeSnapshotClass"
  | "volumeStorageClass";

export type CELExample = { title: string; expr: string };

export type CELContextDef = {
  schema: JSONSchema7;
  blocks: boolean;
  examples: CELExample[];
};

const requestContext = RequestContext as JSONSchema7;
const accessRequest = AccessRequest as JSONSchema7;
const accessCatalog = AccessCatalog as JSONSchema7;
const identityProvider = IdentityProvider as JSONSchema7;
const authenticatorList = AuthenticatorList as JSONSchema7;
const space = Space as JSONSchema7;
const workspace = Workspace as JSONSchema7;
const template = Template as JSONSchema7;
const volume = Volume as JSONSchema7;

const core = (kind: string, description: string): JSONSchema7 => ({
  $ref: `#/definitions/octelium.api.main.core.v1.${kind}`,
  description,
});

const resource = (schema: JSONSchema7, description: string): JSONSchema7 => ({
  $ref: schema.$ref,
  description,
});

const listOf = (items: JSONSchema7, description: string): JSONSchema7 => ({
  type: "array",
  items,
  description,
});

const inputSchema = (
  description: string,
  variables: Record<string, JSONSchema7>,
  sources: JSONSchema7[],
): JSONSchema7 => ({
  type: "object",
  properties: {
    ctx: { type: "object", description, properties: variables },
  },
  definitions: Object.assign(
    {},
    requestContext.definitions,
    ...sources.map((source) => source.definitions),
  ),
});

const requestSchema = (attrs: boolean): JSONSchema7 => ({
  type: "object",
  properties: {
    ctx: {
      $ref: requestContext.$ref,
      description: "Ctx is the context of the request.",
    },
    ...(attrs
      ? {
          attrs: {
            type: "object",
            additionalProperties: true,
            description:
              "Attrs is the map of the user-defined attributes of the Policy.",
          },
        }
      : {}),
  },
  definitions: requestContext.definitions,
});

const requestExamples: CELExample[] = [
  { title: "User is in a Group", expr: '"admins" in ctx.user.spec.groups' },
  {
    title: "Read-only HTTP methods",
    expr: 'ctx.request.http.method in ["GET", "HEAD", "OPTIONS"]',
  },
  {
    title: "HTTP path prefix",
    expr: 'ctx.request.http.path.startsWith("/api/")',
  },
  {
    title: "Business hours in a timezone",
    expr: 'now().getDayOfWeek("Europe/Berlin") in [1, 2, 3, 4, 5] && now().getHours("Europe/Berlin") >= 9 && now().getHours("Europe/Berlin") < 17',
  },
  {
    title: "Source IP range",
    expr: 'net.isIPInRange(ctx.request.ip, "10.0.0.0/8")',
  },
  {
    title: "Multi-factor Session",
    expr: 'ctx.session.status.authentication.info.aal in ["AAL2", "AAL3"]',
  },
  {
    title: "User label",
    expr: 'ctx.user.metadata.labels["team"] == "payments"',
  },
  {
    title: "User email domain",
    expr: 'ctx.user.spec.email.endsWith("@example.com")',
  },
  {
    title: "MCP tool call",
    expr: 'ctx.request.mcp.method == "tools/call" && ctx.request.mcp.name == "delete_repository"',
  },
  {
    title: "Healthy Device",
    expr: 'has(ctx.device.status.posture) && ctx.device.status.posture.threatFree == "PASS"',
  },
  {
    title: "JSON body field",
    expr: 'ctx.request.http.bodyMap.action != "delete"',
  },
];

export const celContexts: Record<CELContext, CELContextDef> = {
  policy: {
    schema: requestSchema(true),
    blocks: true,
    examples: [
      ...requestExamples,
      {
        title: "Policy attribute",
        expr: "ctx.request.http.path in attrs.allowedPaths",
      },
    ],
  },
  service: {
    schema: requestSchema(false),
    blocks: true,
    examples: [
      ...requestExamples,
      {
        title: "LLM model",
        expr: 'ctx.request.llm.model.startsWith("claude-")',
      },
      { title: "Value from the User", expr: "ctx.user.spec.email" },
    ],
  },
  authenticatorEnforcement: {
    schema: inputSchema(
      "Ctx is the input of the Authenticator enforcement rules.",
      {
        user: core("User", "User is the authenticated User."),
        identityProvider: resource(
          identityProvider,
          "IdentityProvider is the IdentityProvider that the User authenticated with.",
        ),
        session: core("Session", "Session is the User's Session."),
        authenticatorList: resource(
          authenticatorList,
          "AuthenticatorList is the list of the User's Authenticators.",
        ),
      },
      [identityProvider, authenticatorList],
    ),
    blocks: false,
    examples: [
      { title: "User is in a Group", expr: '"admins" in ctx.user.spec.groups' },
      { title: "Human Users", expr: 'ctx.user.spec.type == "HUMAN"' },
      { title: "Browser Sessions", expr: "ctx.session.status.isBrowser" },
      {
        title: "IdentityProvider",
        expr: 'ctx.identityProvider.metadata.name == "github"',
      },
      {
        title: "No Authenticator yet",
        expr: "size(ctx.authenticatorList.items) == 0",
      },
      {
        title: "No FIDO Authenticator",
        expr: '!ctx.authenticatorList.items.exists(authn, authn.status.type == "FIDO")',
      },
    ],
  },
  authenticatorPostAuthentication: {
    schema: inputSchema(
      "Ctx is the input of the Authenticator post-authentication rules.",
      {
        authenticator: core(
          "Authenticator",
          "Authenticator is the Authenticator that the User authenticated with.",
        ),
        user: core("User", "User is the authenticated User."),
        session: core("Session", "Session is the User's Session."),
        info: core(
          "Session.Status.Authentication.Info",
          "Info is the information of the Authenticator authentication.",
        ),
      },
      [authenticatorList],
    ),
    blocks: false,
    examples: [
      {
        title: "FIDO Authenticators",
        expr: 'ctx.authenticator.status.type == "FIDO"',
      },
      {
        title: "Passkeys",
        expr: "ctx.info.authenticator.info.fido.isPasskey",
      },
      {
        title: "Hardware keys",
        expr: "ctx.info.authenticator.info.fido.isHardware",
      },
      {
        title: "Verified User",
        expr: "ctx.info.authenticator.info.fido.userVerified",
      },
      { title: "User is in a Group", expr: '"admins" in ctx.user.spec.groups' },
      { title: "Client Sessions", expr: 'ctx.session.status.type == "CLIENT"' },
    ],
  },
  deviceManager: {
    schema: inputSchema(
      "Ctx is the input of the DeviceManager condition.",
      {
        device: core("Device", "Device is the Device."),
        user: core("User", "User is the owner of the Device, if any."),
      },
      [],
    ),
    blocks: false,
    examples: [
      { title: "macOS Devices", expr: 'ctx.device.status.osType == "MAC"' },
      {
        title: "Device label",
        expr: 'ctx.device.metadata.labels["fleet"] == "managed"',
      },
      {
        title: "Owner is in a Group",
        expr: '"engineering" in ctx.user.spec.groups',
      },
      { title: "Human owners", expr: 'ctx.user.spec.type == "HUMAN"' },
    ],
  },
  accessPolicy: {
    schema: inputSchema(
      "Ctx is the input of the access Policy rules.",
      {
        request: resource(
          accessRequest,
          "Request is the access Request that is being evaluated.",
        ),
        requester: core(
          "User",
          "Requester is the User that created the Request.",
        ),
        subject: core(
          "User",
          "Subject is the User that the access is requested for.",
        ),
        user: core("User", "User is an alias of the requester."),
        catalog: resource(accessCatalog, "Catalog is the requested Catalog."),
        accessLevel: {
          $ref: "#/definitions/octelium.api.main.access.v1.Catalog.Spec.AccessLevel",
          description: "AccessLevel is the requested access level.",
        },
        services: listOf(
          core("Service", "Service is a Service of the resolved scope."),
          "Services is the list of the Services of the resolved scope.",
        ),
        namespaces: listOf(
          core("Namespace", "Namespace is a Namespace of the resolved scope."),
          "Namespaces is the list of the Namespaces of the resolved scope.",
        ),
      },
      [accessRequest, accessCatalog],
    ),
    blocks: false,
    examples: [
      {
        title: "Requester is in a Group",
        expr: '"sre" in ctx.requester.spec.groups',
      },
      {
        title: "Urgent request",
        expr: 'ctx.request.spec.urgency in ["HIGH", "VERY_HIGH", "HIGHEST"]',
      },
      {
        title: "Request on behalf of someone else",
        expr: "ctx.subject.metadata.uid != ctx.requester.metadata.uid",
      },
      {
        title: "Catalog",
        expr: 'ctx.catalog.metadata.name == "production-support"',
      },
      { title: "Access level", expr: 'ctx.accessLevel.name == "read-only"' },
      {
        title: "Services in a Namespace",
        expr: 'ctx.services.all(svc, svc.status.namespaceRef.name == "staging")',
      },
      { title: "Ticket is set", expr: 'ctx.request.spec.ticket != ""' },
    ],
  },
  catalogAudience: {
    schema: inputSchema(
      "Ctx is the input of the Catalog audience condition.",
      { user: core("User", "User is the User that requests the Catalog.") },
      [],
    ),
    blocks: false,
    examples: [
      { title: "User is in a Group", expr: '"sre" in ctx.user.spec.groups' },
      {
        title: "User email domain",
        expr: 'ctx.user.spec.email.endsWith("@example.com")',
      },
      {
        title: "User label",
        expr: 'ctx.user.metadata.labels["team"] == "payments"',
      },
      { title: "Human Users", expr: 'ctx.user.spec.type == "HUMAN"' },
    ],
  },
  spaceOwnership: {
    schema: inputSchema(
      "Ctx is the input of the Space ownership rules.",
      {
        user: core("User", "User is the User that creates the Space."),
        space: resource(space, "Space is the Space that is being created."),
      },
      [space],
    ),
    blocks: false,
    examples: [
      {
        title: "User is in a Group",
        expr: '"engineering" in ctx.user.spec.groups',
      },
      {
        title: "Organization Spaces",
        expr: 'ctx.space.status.type == "ORGANIZATION"',
      },
      {
        title: "Space name prefix",
        expr: 'ctx.space.metadata.name.startsWith("team-")',
      },
    ],
  },
  workspaceStorageClass: {
    schema: inputSchema(
      "Ctx is the input of the Workspace storage class rules.",
      {
        workspace: resource(
          workspace,
          "Workspace is the Workspace that is being provisioned.",
        ),
      },
      [workspace],
    ),
    blocks: false,
    examples: [
      { title: "Ephemeral Workspaces", expr: "ctx.workspace.spec.isEphemeral" },
      {
        title: "Organization Spaces",
        expr: 'ctx.workspace.status.spaceType == "ORGANIZATION"',
      },
      { title: "Template builds", expr: "ctx.workspace.status.isBuild" },
    ],
  },
  volumeSnapshotClass: {
    schema: inputSchema(
      "Ctx is the input of the volume snapshot class rules.",
      {
        workspace: resource(
          workspace,
          "Workspace is the snapshotted Workspace, if any.",
        ),
        template: resource(template, "Template is the Workspace's Template."),
      },
      [workspace, template],
    ),
    blocks: false,
    examples: [
      {
        title: "Template pre-build snapshots",
        expr: "has(ctx.template) && !has(ctx.workspace)",
      },
      {
        title: "Template",
        expr: 'ctx.template.metadata.name == "go-dev"',
      },
      {
        title: "Organization Spaces",
        expr: 'ctx.workspace.status.spaceType == "ORGANIZATION"',
      },
    ],
  },
  volumeStorageClass: {
    schema: inputSchema(
      "Ctx is the input of the Volume storage class rules.",
      {
        volume: resource(
          volume,
          "Volume is the Volume that is being provisioned.",
        ),
      },
      [volume],
    ),
    blocks: false,
    examples: [
      {
        title: "Shared Volumes",
        expr: 'ctx.volume.spec.accessMode == "ACCESS_MODE_SHARED"',
      },
      {
        title: "Exclusive Volumes",
        expr: 'ctx.volume.spec.accessMode == "ACCESS_MODE_EXCLUSIVE"',
      },
      {
        title: "Large Volumes",
        expr: "ctx.volume.spec.size.megabytes >= 102400",
      },
    ],
  },
};
