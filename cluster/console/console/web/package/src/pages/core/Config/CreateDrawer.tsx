import * as CoreP from "@/apis/corev1/corev1";
import ResourceCreateRoute from "@/components/ResourceLayout/ResourceCreateRoute";
import { Resource } from "@/utils/pb";
import info from "./router";

const createResource = () => CoreP.Config.create({
  apiVersion: "core/v1",
  kind: "Config",
  metadata: {},
  spec: {},
  data: { type: { oneofKind: "valueBytes", valueBytes: new Uint8Array() } },
});

const CreateDrawer = (props: {
  onCreated: (item: Resource) => void;
  onClose: () => void;
}) => (
  <ResourceCreateRoute
    api="core"
    kind="Config"
    specComponent={info.Item.Edit!}
    createResource={createResource}
    inline
    onCreated={props.onCreated}
    onClose={props.onClose}
  />
);

export default CreateDrawer;
