// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package devwatcher

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/nocturne/nocturne/devicemanager/devicemgrcommon"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type tstReconciler struct {
	mu         sync.Mutex
	failUIDs   map[string]struct{}
	reconciled []string
	resets     map[string]string
	batches    int
}

func (r *tstReconciler) ReconcileDevices(ctx context.Context, devices []*corev1.Device) []error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.batches++
	ret := make([]error, len(devices))
	for i, dev := range devices {
		r.reconciled = append(r.reconciled, dev.Metadata.Uid)
		if _, ok := r.failUIDs[dev.Metadata.Uid]; ok {
			ret[i] = errors.New("reconcile error")
		}
	}
	return ret
}

func (r *tstReconciler) ResetDeviceBinding(ctx context.Context, deviceUID, bindingUID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.resets[deviceUID] = bindingUID
	return nil
}

func TestNewWatcher(t *testing.T) {
	{
		_, err := NewWatcher(nil)
		assert.NotNil(t, err)
	}

	{
		_, err := NewWatcher(&Opts{})
		assert.NotNil(t, err)
	}
}

func TestSweep(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	assert.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	octeliumC := tst.C.OcteliumC

	dm, err := octeliumC.EnterpriseC().CreateDeviceManager(ctx, &enterprisev1.DeviceManager{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &enterprisev1.DeviceManager_Spec{
			Type: &enterprisev1.DeviceManager_Spec_Iru_{
				Iru: &enterprisev1.DeviceManager_Spec_Iru{},
			},
		},
		Status: &enterprisev1.DeviceManager_Status{},
	})
	assert.Nil(t, err)

	registry := devicemgrcommon.NewRegistry()
	registry.SetOwner(devicemgrcommon.NewPendingOwner(dm))

	createDevice := func(binding *corev1.Device_Status_Binding) *corev1.Device {
		dev, err := octeliumC.CoreC().CreateDevice(ctx, &corev1.Device{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: &corev1.Device_Spec{},
			Status: &corev1.Device_Status{
				Binding: binding,
			},
		})
		assert.Nil(t, err)
		return dev
	}

	newBinding := func(ownerRef *metav1.ObjectReference,
		state corev1.Device_Status_Binding_State,
		validity corev1.Device_Status_Binding_Validity) *corev1.Device_Status_Binding {
		return &corev1.Device_Status_Binding{
			Uid:        utilrand.GetRandomStringCanonical(32),
			OwnerRef:   ownerRef,
			ExternalID: utilrand.GetRandomStringCanonical(8),
			State:      state,
			Validity:   validity,
		}
	}

	ownerRef := umetav1.GetObjectReference(dm)
	orphanRef := &metav1.ObjectReference{
		Name: "deleted",
		Uid:  vutils.UUIDv4(),
	}

	valid := createDevice(newBinding(ownerRef, corev1.Device_Status_Binding_ACCEPTED, corev1.Device_Status_Binding_VALID))
	suspended := createDevice(newBinding(ownerRef, corev1.Device_Status_Binding_ACCEPTED, corev1.Device_Status_Binding_SUSPENDED))
	lost := createDevice(newBinding(ownerRef, corev1.Device_Status_Binding_ACCEPTED, corev1.Device_Status_Binding_LOST))
	ambiguous := createDevice(newBinding(ownerRef, corev1.Device_Status_Binding_AMBIGUOUS, corev1.Device_Status_Binding_VALIDITY_UNKNOWN))
	conflict := createDevice(newBinding(ownerRef, corev1.Device_Status_Binding_CONFLICT, corev1.Device_Status_Binding_VALIDITY_UNKNOWN))
	ownerMismatch := createDevice(newBinding(ownerRef, corev1.Device_Status_Binding_OWNER_MISMATCH,
		corev1.Device_Status_Binding_VALIDITY_UNKNOWN))
	orphan := createDevice(newBinding(orphanRef, corev1.Device_Status_Binding_ACCEPTED, corev1.Device_Status_Binding_VALID))
	unbound := createDevice(nil)

	reconciler := &tstReconciler{
		failUIDs: map[string]struct{}{
			suspended.Metadata.Uid: {},
			unbound.Metadata.Uid:   {},
		},
		resets: map[string]string{},
	}

	w, err := NewWatcher(&Opts{
		OcteliumC:  octeliumC,
		Resolver:   registry,
		Reconciler: reconciler,
		Interval:   time.Second,
	})
	assert.Nil(t, err)
	assert.Equal(t, minSweepInterval, w.interval)

	m := metricstest.New(t)
	w.observeMetrics()
	assert.Empty(t, m.ListPoints(metricsee.DeviceBindingCount.Definition))

	w.Nudge()
	w.Nudge()

	assert.Nil(t, w.doSweep(ctx))

	for validity, expected := range map[string]float64{
		"VALID":     2,
		"SUSPENDED": 1,
		"LOST":      1,
	} {
		assert.Equal(t, expected, m.GetValue(metricsee.DeviceBindingCount.Definition,
			metricsee.AttrDeviceBindingValidity.String(validity)), validity)
	}

	{
		expected := []string{
			valid.Metadata.Uid,
			suspended.Metadata.Uid,
			lost.Metadata.Uid,
			ambiguous.Metadata.Uid,
			conflict.Metadata.Uid,
			ownerMismatch.Metadata.Uid,
			unbound.Metadata.Uid,
		}
		sort.Strings(expected)

		reconciled := append([]string(nil), reconciler.reconciled...)
		sort.Strings(reconciled)

		assert.Equal(t, expected, reconciled)
		assert.Equal(t, 1, reconciler.batches)
		assert.Equal(t, map[string]string{
			orphan.Metadata.Uid: orphan.Status.Binding.Uid,
		}, reconciler.resets)
	}

	{
		dm, err := octeliumC.EnterpriseC().GetDeviceManager(ctx, &rmetav1.GetOptions{Uid: dm.Metadata.Uid})
		assert.Nil(t, err)

		linking := dm.Status.Linking
		assert.True(t, linking.LastSweepAt.IsValid())
		assert.Equal(t, uint32(3), linking.LinkedDevices)
		assert.Equal(t, uint32(2), linking.Suspended)
		assert.Equal(t, uint32(1), linking.Ambiguous)
		assert.Equal(t, uint32(1), linking.Conflicts)
		assert.Equal(t, uint32(1), linking.OwnerMismatches)
		assert.Equal(t, uint32(1), linking.FailedUpdates)
	}
}

