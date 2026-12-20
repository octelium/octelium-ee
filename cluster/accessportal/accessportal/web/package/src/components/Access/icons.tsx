import { Service_Spec_Type } from "@/apis/userv1/userv1";
import {
  AppWindow,
  Braces,
  BrainCircuit,
  Cable,
  Database,
  Globe2,
  Layers,
  Monitor,
  Plug,
  Radio,
  Router,
  Server,
  ShipWheel,
  SquareTerminal,
  Waypoints,
  type LucideIcon,
  type LucideProps,
} from "lucide-react";

const SERVICE_ICONS: Partial<Record<Service_Spec_Type, LucideIcon>> = {
  [Service_Spec_Type.HTTP]: Globe2,
  [Service_Spec_Type.WEB]: AppWindow,
  [Service_Spec_Type.DNS]: Waypoints,
  [Service_Spec_Type.SSH]: SquareTerminal,
  [Service_Spec_Type.POSTGRES]: Database,
  [Service_Spec_Type.MYSQL]: Database,
  [Service_Spec_Type.KUBERNETES]: ShipWheel,
  [Service_Spec_Type.MCP]: Plug,
  [Service_Spec_Type.LLM]: BrainCircuit,
  [Service_Spec_Type.TCP]: Cable,
  [Service_Spec_Type.UDP]: Radio,
  [Service_Spec_Type.GRPC]: Braces,
  [Service_Spec_Type.SOCKS5]: Router,
  [Service_Spec_Type.RDP]: Monitor,
  [Service_Spec_Type.RDP_WEB]: Monitor,
};

export const ServiceTypeIcon = ({
  serviceType,
  ...props
}: LucideProps & { serviceType?: Service_Spec_Type }) => {
  const Icon =
    serviceType === undefined ? Server : (SERVICE_ICONS[serviceType] ?? Server);
  return <Icon {...props} />;
};

export const ResourceIcon = ({
  kind,
  ...props
}: LucideProps & { kind: "Service" | "Catalog" | "Unknown" }) => {
  const Icon = kind === "Catalog" ? Layers : Server;
  return <Icon {...props} />;
};
