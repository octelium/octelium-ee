import { Service_Spec_Mode } from "@/apis/corev1/corev1";
import { Panel } from "@/components/Dashboard/components";
import { STATUS_COLORS, useChartColorScheme } from "@/utils/charts/palette";
import {
  Bot,
  Database,
  Globe,
  Network,
  Puzzle,
  SquareTerminal,
  Waypoints,
  type LucideIcon,
} from "lucide-react";
import * as React from "react";
import type { AccessKind } from "./AccessTiles";
import MetricBars from "./MetricBars";
import MetricChart from "./MetricChart";
import {
  ATTR,
  eq,
  isIn,
  isNotIn,
  METRICS,
  type MetricDefinition,
} from "./metrics";
import { totalsBy, useMetric, type MetricQuery } from "./query";
import { LATENCY_QUANTILES } from "./traffic";

const Mode = Service_Spec_Mode;

const REQUEST_MODES = [
  Mode.HTTP,
  Mode.WEB,
  Mode.GRPC,
  Mode.KUBERNETES,
  Mode.MCP,
  Mode.LLM,
];

export const getAccessKind = (mode: Service_Spec_Mode): AccessKind => {
  if (mode === Mode.DNS) return "queries";
  return REQUEST_MODES.includes(mode) ? "requests" : "sessions";
};

const keep = (key: string) => key;

const Section = (props: {
  icon: LucideIcon;
  title: string;
  description: string;
  children: React.ReactNode;
}) => {
  useChartColorScheme();
  return (
    <Panel
      icon={props.icon}
      title={props.title}
      description={props.description}
    >
      <div className="grid gap-6 lg:grid-cols-3">{props.children}</div>
    </Panel>
  );
};

const Changes = (props: {
  title: string;
  metric: MetricDefinition;
  by: string;
  nameOf?: (key: string) => string;
  filters?: MetricQuery["filters"];
  emptyLabel?: string;
}) => (
  <MetricChart
    title={props.title}
    result={useMetric({
      metric: props.metric,
      operation: "increase",
      groupBy: [props.by],
      filters: props.filters,
    })}
    groupBy={props.by}
    nameOf={props.nameOf}
    variant="bar"
    emptyLabel={props.emptyLabel}
    isRare
  />
);

const Top = (props: {
  title: string;
  metric: MetricDefinition;
  by: string;
  nameOf?: (key: string) => string;
  filters?: MetricQuery["filters"];
  emptyLabel?: string;
  color?: string;
}) => {
  const result = useMetric({
    metric: props.metric,
    operation: "increase",
    window: "total",
    groupBy: [props.by],
    filters: props.filters,
    isLargestFirst: true,
  });
  return (
    <MetricBars
      title={props.title}
      items={totalsBy(result.data, props.by)
        .filter((item) => item.key !== "" && item.value > 0)
        .map((item) => ({ ...item, name: props.nameOf?.(item.key) }))}
      color={props.color}
      isLoading={result.isLoading}
      isError={result.isError && !result.data}
      emptyLabel={props.emptyLabel}
    />
  );
};

const GRPC = () => (
  <Section
    icon={Network}
    title="gRPC"
    description="The calls to this Service, by status and method"
  >
    <Changes
      title="Calls, by status"
      metric={METRICS.grpcCalls}
      by={ATTR.rpcStatus}
    />
    <Top
      title="Most used methods"
      metric={METRICS.grpcCalls}
      by={ATTR.rpcMethod}
      nameOf={keep}
    />
    <Top
      title="Methods with errors"
      metric={METRICS.grpcCalls}
      by={ATTR.rpcMethod}
      nameOf={keep}
      filters={[isNotIn(ATTR.rpcStatus, ["OK"])]}
      color={STATUS_COLORS.critical}
      emptyLabel="No call returned an error"
    />
  </Section>
);

