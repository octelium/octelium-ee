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

var LogStoreRecords = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.log_store.records",
	Unit: "{record}",
	Description: "Number of log records that LogStore received by their result. " +
		"The Collector sends the records again when the queue is full or the storage fails.",
	Components: []string{componentLogStore},
	Attributes: []attribute.Key{metrics.AttrLogType, metrics.AttrOutcome, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrLogType: {metrics.LogTypeAccess, metrics.LogTypeComponent, LogTypeAuthentication,
			LogTypeAudit},
		metrics.AttrReason: {LogStoreRecordReasonInvalid, LogStoreRecordReasonTooLarge,
			LogStoreRecordReasonQueueFull, LogStoreRecordReasonStorage},
	},
})

const (
	LogStoreRecordReasonInvalid   = "INVALID"
	LogStoreRecordReasonTooLarge  = "TOO_LARGE"
	LogStoreRecordReasonQueueFull = "QUEUE_FULL"
	LogStoreRecordReasonStorage   = "STORAGE"
)

var LogStoreTrimmedRecords = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.log_store.trimmed_records",
	Unit: "{record}",
	Description: "Number of the oldest log records that LogStore deleted, because their retention ended, " +
		"because there were too many of them, or because its volume was nearly full.",
	Components: []string{componentLogStore},
	Attributes: []attribute.Key{metrics.AttrLogType, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrLogType: {metrics.LogTypeAccess, metrics.LogTypeComponent, LogTypeAuthentication,
			LogTypeAudit},
		metrics.AttrReason: {LogStoreTrimReasonRetention, LogStoreTrimReasonCountLimit,
			LogStoreTrimReasonStoragePressure},
	},
})

const (
	LogStoreTrimReasonRetention       = "RETENTION"
	LogStoreTrimReasonCountLimit      = "COUNT_LIMIT"
	LogStoreTrimReasonStoragePressure = "STORAGE_PRESSURE"
)

var LogStoreStorageUsage = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.log_store.storage.usage",
	Unit: "By",
	Description: "Used space of the volume that LogStore writes to. " +
		"Space that the database can use again counts as free.",
	Components: []string{componentLogStore},
})

var LogStoreStorageLimit = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name:        "octelium.log_store.storage.limit",
	Unit:        "By",
	Description: "Size of the volume that LogStore writes to.",
	Components:  []string{componentLogStore},
})