type nudgedTestCore struct {
	rcorev1.ResourceServiceClient
	calls atomic.Int32
}

func (c *nudgedTestCore) ListDevice(context.Context, *rmetav1.ListOptions, ...grpc.CallOption) (*corev1.DeviceList, error) {
	c.calls.Add(1)
	return &corev1.DeviceList{}, nil
}

type nudgedTestClient struct {
	octeliumc.ClientInterface
	core *nudgedTestCore
}

func (c *nudgedTestClient) CoreC() rcorev1.ResourceServiceClient { return c.core }

func TestDeviceWatcherCoalescesNudgesAndStops(t *testing.T) {
	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	core := &nudgedTestCore{ResourceServiceClient: tst.C.OcteliumC.CoreC()}
	client := &nudgedTestClient{ClientInterface: tst.C.OcteliumC, core: core}
	w, err := NewWatcher(&Opts{
		OcteliumC: client, Resolver: devicemgrcommon.NewRegistry(),
		Reconciler: &tstReconciler{resets: map[string]string{}}, Interval: time.Hour,
	})
	require.NoError(t, err)
	for range 100 {
		w.Nudge()
	}
	assert.Len(t, w.nudgeCh, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("device watcher did not stop")
		}
	})
	require.Eventually(t, func() bool { return core.calls.Load() >= 2 }, 2*time.Second, 5*time.Millisecond)
}

type conflictTestEnterprise struct {
	renterprisev1.ResourceServiceClient
	beforeUpdate func()
	updateCalls  int
}

