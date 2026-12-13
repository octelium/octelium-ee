import { ResourceComponentInfo } from "@/pages/utils/types";
import { lazyNamed, lazyResourceInfo, lazySpec } from "@/pages/utils/lazy";

const resourceComponentInfo: ResourceComponentInfo = {
  API: "risk",
  Kind: "Signal",
  List: {
    labelComponent: lazyNamed(() => import("./List"), "LabelComponent"),
  },
  Item: {
    hasMain: true,
    MainAction: lazySpec(() => import("./Dismiss")),
  },

  infoItemsGetter: lazyResourceInfo(() => import("./Main")),

  unCreatable: true,
  unEditable: true,
  unDeletable: true,
};

export default resourceComponentInfo;
