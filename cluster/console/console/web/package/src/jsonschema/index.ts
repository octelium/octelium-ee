import {
  getAPI,
  Resource,
  ResourceCoreName,
  ResourceEnterpriseName,
} from "@/utils/pb";
import core from "./core";
import enterprise from "./enterprise";
import access from "./access";
import cordium from "./cordium";
import risk from "./risk";
import { match } from "ts-pattern";
import {
  ResourceAccessName,
  ResourceCordiumName,
  ResourceRiskName,
} from "@/utils/pb";

export default (arg: Resource) => {
  return match(getAPI(arg))
    .with("core", () => core(arg.kind as ResourceCoreName))
    .with("enterprise", () => enterprise(arg.kind as ResourceEnterpriseName))
    .with("access", () => access(arg.kind as ResourceAccessName))
    .with("cordium", () => cordium(arg.kind as ResourceCordiumName))
    .with("risk", () => risk(arg.kind as ResourceRiskName))
    .otherwise(() => undefined);
};
