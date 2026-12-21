import * as CordiumP from "@/apis/cordiumv1/cordiumv1";
import EditItem from "@/components/EditItem";
import { strToNum } from "@/utils/convert";
import { NumberInput } from "@mantine/core";

export const ComputeLimit = (props: {
  title: string;
  description: string;
  value?: CordiumP.Workspace_Spec_Limit;
  onChange: (value?: CordiumP.Workspace_Spec_Limit) => void;
}) => (
  <EditItem
    title={props.title}
    description={props.description}
    obj={props.value}
    onSet={() => props.onChange(CordiumP.Workspace_Spec_Limit.create())}
    onUnset={() => props.onChange(undefined)}
  >
    {props.value && (
      <div className="grid min-w-0 gap-4 md:grid-cols-3">
        <NumberInput
          label="CPU (millicores)"
          description="1000 millicores = 1 vCPU."
          placeholder="Not set"
          min={0}
          max={4294967295}
          allowDecimal={false}
          value={props.value.cpu?.millicores ?? ""}
          onChange={(value) => {
            const next = CordiumP.Workspace_Spec_Limit.clone(props.value!);
            next.cpu = value === "" ? undefined : { millicores: strToNum(value) };
            props.onChange(next);
          }}
        />
        <NumberInput
          label="Memory (MB)"
          description="Memory in megabytes."
          placeholder="Not set"
          min={0}
          max={4294967295}
          allowDecimal={false}
          value={props.value.memory?.megabytes ?? ""}
          onChange={(value) => {
            const next = CordiumP.Workspace_Spec_Limit.clone(props.value!);
            next.memory = value === "" ? undefined : { megabytes: strToNum(value) };
            props.onChange(next);
          }}
        />
        <NumberInput
          label="Storage (MB)"
          description="Persistent disk in megabytes."
          placeholder="Not set"
          min={0}
          max={4294967295}
          allowDecimal={false}
          value={props.value.storage?.megabytes ?? ""}
          onChange={(value) => {
            const next = CordiumP.Workspace_Spec_Limit.clone(props.value!);
            next.storage = value === "" ? undefined : { megabytes: strToNum(value) };
            props.onChange(next);
          }}
        />
      </div>
    )}
  </EditItem>
);
