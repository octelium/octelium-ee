import {
  AttributeFilter,
  AttributeFilter_Operator,
  AttributeValue,
  ComponentSelector,
  MetricDescriptor_Kind,
} from "@/apis/visibilityv1/metrics/vmetricsv1";

export type MetricDefinition = {
  name: string;
  kind: MetricDescriptor_Kind;
  isService: boolean;
};

const Kind = MetricDescriptor_Kind;

const define =
  (kind: MetricDescriptor_Kind, isService = false) =>
  (name: string): MetricDefinition => ({ name, kind, isService });

const counter = define(Kind.COUNTER);
const gauge = define(Kind.GAUGE);
const upDown = define(Kind.UP_DOWN_COUNTER);
const duration = define(Kind.HISTOGRAM);

const serviceCounter = define(Kind.COUNTER, true);
const serviceGauge = define(Kind.GAUGE, true);
const serviceUpDown = define(Kind.UP_DOWN_COUNTER, true);
const serviceDuration = define(Kind.HISTOGRAM, true);

export const METRICS = {
  accessDecisions: serviceCounter("octelium.access.decisions"),
  accessIO: serviceCounter("octelium.access.io"),
  accessPackets: serviceCounter("octelium.access.packets"),
  accessRejections: serviceCounter("octelium.access.rejections"),
  accessRequestActive: serviceUpDown("octelium.access.request.active"),
  accessSessionActive: serviceUpDown("octelium.access.session.active"),
  accessSessionDuration: serviceDuration("octelium.access.session.duration"),
  httpRequestDuration: serviceDuration("http.server.request.duration"),
  upstreamOperations: serviceCounter("octelium.upstream.operations"),
  upstreamDuration: serviceDuration("octelium.upstream.operation.duration"),
  upstreamFailovers: serviceCounter("octelium.upstream.failovers"),
  upstreamUnhealthy: serviceGauge("octelium.upstream.endpoint.unhealthy.count"),
  pluginResults: serviceCounter("octelium.plugin.results"),
  grpcCalls: serviceCounter("octelium.grpc.calls"),
  kubernetesRequests: serviceCounter("octelium.kubernetes.requests"),
  mcpOperations: serviceCounter("octelium.mcp.operations"),
  llmRequests: serviceCounter("octelium.llm.requests"),
  llmTimeToFirstToken: serviceDuration("octelium.llm.time_to_first_token"),
  llmInputTokens: serviceCounter("octelium.llm.usage.input_tokens"),
  llmOutputTokens: serviceCounter("octelium.llm.usage.output_tokens"),
  llmCacheReadTokens: serviceCounter(
    "octelium.llm.usage.cache_read.input_tokens",
  ),
  sshChannels: serviceCounter("octelium.ssh.channels"),
  sshRequests: serviceCounter("octelium.ssh.channel.requests"),
  dbCommands: serviceCounter("octelium.db.commands"),
  dnsQueries: serviceCounter("octelium.dns.queries"),

  authorizationDuration: duration("octelium.authorization.decision.duration"),
  sessionValidationFailures: counter(
    "octelium.authorization.session_validation.failures",
  ),
  evaluationFailures: counter("octelium.authorization.evaluation.failures"),
  watchLag: gauge("octelium.watch.lag"),
  watchReconnects: counter("octelium.watch.reconnects"),
  watchEventFailures: counter("octelium.watch.event.failures"),

  authenticationAttempts: counter("octelium.authentication.attempts"),
  authenticationEventDrops: counter("octelium.authentication.event.drops"),
  authenticationProviderDuration: duration(
    "octelium.authentication.provider.operation.duration",
  ),
  authenticationProviderFailing: gauge(
    "octelium.authentication.provider.failing.count",
  ),
  authenticationRegistrations: counter("octelium.authentication.registrations"),
  userCount: gauge("octelium.user.count"),
  sessionCount: gauge("octelium.session.count"),
  deviceCount: gauge("octelium.device.count"),

  clientConnectionActive: upDown("octelium.client.connection.active"),
  clientConnectionSetups: counter("octelium.client.connection.setups"),
  clientConnectionSetupDuration: duration(
    "octelium.client.connection.setup.duration",
  ),
  clientConnectionClosures: counter("octelium.client.connection.closures"),
  tunnelRunning: gauge("octelium.tunnel.running"),
  tunnelPeers: gauge("octelium.tunnel.peer.count"),
  tunnelIO: counter("octelium.tunnel.io"),
  tunnelPacketDrops: counter("octelium.tunnel.packet.drops"),
  tunnelSetups: counter("octelium.tunnel.setups"),
  tunnelOperations: counter("octelium.tunnel.operations"),
  tunnelKeyAge: gauge("octelium.tunnel.key.age"),
  resolverQueries: counter("octelium.resolver.queries"),
  resolverUpstreamDuration: duration("octelium.resolver.upstream.duration"),
  resolverUpstreamFailures: counter("octelium.resolver.upstream.failures"),

  resourceOperations: counter("octelium.resource.operations"),
  resourceOperationDuration: duration("octelium.resource.operation.duration"),
  resourceEventPublishFailures: counter(
    "octelium.resource.event.publish.failures",
  ),
  storageConnections: upDown("octelium.storage.connection.active"),
  storageConnectionLimit: upDown("octelium.storage.connection.limit"),
  storageWaitDuration: duration("octelium.storage.connection.wait.duration"),
  storageTimeouts: counter("octelium.storage.connection.timeouts"),
  secretManagerEnabled: gauge("octelium.secret_manager.enabled"),

  ingressSnapshotUpdates: counter("octelium.ingress.snapshot.updates"),
  ingressSnapshotAge: gauge("octelium.ingress.snapshot.age"),
  ingressXDSStreams: upDown("octelium.ingress.xds.stream.active"),
  ingressXDSResponses: counter("octelium.ingress.xds.responses"),
  certificateValidity: gauge("octelium.certificate.validity.remaining"),
  certificateUnusable: gauge("octelium.certificate.unusable.count"),

  reconcileOperations: counter("octelium.reconcile.operations"),
  reconcileQueue: gauge("octelium.reconcile.queue.size"),
  reconcileFailing: gauge("octelium.reconcile.failing.count"),
  sweepAge: gauge("octelium.sweep.age"),
  sweepItems: counter("octelium.sweep.items"),
  signingKeyAge: gauge("octelium.signing_key.age"),

  logRecords: counter("octelium.telemetry.log.records"),
  panics: counter("octelium.panic.recoveries"),

  pipelineRecords: counter("octelium.telemetry.pipeline.records"),
  pipelineDegraded: gauge("octelium.telemetry.pipeline.degraded"),
  logStoreRecords: counter("octelium.log_store.records"),
  logStoreTrimmed: counter("octelium.log_store.trimmed_records"),
  logStoreUsage: gauge("octelium.log_store.storage.usage"),
  logStoreLimit: gauge("octelium.log_store.storage.limit"),
  metricPoints: counter("octelium.metric_store.points"),
  metricStoreUsage: gauge("octelium.metric_store.storage.usage"),
  auditPending: gauge("octelium.audit.pending.count"),
  auditExportFailures: counter("octelium.audit.export.failures"),
  authenticationExportFailures: counter(
    "octelium.authentication.event.export.failures",
  ),

  riskDetections: counter("octelium.risk.detections"),
  riskResponses: counter("octelium.risk.response.decisions"),
  riskActions: counter("octelium.risk.action.transitions"),
  riskActionsOverdue: gauge("octelium.risk.action.overdue.count"),
  riskSourceLag: gauge("octelium.risk.source.lag"),
  riskSourceGaps: counter("octelium.risk.source.gaps"),
  riskRuleRuns: counter("octelium.risk.rule.runs"),
  riskRuleDuration: duration("octelium.risk.rule.duration"),
  riskRulesBehind: gauge("octelium.risk.rule.behind.count"),
  accessRequests: counter("octelium.access_request.transitions"),
  accessRequestsPending: gauge("octelium.access_request.pending.count"),
  accessGrantsOverdue: gauge("octelium.access_request.grant.overdue.count"),
  deviceManagerPolls: counter("octelium.device_manager.polls"),
  deviceInventoryAge: gauge("octelium.device_manager.inventory.age"),
  deviceBindings: gauge("octelium.device.binding.count"),

  directoryChanges: counter("octelium.directory.changes"),
  directorySyncs: counter("octelium.directory.syncs"),
  directorySyncAge: gauge("octelium.directory.sync.age"),
  directorySCIMRejections: counter("octelium.directory.scim.rejections"),

  licenseValidity: gauge("octelium.license.validity.remaining"),
  certificateIssuances: counter("octelium.certificate.issuances"),
  certificateRenewalsOverdue: gauge(
    "octelium.certificate.renewal.overdue.count",
  ),
  secretOperations: counter("octelium.secret.operations"),
  notificationDeliveries: counter("octelium.notification.deliveries"),
  notificationDrops: counter("octelium.notification.drops"),
  integrationDeliveries: counter("octelium.integration.deliveries"),
  integrationCallbacks: counter("octelium.integration.callbacks"),

  cpuTime: counter("process.cpu.time"),
  memoryUsage: upDown("process.memory.usage"),
  uptime: gauge("process.uptime"),
  goroutines: upDown("go.goroutine.count"),
  goMemoryUsed: upDown("go.memory.used"),
  rpcServerDuration: duration("rpc.server.call.duration"),
};

