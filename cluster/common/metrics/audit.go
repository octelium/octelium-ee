// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import "github.com/octelium/octelium/cluster/common/metrics"

var AuditPendingCount = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name:        "octelium.audit.pending.count",
	Unit:        "{record}",
	Description: "Number of audit logs that are stored and wait to be sent to the Collector.",
	Components:  []string{componentRscStore, componentRiskMan},
})

var AuditExportFailures = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.audit.export.failures",
	Unit: "{failure}",
	Description: "Number of failed attempts to send audit logs to the Collector. " +
		"Each one is repeated and no audit log is lost.",
	Components: []string{componentRscStore, componentRiskMan},
})