const Kubernetes = () => (
  <Section
    icon={Waypoints}
    title="Kubernetes API"
    description="What was done in the Kubernetes cluster through this Service"
  >
    <Changes
      title="Requests, by verb"
      metric={METRICS.kubernetesRequests}
      by={ATTR.kubernetesVerb}
      nameOf={keep}
    />
    <Top
      title="Most used resources"
      metric={METRICS.kubernetesRequests}
      by={ATTR.kubernetesResource}
      nameOf={keep}
    />
    <Top
      title="Deleted resources"
      metric={METRICS.kubernetesRequests}
      by={ATTR.kubernetesResource}
      nameOf={keep}
      filters={[isIn(ATTR.kubernetesVerb, ["delete", "deletecollection"])]}
      color={STATUS_COLORS.warning}
      emptyLabel="Nothing was deleted in this time range"
    />
  </Section>
);

const MCP = () => (
  <Section
    icon={Bot}
    title="Model Context Protocol"
    description="The tools that agents used, and their errors"
  >
    <Changes
      title="Operations, by error"
      metric={METRICS.mcpOperations}
      by={ATTR.mcpError}
    />
    <Top
      title="Most used tools"
      metric={METRICS.mcpOperations}
      by={ATTR.mcpTool}
      nameOf={keep}
      emptyLabel="No tool was called in this time range"
    />
    <Top
      title="Most used methods"
      metric={METRICS.mcpOperations}
      by={ATTR.mcpMethod}
      nameOf={keep}
    />
  </Section>
);

const LLM = () => {
  const latency = useMetric({
    metric: METRICS.llmTimeToFirstToken,
    operation: { quantiles: LATENCY_QUANTILES },
  });

  return (
    <Section
      icon={Bot}
      title="Language models"
      description="The tokens and models that were used through this Service"
    >
      <Changes
        title="Input tokens, by model"
        metric={METRICS.llmInputTokens}
        by={ATTR.llmModel}
        nameOf={keep}
      />
      <Changes
        title="Output tokens, by model"
        metric={METRICS.llmOutputTokens}
        by={ATTR.llmModel}
        nameOf={keep}
      />
      <MetricChart
        title="Time to the first token"
        result={latency}
        nameOf={keep}
        format="seconds"
        emptyLabel="No answer was streamed in this time range"
      />
      <Top
        title="Requests, by model"
        metric={METRICS.llmRequests}
        by={ATTR.llmModel}
        nameOf={keep}
      />
      <Top
        title="Input tokens from the cache"
        metric={METRICS.llmCacheReadTokens}
        by={ATTR.llmModel}
        nameOf={keep}
        emptyLabel="No token was read from the cache"
      />
      <Top
        title="Why answers ended"
        metric={METRICS.llmRequests}
        by={ATTR.llmFinishReason}
      />
    </Section>
  );
};

const SSH = () => (
  <Section
    icon={SquareTerminal}
    title="SSH"
    description="What the clients opened in their SSH sessions"
  >
    <Changes
      title="Channels, by type"
      metric={METRICS.sshChannels}
      by={ATTR.sshChannel}
      nameOf={keep}
    />
    <Changes
      title="Requests, by type"
      metric={METRICS.sshRequests}
      by={ATTR.sshRequest}
      nameOf={keep}
    />
    <Top
      title="Failed requests"
      metric={METRICS.sshRequests}
      by={ATTR.sshRequest}
      nameOf={keep}
      filters={[isNotIn(ATTR.outcome, ["SUCCESS"])]}
      color={STATUS_COLORS.critical}
      emptyLabel="No request failed in this time range"
    />
  </Section>
);

const SQL = () => (
  <Section
    icon={Database}
    title="Database commands"
    description="What the clients sent to the database"
  >
    <Changes
      title="Commands, by type"
      metric={METRICS.dbCommands}
      by={ATTR.dbCommand}
    />
    <Changes
      title="Commands, by decision"
      metric={METRICS.dbCommands}
      by={ATTR.decision}
    />
    <Top
      title="Denied commands"
      metric={METRICS.dbCommands}
      by={ATTR.dbCommand}
      filters={[eq(ATTR.decision, "DENIED")]}
      color={STATUS_COLORS.critical}
      emptyLabel="No command was denied in this time range"
    />
  </Section>
);

