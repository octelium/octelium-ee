import * as Yaml from "js-yaml";
import { loadYAML } from "./yaml";
import { listConfigs } from "./config";
import { listNotifications } from "./notification";

import * as AccessP from "../../apis/accessv1/accessv1";
import * as CordiumP from "../../apis/cordiumv1/cordiumv1";
import * as CoreP from "../../apis/corev1/corev1";
import * as EnterpriseP from "../../apis/enterprisev1/enterprisev1";
import * as MetaPB from "../../apis/metav1/metav1";
import * as RiskP from "../../apis/riskv1/riskv1";
import * as VisibilityCoreP from "../../apis/visibilityv1/core/vcorev1";
import * as VisibilityAccessP from "../../apis/visibilityv1/access/vaccessv1";
import * as VisibilityRiskP from "../../apis/visibilityv1/risk/vriskv1";
import * as VisibilityCordiumP from "../../apis/visibilityv1/cordium/vcordiumv1";
import * as VisibilityEnterpriseP from "../../apis/visibilityv1/enterprise/venterprisev1";

import { queryClient } from "@/utils";
import {
  getAPIFromAPIVersion,
  getAPIKindFromPath,
  getResourcePathFromAPIKind,
  type API,
  type ResourceAccessName,
  type ResourceCordiumName,
  type ResourceCoreName,
  type ResourceEnterpriseName,
  type ResourceName,
  type ResourceRiskName,
} from "./paths";

export * from "./paths";
import { RpcError, RpcOptions } from "@protobuf-ts/runtime-rpc";
import { match } from "ts-pattern";
import {
  getClientAccess,
  getClientCordium,
  getClientCordiumManagement,
  getClientCore,
  getClientEnterprise,
  getClientRisk,
  getClientVisibilityCore,
  getClientVisibilityAccess,
  getClientVisibilityRisk,
  getClientVisibilityCordium,
  getClientVisibilityEnterprise,
} from "../client";

export type Resource =
  | ResourceCore
  | ResourceEnterprise
  | ResourceAccess
  | ResourceCordium
  | ResourceRisk;
export type ResourceList =
  | ResourceCoreList
  | ResourceEnterpriseList
  | ResourceAccessList
  | ResourceCordiumList
  | ResourceRiskList;


export type ResourceCore =
  | CoreP.Service
  | CoreP.Namespace
  | CoreP.Policy
  | CoreP.Session
  | CoreP.User
  | CoreP.Group
  | CoreP.Device
  | CoreP.Secret
  | CoreP.IdentityProvider
  | CoreP.Gateway
  | CoreP.Region
  | CoreP.Credential
  | CoreP.Config
  | CoreP.ClusterConfig
  | CoreP.Authenticator;

export type ResourceEnterprise =
  | EnterpriseP.ClusterConfig
  | EnterpriseP.Secret
  | EnterpriseP.Certificate
  | EnterpriseP.CertificateIssuer
  | EnterpriseP.CollectorExporter
  | EnterpriseP.DNSProvider
  | EnterpriseP.SecretStore
  | EnterpriseP.DirectoryProvider
  | EnterpriseP.DeviceManager
  | EnterpriseP.Notification;

export type ResourceAccess =
  | AccessP.ClusterConfig
  | AccessP.Catalog
  | AccessP.Policy
  | AccessP.Request
  | AccessP.Review
  | AccessP.Secret
  | AccessP.Integration;

export type ResourceCordium =
  | CordiumP.ClusterConfig
  | CordiumP.Workspace
  | CordiumP.Template
  | CordiumP.Space
  | CordiumP.Membership
  | CordiumP.GitProvider
  | CordiumP.Secret
  | CordiumP.UserSecret
  | CordiumP.Region;

export type ResourceRisk =
  | RiskP.ClusterConfig
  | RiskP.DetectionRule
  | RiskP.Detection
  | RiskP.ResponsePolicy
  | RiskP.ResponseAction;

export type ResourceCoreList =
  | CoreP.ServiceList
  | CoreP.NamespaceList
  | CoreP.PolicyList
  | CoreP.SessionList
  | CoreP.UserList
  | CoreP.GroupList
  | CoreP.DeviceList
  | CoreP.SecretList
  | CoreP.IdentityProviderList
  | CoreP.GatewayList
  | CoreP.RegionList
  | CoreP.CredentialList
  | CoreP.ConfigList;

