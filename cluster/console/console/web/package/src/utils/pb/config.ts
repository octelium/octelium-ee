import { Config, ConfigList, ListConfigOptions } from "@/apis/corev1/corev1";
import { CommonListOptions } from "@/apis/metav1/metav1";
import { RpcOptions } from "@protobuf-ts/runtime-rpc";
import { getClientCore } from "../client";

type ConfigListRequest = {
  common?: CommonListOptions & { query?: string };
};

const matches = (item: Config, query: string) =>
  [item.metadata?.name, item.metadata?.displayName, item.metadata?.description]
    .some((value) => value?.toLowerCase().includes(query));

export const listAllConfigs = async (
  request: ListConfigOptions,
  query?: string,
  options?: RpcOptions,
) => {
  const items: Config[] = [];
  let page = 0;
  let hasMore: boolean;
  do {
    const result = await getClientCore().listConfig(
      ListConfigOptions.create({
        common: { ...request.common, page, itemsPerPage: 100 },
      }),
      options,
    );
    const response = result?.response;
    if (!response) {
      throw new Error("The core/Config list API returned no response");
    }
    items.push(...response.items);
    hasMore = response.listResponseMeta?.hasMore ?? false;
    page++;
  } while (hasMore);
  const search = query?.trim().toLowerCase() ?? "";
  return search ? items.filter((item) => matches(item, search)) : items;
};

export const listConfigs = async (
  request: ConfigListRequest,
  options?: RpcOptions,
) => {
  const req = ListConfigOptions.create(request);
  const query = request.common?.query?.trim();
  if (!query) return getClientCore().listConfig(req, options);

  const items = await listAllConfigs(req, query, options);
  const page = req.common?.page ?? 0;
  const itemsPerPage = req.common?.itemsPerPage || 25;
  const start = page * itemsPerPage;
  return {
    response: ConfigList.create({
      apiVersion: "core/v1",
      kind: "ConfigList",
      items: items.slice(start, start + itemsPerPage),
      listResponseMeta: {
        page,
        itemsPerPage,
        totalCount: items.length,
        hasMore: start + itemsPerPage < items.length,
      },
    }),
  };
};