const DNS = () => (
  <Section
    icon={Globe}
    title="DNS"
    description="The queries to this Service and their answers"
  >
    <Changes
      title="Queries, by answer"
      metric={METRICS.dnsQueries}
      by={ATTR.dnsCode}
      nameOf={(key) => key || "No answer"}
    />
    <Top
      title="Queries, by type"
      metric={METRICS.dnsQueries}
      by={ATTR.dnsType}
      nameOf={keep}
    />
    <Top
      title="Failed queries, by type"
      metric={METRICS.dnsQueries}
      by={ATTR.dnsType}
      nameOf={keep}
      filters={[isNotIn(ATTR.outcome, ["SUCCESS"])]}
      color={STATUS_COLORS.critical}
      emptyLabel="Every query was answered"
    />
  </Section>
);

const UDP = () => {
  const result = useMetric({
    metric: METRICS.accessPackets,
    operation: "increase",
    groupBy: [ATTR.direction],
  });

  return (
    <Section
      icon={Network}
      title="UDP packets"
      description="The packets between the clients and this Service"
    >
      <MetricChart
        title="Packets, by direction"
        result={result}
        groupBy={ATTR.direction}
        variant="bar"
        className="lg:col-span-3"
      />
    </Section>
  );
};

const HTTP = () => {
  const methods = useMetric({
    metric: METRICS.httpRequestDuration,
    operation: "observations",
    window: "total",
    groupBy: [ATTR.httpMethod],
  });
  const codes = useMetric({
    metric: METRICS.httpRequestDuration,
    operation: "observations",
    window: "total",
    groupBy: [ATTR.httpStatus],
  });

  return (
    <Section
      icon={Globe}
      title="HTTP"
      description="The requests to this Service and what its Plugins did"
    >
      <MetricBars
        title="Requests, by method"
        items={totalsBy(methods.data, ATTR.httpMethod).map((item) => ({
          ...item,
          name: item.key === "_OTHER" ? "Other" : item.key,
        }))}
        isLoading={methods.isLoading}
        isError={methods.isError && !methods.data}
      />
      <MetricBars
        title="Responses, by status code"
        items={totalsBy(codes.data, ATTR.httpStatus).map((item) => ({
          ...item,
          name: item.key || "No response",
        }))}
        isLoading={codes.isLoading}
        isError={codes.isError && !codes.data}
      />
      <Top
        title="Plugins, by result"
        metric={METRICS.pluginResults}
        by={ATTR.pluginResult}
        emptyLabel="No Plugin was used in this time range"
      />
    </Section>
  );
};

const Plugins = () => {
  const result = useMetric({
    metric: METRICS.pluginResults,
    operation: "increase",
    window: "total",
    groupBy: [ATTR.pluginResult],
  });
  if (!result.data || result.data.series.length === 0) return null;

  return (
    <Section
      icon={Puzzle}
      title="Plugins"
      description="What the Plugins of this Service did with the requests"
    >
      <Changes
        title="Plugins, by result"
        metric={METRICS.pluginResults}
        by={ATTR.pluginResult}
      />
      <Top
        title="Plugins, by type"
        metric={METRICS.pluginResults}
        by={ATTR.pluginType}
      />
      <Top
        title="Plugins that stopped requests"
        metric={METRICS.pluginResults}
        by={ATTR.pluginType}
        filters={[isIn(ATTR.pluginResult, ["DENIED", "ERROR_DENIED"])]}
        color={STATUS_COLORS.critical}
        emptyLabel="No Plugin stopped a request"
      />
    </Section>
  );
};

export const ModeMetrics = (props: { mode: Service_Spec_Mode }) => {
  switch (props.mode) {
    case Mode.GRPC:
      return (
        <>
          <GRPC />
          <Plugins />
        </>
      );
    case Mode.KUBERNETES:
      return <Kubernetes />;
    case Mode.MCP:
      return (
        <>
          <MCP />
          <Plugins />
        </>
      );
    case Mode.LLM:
      return (
        <>
          <LLM />
          <Plugins />
        </>
      );
    case Mode.HTTP:
    case Mode.WEB:
      return <HTTP />;
    case Mode.SSH:
      return <SSH />;
    case Mode.POSTGRES:
    case Mode.MYSQL:
      return <SQL />;
    case Mode.DNS:
      return <DNS />;
    case Mode.UDP:
      return <UDP />;
    default:
      return null;
  }
};
