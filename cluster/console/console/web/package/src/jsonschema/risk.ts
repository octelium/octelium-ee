import Action from "./risk/Action.json";
import Case from "./risk/Case.json";
import ClusterConfig from "./risk/ClusterConfig.json";
import Detection from "./risk/Detection.json";
import ResponsePolicy from "./risk/ResponsePolicy.json";
import Signal from "./risk/Signal.json";

import { ResourceRiskName } from "@/utils/pb";
import { match } from "ts-pattern";

export default (arg: ResourceRiskName) => {
  return match(arg)
    .with("ClusterConfig", () => ClusterConfig)
    .with("Detection", () => Detection)
    .with("Signal", () => Signal)
    .with("Case", () => Case)
    .with("ResponsePolicy", () => ResponsePolicy)
    .with("Action", () => Action)
    .otherwise(() => undefined);
};