export type ResourceEnterpriseList =
  | EnterpriseP.SecretList
  | EnterpriseP.CertificateList
  | EnterpriseP.CertificateIssuerList
  | EnterpriseP.CollectorExporterList
  | EnterpriseP.DNSProviderList
  | EnterpriseP.SecretStoreList
  | EnterpriseP.DirectoryProviderList
  | EnterpriseP.DeviceManagerList
  | EnterpriseP.NotificationList;

export type ResourceAccessList =
  | AccessP.CatalogList
  | AccessP.PolicyList
  | AccessP.RequestList
  | AccessP.ReviewList
  | AccessP.SecretList
  | AccessP.IntegrationList;

export type ResourceCordiumList =
  | CordiumP.WorkspaceList
  | CordiumP.TemplateList
  | CordiumP.SpaceList
  | CordiumP.MembershipList
  | CordiumP.GitProviderList
  | CordiumP.SecretList
  | CordiumP.UserSecretList
  | CordiumP.RegionList;

export type ResourceRiskList =
  | RiskP.DetectionRuleList
  | RiskP.DetectionList
  | RiskP.ResponsePolicyList
  | RiskP.ResponseActionList;

export const getAPI = (arg: Resource): API | undefined =>
  getAPIFromAPIVersion(arg.apiVersion);

export const getAPIFromResourceList = (arg: ResourceList): API | undefined =>
  getAPIFromAPIVersion(arg.apiVersion);

export const getResourcePathKind = (arg: Resource): string => {
  return getResourcePathFromResource(arg);
};

export const getResourcePathFromResource = (arg: Resource): string => {
  const api = getAPI(arg);
  return getResourcePathFromAPIKind({
    api: api as API,
    kind: arg.kind as ResourceName,
  });
};

export const cloneResource = (arg: Resource): Resource => {
  switch (getAPI(arg)) {
    case "core":
      return CoreP[arg.kind as ResourceCoreName].clone(arg as any) as Resource;
    case "enterprise":
      return EnterpriseP[arg.kind as ResourceEnterpriseName].clone(
        arg as any,
      ) as Resource;
    case "access":
      return AccessP[arg.kind as ResourceAccessName].clone(
        arg as any,
      ) as Resource;
    case "cordium":
      return CordiumP[arg.kind as ResourceCordiumName].clone(
        arg as any,
      ) as Resource;
    case "risk":
      return RiskP[arg.kind as ResourceRiskName].clone(arg as any) as Resource;
    default:
      return CoreP[arg.kind as ResourceCoreName].clone(arg as any) as Resource;
  }
};

const safeJSONStringify = (obj: unknown): string =>
  JSON.stringify(obj, null, 2);

export const resourceToJSON = (arg: Resource): string => {
  try {
    switch (getAPI(arg)) {
      case "core":
        return safeJSONStringify(
          JSON.parse(
            CoreP[arg.kind as ResourceCoreName].toJsonString(arg as any),
          ),
        );
      case "enterprise":
        return safeJSONStringify(
          JSON.parse(
            EnterpriseP[arg.kind as ResourceEnterpriseName].toJsonString(
              arg as any,
            ),
          ),
        );
      case "access":
        return safeJSONStringify(
          JSON.parse(
            AccessP[arg.kind as ResourceAccessName].toJsonString(arg as any),
          ),
        );
      case "cordium":
        return safeJSONStringify(
          JSON.parse(
            CordiumP[arg.kind as ResourceCordiumName].toJsonString(arg as any),
          ),
        );
      case "risk":
        return safeJSONStringify(
          JSON.parse(
            RiskP[arg.kind as ResourceRiskName].toJsonString(arg as any),
          ),
        );
      default:
        return "";
    }
  } catch (err) {
    console.error("resourceToJSON err:", err);
    return "";
  }
};

export const resourceToJSONObject = (arg: Resource): any =>
  JSON.parse(resourceToJSON(arg));

export const resourceSpecToJSON = (arg: Resource): string =>
  safeJSONStringify(resourceToJSONObject(arg)["spec"]);

export const resourceSpecToYAML = (arg: Resource): string =>
  jsonToYAML(resourceSpecToJSON(arg));

export const resourceStatusToJSON = (arg: Resource): string =>
  safeJSONStringify(resourceToJSONObject(arg)["status"]);

export const resourceStatusToYAML = (arg: Resource): string =>
  jsonToYAML(resourceStatusToJSON(arg));

export const resourceMetadataToJSON = (arg: Resource): string =>
  safeJSONStringify(resourceToJSONObject(arg)["metadata"]);

