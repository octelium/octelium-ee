// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import (
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

const (
	AttrTelemetrySignal      = attribute.Key("octelium.telemetry.signal")
	AttrTelemetryDestination = attribute.Key("octelium.telemetry.destination")
)

const (
	LogTypeAuthentication = "AUTHENTICATION"
	LogTypeAudit          = "AUDIT"
)

func init() {
	metrics.DefineAttributes(
		&metrics.AttributeDefinition{
			Key:         AttrTelemetrySignal,
			Description: "Whether these are logs or metrics.",
			Values:      []string{TelemetrySignalLogs, TelemetrySignalMetrics},
		},
		&metrics.AttributeDefinition{
			Key: AttrTelemetryDestination,
			Description: "Where the Collector sent them: LogStore, MetricStore or the type of the " +
				"CollectorExporter.",
			Values: []string{TelemetryDestinationLogStore, TelemetryDestinationMetricStore, "OTLP", "OTLP_HTTP",
				"AWS_S3", "AZURE_DATA_EXPLORER", "AZURE_MONITOR", "CLICKHOUSE", "DATADOG", "ELASTICSEARCH",
				"INFLUXDB", "KAFKA", "LOGZIO", "PROMETHEUS_REMOTE_WRITE", "SPLUNK", "SUMO_LOGIC",
				TelemetryDestinationOther},
		},

		&metrics.AttributeDefinition{
			Key:         AttrAccessRequestStatus,
			Description: "The status that the access Request reached.",
			Values:      metrics.EnumValues(accessv1.Request_Status_State_STATUS_UNKNOWN),
		},
		&metrics.AttributeDefinition{
			Key:         AttrAccessRequestPhase,
			Description: "Whether the grant should become active or should be removed.",
			Values:      []string{AccessRequestPhaseActivate, AccessRequestPhaseRemove},
		},
		&metrics.AttributeDefinition{
			Key:         AttrDeviceManagerType,
			Description: "The type of the DeviceManager.",
			Values:      metrics.EnumValues(enterprisev1.DeviceManager_Status_TYPE_UNKNOWN),
		},
		&metrics.AttributeDefinition{
			Key:         AttrDeviceBindingValidity,
			Description: "Whether the link between the Device and the inventory entry can be used.",
			Values:      metrics.EnumValues(corev1.Device_Status_Binding_VALIDITY_UNKNOWN),
		},
		&metrics.AttributeDefinition{
			Key:         AttrIntegrationType,
			Description: "The type of the Integration.",
			Values:      metrics.EnumValues(accessv1.Integration_Status_TYPE_UNSET),
		},

		&metrics.AttributeDefinition{
			Key:         AttrRiskSeverity,
			Description: "The severity of the Detection.",
			Values:      metrics.EnumValues(riskv1.Severity_SEVERITY_UNSET),
		},
		&metrics.AttributeDefinition{
			Key:         AttrRiskActionEffect,
			Description: "What the ResponseAction does.",
			Values:      metrics.EnumValues(vriskv1.EffectType_EFFECT_TYPE_UNSET),
		},
		&metrics.AttributeDefinition{
			Key:         AttrRiskActionState,
			Description: "The state that the ResponseAction reached.",
			Values:      metrics.EnumValues(riskv1.ResponseAction_Status_STATE_UNSET),
		},
		&metrics.AttributeDefinition{
			Key:         AttrRiskActionPhase,
			Description: "Whether the ResponseAction should be applied or reverted.",
			Values:      []string{RiskActionPhaseApply, RiskActionPhaseRevert},
		},
	)
}
