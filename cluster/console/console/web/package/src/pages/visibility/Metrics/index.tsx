import { DashboardControls } from "@/components/Dashboard/components";
import { AutoRefreshContext } from "@/components/Dashboard/utils";
import Meta from "@/components/Meta";
import {
  DEFAULT_PERIOD_MINUTES,
  MAXIMUM_PERIOD_MINUTES,
} from "@/components/Metrics/query";
import { MetricsScopeProvider } from "@/components/Metrics/scope";
import { usePeriodRange } from "@/hooks/use-period-range";
import { SegmentedControl } from "@mantine/core";
import {
  Boxes,
  Cable,
  Radar,
  Server,
  ShieldCheck,
  ShieldEllipsis,
  ShieldUser,
  Workflow,
  type LucideIcon,
} from "lucide-react";
import * as React from "react";
import {
  Navigate,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router";
import Access from "./Access";
import Components from "./Components";
import Connectivity from "./Connectivity";
import Enforcement from "./Enforcement";
import Identity from "./Identity";
import Logs from "./Logs";
import Platform from "./Platform";
import Risk from "./Risk";

const ROOT = "/visibility/metrics";

type View = {
  value: string;
  label: string;
  icon: LucideIcon;
  page: React.ComponentType;
};

const VIEWS: View[] = [
  { value: "", label: "Access", icon: ShieldEllipsis, page: Access },
  { value: "identity", label: "Sign-in", icon: ShieldUser, page: Identity },
  {
    value: "connectivity",
    label: "Connectivity",
    icon: Cable,
    page: Connectivity,
  },
  {
    value: "enforcement",
    label: "Enforcement",
    icon: ShieldCheck,
    page: Enforcement,
  },
  { value: "risk", label: "Risk", icon: Radar, page: Risk },
  { value: "platform", label: "Platform", icon: Server, page: Platform },
  { value: "logs", label: "Logs", icon: Workflow, page: Logs },
  { value: "components", label: "Components", icon: Boxes, page: Components },
];

const LEGACY_VIEWS: Record<string, string> = {
  octovigil: "/enforcement",
  rscserver: "/platform",
  ingress: "/platform",
  components: "/components",
};

const LEGACY_PARAMS = [
  "metrics.view",
  "metrics.resolution",
  "metrics.componentType",
  "metrics.componentNamespace",
  "metrics.service",
  "metrics.trafficDetail",
  "metrics.operation",
];

const withSearch = (path: string, params: URLSearchParams) => {
  const search = params.toString();
  return search ? `${path}?${search}` : path;
};

const Metrics = () => {
  const { view: name = "" } = useParams();
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const { periodMinutes, setPeriodMinutes } = usePeriodRange({
    defaultMinutes: DEFAULT_PERIOD_MINUTES,
    legacyParam: "metrics.range",
    maxMinutes: MAXIMUM_PERIOD_MINUTES,
  });
  const [autoRefresh, setAutoRefresh] = React.useState(true);
  const scope = React.useMemo(
    () => ({ periodMinutes, filters: [] }),
    [periodMinutes],
  );

  if (LEGACY_PARAMS.some((key) => searchParams.has(key))) {
    const params = new URLSearchParams(searchParams);
    LEGACY_PARAMS.forEach((key) => params.delete(key));
    const path = LEGACY_VIEWS[searchParams.get("metrics.view") ?? ""] ?? "";
    return <Navigate to={withSearch(`${ROOT}${path}`, params)} replace />;
  }

  const view = VIEWS.find((item) => item.value === name);
  if (!view) return <Navigate to={withSearch(ROOT, searchParams)} replace />;

  const Page = view.page;

  return (
    <AutoRefreshContext.Provider value={autoRefresh}>
      <MetricsScopeProvider value={scope}>
        <Meta title={`${view.label} metrics`} />
        <DashboardControls
          periodMinutes={periodMinutes}
          onPeriodChange={setPeriodMinutes}
          maxMinutes={MAXIMUM_PERIOD_MINUTES}
          autoRefresh={autoRefresh}
          onAutoRefreshChange={setAutoRefresh}
        />
        <div className="flex w-full flex-col gap-4 py-4">
          <nav
            aria-label="Metrics pages"
            className="-mx-4 overflow-x-auto px-4"
          >
            <SegmentedControl
              value={view.value}
              styles={{ root: { minWidth: "max-content" } }}
              onChange={(value) =>
                navigate(
                  withSearch(value ? `${ROOT}/${value}` : ROOT, searchParams),
                )
              }
              data={VIEWS.map(({ value, label, icon: Icon }) => ({
                value,
                label: (
                  <span className="flex items-center gap-1.5 whitespace-nowrap px-1">
                    <Icon size={13} strokeWidth={2.5} />
                    {label}
                  </span>
                ),
              }))}
            />
          </nav>
          <Page key={view.value} />
        </div>
      </MetricsScopeProvider>
    </AutoRefreshContext.Provider>
  );
};

export default Metrics;
