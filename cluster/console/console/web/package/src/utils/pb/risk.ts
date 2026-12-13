import * as RiskP from "@/apis/riskv1/riskv1";
import { CommonListOptions, ListResponseMeta, Metadata } from "@/apis/metav1/metav1";
import { RpcOptions } from "@protobuf-ts/runtime-rpc";
import { getClientRisk } from "../client";

type RiskListRequest = {
  common?: CommonListOptions & { query?: string };
};

type RiskItem = { metadata?: Metadata };

type RiskList = {
  apiVersion: string;
  kind: string;
  items: RiskItem[];
  listResponseMeta?: ListResponseMeta;
};

type ListMethod = (
  request: unknown,
  options?: RpcOptions,
) => PromiseLike<{ response: RiskList }>;

type MessageType = { create: (value?: unknown) => RiskListRequest };

const getListOptions = (kind: string) =>
  (RiskP as unknown as Record<string, MessageType>)[`List${kind}Options`];

const callList = (kind: string, request: unknown, options?: RpcOptions) =>
  (getClientRisk() as unknown as Record<string, ListMethod>)[`list${kind}`](
    request,
    options,
  );

const matches = (item: RiskItem, query: string) =>
  [item.metadata?.name, item.metadata?.displayName, item.metadata?.description]
    .some((value) => value?.toLowerCase().includes(query));

export const listAllRisk = async (
  kind: string,
  request: RiskListRequest,
  query?: string,
  options?: RpcOptions,
) => {
  const items: RiskItem[] = [];
  let page = 0;
  let hasMore: boolean;
  do {
    const result = await callList(
      kind,
      getListOptions(kind).create({
        ...request,
        common: {
          orderBy: request.common?.orderBy,
          page,
          itemsPerPage: 100,
        },
      }),
      options,
    );
    const response = result?.response;
    if (!response) {
      throw new Error(`The risk/${kind} list API returned no response`);
    }
    items.push(...response.items);
    hasMore = response.listResponseMeta?.hasMore ?? false;
    page++;
  } while (hasMore);
  const search = query?.trim().toLowerCase() ?? "";
  return search ? items.filter((item) => matches(item, search)) : items;
};

export const listRisk = async (
  kind: string,
  request: RiskListRequest,
  options?: RpcOptions,
) => {
  const query = request.common?.query?.trim();
  if (!query) return callList(kind, request, options);

  const items = await listAllRisk(kind, request, query, options);
  const page = request.common?.page ?? 0;
  const itemsPerPage = request.common?.itemsPerPage || 25;
  const start = page * itemsPerPage;
  return {
    response: {
      apiVersion: "risk/v1",
      kind: `${kind}List`,
      items: items.slice(start, start + itemsPerPage),
      listResponseMeta: ListResponseMeta.create({
        page,
        itemsPerPage,
        totalCount: items.length,
        hasMore: start + itemsPerPage < items.length,
      }),
    },
  };
};
