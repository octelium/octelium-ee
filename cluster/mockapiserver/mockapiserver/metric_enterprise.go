// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package apiserver

import (
	"slices"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/components"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	ccomponents "github.com/octelium/octelium/cluster/common/components"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

func (g *mockMetricGenerator) addEnterpriseComponents() {
	for _, typ := range []ccomponents.ComponentType{
		components.APIServer, components.RscServer, components.Nocturne, components.DirSync,
		components.SecretMan, components.CloudMan, components.Collector, components.PublicServer,
		components.LogStore, components.RscStore, components.MetricStore, components.PolicyPortal,
		components.AccessPortal, components.AccessMCP, components.RiskMan, components.NotificationMan,
	} {
		c := g.newComponent(typ, components.ComponentNamespaceOcteliumEE)

		switch typ {
		case components.APIServer:
			c.add(metricsee.LicenseValidityRemaining.Definition, mockConst(212*86400))
		case components.Nocturne:
			c.addAccessRequests()
			c.addRiskActions()
			c.addDeviceManagers()
			c.addIntegrations()
		case components.DirSync:
			c.addDirectories(g.lastAt)
		case components.SecretMan:
			c.addSecrets()
		case components.CloudMan:
			c.addCertificates()
		case components.Collector:
			c.addTelemetryPipeline()
		case components.PublicServer:
			c.addOutcomes(metricsee.IntegrationCallbacks.Definition, 0.0015,
				metricsee.AttrIntegrationType.String(accessv1.Integration_Status_SLACK.String()))
		case components.LogStore:
			c.addLogStore()
		case components.RscStore:
			c.add(metricsee.AuditPendingCount.Definition, mockWave(3, 1))
		case components.MetricStore:
			c.addMetricStore()
		case components.RiskMan:
			c.addRiskEngine()
		case components.NotificationMan:
			c.addNotifications()
		}
	}
}

func (c *mockMetricComponent) addOutcomes(def *metrics.Definition, rate float64, attrs ...attribute.KeyValue) {
	c.add(def, mockWave(rate, 0.8), append(slices.Clone(attrs), metrics.AttrOutcome.String(metrics.OutcomeSuccess))...)
	c.add(def, mockWave(rate/60, 0.8), append(slices.Clone(attrs), metrics.AttrOutcome.String(metrics.OutcomeRejected))...)
}

func (c *mockMetricComponent) addAccessRequests() {
	for status, rate := range map[accessv1.Request_Status_State_Status]float64{
		accessv1.Request_Status_State_PENDING:  0.002,
		accessv1.Request_Status_State_APPROVED: 0.0014,
		accessv1.Request_Status_State_REJECTED: 0.0003,
		accessv1.Request_Status_State_EXPIRED:  0.0011,
	} {
		c.add(metricsee.AccessRequestTransitions.Definition, mockWave(rate, 0.8),
			metricsee.AttrAccessRequestStatus.String(status.String()))
	}
	c.add(metricsee.AccessRequestPendingCount.Definition, mockWave(4, 0.8))
	for _, phase := range []string{metricsee.AccessRequestPhaseActivate, metricsee.AccessRequestPhaseRemove} {
		c.add(metricsee.AccessRequestGrantOverdueCount.Definition, mockConst(0),
			metricsee.AttrAccessRequestPhase.String(phase))
	}
}

func (c *mockMetricComponent) addRiskActions() {
	for state, rate := range map[riskv1.ResponseAction_Status_State]float64{
		riskv1.ResponseAction_Status_PENDING_APPROVAL: 0.0002,
		riskv1.ResponseAction_Status_APPLIED:          0.0006,
		riskv1.ResponseAction_Status_COMPLETED:        0.0005,
	} {
		c.add(metricsee.RiskActionTransitions.Definition, mockWave(rate, 0.8),
			metricsee.AttrRiskActionEffect.String(vriskv1.EffectType_RESTRICT_ACCESS.String()),
			metricsee.AttrRiskActionState.String(state.String()))
	}
	for _, phase := range []string{metricsee.RiskActionPhaseApply, metricsee.RiskActionPhaseRevert} {
		c.add(metricsee.RiskActionOverdueCount.Definition, mockConst(0), metricsee.AttrRiskActionPhase.String(phase))
	}
}

func (c *mockMetricComponent) addDeviceManagers() {
	for _, typ := range []enterprisev1.DeviceManager_Status_Type{
		enterprisev1.DeviceManager_Status_CROWDSTRIKE, enterprisev1.DeviceManager_Status_MICROSOFT_INTUNE,
	} {
		typAttr := metricsee.AttrDeviceManagerType.String(typ.String())
		c.add(metricsee.DeviceManagerPolls.Definition, mockWave(1.0/900, 0.8),
			typAttr, metrics.AttrOutcome.String(metrics.OutcomeSuccess))
		c.add(metricsee.DeviceManagerPolls.Definition, mockWave(1.0/54000, 0.8),
			typAttr, metrics.AttrOutcome.String(metrics.OutcomeFailure))
		c.add(metricsee.DeviceManagerInventoryAge.Definition, mockWave(500, 0.9), typAttr)
	}
	for validity, count := range map[corev1.Device_Status_Binding_Validity]float64{
		corev1.Device_Status_Binding_VALID:     341,
		corev1.Device_Status_Binding_SUSPENDED: 6,
		corev1.Device_Status_Binding_LOST:      2,
	} {
		c.add(metricsee.DeviceBindingCount.Definition, mockConst(count),
			metricsee.AttrDeviceBindingValidity.String(validity.String()))
	}
}

func (c *mockMetricComponent) addIntegrations() {
	c.add(metricsee.IntegrationDeliveries.Definition, mockWave(0.004, 0.8),
		metricsee.AttrIntegrationType.String(accessv1.Integration_Status_SLACK.String()),
		metrics.AttrOutcome.String(metrics.OutcomeSuccess))
}

func (c *mockMetricComponent) addDirectories(at time.Time) {
	for operation, rate := range map[string]float64{
		metricsee.DirectoryChangeCreate:     0.0002,
		metricsee.DirectoryChangeUpdate:     0.0012,
		metricsee.DirectoryChangeDeactivate: 0.0001,
		metricsee.DirectoryChangeMembership: 0.0008,
	} {
		c.add(metricsee.DirectoryChanges.Definition, mockWave(rate, 0.8),
			metrics.AttrOperation.String(operation), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	}
	c.add(metricsee.DirectorySyncs.Definition, mockConst(1.0/3600), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.add(metricsee.DirectorySyncAge.Definition, func(now time.Time) float64 {
		return float64(int64(now.Sub(at.Add(-48*time.Hour)).Seconds()) % 3600)
	})
	c.add(metricsee.DirectorySCIMRejections.Definition, mockConst(1.0/30000),
		metrics.AttrReason.String(metricsee.DirectorySCIMRejectionReasonInvalid))
}

func (c *mockMetricComponent) addSecrets() {
	for operation, rate := range map[string]float64{
		metricsee.SecretOperationGet:  0.3,
		metricsee.SecretOperationSet:  0.002,
		metricsee.SecretOperationList: 0.001,
	} {
		c.addOutcomes(metricsee.SecretOperations.Definition, rate, metrics.AttrOperation.String(operation))
	}
}

func (c *mockMetricComponent) addCertificates() {
	c.add(metricsee.CertificateIssuances.Definition, mockConst(1.0/20000),
		metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.add(metricsee.CertificateIssuances.Definition, mockConst(1.0/90000),
		metrics.AttrOutcome.String(metrics.OutcomeFailure),
		metrics.AttrReason.String(metricsee.CertificateIssuanceReasonDNSChallenge))
	c.add(metricsee.CertificateRenewalOverdueCount.Definition, mockConst(0))
}

func (c *mockMetricComponent) addTelemetryPipeline() {
	for signal, rate := range map[string]float64{
		metricsee.TelemetrySignalLogs:    25,
		metricsee.TelemetrySignalMetrics: 40,
	} {
		destination := metricsee.TelemetryDestinationLogStore
		if signal == metricsee.TelemetrySignalMetrics {
			destination = metricsee.TelemetryDestinationMetricStore
		}
		for _, dest := range []string{destination, "SPLUNK"} {
			c.add(metricsee.TelemetryPipelineRecords.Definition, mockWave(rate, 0.7),
				metricsee.AttrTelemetrySignal.String(signal),
				metricsee.AttrTelemetryDestination.String(dest),
				metrics.AttrOutcome.String(metrics.OutcomeSuccess))
		}
		c.add(metricsee.TelemetryPipelineRecords.Definition, mockConst(rate/20000),
			metricsee.AttrTelemetrySignal.String(signal),
			metricsee.AttrTelemetryDestination.String("SPLUNK"),
			metrics.AttrOutcome.String(metrics.OutcomeFailure),
			metrics.AttrReason.String(metricsee.TelemetryPipelineReasonExport))
	}
	for _, reason := range []string{
		metricsee.TelemetryPipelineDegradedReasonExporterIgnored,
		metricsee.TelemetryPipelineDegradedReasonInlineConfigIgnored,
		metricsee.TelemetryPipelineDegradedReasonInternalOnly,
		metricsee.TelemetryPipelineDegradedReasonMemoryQueue,
	} {
		c.add(metricsee.TelemetryPipelineDegraded.Definition, mockConst(0), metrics.AttrReason.String(reason))
	}
}

func (c *mockMetricComponent) addLogStore() {
	for logType, rate := range map[string]float64{
		metrics.LogTypeAccess:           22,
		metrics.LogTypeComponent:        1,
		metricsee.LogTypeAuthentication: 0.05,
		metricsee.LogTypeAudit:          0.02,
	} {
		logAttr := metrics.AttrLogType.String(logType)
		c.add(metricsee.LogStoreRecords.Definition, mockWave(rate, 0.7), logAttr,
			metrics.AttrOutcome.String(metrics.OutcomeSuccess))
		c.add(metricsee.LogStoreTrimmedRecords.Definition, mockWave(rate, 0.3), logAttr,
			metrics.AttrReason.String(metricsee.LogStoreTrimReasonRetention))
	}
	c.add(metricsee.LogStoreRecords.Definition, mockConst(1.0/9000),
		metrics.AttrLogType.String(metrics.LogTypeAccess),
		metrics.AttrOutcome.String(metrics.OutcomeRejected),
		metrics.AttrReason.String(metricsee.LogStoreRecordReasonTooLarge))
	c.add(metricsee.LogStoreStorageUsage.Definition, mockWave(11*(1<<30), 0.04))
	c.add(metricsee.LogStoreStorageLimit.Definition, mockConst(32*(1<<30)))
}

func (c *mockMetricComponent) addMetricStore() {
	c.add(metricsee.MetricStorePoints.Definition, mockWave(45, 0.2), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.add(metricsee.MetricStoreStorageUsage.Definition, mockWave(1.4*(1<<30), 0.06))
	c.add(metricsee.MetricStoreStorageLimit.Definition, mockConst(8*(1<<30)))
}

func (c *mockMetricComponent) addRiskEngine() {
	for _, kind := range []riskv1.Event_Kind{
		riskv1.Event_ACCESS, riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT,
	} {
		c.add(metricsee.RiskSourceLag.Definition, mockWave(75, 0.2), metrics.AttrLogType.String(kind.String()))
	}
	for severity, rate := range map[riskv1.Severity]float64{
		riskv1.Severity_LOW: 0.002, riskv1.Severity_MEDIUM: 0.0012,
		riskv1.Severity_HIGH: 0.0004, riskv1.Severity_CRITICAL: 0.0001,
	} {
		c.add(metricsee.RiskDetections.Definition, mockWave(rate, 0.9), metricsee.AttrRiskSeverity.String(severity.String()))
	}
	for reason, rate := range map[string]float64{
		riskv1.ResponseAction_Status_APPROVED.String():              0.0006,
		riskv1.ResponseAction_Status_PENDING_APPROVAL.String():      0.0002,
		riskv1.Detection_Status_Response_ALREADY_RESPONDED.String(): 0.0005,
		riskv1.Detection_Status_Response_PROTECTED.String():         0.0001,
		riskv1.Detection_Status_Response_NO_TARGET.String():         0.0001,
	} {
		c.add(metricsee.RiskResponseDecisions.Definition, mockWave(rate, 0.8), metrics.AttrReason.String(reason))
	}
	c.add(metricsee.RiskRuleRuns.Definition, mockWave(0.4, 0.1), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.add(metricsee.RiskRuleRuns.Definition, mockConst(1.0/20000), metrics.AttrOutcome.String(metrics.OutcomeFailure))
	c.addDuration(metricsee.RiskRuleDuration.Definition, 0.05, mockWave(0.4, 0.1))
	c.add(metricsee.RiskRuleBehindCount.Definition, mockConst(0))
}

func (c *mockMetricComponent) addNotifications() {
	c.add(metricsee.NotificationDeliveries.Definition, mockWave(0.004, 0.8),
		metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.add(metricsee.NotificationDeliveries.Definition, mockConst(1.0/40000),
		metrics.AttrOutcome.String(metrics.OutcomeFailure))
}
