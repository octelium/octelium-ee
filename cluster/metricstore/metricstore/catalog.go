// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"context"
	"slices"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

const (
	catalogAttrComponentType      = attribute.Key("octelium.component.type")
	catalogAttrComponentNamespace = attribute.Key("octelium.component.namespace")
)

type catalogEntry struct {
	id          string
	displayName string
	definition  *metrics.Definition
	operation   *vmetricsv1.QueryOperation
	aggregation vmetricsv1.QueryMetricsRequest_SeriesAggregation
	groupBy     []attribute.Key
	filters     []*vmetricsv1.AttributeFilter
	components  []string
}

func catalogLast() *vmetricsv1.QueryOperation {
	return &vmetricsv1.QueryOperation{
		Type: &vmetricsv1.QueryOperation_Gauge{Gauge: &vmetricsv1.GaugeOperation{
			Function: vmetricsv1.GaugeOperation_LAST,
		}},
	}
}

func catalogRate() *vmetricsv1.QueryOperation {
	return &vmetricsv1.QueryOperation{
		Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
			Function: vmetricsv1.CounterOperation_RATE,
		}},
	}
}

func catalogIncrease() *vmetricsv1.QueryOperation {
	return &vmetricsv1.QueryOperation{
		Type: &vmetricsv1.QueryOperation_Counter{Counter: &vmetricsv1.CounterOperation{
			Function: vmetricsv1.CounterOperation_INCREASE,
		}},
	}
}

func catalogP95() *vmetricsv1.QueryOperation {
	return &vmetricsv1.QueryOperation{
		Type: &vmetricsv1.QueryOperation_Histogram{Histogram: &vmetricsv1.HistogramOperation{
			Function:  vmetricsv1.HistogramOperation_QUANTILE,
			Quantiles: []float64{0.95},
		}},
	}
}

func catalogFilter(key attribute.Key, value string) *vmetricsv1.AttributeFilter {
	return &vmetricsv1.AttributeFilter{
		Key:      string(key),
		Operator: vmetricsv1.AttributeFilter_EQ,
		Value: &vmetricsv1.AttributeValue{
			Value: &vmetricsv1.AttributeValue_StringValue{StringValue: value},
		},
	}
}

