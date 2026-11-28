import { Config, ListConfigOptions } from "@/apis/corev1/corev1";
import { CommonListOptions_OrderBy_Type as CoreOrderByType } from "@/apis/metav1/metav1";
import {
  CommonListOptions,
  CommonListOptions_OrderBy_Type,
} from "@/apis/visibilityv1/meta/vmetav1";
import {
  API,
  getListOptionsPB,
  listResourcesPB,
  Resource,
  ResourceList,
} from "@/utils/pb";
import { getClientCore } from "@/utils/client";

export const SELECT_PAGE_SIZE = 100;

export const listResourcesForSelect = async (
  api: string,
  kind: string,
  query?: string,
  signal?: AbortSignal,
): Promise<Resource[]> => {
  if (api === "core" && kind === "Config") {
    const items: Config[] = [];
    let page = 0;
    let hasMore: boolean;
    do {
      const result = await getClientCore().listConfig(
        ListConfigOptions.create({
          common: {
            page,
            itemsPerPage: SELECT_PAGE_SIZE,
            orderBy: { type: CoreOrderByType.NAME },
          },
        }),
        { abort: signal },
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
    return search
      ? items.filter((item) =>
          [
            item.metadata?.name,
            item.metadata?.displayName,
            item.metadata?.description,
          ].some((value) => value?.toLowerCase().includes(search)),
        )
      : items;
  }

  const requestType = getListOptionsPB(api as API, kind);
  if (!requestType?.create) {
    throw new Error(`The ${api}/${kind} list API is not available`);
  }

  const request = requestType.create({
    common: CommonListOptions.create({
      page: 0,
      itemsPerPage: SELECT_PAGE_SIZE,
      orderBy: { type: CommonListOptions_OrderBy_Type.NAME },
      query: query?.trim() ?? "",
    }),
  });

  const result = await listResourcesPB(api as API, kind, request, { abort: signal });
  const response = result?.response as ResourceList | undefined;

  if (!response) {
    throw new Error(`The ${api}/${kind} list API returned no response`);
  }

  return response.items;
};