export const resourceMetadataToYAML = (arg: Resource): string =>
  jsonToYAML(resourceMetadataToJSON(arg));

export const resourceFingerprint = (arg: Resource): string => {
  try {
    switch (getAPI(arg)) {
      case "core":
        return CoreP[arg.kind as ResourceCoreName].toJsonString(arg as any);
      case "enterprise":
        return EnterpriseP[arg.kind as ResourceEnterpriseName].toJsonString(
          arg as any,
        );
      case "access":
        return AccessP[arg.kind as ResourceAccessName].toJsonString(arg as any);
      case "cordium":
        return CordiumP[arg.kind as ResourceCordiumName].toJsonString(
          arg as any,
        );
      case "risk":
        return RiskP[arg.kind as ResourceRiskName].toJsonString(arg as any);
      default:
        return "";
    }
  } catch {
    return "";
  }
};

export const resourceToYAML = (arg: Resource): string => {
  try {
    return Yaml.dump(JSON.parse(resourceToJSON(arg)));
  } catch (err) {
    console.error("resourceToYAML err:", err);
    return "";
  }
};

const jsonToYAML = (arg: string): string => {
  try {
    return Yaml.dump(JSON.parse(arg));
  } catch (err) {
    console.error("jsonToYAML err:", err);
    return "";
  }
};

export const resourceFromYAML = (arg: string): Resource | undefined => {
  try {
    const obj = loadYAML(arg) as any;
    if (!obj) return undefined;
    return resourceFromJSON(JSON.stringify(obj));
  } catch (err) {
    console.error("resourceFromYAML err:", err);
    return undefined;
  }
};

export const resourceFromJSON = (arg: string): Resource | undefined => {
  try {
    const obj = JSON.parse(arg);
    if (!obj) return undefined;

    const kind = obj["kind"] as string | undefined;
    const apiVersion = obj["apiVersion"] as string | undefined;
    if (!kind || !apiVersion) return undefined;

    switch (getAPIFromAPIVersion(apiVersion)) {
      case "core":
        return CoreP[kind as ResourceCoreName].fromJsonString(arg);
      case "enterprise":
        return EnterpriseP[kind as ResourceEnterpriseName].fromJsonString(arg);
      case "access":
        return AccessP[kind as ResourceAccessName].fromJsonString(arg);
      case "cordium":
        return CordiumP[kind as ResourceCordiumName].fromJsonString(arg);
      case "risk":
        return RiskP[kind as ResourceRiskName].fromJsonString(arg);
      default:
        return undefined;
    }
  } catch (err) {
    console.error("resourceFromJSON err:", err);
    return undefined;
  }
};

export const getResourceRef = (arg: Resource): MetaPB.ObjectReference =>
  MetaPB.ObjectReference.create({
    apiVersion: arg.apiVersion,
    kind: arg.kind,
    uid: arg.metadata?.uid,
    name: arg.metadata?.name,
  });

export const getShortName = (arg: Resource): string =>
  getShortNameFromStr(arg.metadata!.name);

export const getShortNameFromRef = (arg: MetaPB.ObjectReference): string =>
  getShortNameFromStr(arg.name);

export const getShortNameFromStr = (arg: string): string =>
  arg.split(".").at(0) ?? "";

export const getResourcePath = (arg: Resource): string =>
  `/${getAPI(arg)}/${getResourcePathFromAPIKind({ api: getAPI(arg) as API, kind: arg.kind as ResourceName })}/${arg.metadata!.name}`;

export const getResourceListPath = (arg: ResourceList): string => {
  const api = getAPIFromAPIVersion(arg.apiVersion) as API;
  return `/${api}/${getResourcePathFromAPIKind({ api, kind: getKindFromResourceList(arg) })}`;
};

export const getResourceListPathFromResource = (arg: Resource): string =>
  `/${getAPI(arg)}/${getResourcePathFromAPIKind({ api: getAPI(arg) as API, kind: arg.kind as ResourceName })}`;

const invalidateSummaries = (arg: Resource) => {
  queryClient.invalidateQueries({
    queryKey: ["visibility", getAPI(arg), "summary", arg.kind],
  });
  queryClient.invalidateQueries({
    queryKey: ["visibility", "cluster", "summary"],
  });
};

export const invalidateResource = (arg: Resource) => {
  queryClient.invalidateQueries({
    queryKey: [getGetKey(arg), arg.metadata?.uid],
  });
  queryClient.invalidateQueries({
    queryKey: [getGetKey(arg), arg.metadata?.name],
  });
  invalidateSummaries(arg);
};

