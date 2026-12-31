// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import "github.com/octelium/octelium/cluster/common/metrics"

var LicenseValidityRemaining = metrics.NewObservableGauge[float64](&metrics.Opts{
	Name: "octelium.license.validity.remaining",
	Unit: "s",
	Description: "Time until the License of the Cluster expires. It is negative after that and 0 when the License " +
		"cannot be verified. It is absent without a License and for a License that never expires.",
	Components: []string{componentAPIServer},
})
