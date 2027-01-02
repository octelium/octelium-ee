import type { JSONSchema7 } from "json-schema";
import AccessCatalog from "@/jsonschema/access/Catalog.json";
import AccessRequest from "@/jsonschema/access/Request.json";
import Space from "@/jsonschema/cordium/Space.json";
import Template from "@/jsonschema/cordium/Template.json";
import Volume from "@/jsonschema/cordium/Volume.json";
import Workspace from "@/jsonschema/cordium/Workspace.json";
import AccessLog from "@/jsonschema/core/AccessLog.json";
import AuthenticatorList from "@/jsonschema/core/AuthenticatorList.json";
import ComponentLog from "@/jsonschema/core/ComponentLog.json";
import IdentityProvider from "@/jsonschema/core/IdentityProvider.json";
import RequestContext from "@/jsonschema/core/RequestContext.json";
import AuditLog from "@/jsonschema/enterprise/AuditLog.json";
import AuthenticationLog from "@/jsonschema/enterprise/AuthenticationLog.json";
import RiskDetection from "@/jsonschema/risk/Detection.json";

export type CELContext =
  | "policy"
  | "service"
  | "authenticatorEnforcement"
  | "authenticatorPostAuthentication"
  | "loginDefaultService"
  | "identityProviderAAL"
  | "identityProviderPostAuthentication"
  | "deviceManager"
  | "accessPolicy"
  | "catalogAudience"
  | "spaceOwnership"
  | "workspaceStorageClass"
  | "volumeSnapshotClass"
  | "volumeStorageClass"
  | "notification"
  | "notificationPayload"
  | "responsePolicy"
  | "detectionRule"
  | "collectorExporter";

export type CELExample = { title: string; expr: string };

