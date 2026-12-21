import { Service } from "@/apis/accessv1/accessv1";
import { Service_Spec_Mode } from "@/apis/corev1/corev1";
import { getDomain, serviceModeLabel } from "@/utils";

export const CORDIUM_SERVICE_NAME = "default.cordium";

export const getServicePrivateFQDN = (arg: Service, domain: string): string => {
  return arg.status?.primaryHostname
    ? `${arg.status?.primaryHostname}.local.${domain}`
    : `local.${domain}`;
};

export const getServicePublicFQDN = (arg: Service, domain: string): string => {
  return arg.status?.primaryHostname
    ? `${arg.status?.primaryHostname}.${domain}`
    : `${domain}`;
};

export const getServicePublicURL = (arg: Service, domain: string): string => {
  return `https://${getServicePublicFQDN(arg, domain)}`;
};

export const getServiceHostname = (arg: Service): string =>
  arg.status?.primaryHostname || arg.metadata?.name || "";

export const hasCordiumConnect = (arg: Service): boolean => {
  switch (arg.spec?.type) {
    case undefined:
    case Service_Spec_Mode.MODE_UNSET:
    case Service_Spec_Mode.RDP:
    case Service_Spec_Mode.RDP_WEB:
      return false;
    default:
      return true;
  }
};

export const getCordiumConnectURL = (
  cordium: Service,
  arg: Service,
  domain: string,
): string => {
  return `${getServicePublicURL(cordium, domain)}/services/${encodeURIComponent(arg.metadata!.name)}/connect`;
};

export const canOpen = (service: Service) =>
  service.spec?.isPublic &&
  (service.spec.type === Service_Spec_Mode.WEB ||
    service.spec.type === Service_Spec_Mode.RDP_WEB);

export const tokenize = (query: string) =>
  query.toLowerCase().trim().split(/\s+/).filter(Boolean);

export const matches = (tokens: string[], fields: (string | undefined)[]) => {
  const text = fields.join(" ").toLowerCase();
  return tokens.every((token) => text.includes(token));
};

export const countByNamespace = (services: Service[]) => {
  const counts = new Map<string, number>();
  for (const service of services) {
    const name = service.status?.namespace;
    if (name) counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  return counts;
};

const rankMatch = (service: Service, search: string) => {
  const hostname = getServiceHostname(service).toLowerCase();
  if (hostname === search) return 0;
  if (hostname.startsWith(search)) return 1;
  if (hostname.includes(search)) return 2;
  return 3;
};

export const filterServices = (
  services: Service[],
  tokens: string[],
  type?: Service_Spec_Mode,
) => {
  const domain = getDomain();
  const items = type ? services.filter((s) => s.spec?.type === type) : services;
  if (!tokens.length) return items;

  const search = tokens.join(" ");
  return items
    .filter((s) =>
      matches(tokens, [
        getServiceHostname(s),
        s.metadata?.name,
        s.metadata?.displayName,
        s.metadata?.description,
        s.status?.namespace,
        serviceModeLabel(s.spec?.type),
        s.spec?.port ? String(s.spec.port) : "",
        s.spec?.isTLS ? "TLS" : "",
        s.spec?.isPublic ? "Public" : "",
        getServicePrivateFQDN(s, domain),
        s.spec?.isPublic ? getServicePublicFQDN(s, domain) : "",
        ...(s.status?.addresses ?? []),
      ]),
    )
    .sort((a, b) => rankMatch(a, search) - rankMatch(b, search));
};

export type ServiceFilters = {
  q?: string;
  namespace?: string;
  type?: string;
  page?: number;
};

export const servicesURL = (filters: ServiceFilters) => {
  const params = new URLSearchParams();
  if (filters.q) params.set("q", filters.q);
  if (filters.namespace) params.set("namespace", filters.namespace);
  if (filters.type) params.set("type", filters.type);
  if (filters.page && filters.page > 1)
    params.set("page", String(filters.page));
  return `/user/services${params.size ? `?${params}` : ""}`;
};