export const invalidateResourceList = (arg: Resource) => {
  queryClient.invalidateQueries({ queryKey: [getListKey(arg)] });
  queryClient.invalidateQueries({
    queryKey: ["listSelectComponent", getAPI(arg), arg.kind],
  });
  invalidateSummaries(arg);
};

export const getKindFromResourceList = (arg: ResourceList): ResourceName =>
  arg.kind.replace(/List$/, "") as ResourceName;

export const invalidateResourceListFromList = (arg: ResourceList) => {
  const kind = getKindFromResourceList(arg);
  const api = getAPIFromAPIVersion(arg.apiVersion);
  queryClient.invalidateQueries({ queryKey: [`${api}.list${kind}`] });
};

export const invalidateKey = (key: string[]) => {
  queryClient.invalidateQueries({ queryKey: key });
};

export const getListKey = (arg: Resource): string =>
  `${getAPI(arg)}.list${arg.kind}`;

export const getGetKey = (arg: Resource): string =>
  `${getAPI(arg)}.get${arg.kind}`;

export const getGetKeyFromRef = (arg: MetaPB.ObjectReference): string =>
  `${getAPIFromAPIVersion(arg.apiVersion)}.get${arg.kind}`;

export const getListKeyFromResource = (arg: Resource): string =>
  `${getAPI(arg)}.list${arg.kind}`;

export const getListKeyFromPath = (path: string): string => {
  const apiKind = getAPIKindFromPath(path);
  return `${apiKind?.api}.list${apiKind?.kind}`;
};

export const getGetKeyFromPath = (path: string): string => {
  const apiKind = getAPIKindFromPath(path);
  return `${apiKind?.api}.get${apiKind?.kind}`;
};

export const getPB = (arg: Resource) => getPBFromAPI(getAPI(arg) as API);

export const getPBFromAPI = (api: API) =>
  match(api)
    .with("core", () => CoreP)
    .with("enterprise", () => EnterpriseP)
    .with("access", () => AccessP)
    .with("cordium", () => CordiumP)
    .with("risk", () => RiskP)
    .otherwise(() => undefined);

export const getPBResourceListFromAPI = (api: API) =>
  match(api)
    .with("core", () => VisibilityCoreP)
    .with("enterprise", () => VisibilityEnterpriseP)
    .with("access", () => VisibilityAccessP)
    .with("cordium", () => VisibilityCordiumP)
    .with("risk", () => VisibilityRiskP)
    .otherwise(() => undefined);

export const getClient = (api: API) =>
  match(api)
    .with("core", () => getClientCore())
    .with("enterprise", () => getClientEnterprise())
    .with("access", () => getClientAccess())
    .with("cordium", () => getClientCordium())
    .with("risk", () => getClientRisk())
    .otherwise(() => undefined);

export const getResourceClient = (arg: Resource) => {
  const api = getAPI(arg);
  if (!api) return undefined;
  if (api === "cordium" && arg.kind === "ClusterConfig") {
    return getClientCordiumManagement();
  }
  return getClient(api);
};

export const getPathClient = (path: string) => {
  const apiKind = getAPIKindFromPath(path);
  if (!apiKind) return undefined;
  return getClient(apiKind.api);
};

export const getClientResourceList = (api: API) =>
  match(api)
    .with("core", () => getClientVisibilityCore())
    .with("enterprise", () => getClientVisibilityEnterprise())
    .with("access", () => getClientVisibilityAccess())
    .with("cordium", () => getClientVisibilityCordium())
    .with("risk", () => getClientVisibilityRisk())
    .otherwise(() => undefined);

export const getClientResourceListP = (api: API) =>
  match(api)
    .with("core", () => VisibilityCoreP)
    .with("enterprise", () => VisibilityEnterpriseP)
    .with("access", () => VisibilityAccessP)
    .with("cordium", () => VisibilityCordiumP)
    .with("risk", () => VisibilityRiskP)
    .otherwise(() => undefined);

type AnyClient = Record<string, (...args: any[]) => any>;
type AnyMessageType = Record<string, (...args: any[]) => any>;

export const isClientListQuery = (api: API, kind: string) =>
  (api === "core" && kind === "Config") ||
  (api === "enterprise" && kind === "Notification");

