import ListFilters from "@/components/ResourceLayout/ListFilters";
import { getRiskListFilters } from "./listFilters";

const RiskListFilters = (props: { kind: string }) => (
  <ListFilters filters={getRiskListFilters(props.kind)} />
);

export default RiskListFilters;