export type CELContextDef = {
  schema: JSONSchema7;
  blocks: boolean;
  excludedFunctions?: string[];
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
const detectionStatus = "octelium.api.main.risk.v1.Detection.Status";
const statusFields = Object.fromEntries(
  Object.entries(RiskDetection.definitions[detectionStatus].properties).filter(
    ([field]) => field !== "triage" && field !== "responses",
  ),
);
const riskDetection = {
  ...RiskDetection,
  definitions: {
    ...RiskDetection.definitions,
    [detectionStatus]: {
      ...RiskDetection.definitions[detectionStatus],
      properties: statusFields,
    },
  },
} as JSONSchema7;
const accessLog = AccessLog as JSONSchema7;
const authenticationLog = AuthenticationLog as JSONSchema7;
const auditLog = AuditLog as JSONSchema7;
const componentLog = ComponentLog as JSONSchema7;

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

const objectRef = (description: string): JSONSchema7 => ({
  $ref: "#/definitions/octelium.api.main.meta.v1.ObjectReference",
  description,
});

const notificationEvent: JSONSchema7 = {
  type: "object",
  description: "Event is the CloudEvent that is matched by the filter.",
  properties: {
    specversion: {
      type: "string",
      description: "Specversion is the CloudEvents version (i.e. 1.0).",
    },
    id: { type: "string", description: "ID is the event ID." },
    source: {
      type: "string",
      description: "Source is the URL of the Cluster.",
    },
    type: {
      type: "string",
      description:
        "Type is the event type (e.g. com.octelium.core.v1.Service.updated).",
    },
    subject: {
      type: "string",
      description:
        "Subject is the resource of the event (e.g. core/v1/Service/my-api.default).",
    },
    time: {
      type: "string",
      description: "Time is the RFC 3339 time of the change.",
    },
    datacontenttype: {
      type: "string",
      description: "Datacontenttype is the content type of the data.",
    },
    data: {
      type: "object",
      description: "Data is the data of the resource event.",
      properties: {
        resourceRef: objectRef(
          "ResourceRef is a reference to the resource. Its resourceVersion is the resourceVersion of the change.",
        ),
        previousResourceVersion: {
          type: "string",
          description:
            "PreviousResourceVersion is the resourceVersion of the resource before the change.",
        },
        actor: {
          type: "object",
          description:
            "Actor is the identity that made the change. It is unset if the change was made by the Cluster itself.",
          properties: {
            sessionRef: objectRef("SessionRef is a reference to the Session."),
            userRef: objectRef(
              "UserRef is a reference to the User of the Session, if known.",
            ),
            operation: {
              type: "string",
              description: "Operation is the API method that made the change.",
            },
          },
        },
        changedPaths: {
          type: "array",
          items: { type: "string" },
          description:
            "ChangedPaths is the list of the changed field paths of an update.",
        },
        object: {
          type: "object",
          additionalProperties: true,
          description:
            "Object is the resource object after the change. For deletions, it is the last state of the resource.",
        },
        previousObject: {
          type: "object",
          additionalProperties: true,
          description:
            "PreviousObject is the resource object before an update.",
        },
      },
    },
  },
};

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
  loginDefaultService: {
    schema: inputSchema(
      "Ctx is the input of the login default Service rules.",
      {
        user: core("User", "User is the authenticated User."),
        session: core("Session", "Session is the User's Session."),
      },
      [],
    ),
    blocks: false,
    examples: [
      { title: "User is in a Group", expr: '"admins" in ctx.user.spec.groups' },
      {
        title: "Email domain",
        expr: 'ctx.user.spec.email.endsWith("@example.com")',
      },
      {
        title: "IdentityProvider",
        expr: 'ctx.session.status.initialAuthentication.info.identityProvider.identityProviderRef.name == "github"',
      },
      {
        title: "Single-factor authentication",
        expr: 'ctx.session.status.authentication.info.aal == "AAL1"',
      },
    ],
  },
  identityProviderAAL: {
    schema: inputSchema(
      "Ctx is the input of the IdentityProvider assurance level rules.",
      {
        assertionMap: {
          type: "object",
          additionalProperties: true,
          description:
            "OIDC claims or the GitHub user profile. The available keys depend on the provider.",
          properties: {
            acr: { type: "string", description: "OIDC authentication context class reference." },
            amr: listOf({ type: "string" }, "OIDC authentication methods used."),
            iss: { type: "string", description: "OIDC issuer." },
            sub: { type: "string", description: "OIDC subject." },
            login: { type: "string", description: "GitHub username." },
          },
        },
        assertion: {
          type: "string",
          description: "The SAML assertion as XML. Empty for other providers.",
        },
      },
      [],
    ),
    blocks: false,
    examples: [
      {
        title: "OIDC authentication methods",
        expr: 'has(ctx.assertionMap.amr) && "otp" in ctx.assertionMap.amr',
      },
      {
        title: "OIDC authentication context",
        expr: 'has(ctx.assertionMap.acr) && ctx.assertionMap.acr == "aal2"',
      },
      { title: "GitHub username", expr: 'ctx.assertionMap.login == "alice"' },
      {
        title: "SAML authentication context",
        expr: 'ctx.assertion.contains("urn:oasis:names:tc:SAML:2.0:ac:classes:PasswordProtectedTransport")',
      },
    ],
  },
  identityProviderPostAuthentication: {
    schema: inputSchema(
      "Ctx is the input of the IdentityProvider post-authentication rules.",
      {
        user: core("User", "User is the effective User after authentication."),
        identityProvider: resource(
          identityProvider,
          "IdentityProvider is the IdentityProvider that the User authenticated with.",
        ),
        authenticationInfo: core(
          "Session.Status.Authentication.Info",
          "AuthenticationInfo describes the authentication by this IdentityProvider.",
        ),
      },
      [identityProvider],
    ),
    blocks: false,
    examples: [
      {
        title: "Single-factor authentication",
        expr: 'ctx.authenticationInfo.aal == "AAL1"',
      },
      {
        title: "Provider account",
        expr: 'ctx.authenticationInfo.identityProvider.identifier == "alice"',
      },
      { title: "User is in a Group", expr: '"admins" in ctx.user.spec.groups' },
      {
        title: "IdentityProvider",
        expr: 'ctx.identityProvider.metadata.name == "github"',
      },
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
  notification: {
    schema: inputSchema(
      "Ctx is the input of the Notification filter condition.",
      { event: notificationEvent },
      [],
    ),
    blocks: false,
    examples: [
      {
        title: "Service updates",
        expr: 'ctx.event.type == "com.octelium.core.v1.Service.updated"',
      },
      {
        title: "Changed upstream",
        expr: 'ctx.event.data.changedPaths.exists(p, p.startsWith("spec.config.upstream"))',
      },
      {
        title: "Made by a User",
        expr: 'has(ctx.event.data.actor.userRef) && ctx.event.data.actor.userRef.name == "alice"',
      },
      {
        title: "Resource label",
        expr: 'ctx.event.data.object.metadata.labels["env"] == "production"',
      },
      {
        title: "Production Services",
        expr: 'ctx.event.subject.endsWith(".production")',
      },
    ],
  },
  notificationPayload: {
    schema: inputSchema(
      "Ctx is the input of the custom payload of the Notification. The result must be a map.",
      {
        event: {
          ...notificationEvent,
          description:
            "Event is the full CloudEvent. The data of the test and events_dropped events has no resource.",
        },
      },
      [],
    ),
    blocks: false,
    examples: [
      {
        title: "Text message",
        expr: '{\n  "text": ctx.event.type + " " + ctx.event.subject\n}',
      },
      {
        title: "Flat fields",
        expr: '{\n  "id": ctx.event.id,\n  "type": ctx.event.type,\n  "resource": ctx.event.subject,\n  "time": ctx.event.time\n}',
      },
      {
        title: "User that made the change",
        expr: '{\n  "text": ctx.event.subject,\n  "user": has(ctx.event.data.actor) && has(ctx.event.data.actor.userRef)\n    ? ctx.event.data.actor.userRef.name\n    : "cluster"\n}',
      },
      {
        title: "Changed fields",
        expr: '{\n  "resource": ctx.event.subject,\n  "changes": has(ctx.event.data.changedPaths) ? ctx.event.data.changedPaths : []\n}',
      },
      {
        title: "Different payload for deletions",
        expr: 'ctx.event.type.endsWith(".deleted")\n  ? {"action": "close", "alias": ctx.event.subject}\n  : {"action": "create", "alias": ctx.event.subject, "message": ctx.event.type}',
      },
    ],
  },
  responsePolicy: {
    schema: inputSchema(
      "Ctx is the input of the ResponsePolicy condition when a Detection becomes active.",
      {
        user: core("User", "User is the User of the Detection, if any."),
        session: core("Session", "Session is the Session of the Detection, if any."),
        detection: resource(
          riskDetection,
          "Detection is the active Detection without its triage and responses.",
        ),
      },
      [riskDetection],
    ),
    blocks: false,
    examples: [
      {
        title: "User is not in a Group",
        expr: '!has(ctx.user.spec.groups) || !("break-glass" in ctx.user.spec.groups)',
      },
      { title: "Human Users", expr: 'ctx.user.spec.type == "HUMAN"' },
      {
        title: "Outside business hours",
        expr: '!(now().getHours("Europe/Berlin") in [9, 10, 11, 12, 13, 14, 15, 16, 17])',
      },
      {
        title: "Browser Sessions",
        expr: "has(ctx.session) && ctx.session.status.isBrowser",
      },
      {
        title: "ATT&CK technique of the Detection",
        expr: 'ctx.detection.status.mitreTechniqueIDs.exists(id, id.startsWith("T1110"))',
      },
      {
        title: "High Detection score",
        expr: "ctx.detection.status.score >= 70",
      },
    ],
  },
  detectionRule: {
    excludedFunctions: ["now"],
    schema: inputSchema(
      "Ctx is the log of the Event. Only one of its logs is set. Expressions cannot use the current time. The HTTP bodies and headers, the SSH commands, the SQL queries and the external authentication attributes are not available.",
      {
        accessLog: resource(
          accessLog,
          "AccessLog is the access log of an access Event.",
        ),
        authenticationLog: resource(
          authenticationLog,
          "AuthenticationLog is the authentication log of an authentication Event.",
        ),
        auditLog: resource(
          auditLog,
          "AuditLog is the audit log of an audit Event.",
        ),
      },
      [accessLog, authenticationLog, auditLog],
    ),
    blocks: false,
    examples: [
      {
        title: "Kubernetes exec",
        expr: 'ctx.accessLog.entry.info.kubernetes.subresource == "exec"',
      },
      {
        title: "HTTP path prefix",
        expr: 'ctx.accessLog.entry.info.http.request.path.startsWith("/admin")',
      },
      {
        title: "MCP tool",
        expr: 'ctx.accessLog.entry.info.mcp.name == "delete_repository"',
      },
      {
        title: "LLM model",
        expr: 'ctx.accessLog.entry.info.llm.model.effective.startsWith("gpt-")',
      },
      {
        title: "IdentityProvider",
        expr: 'ctx.authenticationLog.entry.authentication.info.identityProvider.identityProviderRef.name == "github"',
      },
      {
        title: "Single-factor authentication",
        expr: 'ctx.authenticationLog.entry.authentication.info.aal == "AAL1"',
      },
      {
        title: "Deletions of Cluster resources",
        expr: 'ctx.auditLog.entry.method.startsWith("Delete")',
      },
    ],
  },
  collectorExporter: {
    schema: inputSchema(
      "Ctx is the log that is about to be exported. Only one of its logs is set.",
      {
        accessLog: resource(
          accessLog,
          "AccessLog is the log of a request to a Service.",
        ),
        authenticationLog: resource(
          authenticationLog,
          "AuthenticationLog is the log of an authentication of a Session.",
        ),
        auditLog: resource(
          auditLog,
          "AuditLog is the log of a change to a Cluster resource.",
        ),
        componentLog: resource(
          componentLog,
          "ComponentLog is a log of a Cluster component.",
        ),
      },
      [accessLog, authenticationLog, auditLog, componentLog],
    ),
    blocks: false,
    examples: [
      {
        title: "Access logs of a Service",
        expr: 'ctx.accessLog.entry.common.serviceRef.name == "api.default"',
      },
      {
        title: "Access logs of a Namespace",
        expr: 'ctx.accessLog.entry.common.namespaceRef.name == "production"',
      },
      {
        title: "Access logs of a User",
        expr: 'ctx.accessLog.entry.common.userRef.name == "alice"',
      },
      {
        title: "Access logs of a Service mode",
        expr: 'ctx.accessLog.entry.common.mode in ["SSH", "KUBERNETES", "POSTGRES"]',
      },
      {
        title: "Denied requests",
        expr: 'ctx.accessLog.entry.common.status == "DENIED"',
      },
      {
        title: "Failed authentications",
        expr: 'ctx.authenticationLog.entry.status == "FAILURE"',
      },
      {
        title: "Deletions of Cluster resources",
        expr: 'ctx.auditLog.entry.method.startsWith("Delete")',
      },
      {
        title: "Component errors",
        expr: 'ctx.componentLog.entry.level in ["ERROR", "PANIC", "FATAL"]',
      },
      {
        title: "Every log but the component logs",
        expr: "!has(ctx.componentLog)",
      },
    ],
  },
};
