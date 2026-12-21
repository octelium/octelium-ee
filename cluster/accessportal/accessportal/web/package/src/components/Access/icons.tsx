import { Service_Spec_Mode } from "@/apis/corev1/corev1";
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

const SERVICE_ICONS: Partial<Record<Service_Spec_Mode, LucideIcon>> = {
  [Service_Spec_Mode.HTTP]: Globe2,
  [Service_Spec_Mode.WEB]: AppWindow,
  [Service_Spec_Mode.DNS]: Waypoints,
  [Service_Spec_Mode.SSH]: SquareTerminal,
  [Service_Spec_Mode.POSTGRES]: Database,
  [Service_Spec_Mode.MYSQL]: Database,
  [Service_Spec_Mode.KUBERNETES]: ShipWheel,
  [Service_Spec_Mode.MCP]: Plug,
  [Service_Spec_Mode.LLM]: BrainCircuit,
  [Service_Spec_Mode.TCP]: Cable,
  [Service_Spec_Mode.UDP]: Radio,
  [Service_Spec_Mode.GRPC]: Braces,
  [Service_Spec_Mode.SOCKS5]: Router,
  [Service_Spec_Mode.RDP]: Monitor,
  [Service_Spec_Mode.RDP_WEB]: Monitor,
};

export const ServiceTypeIcon = ({
  serviceType,
  ...props
}: LucideProps & { serviceType?: Service_Spec_Mode }) => {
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
