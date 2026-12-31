// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.
package metrics_test

import (
	"testing"

	"github.com/octelium/octelium-ee/cluster/common/components"
	_ "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
)

func TestDefinitions(t *testing.T) {
	metricstest.CheckDefinitions(t)
}

func TestExportedDefinitions(t *testing.T) {
	metricstest.CheckExportedDefinitions(t, components.ComponentNamespaceOcteliumEE, "metrics.json")
}
