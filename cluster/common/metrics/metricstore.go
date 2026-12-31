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

var MetricStorePoints = metrics.NewCounter(&metrics.Opts{
	Name: "octelium.metric_store.points",
	Unit: "{point}",
	Description: "Number of metric data points that MetricStore received by their result. " +
		"The Collector sends the points again when the queue is full or the storage fails.",
	Components: []string{componentMetricStore},
	Attributes: []attribute.Key{metrics.AttrOutcome, metrics.AttrReason},
	Values: metrics.Values{
		metrics.AttrReason: {MetricStorePointReasonInvalid, MetricStorePointReasonQueueFull,
			MetricStorePointReasonStorage},
	},
})

const (
	MetricStorePointReasonInvalid   = "INVALID"
	MetricStorePointReasonQueueFull = "QUEUE_FULL"
	MetricStorePointReasonStorage   = "STORAGE"
)

var MetricStoreStorageUsage = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name: "octelium.metric_store.storage.usage",
	Unit: "By",
	Description: "Used space of the volume that MetricStore writes to. " +
		"Space that the database can use again counts as free.",
	Components: []string{componentMetricStore},
})

var MetricStoreStorageLimit = metrics.NewObservableGauge[int64](&metrics.Opts{
	Name:        "octelium.metric_store.storage.limit",
	Unit:        "By",
	Description: "Size of the volume that MetricStore writes to.",
	Components:  []string{componentMetricStore},
})
