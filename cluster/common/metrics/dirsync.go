// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metrics

import (
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.opentelemetry.io/otel/attribute"
)

var DirectoryChanges = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.directory.changes",
	Unit: "{change}",
	Description: "Number of changes of Users, Groups and memberships that a DirectoryProvider asked for. " +
		"A failed DEACTIVATE, DELETE or MEMBERSHIP can leave access that should be gone.",
	Components: []string{componentDirSync},
	Attributes: []attribute.Key{metrics.AttrOperation, metrics.AttrOutcome},
	Values: metrics.Values{
		metrics.AttrOperation: {DirectoryChangeCreate, DirectoryChangeUpdate, DirectoryChangeDeactivate,
			DirectoryChangeDelete, DirectoryChangeMembership},
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure, metrics.OutcomeCancelled},
	},
})

const (
	DirectoryChangeCreate     = "CREATE"
	DirectoryChangeUpdate     = "UPDATE"
	DirectoryChangeDeactivate = "DEACTIVATE"
	DirectoryChangeDelete     = "DELETE"
	DirectoryChangeMembership = "MEMBERSHIP"
)

var DirectorySyncs = metrics.NewCounter(&metrics.Opts{
	Name:        "octelium.directory.syncs",
	Unit:        "{sync}",
	Description: "Number of synchronizations of DirectoryProviders. SCIM has no synchronizations.",
	Components:  []string{componentDirSync},
	Attributes:  []attribute.Key{metrics.AttrOutcome},
	Values: metrics.Values{
		metrics.AttrOutcome: {metrics.OutcomeSuccess, metrics.OutcomeFailure, metrics.OutcomeCancelled},
	},
})

var DirectorySyncAge = metrics.NewObservableGauge[float64](&metrics.Opts{
	Name: "octelium.directory.sync.age",
	Unit: "s",
	Description: "Time since the last successful synchronization. It is the maximum over all enabled " +
		"DirectoryProviders that synchronize on a schedule.",
	Components: []string{componentDirSync},
})

var DirectorySCIMRejections = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.directory.scim.rejections",
	Unit: "{request}",
	Description: "Number of SCIM requests that were answered with an error. " +
		"Reads of an entry that does not exist are left out.",
	Components: []string{componentDirSync},
	Attributes: []attribute.Key{metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: {DirectorySCIMRejectionReasonUnauthenticated,
			DirectorySCIMRejectionReasonInvalid, DirectorySCIMRejectionReasonInternal},
	},
})

const (
	DirectorySCIMRejectionReasonUnauthenticated = "UNAUTHENTICATED"
	DirectorySCIMRejectionReasonInvalid         = "INVALID"
	DirectorySCIMRejectionReasonInternal        = "INTERNAL"
)
