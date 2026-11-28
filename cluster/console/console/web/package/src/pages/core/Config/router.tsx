import { ResourceComponentInfo } from "@/pages/utils/types";
import { lazyResourceInfo, lazySpec } from "@/pages/utils/lazy";

const resourceComponentInfo: ResourceComponentInfo = {
  API: "core",
  Kind: "Config",
  List: {},
  Item: {
    Edit: lazySpec(() => import("./Edit")),
    hasMain: true,
  },

  infoItemsGetter: lazyResourceInfo(() => import("./Main")),
};

export default resourceComponentInfo;