func (c *conflictTestEnterprise) UpdateDeviceManager(ctx context.Context,
	dm *enterprisev1.DeviceManager, opts ...grpc.CallOption) (*enterprisev1.DeviceManager, error) {
	c.updateCalls++
	if c.beforeUpdate != nil {
		c.beforeUpdate()
	}
	return c.ResourceServiceClient.UpdateDeviceManager(ctx, dm, opts...)
}

type conflictTestClient struct {
	octeliumc.ClientInterface
	enterprise *conflictTestEnterprise
}

func (c *conflictTestClient) EnterpriseC() renterprisev1.ResourceServiceClient { return c.enterprise }

func TestUpdateLinkingStatusConflict(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })

	octeliumC := tst.C.OcteliumC

	dm, err := octeliumC.EnterpriseC().CreateDeviceManager(ctx, &enterprisev1.DeviceManager{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &enterprisev1.DeviceManager_Spec{
			Type: &enterprisev1.DeviceManager_Spec_Iru_{
				Iru: &enterprisev1.DeviceManager_Spec_Iru{},
			},
		},
		Status: &enterprisev1.DeviceManager_Status{},
	})
	require.NoError(t, err)

	registry := devicemgrcommon.NewRegistry()
	registry.SetOwner(devicemgrcommon.NewPendingOwner(dm))

	collection := &enterprisev1.DeviceManager_Status_Collection{
		LastSuccessAt:  pbutils.Now(),
		ManagedDevices: 9,
	}

	enterprise := &conflictTestEnterprise{ResourceServiceClient: octeliumC.EnterpriseC()}
	enterprise.beforeUpdate = func() {
		if enterprise.updateCalls != 1 {
			return
		}
		cur, err := octeliumC.EnterpriseC().GetDeviceManager(ctx, &rmetav1.GetOptions{Uid: dm.Metadata.Uid})
		assert.Nil(t, err)
		cur.Status.State = enterprisev1.DeviceManager_Status_OK
		cur.Status.Collection = collection
		_, err = octeliumC.EnterpriseC().UpdateDeviceManager(ctx, cur)
		assert.Nil(t, err)
	}

	w, err := NewWatcher(&Opts{
		OcteliumC:  &conflictTestClient{ClientInterface: octeliumC, enterprise: enterprise},
		Resolver:   registry,
		Reconciler: &tstReconciler{resets: map[string]string{}},
	})
	require.NoError(t, err)

	sweepAt := pbutils.Now()
	w.updateLinkingStatus(ctx, map[string]*linkTally{
		dm.Metadata.Uid: {linked: 4, suspended: 1},
	}, sweepAt)

	cur, err := octeliumC.EnterpriseC().GetDeviceManager(ctx, &rmetav1.GetOptions{Uid: dm.Metadata.Uid})
	require.NoError(t, err)
	assert.Equal(t, 2, enterprise.updateCalls)
	assert.Equal(t, enterprisev1.DeviceManager_Status_OK, cur.Status.State)
	assert.True(t, pbutils.IsEqual(collection, cur.Status.Collection))
	assert.True(t, pbutils.IsEqual(sweepAt, cur.Status.Linking.LastSweepAt))
	assert.Equal(t, uint32(4), cur.Status.Linking.LinkedDevices)
	assert.Equal(t, uint32(1), cur.Status.Linking.Suspended)
}

type cancelingReconciler struct {
	tstReconciler
	cancel context.CancelFunc
}

func (r *cancelingReconciler) ReconcileDevices(ctx context.Context, devices []*corev1.Device) []error {
	r.cancel()
	ret := make([]error, len(devices))
	for i := range devices {
		ret[i] = ctx.Err()
	}
	return ret
}

