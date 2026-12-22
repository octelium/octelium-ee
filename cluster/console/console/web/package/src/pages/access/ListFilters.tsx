import ListFilters from "@/components/ResourceLayout/ListFilters";
import { getAccessListFilters } from "./listFilters";

const AccessListFilters = (props: { kind: string }) => (
  <ListFilters filters={getAccessListFilters(props.kind)} />
);

export default AccessListFilters;
