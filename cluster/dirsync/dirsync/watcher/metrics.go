// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package watcher

import (
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
)

func (s *Watcher) observeMetrics() {
	metricsee.DirectorySyncAge.Observe(func(observe metrics.ObserveFn[float64]) {
		if oldestSyncAt := s.oldestSyncAt.Load(); oldestSyncAt != nil {
			observe(time.Since(*oldestSyncAt).Seconds())
		}
	})
}

func (s *Watcher) setOldestSyncAt(dps []*enterprisev1.DirectoryProvider) {
	var oldestSyncAt *time.Time
	for _, dp := range dps {
		if pollingInterval(dp) <= 0 || dp.Spec.GetIsDisabled() {
			continue
		}

		if syncedAt := getLastSyncAt(dp); oldestSyncAt == nil || syncedAt.Before(*oldestSyncAt) {
			oldestSyncAt = &syncedAt
		}
	}

	s.oldestSyncAt.Store(oldestSyncAt)
}

func getLastSyncAt(dp *enterprisev1.DirectoryProvider) time.Time {
	ret := dp.Metadata.CreatedAt.AsTime()
	for _, sync := range dp.Status.GetLastSynchronizations() {
		if sync.State == enterprisev1.DirectoryProvider_Status_Synchronization_SUCCESS {
			return sync.CompletedAt.AsTime()
		}
		ret = sync.CreatedAt.AsTime()
	}

	return ret
}
