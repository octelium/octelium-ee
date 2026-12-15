import { ListConfigOptions } from "@/apis/corev1/corev1";
import { ListNotificationOptions } from "@/apis/enterprisev1/enterprisev1";
import {
  CommonListOptions as CoreCommonListOptions,
  CommonListOptions_OrderBy_Type as CoreOrderByType,
} from "@/apis/metav1/metav1";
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
import { listAllConfigs } from "@/utils/pb/config";
import { listAllNotifications } from "@/utils/pb/notification";
import { listAllRisk } from "@/utils/pb/risk";

export const SELECT_PAGE_SIZE = 100;

export const listResourcesForSelect = async (
  api: string,
  kind: string,
  query?: string,
  signal?: AbortSignal,
): Promise<Resource[]> => {
  if (api === "core" && kind === "Config") {
    return listAllConfigs(
      ListConfigOptions.create({ common: { orderBy: { type: CoreOrderByType.NAME } } }),
      query,
      { abort: signal },
    );
  }

  if (api === "enterprise" && kind === "Notification") {
    return listAllNotifications(
      ListNotificationOptions.create({
        common: { orderBy: { type: CoreOrderByType.NAME } },
      }),
      query,
      { abort: signal },
    );
  }

  if (api === "risk") {
    return (await listAllRisk(
      kind,
      {
        common: CoreCommonListOptions.create({
          orderBy: { type: CoreOrderByType.NAME },
        }),
      },
      query,
      { abort: signal },
    )) as Resource[];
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