func TestSweepCanceledDuringReconciliation(t *testing.T) {
	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })

	octeliumC := tst.C.OcteliumC

	dm, err := octeliumC.EnterpriseC().CreateDeviceManager(t.Context(), &enterprisev1.DeviceManager{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &enterprisev1.DeviceManager_Spec{
			Type: &enterprisev1.DeviceManager_Spec_Iru_{
				Iru: &enterprisev1.DeviceManager_Spec_Iru{},
			},
		},
		Status: &enterprisev1.DeviceManager_Status{},
	})
	require.NoError(t, err)

	_, err = octeliumC.CoreC().CreateDevice(t.Context(), &corev1.Device{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec:   &corev1.Device_Spec{},
		Status: &corev1.Device_Status{},
	})
	require.NoError(t, err)

	registry := devicemgrcommon.NewRegistry()
	registry.SetOwner(devicemgrcommon.NewPendingOwner(dm))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	w, err := NewWatcher(&Opts{
		OcteliumC: octeliumC,
		Resolver:  registry,
		Reconciler: &cancelingReconciler{
			tstReconciler: tstReconciler{resets: map[string]string{}},
			cancel:        cancel,
		},
	})
	require.NoError(t, err)

	assert.ErrorIs(t, w.doSweep(ctx), context.Canceled)

	cur, err := octeliumC.EnterpriseC().GetDeviceManager(t.Context(), &rmetav1.GetOptions{Uid: dm.Metadata.Uid})
	require.NoError(t, err)
	assert.Nil(t, cur.Status.Linking)
}

type tstEmptyListEnterpriseClient struct {
	renterprisev1.ResourceServiceClient
	getErr error
}

func (c *tstEmptyListEnterpriseClient) ListDeviceManager(context.Context, *rmetav1.ListOptions, ...grpc.CallOption) (*enterprisev1.DeviceManagerList, error) {
	return &enterprisev1.DeviceManagerList{}, nil
}

func (c *tstEmptyListEnterpriseClient) GetDeviceManager(ctx context.Context, req *rmetav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.DeviceManager, error) {
	if c.getErr != nil {
		return nil, c.getErr
	}
	return c.ResourceServiceClient.GetDeviceManager(ctx, req, opts...)
}

type tstEmptyListClient struct {
	octeliumc.ClientInterface
	enterpriseC *tstEmptyListEnterpriseClient
}

func (c *tstEmptyListClient) EnterpriseC() renterprisev1.ResourceServiceClient { return c.enterpriseC }

func TestSweepKeepsUnlistedDeviceManager(t *testing.T) {
	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })

	dm, err := tst.C.OcteliumC.EnterpriseC().CreateDeviceManager(t.Context(), &enterprisev1.DeviceManager{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec:     &enterprisev1.DeviceManager_Spec{},
		Status:   &enterprisev1.DeviceManager_Status{},
	})
	require.NoError(t, err)

	dev, err := tst.C.OcteliumC.CoreC().CreateDevice(t.Context(), &corev1.Device{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec:     &corev1.Device_Spec{},
		Status: &corev1.Device_Status{
			Binding: &corev1.Device_Status_Binding{
				Uid:      utilrand.GetRandomStringCanonical(32),
				OwnerRef: umetav1.GetObjectReference(dm),
				State:    corev1.Device_Status_Binding_ACCEPTED,
			},
		},
	})
	require.NoError(t, err)

	reconciler := &tstReconciler{resets: map[string]string{}}
	enterpriseC := &tstEmptyListEnterpriseClient{ResourceServiceClient: tst.C.OcteliumC.EnterpriseC()}
	w, err := NewWatcher(&Opts{
		OcteliumC:  &tstEmptyListClient{ClientInterface: tst.C.OcteliumC, enterpriseC: enterpriseC},
		Resolver:   devicemgrcommon.NewRegistry(),
		Reconciler: reconciler,
	})
	require.NoError(t, err)

	require.NoError(t, w.doSweep(t.Context()))
	assert.Empty(t, reconciler.resets, "a DeviceManager that still exists must keep its Bindings")

	_, err = tst.C.OcteliumC.EnterpriseC().DeleteDeviceManager(t.Context(), &rmetav1.DeleteOptions{Uid: dm.Metadata.Uid})
	require.NoError(t, err)

	enterpriseC.getErr = errors.New("unavailable")
	require.NoError(t, w.doSweep(t.Context()))
	assert.Empty(t, reconciler.resets)

	enterpriseC.getErr = nil
	require.NoError(t, w.doSweep(t.Context()))
	assert.Equal(t, map[string]string{dev.Metadata.Uid: dev.Status.Binding.Uid}, reconciler.resets)
}