func getCatalogEntries() []*catalogEntry {
	component := []attribute.Key{catalogAttrComponentType, catalogAttrComponentNamespace}
	service := []attribute.Key{metrics.AttrServiceName}

	return []*catalogEntry{
		{
			id:          "process_goroutines",
			displayName: "Goroutines",
			definition:  metrics.GoGoroutineCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     component,
		},
		{
			id:          "process_memory",
			displayName: "Memory",
			definition:  metrics.ProcessMemoryUsage.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     component,
		},
		{
			id:          "process_cpu",
			displayName: "CPU",
			definition:  metrics.ProcessCPUTime.Definition,
			operation:   catalogRate(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     component,
		},
		{
			id:          "panics",
			displayName: "Recovered panics",
			definition:  metrics.PanicRecoveries.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     component,
		},
		{
			id:          "watch_lag",
			displayName: "Watch lag",
			definition:  metrics.WatchLag.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     component,
		},
		{
			id:          "log_records",
			displayName: "Log records",
			definition:  metrics.LogRecords.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrLogType, metrics.AttrOutcome},
		},
		{
			id:          "access_decisions",
			displayName: "Access decisions",
			definition:  metrics.AccessDecisions.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrDecision},
			components:  []string{"vigil"},
		},
		{
			id:          "access_denials",
			displayName: "Denied access",
			definition:  metrics.AccessDecisions.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			filters: []*vmetricsv1.AttributeFilter{
				catalogFilter(metrics.AttrDecision, metrics.DecisionDenied),
			},
			components: []string{"vigil"},
		},
		{
			id:          "access_rejections",
			displayName: "Rejected connections and requests",
			definition:  metrics.AccessRejections.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"vigil"},
		},
		{
			id:          "request_p95_latency",
			displayName: "Request p95 latency",
			definition:  metrics.HTTPServerRequestDuration.Definition,
			operation:   catalogP95(),
			aggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			groupBy:     service,
			components:  []string{"vigil"},
		},
		{
			id:          "active_requests",
			displayName: "Active requests",
			definition:  metrics.AccessRequestActive.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     service,
			components:  []string{"vigil"},
		},
		{
			id:          "active_sessions",
			displayName: "Active sessions",
			definition:  metrics.AccessSessionActive.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrServiceMode},
			components:  []string{"vigil"},
		},
		{
			id:          "session_p95_duration",
			displayName: "Session p95 duration",
			definition:  metrics.AccessSessionDuration.Definition,
			operation:   catalogP95(),
			aggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			groupBy:     []attribute.Key{metrics.AttrServiceMode},
			components:  []string{"vigil"},
		},
		{
			id:          "access_io",
			displayName: "Traffic",
			definition:  metrics.AccessIO.Definition,
			operation:   catalogRate(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrNetworkIODirection},
			components:  []string{"vigil"},
		},
		{
			id:          "upstream_failures",
			displayName: "Upstream failures",
			definition:  metrics.UpstreamOperations.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			filters: []*vmetricsv1.AttributeFilter{
				catalogFilter(metrics.AttrOutcome, metrics.OutcomeFailure),
			},
			components: []string{"vigil"},
		},
		{
			id:          "upstream_p95_latency",
			displayName: "Upstream p95 latency",
			definition:  metrics.UpstreamOperationDuration.Definition,
			operation:   catalogP95(),
			aggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			groupBy:     service,
			components:  []string{"vigil"},
		},
		{
			id:          "upstream_unhealthy_endpoints",
			displayName: "Unhealthy upstream endpoints",
			definition:  metrics.UpstreamEndpointUnhealthyCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     service,
			components:  []string{"vigil"},
		},
		{
			id:          "authorization_p95_latency",
			displayName: "Authorization p95 latency",
			definition:  metrics.AuthorizationDecisionDuration.Definition,
			operation:   catalogP95(),
			aggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			groupBy:     component,
			components:  []string{"octovigil"},
		},
		{
			id:          "session_validation_failures",
			displayName: "Session validation failures",
			definition:  metrics.AuthorizationSessionValidationFailures.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"octovigil"},
		},
		{
			id:          "policy_evaluation_failures",
			displayName: "Policy evaluation failures",
			definition:  metrics.AuthorizationEvaluationFailures.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrEvaluationStage, metrics.AttrReason},
			components:  []string{"octovigil"},
		},
		{
			id:          "authentication_attempts",
			displayName: "Authentication attempts",
			definition:  metrics.AuthenticationAttempts.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOutcome},
			components:  []string{"authserver"},
		},
		{
			id:          "active_client_connections",
			displayName: "Connected clients",
			definition:  metrics.ClientConnectionActive.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrTunnelType},
			components:  []string{"apiserver"},
		},
		{
			id:          "client_connection_setups",
			displayName: "Client connection setups",
			definition:  metrics.ClientConnectionSetups.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOutcome},
			components:  []string{"apiserver"},
		},
		{
			id:          "tunnel_running",
			displayName: "Tunnels running",
			definition:  metrics.TunnelRunning.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MIN,
			groupBy:     []attribute.Key{metrics.AttrTunnelType},
			components:  []string{"gwagent"},
		},
		{
			id:          "tunnel_io",
			displayName: "Tunnel traffic",
			definition:  metrics.TunnelIO.Definition,
			operation:   catalogRate(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrNetworkIODirection},
			components:  []string{"gwagent"},
		},
		{
			id:          "resolver_queries_rate",
			displayName: "Private DNS queries rate",
			definition:  metrics.ResolverQueries.Definition,
			operation:   catalogRate(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrResolverSource},
			components:  []string{"dnsserver"},
		},
		{
			id:          "resolver_upstream_p95_latency",
			displayName: "DNS server p95 latency",
			definition:  metrics.ResolverUpstreamDuration.Definition,
			operation:   catalogP95(),
			aggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			components:  []string{"dnsserver"},
		},
		{
			id:          "resolver_upstream_failures",
			displayName: "Failed DNS server attempts",
			definition:  metrics.ResolverUpstreamFailures.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"dnsserver"},
		},
		{
			id:          "resource_operations_rate",
			displayName: "Resource operations rate",
			definition:  metrics.ResourceOperations.Definition,
			operation:   catalogRate(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOperation},
			components:  []string{"rscserver"},
		},
		{
			id:          "resource_operation_failures",
			displayName: "Failed resource operations",
			definition:  metrics.ResourceOperations.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOperation},
			filters: []*vmetricsv1.AttributeFilter{
				catalogFilter(metrics.AttrOutcome, metrics.OutcomeFailure),
			},
			components: []string{"rscserver"},
		},
		{
			id:          "resource_operation_p95_latency",
			displayName: "Resource operation p95 latency",
			definition:  metrics.ResourceOperationDuration.Definition,
			operation:   catalogP95(),
			aggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			groupBy:     []attribute.Key{metrics.AttrOperation},
			components:  []string{"rscserver"},
		},
		{
			id:          "storage_connection_timeouts",
			displayName: "Storage connection timeouts",
			definition:  metrics.StorageConnectionTimeouts.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOperation},
			components:  []string{"rscserver"},
		},
		{
			id:          "certificate_validity_remaining",
			displayName: "Certificate validity",
			definition:  metrics.CertificateValidityRemaining.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MIN,
			groupBy:     []attribute.Key{metrics.AttrCertificateName},
			components:  []string{"ingress"},
		},
		{
			id:          "ingress_snapshot_age",
			displayName: "Ingress configuration age",
			definition:  metrics.IngressSnapshotAge.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     component,
			components:  []string{"ingress"},
		},
		{
			id:          "reconcile_failing",
			displayName: "Resources that cannot be reconciled",
			definition:  metrics.ReconcileFailingCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrResourceAPIVersion, metrics.AttrResourceKind},
			components:  []string{"nocturne"},
		},
		{
			id:          "session_count",
			displayName: "Sessions",
			definition:  metrics.SessionCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     []attribute.Key{metrics.AttrSessionType, metrics.AttrSessionState},
			components:  []string{"nocturne"},
		},
		{
			id:          "license_validity_remaining",
			displayName: "License validity",
			definition:  metricsee.LicenseValidityRemaining.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MIN,
			components:  []string{"apiserver"},
		},
		{
			id:          "telemetry_pipeline_records",
			displayName: "Records in the telemetry pipeline",
			definition:  metricsee.TelemetryPipelineRecords.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metricsee.AttrTelemetryDestination, metrics.AttrOutcome},
			components:  []string{"collector"},
		},
		{
			id:          "telemetry_pipeline_degraded",
			displayName: "Degraded telemetry pipeline",
			definition:  metricsee.TelemetryPipelineDegraded.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"collector"},
		},
		{
			id:          "log_store_records",
			displayName: "Records of the log store",
			definition:  metricsee.LogStoreRecords.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrLogType, metrics.AttrOutcome},
			components:  []string{"logstore"},
		},
		{
			id:          "log_store_storage_usage",
			displayName: "Storage of the log store",
			definition:  metricsee.LogStoreStorageUsage.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			components:  []string{"logstore"},
		},
		{
			id:          "metric_store_points",
			displayName: "Points of the metric store",
			definition:  metricsee.MetricStorePoints.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOutcome},
			components:  []string{"metricstore"},
		},
		{
			id:          "metric_store_storage_usage",
			displayName: "Storage of the metric store",
			definition:  metricsee.MetricStoreStorageUsage.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			components:  []string{"metricstore"},
		},
		{
			id:          "audit_pending",
			displayName: "Audit records that wait for their export",
			definition:  metricsee.AuditPendingCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			components:  []string{"rscstore"},
		},
		{
			id:          "audit_export_failures",
			displayName: "Failed audit exports",
			definition:  metricsee.AuditExportFailures.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			components:  []string{"rscstore"},
		},
		{
			id:          "risk_detections",
			displayName: "Risk detections",
			definition:  metricsee.RiskDetections.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metricsee.AttrRiskSeverity},
			components:  []string{"riskman"},
		},
		{
			id:          "risk_response_decisions",
			displayName: "Risk response decisions",
			definition:  metricsee.RiskResponseDecisions.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"riskman"},
		},
		{
			id:          "risk_source_lag",
			displayName: "Lag of the risk engine",
			definition:  metricsee.RiskSourceLag.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     []attribute.Key{metrics.AttrLogType},
			components:  []string{"riskman"},
		},
		{
			id:          "risk_actions_overdue",
			displayName: "Overdue risk actions",
			definition:  metricsee.RiskActionOverdueCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     []attribute.Key{metricsee.AttrRiskActionPhase},
			components:  []string{"nocturne"},
		},
		{
			id:          "access_request_transitions",
			displayName: "Access Request transitions",
			definition:  metricsee.AccessRequestTransitions.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metricsee.AttrAccessRequestStatus},
			components:  []string{"nocturne"},
		},
		{
			id:          "access_requests_pending",
			displayName: "Pending access Requests",
			definition:  metricsee.AccessRequestPendingCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			components:  []string{"nocturne"},
		},
		{
			id:          "access_grants_overdue",
			displayName: "Overdue access grants",
			definition:  metricsee.AccessRequestGrantOverdueCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     []attribute.Key{metricsee.AttrAccessRequestPhase},
			components:  []string{"nocturne"},
		},
		{
			id:          "device_manager_inventory_age",
			displayName: "Age of the Device inventory",
			definition:  metricsee.DeviceManagerInventoryAge.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     []attribute.Key{metricsee.AttrDeviceManagerType},
			components:  []string{"nocturne"},
		},
		{
			id:          "device_bindings",
			displayName: "Device bindings",
			definition:  metricsee.DeviceBindingCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			groupBy:     []attribute.Key{metricsee.AttrDeviceBindingValidity},
			components:  []string{"nocturne"},
		},
		{
			id:          "authentication_event_export_failures",
			displayName: "Failed exports of authentication events",
			definition:  metricsee.AuthenticationEventExportFailures.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"nocturne"},
		},
		{
			id:          "integration_deliveries",
			displayName: "Integration deliveries",
			definition:  metricsee.IntegrationDeliveries.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metricsee.AttrIntegrationType, metrics.AttrOutcome},
			components:  []string{"nocturne"},
		},
		{
			id:          "integration_callbacks",
			displayName: "Integration callbacks",
			definition:  metricsee.IntegrationCallbacks.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metricsee.AttrIntegrationType, metrics.AttrOutcome},
			components:  []string{"publicserver"},
		},
		{
			id:          "directory_changes",
			displayName: "Directory changes",
			definition:  metricsee.DirectoryChanges.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOperation, metrics.AttrOutcome},
			components:  []string{"dirsync"},
		},
		{
			id:          "directory_sync_age",
			displayName: "Age of the last directory synchronization",
			definition:  metricsee.DirectorySyncAge.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			components:  []string{"dirsync"},
		},
		{
			id:          "directory_scim_rejections",
			displayName: "Rejected SCIM requests",
			definition:  metricsee.DirectorySCIMRejections.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"dirsync"},
		},
		{
			id:          "secret_operations",
			displayName: "Secret operations",
			definition:  metricsee.SecretOperations.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOperation, metrics.AttrOutcome},
			components:  []string{"secretman"},
		},
		{
			id:          "secret_store_p95_latency",
			displayName: "SecretStore p95 latency",
			definition:  metricsee.SecretStoreDuration.Definition,
			operation:   catalogP95(),
			aggregation: vmetricsv1.QueryMetricsRequest_MERGE,
			groupBy:     []attribute.Key{metrics.AttrOutcome},
			components:  []string{"secretman"},
		},
		{
			id:          "certificate_issuances",
			displayName: "Certificate issuances",
			definition:  metricsee.CertificateIssuances.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOutcome},
			components:  []string{"cloudman"},
		},
		{
			id:          "certificate_renewals_overdue",
			displayName: "Overdue Certificate renewals",
			definition:  metricsee.CertificateRenewalOverdueCount.Definition,
			operation:   catalogLast(),
			aggregation: vmetricsv1.QueryMetricsRequest_MAX,
			components:  []string{"cloudman"},
		},
		{
			id:          "notification_deliveries",
			displayName: "Notification deliveries",
			definition:  metricsee.NotificationDeliveries.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrOutcome},
			components:  []string{"notificationman"},
		},
		{
			id:          "notification_drops",
			displayName: "Dropped notification events",
			definition:  metricsee.NotificationDrops.Definition,
			operation:   catalogIncrease(),
			aggregation: vmetricsv1.QueryMetricsRequest_SUM,
			groupBy:     []attribute.Key{metrics.AttrReason},
			components:  []string{"notificationman"},
		},
	}
}

