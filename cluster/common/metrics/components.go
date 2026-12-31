// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import "github.com/octelium/octelium-ee/cluster/common/components"

const (
	componentAPIServer       = components.ComponentNamespaceOcteliumEE + "/" + components.APIServer
	componentCloudMan        = components.ComponentNamespaceOcteliumEE + "/" + components.CloudMan
	componentCollector       = components.ComponentNamespaceOcteliumEE + "/" + components.Collector
	componentDirSync         = components.ComponentNamespaceOcteliumEE + "/" + components.DirSync
	componentLogStore        = components.ComponentNamespaceOcteliumEE + "/" + components.LogStore
	componentMetricStore     = components.ComponentNamespaceOcteliumEE + "/" + components.MetricStore
	componentNocturne        = components.ComponentNamespaceOcteliumEE + "/" + components.Nocturne
	componentNotificationMan = components.ComponentNamespaceOcteliumEE + "/" + components.NotificationMan
	componentPublicServer    = components.ComponentNamespaceOcteliumEE + "/" + components.PublicServer
	componentRiskMan         = components.ComponentNamespaceOcteliumEE + "/" + components.RiskMan
	componentRscStore        = components.ComponentNamespaceOcteliumEE + "/" + components.RscStore
	componentSecretMan       = components.ComponentNamespaceOcteliumEE + "/" + components.SecretMan
)
