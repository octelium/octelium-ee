// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import (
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
