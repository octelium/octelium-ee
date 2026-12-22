import { DashboardControls } from "@/components/Dashboard/components";
import {
  DashboardLayout,
  DashboardWidget,
} from "@/components/Dashboard/layout";
import {
  AutoRefreshContext,
  useDashboardRange,
} from "@/components/Dashboard/utils";
import Meta from "@/components/Meta";
import { motion } from "framer-motion";
import {
  Database,
  Gauge,
  Hourglass,
  Layers,
  Radar,
  ShieldAlert,
  ShieldBan,
  Siren,
} from "lucide-react";
import * as React from "react";
import Activity from "./Activity";
import Attention from "./Attention";
import Inventory from "./Inventory";
import { DEFAULT_RANGE_MINUTES } from "./queries";
import { ToApprove, TopEntities, ToTriage } from "./Queues";
import Responses from "./Responses";
import Rules from "./Rules";
import Signals from "./Signals";
import Sources from "./Sources";

const Overview = () => {
  const { periodMinutes, setPeriodMinutes } = useDashboardRange({
    defaultMinutes: DEFAULT_RANGE_MINUTES,
  });
  const [autoRefresh, setAutoRefresh] = React.useState(true);
  const [customizing, setCustomizing] = React.useState(false);

  const widgets: DashboardWidget[] = [
    {
      id: "signals",
      title: "Signals",
      description: "Detections to triage, entities at risk and responses",
      icon: Gauge,
      eager: true,
      render: () => <Signals periodMinutes={periodMinutes} />,
    },
    {
      id: "attention",
      title: "Needs attention",
      description: "Severe Detections and problems of the detection engine",
      icon: ShieldAlert,
      eager: true,
      locked: true,
      render: () => <Attention periodMinutes={periodMinutes} />,
    },
    {
      id: "queues",
      title: "Decisions and entities",
      description: "Detections to triage, responses to approve, top entities",
      icon: Hourglass,
      eager: true,
      render: () => (
        <div className="grid grid-cols-1 gap-4 xl:grid-cols-3">
          <ToTriage periodMinutes={periodMinutes} />
          <TopEntities />
          <ToApprove periodMinutes={periodMinutes} />
        </div>
      ),
    },
    {
      id: "activity",
      title: "Detection activity",
      description: "Detections by severity, verdicts, triage time and tops",
      icon: Siren,
      height: 900,
      render: () => <Activity periodMinutes={periodMinutes} />,
    },
    {
      id: "rules",
      title: "Detection Rules",
      description: "What each rule raised and how it was judged",
      icon: Radar,
      height: 520,
      render: () => <Rules periodMinutes={periodMinutes} />,
    },
    {
      id: "responses",
      title: "Response activity",
      description: "Response Actions by effect, outcome and approval time",
      icon: ShieldBan,
      height: 700,
      render: () => <Responses periodMinutes={periodMinutes} />,
    },
    {
      id: "sources",
      title: "Log sources",
      description: "How far the logs of the Cluster have been read",
      icon: Database,
      height: 260,
      render: () => <Sources />,
    },
    {
      id: "inventory",
      title: "Risk inventory",
      description: "Counts of the risk resources",
      icon: Layers,
      height: 220,
      render: () => <Inventory periodMinutes={periodMinutes} />,
    },
  ];

  return (
    <AutoRefreshContext.Provider value={autoRefresh}>
      <motion.div
        initial={{ opacity: 0, y: 6 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.2, ease: "easeOut" }}
        className="flex w-full flex-col gap-4 py-4"
      >
        <Meta title="Risk" />

        <DashboardControls
          periodMinutes={periodMinutes}
          onPeriodChange={setPeriodMinutes}
          autoRefresh={autoRefresh}
          onAutoRefreshChange={setAutoRefresh}
          onCustomize={() => setCustomizing(true)}
        />

        <DashboardLayout
          page="risk"
          widgets={widgets}
          customizing={customizing}
          onCustomizingChange={setCustomizing}
        />
      </motion.div>
    </AutoRefreshContext.Provider>
  );
};

export default Overview;