export const getListOptionsPB = (api: API, kind: string): AnyMessageType =>
  api === "core" && kind === "Config"
    ? CoreP.ListConfigOptions as unknown as AnyMessageType
    : api === "enterprise" && kind === "Notification"
      ? EnterpriseP.ListNotificationOptions as unknown as AnyMessageType
      : (getClientResourceListP(api) as unknown as Record<string, AnyMessageType>)[
          `List${kind}Options`
        ];

export const listResourcesPB = (
  api: API,
  kind: string,
  req: unknown,
  options?: RpcOptions,
) =>
  api === "core" && kind === "Config"
    ? listConfigs(req as CoreP.ListConfigOptions, options)
    : api === "enterprise" && kind === "Notification"
      ? listNotifications(req as EnterpriseP.ListNotificationOptions, options)
      : (getClientResourceList(api) as unknown as AnyClient)[`list${kind}`](req, options);

const getResourceFromListPB = async (
  api: API,
  kind: string,
  arg: { name?: string },
) => {
  const name = arg.name ?? "";
  const { response } = await listResourcesPB(
    api,
    kind,
    getListOptionsPB(api, kind)["create"]({
      common: { query: name, itemsPerPage: 25 },
    }),
  );

  const item = (response as ResourceList).items.find(
    (itm) => itm.metadata?.name === name,
  );
  if (!item) {
    throw new RpcError(`${kind} ${name} does not exist`, "NOT_FOUND");
  }

  return { response: item as Resource };
};

export const getResourcePB = (api: API, kind: string, arg: unknown) =>
  api === "cordium" && kind === "ClusterConfig"
    ? getClientCordiumManagement().getClusterConfig({})
    : api === "risk" && kind === "ClusterConfig"
      ? getClientRisk().getClusterConfig({})
      : api === "cordium"
        ? getResourceFromListPB(api, kind, arg as { name?: string })
        : (getClient(api) as unknown as AnyClient)[`get${kind}`](arg);

export const createResourcePB = (api: API, kind: string, arg: unknown) =>
  (getClient(api) as unknown as AnyClient)[`create${kind}`](arg);

export const updateResourcePB = (arg: Resource) =>
  (getResourceClient(arg) as unknown as AnyClient)[`update${arg.kind}`](arg);

export const deleteResourcePB = (arg: Resource) =>
  (getResourceClient(arg) as unknown as AnyClient)[`delete${arg.kind}`]({
    uid: arg.metadata!.uid,
  });

export const listSecretsPB = (api: API, arg: unknown) =>
  (getClient(api) as unknown as AnyClient)["listSecret"](arg);

export const newResourcePB = (api: API, kind: string, arg: unknown): Resource =>
  (getPBFromAPI(api) as unknown as Record<string, AnyMessageType>)[kind][
    "create"
  ](arg) as Resource;

export const printResourceNameWithDisplay = (arg: Resource): string =>
  arg.metadata?.displayName
    ? `${arg.metadata.name} (${arg.metadata.displayName})`
    : (arg.metadata?.name ?? "");

export const printUserWithEmail = (arg: CoreP.User): string => {
  if (arg.spec?.email) {
    return arg.metadata?.displayName
      ? `${arg.metadata.displayName} (${arg.spec.email})`
      : arg.spec.email;
  }
  return arg.metadata?.displayName
    ? `${arg.metadata.name} (${arg.metadata.displayName})`
    : (arg.metadata?.name ?? "");
};

export const SERVICE_CRITICALITIES = [
  { value: CoreP.Service_Spec_Criticality.LOW, label: "Low" },
  { value: CoreP.Service_Spec_Criticality.MEDIUM, label: "Medium" },
  { value: CoreP.Service_Spec_Criticality.HIGH, label: "High" },
  { value: CoreP.Service_Spec_Criticality.CRITICAL, label: "Critical" },
];

export const printServiceCriticality = (value?: CoreP.Service_Spec_Criticality) =>
  SERVICE_CRITICALITIES.find((item) => item.value === value)?.label ??
  (value ? "Unknown" : "Unclassified");

