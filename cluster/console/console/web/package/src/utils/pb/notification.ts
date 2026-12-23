import {
  ListNotificationOptions,
  Notification,
  NotificationList,
} from "@/apis/enterprisev1/enterprisev1";
import { CommonListOptions } from "@/apis/metav1/metav1";
import { RpcOptions } from "@protobuf-ts/runtime-rpc";
import { getClientEnterprise } from "../client";

type NotificationListRequest = {
  common?: CommonListOptions & { query?: string };
};

const getEndpoint = (item: Notification) => {
  if (item.spec?.type.oneofKind !== "webhook") return undefined;
  const type = item.spec.type.webhook.endpoint?.type;
  return type?.oneofKind === "url"
    ? type.url
    : type?.oneofKind === "fromSecret"
      ? type.fromSecret
      : undefined;
};

const matches = (item: Notification, query: string) =>
  [
    item.metadata?.name,
    item.metadata?.displayName,
    item.metadata?.description,
    getEndpoint(item),
  ].some((value) => value?.toLowerCase().includes(query));

export const listAllNotifications = async (
  request: ListNotificationOptions,
  query?: string,
  options?: RpcOptions,
) => {
  const items: Notification[] = [];
  let page = 0;
  let hasMore: boolean;
  do {
    const result = await getClientEnterprise().listNotification(
      ListNotificationOptions.create({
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
      throw new Error(
        "The enterprise/Notification list API returned no response",
      );
    }
    items.push(...response.items);
    hasMore = response.listResponseMeta?.hasMore ?? false;
    page++;
  } while (hasMore);
  const search = query?.trim().toLowerCase() ?? "";
  return search ? items.filter((item) => matches(item, search)) : items;
};

export const listNotifications = async (
  request: NotificationListRequest,
  options?: RpcOptions,
) => {
  const req = ListNotificationOptions.create(request);
  const query = request.common?.query?.trim();
  if (!query) return getClientEnterprise().listNotification(req, options);

  const items = await listAllNotifications(req, query, options);
  const page = req.common?.page ?? 0;
  const itemsPerPage = req.common?.itemsPerPage || 25;
  const start = page * itemsPerPage;
  return {
    response: NotificationList.create({
      apiVersion: "enterprise/v1",
      kind: "NotificationList",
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
