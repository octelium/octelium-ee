import { ResourceComponentInfo } from "@/pages/utils/types";
import { lazyNamed, lazyResourceInfo, lazySpec } from "@/pages/utils/lazy";

const resourceComponentInfo: ResourceComponentInfo = {
  API: "risk",
  Kind: "ResponseAction",
  List: {
    labelComponent: lazyNamed(() => import("./List"), "LabelComponent"),
    SummaryComponent: lazyNamed(() => import("./Summary"), "Summary"),
  },
  Item: {
    Edit: lazySpec(() => import("./Edit")),
    hasMain: true,
    MainAction: lazySpec(() => import("./Decide")),
  },

  infoItemsGetter: lazyResourceInfo(() => import("./Main")),

  unEditable: true,
  unDeletable: true,
};

export default resourceComponentInfo;
