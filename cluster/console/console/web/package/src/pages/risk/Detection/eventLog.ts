import * as CoreP from "@/apis/corev1/corev1";
import * as EnterpriseP from "@/apis/enterprisev1/enterprisev1";
import * as RiskP from "@/apis/riskv1/riskv1";
import type { LogItem } from "@/components/AccessLogViewer/Editor";

const join = (...items: (string | undefined)[]) =>
  items.filter(Boolean).join(" ");

const enumName = (values: Record<number, string>, value: number) =>
  value ? values[value] : undefined;

const describeAccessLog = (log: CoreP.AccessLog) => {
  const type = log.entry?.info?.type;
  switch (type?.oneofKind) {
    case "http":
      return join(type.http.request?.method, type.http.request?.path);
    case "kubernetes": {
      const { verb, resource, subresource, name } = type.kubernetes;
      return join(
        verb,
        subresource ? `${resource}/${subresource}` : resource,
        name,
      );
    }
    case "grpc":
      return join(type.grpc.serviceFullName, type.grpc.method);
    case "ssh": {
      const details = type.ssh.details;
      return join(
        enumName(CoreP.AccessLog_Entry_Info_SSH_Type, type.ssh.type),
        details.oneofKind === "start"
          ? details.start.user
          : details.oneofKind === "directTCPIPStart"
            ? `${details.directTCPIPStart.host}:${details.directTCPIPStart.port}`
            : undefined,
      );
    }
    case "postgres": {
      const details = type.postgres.details;
      return join(
        enumName(CoreP.AccessLog_Entry_Info_Postgres_Type, type.postgres.type),
        details.oneofKind === "start" ? details.start.database : undefined,
      );
    }
    case "mysql": {
      const details = type.mysql.details;
      return join(
        enumName(CoreP.AccessLog_Entry_Info_MySQL_Type, type.mysql.type),
        details.oneofKind === "initDB"
          ? details.initDB.database
          : details.oneofKind === "createDB"
            ? details.createDB.database
            : details.oneofKind === "dropDB"
              ? details.dropDB.database
              : undefined,
      );
    }
    case "dns":
      return join(
        enumName(CoreP.AccessLog_Entry_Info_DNS_Type, type.dns.type),
        type.dns.name,
      );
    case "mcp":
      return join(type.mcp.method, type.mcp.name);
    case "llm":
      return join(
        enumName(CoreP.Service_Spec_Config_LLM_Operation, type.llm.operation),
        type.llm.model?.effective || type.llm.model?.requested,
      );
    default:
      return "";
  }
};

const describeAuthenticationLog = (log: EnterpriseP.AuthenticationLog) => {
  const info = log.entry?.authentication?.info;
  if (!info) return "";
  const details = info.details;
  const ref =
    details.oneofKind === "identityProvider"
      ? details.identityProvider.identityProviderRef
      : details.oneofKind === "credential"
        ? details.credential.credentialRef
        : details.oneofKind === "authenticator"
          ? details.authenticator.authenticatorRef
          : undefined;
  return join(
    enumName(CoreP.Session_Status_Authentication_Info_Type, info.type),
    ref?.name,
  );
};

const describeAuditLog = (log: EnterpriseP.AuditLog) => {
  const ref = log.entry?.resourceRef;
  return join(
    log.entry?.method,
    ref
      ? [ref.apiVersion, ref.kind, ref.name].filter(Boolean).join("/")
      : undefined,
  );
};

export const getEventLog = (event: RiskP.Event): LogItem | undefined => {
  const log = event.log;
  switch (log.oneofKind) {
    case "accessLog":
      return { ...log.accessLog, kind: "AccessLog" };
    case "authenticationLog":
      return { ...log.authenticationLog, kind: "AuthenticationLog" };
    case "auditLog":
      return { ...log.auditLog, kind: "AuditLog" };
    default:
      return undefined;
  }
};

export const describeEventLog = (event: RiskP.Event) => {
  const log = event.log;
  switch (log.oneofKind) {
    case "accessLog":
      return describeAccessLog(log.accessLog);
    case "authenticationLog":
      return describeAuthenticationLog(log.authenticationLog);
    case "auditLog":
      return describeAuditLog(log.auditLog);
    default:
      return "";
  }
};
