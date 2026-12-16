import { ResourceComponentInfo } from "@/pages/utils/types";
import { lazyNamed, lazyResourceInfo, lazySpec } from "@/pages/utils/lazy";

const resourceComponentInfo: ResourceComponentInfo = {
  API: "risk",
  Kind: "Detection",
  List: {
    labelComponent: lazyNamed(() => import("./List"), "LabelComponent"),
  },
  Item: {
    hasMain: true,
    MainAction: lazySpec(() => import("./Review")),
  },

  infoItemsGetter: lazyResourceInfo(() => import("./Main")),

  unCreatable: true,
  unEditable: true,
  unDeletable: true,
};

export default resourceComponentInfo;
