// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package devicemanagers

import (
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/nocturne/nocturne/devicemanager/devicemgrcommon"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
)

func (c *Controller) observeMetrics() {
	metricsee.DeviceManagerInventoryAge.Observe(func(observe metrics.ObserveFn[float64]) {
		now := time.Now()

		ages := map[enterprisev1.DeviceManager_Status_Type]float64{}
		for _, owner := range c.registry.ListOwners() {
			if devicemgrcommon.IsDisabled(owner.DM) {
				continue
			}

			typ := getStatusType(owner.DM)
			ages[typ] = max(ages[typ], now.Sub(getCollectedAt(owner)).Seconds())
		}

		for typ, age := range ages {
			observe(age, metricsee.AttrDeviceManagerType.String(typ.String()))
		}
	})
}

func getCollectedAt(owner *devicemgrcommon.Owner) time.Time {
	if !owner.CollectedAt.IsZero() {
		return owner.CollectedAt
	}

	if lastSuccessAt := owner.DM.Status.GetCollection().GetLastSuccessAt(); lastSuccessAt != nil {
		return lastSuccessAt.AsTime()
	}

	return owner.DM.Metadata.CreatedAt.AsTime()
}

func (w *worker) addPoll(outcome string) {
	metricsee.DeviceManagerPolls.Add(w.ctx, 1,
		metricsee.AttrDeviceManagerType.String(getStatusType(w.dm).String()),
		metrics.AttrOutcome.String(outcome))
}
