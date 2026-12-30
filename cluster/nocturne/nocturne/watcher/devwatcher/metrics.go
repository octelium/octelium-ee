// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package devwatcher

import (
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/metrics"
)

func (w *Watcher) observeMetrics() {
	metricsee.DeviceBindingCount.Observe(func(observe metrics.ObserveFn[int64]) {
		counts := w.bindingCounts.Load()
		if counts == nil {
			return
		}

		for _, validity := range []corev1.Device_Status_Binding_Validity{
			corev1.Device_Status_Binding_VALID,
			corev1.Device_Status_Binding_SUSPENDED,
			corev1.Device_Status_Binding_LOST,
		} {
			observe((*counts)[validity], metricsee.AttrDeviceBindingValidity.String(validity.String()))
		}
	})
}

func (w *Watcher) setBindingCounts(devices []*corev1.Device) {
	counts := map[corev1.Device_Status_Binding_Validity]int64{}
	for _, dev := range devices {
		if binding := dev.Status.GetBinding(); binding.GetState() == corev1.Device_Status_Binding_ACCEPTED {
			counts[binding.Validity]++
		}
	}

	w.bindingCounts.Store(&counts)
}
