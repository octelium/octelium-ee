// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.
package metrics_test

import (
	"strings"
	"testing"

	_ "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
)

func TestDefinitions(t *testing.T) {
	metricstest.CheckDefinitions(t)
}

func TestCatalog(t *testing.T) {
	want := map[string]string{
		"octelium.access_request.grant.overdue.count":   "{grant} octelium.access_request.phase",
		"octelium.access_request.pending.count":         "{request}",
		"octelium.access_request.transitions":           "{transition} octelium.access_request.status octelium.reason",
		"octelium.audit.export.failures":                "{failure}",
		"octelium.audit.pending.count":                  "{record}",
		"octelium.authentication.event.export.failures": "{failure} octelium.reason",
		"octelium.certificate.issuances":                "{issuance} octelium.outcome octelium.reason",
		"octelium.certificate.renewal.overdue.count":    "{certificate}",
		"octelium.device.binding.count":                 "{device} octelium.device.binding.validity",
		"octelium.device_manager.inventory.age":         "s octelium.device_manager.type",
		"octelium.device_manager.polls":                 "{poll} octelium.device_manager.type octelium.outcome",
		"octelium.directory.changes":                    "{change} octelium.operation octelium.outcome",
		"octelium.directory.scim.rejections":            "{request} octelium.reason",
		"octelium.directory.sync.age":                   "s",
		"octelium.directory.syncs":                      "{sync} octelium.outcome",
		"octelium.integration.callbacks":                "{callback} octelium.integration.type octelium.outcome octelium.reason",
		"octelium.integration.deliveries":               "{delivery} octelium.integration.type octelium.outcome",
		"octelium.license.validity.remaining":           "s",
		"octelium.log_store.records":                    "{record} octelium.log.type octelium.outcome octelium.reason",
		"octelium.log_store.storage.limit":              "By",
		"octelium.log_store.storage.usage":              "By",
		"octelium.log_store.trimmed_records":            "{record} octelium.log.type octelium.reason",
		"octelium.metric_store.points":                  "{point} octelium.outcome octelium.reason",
		"octelium.metric_store.storage.limit":           "By",
		"octelium.metric_store.storage.usage":           "By",
		"octelium.notification.deliveries":              "{delivery} octelium.outcome",
		"octelium.notification.drops":                   "{event} octelium.reason",
		"octelium.risk.action.overdue.count":            "{action} octelium.risk.action.phase",
		"octelium.risk.action.transitions":              "{transition} octelium.risk.action.effect octelium.risk.action.state",
		"octelium.risk.detections":                      "{detection} octelium.risk.severity",
		"octelium.risk.response.decisions":              "{decision} octelium.reason",
		"octelium.risk.rule.behind.count":               "{rule}",
		"octelium.risk.rule.duration":                   "s",
		"octelium.risk.rule.runs":                       "{run} octelium.outcome",
		"octelium.risk.source.gaps":                     "{gap} octelium.log.type octelium.reason",
		"octelium.risk.source.lag":                      "s octelium.log.type",
		"octelium.secret.operations":                    "{operation} octelium.operation octelium.outcome",
		"octelium.secret_store.duration":                "s octelium.outcome",
		"octelium.telemetry.pipeline.degraded":          "1 octelium.reason",
		"octelium.telemetry.pipeline.records":           "{record} octelium.telemetry.signal octelium.telemetry.destination octelium.outcome octelium.reason",
	}

	got := map[string]string{}
	for _, def := range metrics.ListDefinitions() {
		if _, ok := want[def.Name]; !ok {
			continue
		}

		fields := []string{def.Unit}
		for _, attr := range def.Attributes {
			fields = append(fields, string(attr))
		}
		got[def.Name] = strings.Join(fields, " ")
	}

	assert.Equal(t, want, got, "the names, units and attributes are used by dashboards and alerts outside this repo")
}
