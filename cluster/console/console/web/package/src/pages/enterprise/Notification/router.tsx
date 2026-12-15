import { ResourceComponentInfo } from "@/pages/utils/types";
import { lazyNamed, lazyResourceInfo, lazySpec } from "@/pages/utils/lazy";

import {
  Notification,
  Notification_Spec,
  Notification_Spec_Webhook,
} from "@/apis/enterprisev1/enterprisev1";

const resourceComponentInfo: ResourceComponentInfo = {
  API: "enterprise",
  Kind: "Notification",
  List: {
    labelComponent: lazyNamed(() => import("./List"), "LabelComponent"),
    SummaryComponent: lazyNamed(() => import("./List"), "Summary"),
  },
  Item: {
    Edit: lazySpec(() => import("./Edit")),
    hasMain: true,

    createResource: () => {
      return Notification.create({
        apiVersion: "enterprise/v1",
        kind: "Notification",
        metadata: {},
        spec: Notification_Spec.create({
          type: {
            oneofKind: "webhook",
            webhook: Notification_Spec_Webhook.create(),
          },
        }),
        status: {},
      });
    },
  },

  infoItemsGetter: lazyResourceInfo(() => import("./Main")),

  cloneable: true,
};

export default resourceComponentInfo;
