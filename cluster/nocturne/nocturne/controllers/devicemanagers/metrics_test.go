// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package devicemanagers

import (
	"errors"
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/nocturne/nocturne/devicemanager/devicemgrcommon"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
)

func TestPollMetrics(t *testing.T) {
	env := newTstEnv(t)
	m := metricstest.New(t)

	getCount := func(outcome string) int {
		return int(m.GetValue(metricsee.DeviceManagerPolls.Definition,
			metricsee.AttrDeviceManagerType.String("FLEETDM"), metrics.AttrOutcome.String(outcome)))
	}

	mgr := &tstManager{fleet: devicemgrcommon.NewFleet(nil)}
	w := newWorker(env.ctx, env.octeliumC, env.registry, env.nudger,
		env.createDeviceManager(t, utilrand.GetRandomStringCanonical(8)), mgr, "")

	w.poll()
	mgr.err = errors.New("collection error")
	w.poll()
	w.poll()
	assert.Equal(t, 1, getCount("SUCCESS"))
	assert.Equal(t, 2, getCount("FAILURE"))

	w.cancel()
	w.poll()
	mgr.err = nil
	w.poll()
	assert.Equal(t, 1, getCount("SUCCESS"))
	assert.Equal(t, 2, getCount("FAILURE"))
}

func TestInventoryAgeMetrics(t *testing.T) {
	env := newTstEnv(t)
	m := metricstest.New(t)
	env.ctrl.observeMetrics()
	assert.Empty(t, m.ListPoints(metricsee.DeviceManagerInventoryAge.Definition))

	now := time.Now()
	newDeviceManager := func(spec *enterprisev1.DeviceManager_Spec) *enterprisev1.DeviceManager {
		return &enterprisev1.DeviceManager{
			Metadata: &metav1.Metadata{
				Name:      utilrand.GetRandomStringCanonical(8),
				Uid:       utilrand.GetRandomStringCanonical(16),
				CreatedAt: pbutils.Timestamp(now.Add(-time.Hour)),
			},
			Spec:   spec,
			Status: &enterprisev1.DeviceManager_Status{},
		}
	}
	newFleetDM := func() *enterprisev1.DeviceManager {
		return newDeviceManager(&enterprisev1.DeviceManager_Spec{
			Type: &enterprisev1.DeviceManager_Spec_FleetDM_{
				FleetDM: &enterprisev1.DeviceManager_Spec_FleetDM{},
			},
		})
	}
	getAge := func(typ string) float64 {
		return m.GetValue(metricsee.DeviceManagerInventoryAge.Definition, metricsee.AttrDeviceManagerType.String(typ))
	}

	env.registry.SetOwner(devicemgrcommon.NewOwner(&tstManager{}, newFleetDM(),
		devicemgrcommon.NewFleet(nil), now.Add(-time.Minute), time.Hour))
	assert.InDelta(t, 60, getAge("FLEETDM"), 10)

	restarted := newFleetDM()
	restarted.Status.Collection = &enterprisev1.DeviceManager_Status_Collection{
		LastSuccessAt: pbutils.Timestamp(now.Add(-5 * time.Minute)),
	}
	env.registry.SetOwner(devicemgrcommon.NewPendingOwner(restarted))
	assert.InDelta(t, 300, getAge("FLEETDM"), 10)

	env.registry.SetOwner(devicemgrcommon.NewPendingOwner(newFleetDM()))
	assert.InDelta(t, 3600, getAge("FLEETDM"), 10)
	assert.Len(t, m.ListPoints(metricsee.DeviceManagerInventoryAge.Definition), 1)

	env.registry.SetOwner(devicemgrcommon.NewPendingOwner(newDeviceManager(&enterprisev1.DeviceManager_Spec{
		Polling: &enterprisev1.DeviceManager_Spec_Polling{IsDisabled: true},
		Type: &enterprisev1.DeviceManager_Spec_Iru_{
			Iru: &enterprisev1.DeviceManager_Spec_Iru{},
		},
	})))
	assert.Len(t, m.ListPoints(metricsee.DeviceManagerInventoryAge.Definition), 1)
}