export const printServiceMode = (mode: CoreP.Service_Spec_Mode): string =>
  match(mode)
    .with(CoreP.Service_Spec_Mode.GRPC, () => "gRPC")
    .with(CoreP.Service_Spec_Mode.HTTP, () => "HTTP")
    .with(CoreP.Service_Spec_Mode.KUBERNETES, () => "Kubernetes")
    .with(CoreP.Service_Spec_Mode.MYSQL, () => "MySQL")
    .with(CoreP.Service_Spec_Mode.POSTGRES, () => "PostgreSQL")
    .with(CoreP.Service_Spec_Mode.SSH, () => "SSH")
    .with(CoreP.Service_Spec_Mode.TCP, () => "TCP")
    .with(CoreP.Service_Spec_Mode.UDP, () => "UDP")
    .with(CoreP.Service_Spec_Mode.WEB, () => "Web")
    .with(CoreP.Service_Spec_Mode.DNS, () => "DNS")
    .with(CoreP.Service_Spec_Mode.SOCKS5, () => "SOCKS5")
    .with(CoreP.Service_Spec_Mode.RDP_WEB, () => "RDP Web")
    .with(CoreP.Service_Spec_Mode.RDP, () => "RDP")
    .with(CoreP.Service_Spec_Mode.MCP, () => "MCP")
    .with(CoreP.Service_Spec_Mode.LLM, () => "LLM / AI")
    .otherwise((v) => v.toString());

export const hasAuthenticationLog = (resource: Resource): boolean =>
  resource.apiVersion === "core/v1" &&
  match(resource.kind)
    .with(
      "User",
      "Session",
      "IdentityProvider",
      "Credential",
      "Authenticator",
      () => true,
    )
    .otherwise(() => false);

export const hasAccessLog = (resource: Resource): boolean =>
  resource.apiVersion === "core/v1" &&
  match(resource.kind)
    .with(
      "User",
      "Session",
      "Device",
      "Service",
      "Namespace",
      "Region",
      "Policy",
      () => true,
    )
    .otherwise(() => false);

export const hasAuditLog = (resource: Resource): boolean =>
  resource.apiVersion === "core/v1" &&
  match(resource.kind)
    .with("User", "Session", "Device", () => true)
    .otherwise(() => false);

export const hasLLMVisibility = (resource: Resource): boolean => {
  if (resource.apiVersion !== "core/v1") return false;
  return match(resource.kind)
    .with("User", "Session", "Device", "Namespace", "Region", () => true)
    .with(
      "Service",
      () =>
        (resource as CoreP.Service).spec?.mode === CoreP.Service_Spec_Mode.LLM,
    )
    .otherwise(() => false);
};

export const hasSSHSessionLog = (resource: Resource): boolean => {
  if (resource.apiVersion !== "core/v1") return false;
  return match(resource.kind)
    .with("User", "Session", "Device", "Namespace", () => true)
    .with(
      "Service",
      () =>
        (resource as CoreP.Service).spec?.mode === CoreP.Service_Spec_Mode.SSH,
    )
    .otherwise(() => false);
};

export const hasPlayground = (resource: Resource): boolean => {
  if (resource.apiVersion !== "core/v1" || resource.kind !== "Service") {
    return false;
  }
  const spec = (resource as CoreP.Service).spec;
  return (
    spec?.isPublic === true &&
    (spec.mode === CoreP.Service_Spec_Mode.LLM ||
      spec.mode === CoreP.Service_Spec_Mode.MCP)
  );
};

export const hasConnect = (resource: Resource): boolean => {
  if (resource.apiVersion !== "core/v1" || resource.kind !== "Service") {
    return false;
  }
  return match((resource as CoreP.Service).spec?.mode)
    .with(
      undefined,
      CoreP.Service_Spec_Mode.MODE_UNSET,
      CoreP.Service_Spec_Mode.RDP,
      CoreP.Service_Spec_Mode.RDP_WEB,
      () => false,
    )
    .otherwise(() => true);
};

export const getRefName = (arg: Resource): string => {
  const kind = arg.kind;
  return `${kind.at(0)?.toLowerCase() ?? ""}${kind.slice(1)}Ref`;
};

export const getRefNameQueryArg = (arg: Resource) => ({
  key: getRefName(arg),
  name: arg.metadata?.name,
});

export const getRefNameQueryArgStr = (arg: Resource): string => {
  const r = getRefNameQueryArg(arg);
  return `${r.key}.name=${r.name}`;
};

export const getAuditLogQueryArgStr = (arg: Resource): string =>
  hasAuditLog(arg)
    ? getRefNameQueryArgStr(arg)
    : `resourceRef.name=${arg.metadata?.name}`;

export const getVisibilityAPIKindFromPath = (
  pth: string,
): string | undefined => {
  switch (pth.split("/").at(2)) {
    case "accesslogs":
      return "AccessLog";
    case "auditlogs":
      return "AuditLog";
    case "authenticationlogs":
      return "AuthenticationLog";
    case "componentlogs":
      return "ComponentLog";
    case "ssh":
      return "SSHSession";
    default:
      return undefined;
  }
};
