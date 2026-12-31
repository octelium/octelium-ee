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

var SecretOperations = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.secret.operations",
	Unit: "{operation}",
	Description: "Number of operations on the encrypted data of Secrets. " +
		"SYNC is a synchronization of a SecretStore.",
	Components: []string{componentSecretMan},
	Attributes: []attribute.Key{metrics.AttrOperation, metrics.AttrOutcome},
	Values: metrics.Values{
		metrics.AttrOperation: {SecretOperationGet, SecretOperationSet, SecretOperationDelete,
			SecretOperationList, SecretOperationSync},
	},
})

const (
	SecretOperationGet    = "GET"
	SecretOperationSet    = "SET"
	SecretOperationDelete = "DELETE"
	SecretOperationList   = "LIST"
	SecretOperationSync   = "SYNC"
)

var SecretStoreDuration = metrics.NewHistogram(&metrics.Opts{
	Name: "octelium.secret_store.duration",
	Unit: "s",
	Description: "Duration of the calls to a SecretStore that encrypt or decrypt a data encryption key. " +
		"They take place at the start of the secret manager and at the synchronizations of a SecretStore.",
	Components: []string{componentSecretMan},
	Attributes: []attribute.Key{metrics.AttrOutcome},
})
