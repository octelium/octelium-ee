import * as AccessP from "@/apis/accessv1/accessv1";
import * as MetaP from "@/apis/metav1/metav1";
import * as UserP from "@/apis/userv1/userv1";
import { useQuery } from "@tanstack/react-query";

import { getReviewerClient, getUserClient } from "@/utils/client";

const MAX_PAGES = 1000;

const subjectRef = (subject: string) =>
  subject ? MetaP.ObjectReference.create({ name: subject }) : undefined;

export const listAllServices = async (
  namespace = "",
  subject = "",
  signal?: AbortSignal,
): Promise<UserP.Service[]> => {
  const items: UserP.Service[] = [];
  let page = 0;

  for (;;) {
    const { response } = await getUserClient().listService(
      AccessP.ListUserServiceOptions.create({
        common: { page, itemsPerPage: 500 },
        namespaceRef: namespace
          ? MetaP.ObjectReference.create({ name: namespace })
          : undefined,
        subjectRef: subjectRef(subject),
      }),
      { abort: signal },
    );
    items.push(...response.items);
    if (!response.listResponseMeta?.hasMore || page > MAX_PAGES) break;
    page += 1;
  }

  return items;
};

export const listAllNamespaces = async (
  subject = "",
  signal?: AbortSignal,
): Promise<UserP.Namespace[]> => {
  const items: UserP.Namespace[] = [];
  let page = 0;

  for (;;) {
    const { response } = await getUserClient().listNamespace(
      AccessP.ListUserNamespaceOptions.create({
        common: { page, itemsPerPage: 500 },
        subjectRef: subjectRef(subject),
      }),
      { abort: signal },
    );
    items.push(...response.items);
    if (!response.listResponseMeta?.hasMore || page > MAX_PAGES) break;
    page += 1;
  }

  return items;
};

export const listAllCatalogs = async (
  subject = "",
  signal?: AbortSignal,
): Promise<AccessP.UserCatalog[]> => {
  const items: AccessP.UserCatalog[] = [];
  let page = 0;

  for (;;) {
    const { response } = await getUserClient().listCatalog(
      AccessP.ListUserCatalogOptions.create({
        common: { page, itemsPerPage: 500 },
        subjectRef: subjectRef(subject),
      }),
      { abort: signal },
    );
    items.push(...response.items);
    if (!response.listResponseMeta?.hasMore || page > MAX_PAGES) break;
    page += 1;
  }

  return items;
};

export const useServices = (namespace = "", subject = "", enabled = true) =>
  useQuery({
    queryKey: ["user", "listService", namespace, subject],
    queryFn: ({ signal }) => listAllServices(namespace, subject, signal),
    staleTime: 60 * 1000,
    enabled,
  });

export const useNamespaces = (subject = "", enabled = true) =>
  useQuery({
    queryKey: ["user", "listNamespace", subject],
    queryFn: ({ signal }) => listAllNamespaces(subject, signal),
    staleTime: 5 * 60 * 1000,
    enabled,
  });

export const useCatalogs = (subject = "", enabled = true) =>
  useQuery({
    queryKey: ["user", "listCatalog", subject],
    enabled,
    queryFn: ({ signal }) => listAllCatalogs(subject, signal),
    staleTime: 60 * 1000,
  });

export const listCatalogServices = async (
  catalogName: string,
  signal?: AbortSignal,
): Promise<UserP.Service[]> => {
  const items: UserP.Service[] = [];
  let page = 0;

  for (;;) {
    const { response } = await getUserClient().listCatalogService(
      AccessP.ListUserCatalogServiceOptions.create({
        common: { page, itemsPerPage: 500 },
        catalogRef: MetaP.ObjectReference.create({ name: catalogName }),
      }),
      { abort: signal },
    );
    items.push(...response.items);
    if (!response.listResponseMeta?.hasMore || page > MAX_PAGES) break;
    page += 1;
  }

  return items;
};

export const useCatalogServices = (catalogName?: string) =>
  useQuery({
    queryKey: ["user", "listCatalogService", catalogName],
    enabled: !!catalogName,
    staleTime: 60 * 1000,
    queryFn: ({ signal }) => listCatalogServices(catalogName!, signal),
  });

export const listRequestServices = async (
  requestName: string,
  reviewer: boolean,
  signal?: AbortSignal,
): Promise<UserP.Service[]> => {
  const items: UserP.Service[] = [];
  let page = 0;
  const client = reviewer ? getReviewerClient() : getUserClient();

  for (;;) {
    const { response } = await client.listRequestService(
      AccessP.ListRequestServiceOptions.create({
        common: { page, itemsPerPage: 500 },
        requestRef: MetaP.ObjectReference.create({ name: requestName }),
      }),
      { abort: signal },
    );
    items.push(...response.items);
    if (!response.listResponseMeta?.hasMore || page > MAX_PAGES) break;
    page += 1;
  }

  return items;
};

export const useRequestServices = (requestName?: string, reviewer = false) =>
  useQuery({
    queryKey: [reviewer ? "reviewer" : "user", "listRequestService", requestName],
    enabled: !!requestName,
    staleTime: 60 * 1000,
    queryFn: ({ signal }) => listRequestServices(requestName!, reviewer, signal),
  });

export const useInbox = () =>
  useQuery({
    queryKey: ["user", "getInbox"],
    staleTime: 15 * 1000,
    refetchInterval: 30 * 1000,
    queryFn: async ({ signal }) => {
      const { response } = await getUserClient().getInbox(
        AccessP.GetInboxRequest.create({}),
        { abort: signal },
      );
      return response;
    },
  });

export const useRequestPreview = (specJson: string) =>
  useQuery({
    queryKey: ["user", "previewRequest", specJson],
    enabled: !!specJson,
    staleTime: 10 * 1000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { response } = await getUserClient().previewRequest(
        AccessP.Request.create({
          spec: AccessP.Request_Spec.fromJsonString(specJson),
        }),
        { abort: signal },
      );
      return response;
    },
  });

export const useService = (name?: string) =>
  useQuery({
    queryKey: ["user", "getService", name],
    enabled: !!name,
    staleTime: 60 * 1000,
    queryFn: async ({ signal }) => {
      const { response } = await getUserClient().getService(
        MetaP.GetOptions.create({ name: name! }),
        { abort: signal },
      );
      return response;
    },
  });

export const useSubjectUser = (name?: string) =>
  useQuery({
    queryKey: ["access", "getSubjectUser", name],
    enabled: !!name,
    staleTime: 5 * 60 * 1000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { response } = await getUserClient().getSubjectUser(
        AccessP.GetSubjectUserRequest.create({
          userRef: MetaP.ObjectReference.create({ name: name! }),
        }),
        { abort: signal },
      );
      return response;
    },
  });