export const ATTR = {
  outcome: "octelium.outcome",
  reason: "octelium.reason",
  operation: "octelium.operation",
  resourceKind: "octelium.resource.kind",
  userType: "octelium.user.type",
  tunnelType: "octelium.tunnel.type",
  logType: "octelium.log.type",
  service: "octelium.service.name",
  mode: "octelium.service.mode",
  namespace: "octelium.namespace.name",
  decision: "octelium.decision",
  stage: "octelium.evaluation.stage",
  sessionType: "octelium.session.type",
  sessionState: "octelium.session.state",
  deviceState: "octelium.device.state",
  authenticationType: "octelium.authentication.type",
  authenticationMethod: "octelium.authentication.method",
  authenticationProvider: "octelium.authentication.provider.type",
  registrationType: "octelium.authentication.registration.type",
  peerState: "octelium.tunnel.peer.state",
  resolverSource: "octelium.resolver.source",
  certificate: "octelium.certificate.name",
  sweepType: "octelium.sweep.type",
  signingKeyType: "octelium.signing_key.type",
  xdsType: "octelium.ingress.xds.type",
  riskSeverity: "octelium.risk.severity",
  riskActionState: "octelium.risk.action.state",
  riskActionPhase: "octelium.risk.action.phase",
  telemetryDestination: "octelium.telemetry.destination",
  accessRequestStatus: "octelium.access_request.status",
  accessRequestPhase: "octelium.access_request.phase",
  deviceManagerType: "octelium.device_manager.type",
  deviceBindingValidity: "octelium.device.binding.validity",
  pluginType: "octelium.plugin.type",
  pluginResult: "octelium.plugin.result",
  kubernetesVerb: "octelium.kubernetes.verb",
  kubernetesResource: "octelium.kubernetes.resource",
  mcpMethod: "octelium.mcp.method",
  mcpTool: "octelium.mcp.tool",
  mcpError: "octelium.mcp.error",
  llmModel: "octelium.llm.model",
  llmFinishReason: "octelium.llm.finish_reason",
  sshChannel: "octelium.ssh.channel.type",
  sshRequest: "octelium.ssh.request.type",
  dbCommand: "octelium.db.command",
  dnsType: "octelium.dns.question.type",
  dnsCode: "octelium.dns.response_code",
  direction: "network.io.direction",
  httpMethod: "http.request.method",
  httpStatus: "http.response.status_code",
  rpcMethod: "rpc.method",
  rpcStatus: "rpc.status_code",
  goMemoryType: "go.memory.type",
  component: "octelium.component.type",
  componentNamespace: "octelium.component.namespace",
  instance: "service.instance.id",
} as const;

export const UNDECIDED_REASONS = [
  "AUTHORIZATION_UNAVAILABLE",
  "AUTHORIZATION_ERROR",
];

export const NOT_DENIED_REASONS = ["UNAUTHENTICATED", ...UNDECIDED_REASONS];

const stringValue = (value: string) =>
  AttributeValue.create({
    value: { oneofKind: "stringValue", stringValue: value },
  });

export const eq = (key: string, value: string): AttributeFilter =>
  AttributeFilter.create({
    key,
    operator: AttributeFilter_Operator.EQ,
    value: stringValue(value),
  });

const listFilter =
  (operator: AttributeFilter_Operator) =>
  (key: string, values: string[]): AttributeFilter =>
    AttributeFilter.create({
      key,
      operator,
      values: values.map(stringValue),
    });

export const isIn = listFilter(AttributeFilter_Operator.IN);
export const isNotIn = listFilter(AttributeFilter_Operator.NOT_IN);

export const component = (type: string, namespace = "octelium") =>
  ComponentSelector.create({ type, namespace });
