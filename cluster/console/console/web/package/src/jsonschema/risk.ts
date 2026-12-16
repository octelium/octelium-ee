import ClusterConfig from "./risk/ClusterConfig.json";
import Detection from "./risk/Detection.json";
import DetectionRule from "./risk/DetectionRule.json";
import ResponseAction from "./risk/ResponseAction.json";
import ResponsePolicy from "./risk/ResponsePolicy.json";

import { ResourceRiskName } from "@/utils/pb";
import { match } from "ts-pattern";

export default (arg: ResourceRiskName) => {
  return match(arg)
    .with("ClusterConfig", () => ClusterConfig)
    .with("DetectionRule", () => DetectionRule)
    .with("Detection", () => Detection)
    .with("ResponsePolicy", () => ResponsePolicy)
    .with("ResponseAction", () => ResponseAction)
    .otherwise(() => undefined);
};