func (e *catalogEntry) toProto() *vmetricsv1.MetricCatalogItem {
	unit := e.definition.Unit
	if counter := e.operation.GetCounter(); counter != nil {
		unit = counterResultUnit(unit, counter.Function)
	}

	groupBy := make([]string, 0, len(e.groupBy))
	for _, key := range e.groupBy {
		groupBy = append(groupBy, string(key))
	}

	return &vmetricsv1.MetricCatalogItem{
		Id:          e.id,
		DisplayName: e.displayName,
		Description: e.definition.Description,
		Metric: &vmetricsv1.MetricSelector{
			Selector: &vmetricsv1.MetricSelector_Name{Name: e.definition.Name},
			Kind:     kindFromString(string(e.definition.Kind)),
			Unit:     e.definition.Unit,
			Latest:   true,
		},
		DefaultOperation:         e.operation,
		DefaultGroupBy:           groupBy,
		DefaultFilters:           e.filters,
		Unit:                     unit,
		DefaultSeriesAggregation: e.aggregation,
		DefaultStep:              durationPB(time.Minute),
	}
}

func (s *srvMetric) ListMetricCatalog(_ context.Context,
	req *vmetricsv1.ListMetricCatalogRequest) (*vmetricsv1.ListMetricCatalogResponse, error) {
	componentType := req.GetComponent().GetType()

	ret := &vmetricsv1.ListMetricCatalogResponse{}
	for _, entry := range getCatalogEntries() {
		if componentType != "" && len(entry.components) > 0 &&
			!slices.Contains(entry.components, componentType) {
			continue
		}
		ret.Items = append(ret.Items, entry.toProto())
	}

	return ret, nil
}
