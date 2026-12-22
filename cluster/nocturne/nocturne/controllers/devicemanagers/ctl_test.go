// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package devicemanagers

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/nocturne/nocturne/devicemanager/devicemgrcommon"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"k8s.io/client-go/util/retry"
)

type tstNudger struct {
	count atomic.Int32
}

func (n *tstNudger) Nudge() {
	n.count.Add(1)
}

type tstManager struct {
	fleet *devicemgrcommon.Fleet
	err   error
}

func (m *tstManager) Type() devicemgrcommon.ProviderType {
	return enterprisev1.DeviceManager_Status_FLEETDM
}

func (m *tstManager) IdentityProbes() []*devicemgrcommon.Probe {
	return nil
}

func (m *tstManager) ParseExternalID(osType corev1.Device_Status_OSType,
	results []*devicemgrcommon.ProbeResult) (string, error) {
	return "", nil
}

func (m *tstManager) Collect(ctx context.Context) (*devicemgrcommon.Fleet, error) {
	return m.fleet, m.err
}

func (m *tstManager) Close() error {
	return nil
}

type tstResetter struct {
	mu   sync.Mutex
	uids []string
}

func (r *tstResetter) ResetBindingsForOwner(ctx context.Context, ownerUID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.uids = append(r.uids, ownerUID)
	return nil
}

func (r *tstResetter) getUIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.uids...)
}

type tstEnv struct {
	ctx       context.Context
	ctrl      *Controller
	registry  *devicemgrcommon.Registry
	resetter  *tstResetter
	nudger    *tstNudger
	octeliumC octeliumc.ClientInterface
}

type tstStatusClient struct {
	octeliumc.ClientInterface
	enterpriseC *tstStatusEnterpriseClient
	coreC       *tstStatusCoreClient
}

func (c *tstStatusClient) EnterpriseC() renterprisev1.ResourceServiceClient {
	return c.enterpriseC
}

func (c *tstStatusClient) CoreC() rcorev1.ResourceServiceClient {
	if c.coreC != nil {
		return c.coreC
	}
	return c.ClientInterface.CoreC()
}

type tstStatusCoreClient struct {
	rcorev1.ResourceServiceClient
	beforeUpdate func()
	updateCalls  int
}

func (c *tstStatusCoreClient) UpdateClusterConfig(ctx context.Context,
	cc *corev1.ClusterConfig, opts ...grpc.CallOption) (*corev1.ClusterConfig, error) {
	c.updateCalls++
	if c.beforeUpdate != nil {
		c.beforeUpdate()
	}
	return c.ResourceServiceClient.UpdateClusterConfig(ctx, cc, opts...)
}

type tstStatusEnterpriseClient struct {
	renterprisev1.ResourceServiceClient
	beforeUpdate func()
	updateCalls  int
	getSecretErr error
}

func (c *tstStatusEnterpriseClient) GetSecret(ctx context.Context,
	req *rmetav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.Secret, error) {
	if c.getSecretErr != nil {
		return nil, c.getSecretErr
	}
	return c.ResourceServiceClient.GetSecret(ctx, req, opts...)
}

func (c *tstStatusEnterpriseClient) UpdateDeviceManager(ctx context.Context,
	dm *enterprisev1.DeviceManager, opts ...grpc.CallOption) (*enterprisev1.DeviceManager, error) {
	c.updateCalls++
	if c.beforeUpdate != nil {
		c.beforeUpdate()
	}
	return c.ResourceServiceClient.UpdateDeviceManager(ctx, dm, opts...)
}

func newTstEnv(t *testing.T) *tstEnv {
	ctx, cancel := context.WithCancel(context.Background())

	tst, err := tests.Initialize(nil)
	assert.Nil(t, err)

	registry := devicemgrcommon.NewRegistry()
	resetter := &tstResetter{}
	nudger := &tstNudger{}

	ctrl, err := NewController(ctx, tst.C.OcteliumC, registry, nudger, resetter)
	assert.Nil(t, err)

	t.Cleanup(func() {
		for _, w := range ctrl.snapshotWorkers() {
			ctrl.stopWorker(w.uid)
		}
		cancel()
		tst.Destroy()
	})

	return &tstEnv{
		ctx:       ctx,
		ctrl:      ctrl,
		registry:  registry,
		resetter:  resetter,
		nudger:    nudger,
		octeliumC: tst.C.OcteliumC,
	}
}

func (e *tstEnv) createSecret(t *testing.T, name string) {
	_, err := e.octeliumC.EnterpriseC().CreateSecret(e.ctx, &enterprisev1.Secret{
		Metadata: &metav1.Metadata{
			Name: name,
		},
		Spec:   &enterprisev1.Secret_Spec{},
		Status: &enterprisev1.Secret_Status{},
		Data: &enterprisev1.Secret_Data{
			Type: &enterprisev1.Secret_Data_Value{
				Value: utilrand.GetRandomString(32),
			},
		},
	})
	assert.Nil(t, err)
}

func (e *tstEnv) createDeviceManager(t *testing.T, secretName string) *enterprisev1.DeviceManager {
	dm, err := e.octeliumC.EnterpriseC().CreateDeviceManager(e.ctx, &enterprisev1.DeviceManager{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &enterprisev1.DeviceManager_Spec{
			Type: &enterprisev1.DeviceManager_Spec_FleetDM_{
				FleetDM: &enterprisev1.DeviceManager_Spec_FleetDM{
					BaseURL: "https://127.0.0.1:1",
					ApiToken: &enterprisev1.DeviceManager_Spec_SecretRef{
						Type: &enterprisev1.DeviceManager_Spec_SecretRef_FromSecret{
							FromSecret: secretName,
						},
					},
				},
			},
		},
		Status: &enterprisev1.DeviceManager_Status{},
	})
	assert.Nil(t, err)
	return dm
}

func (e *tstEnv) getDeviceManager(t *testing.T, dm *enterprisev1.DeviceManager) *enterprisev1.DeviceManager {
	ret, err := e.octeliumC.EnterpriseC().GetDeviceManager(e.ctx, &rmetav1.GetOptions{Uid: dm.Metadata.Uid})
	assert.Nil(t, err)
	return ret
}

func (e *tstEnv) updateSpec(t *testing.T, dm *enterprisev1.DeviceManager,
	fn func(spec *enterprisev1.DeviceManager_Spec)) (*enterprisev1.DeviceManager, *enterprisev1.DeviceManager) {
	var updated, old *enterprisev1.DeviceManager
	err := retry.OnError(retry.DefaultRetry, grpcerr.IsResourceChanged, func() error {
		old = e.getDeviceManager(t, dm)

		cur := pbutils.Clone(old).(*enterprisev1.DeviceManager)
		fn(cur.Spec)

		var err error
		updated, err = e.octeliumC.EnterpriseC().UpdateDeviceManager(e.ctx, cur)
		return err
	})
	require.Nil(t, err)
	return updated, old
}

func (e *tstEnv) getProbeIDs(t *testing.T) []string {
	cc, err := e.octeliumC.CoreV1Utils().GetClusterConfig(e.ctx)
	assert.Nil(t, err)

	var ret []string
	for _, p := range cc.GetStatus().GetDevice().GetProbes() {
		ret = append(ret, p.Id)
	}
	return ret
}

func TestDeviceManagerUpdateSpecConflict(t *testing.T) {
	env := newTstEnv(t)
	dm := env.createDeviceManager(t, utilrand.GetRandomStringCanonical(8))
	linking := &enterprisev1.DeviceManager_Status_Linking{
		LastSweepAt:   pbutils.Now(),
		LinkedDevices: 3,
	}

	client := &tstStatusEnterpriseClient{
		ResourceServiceClient: env.octeliumC.EnterpriseC(),
	}
	client.beforeUpdate = func() {
		if client.updateCalls != 1 {
			return
		}
		cur := env.getDeviceManager(t, dm)
		cur.Status.Linking = linking
		_, err := client.ResourceServiceClient.UpdateDeviceManager(env.ctx, cur)
		require.Nil(t, err)
	}
	env.octeliumC = &tstStatusClient{
		ClientInterface: env.octeliumC,
		enterpriseC:     client,
	}

	updated, old := env.updateSpec(t, dm, func(spec *enterprisev1.DeviceManager_Spec) {
		spec.GetFleetDM().TeamID = proto.Uint32(3)
	})
	require.NotNil(t, updated)
	assert.Equal(t, uint32(3), updated.Spec.GetFleetDM().GetTeamID())
	assert.Equal(t, uint32(0), old.Spec.GetFleetDM().GetTeamID())
	assert.True(t, pbutils.IsEqual(linking, old.Status.Linking))
	assert.True(t, pbutils.IsEqual(linking, updated.Status.Linking))
	assert.True(t, pbutils.IsEqual(updated, env.getDeviceManager(t, dm)))
	assert.Equal(t, 2, client.updateCalls)
}

func TestDeviceManagerLifecycle(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	env.createSecret(t, secretName)

	dm := env.createDeviceManager(t, secretName)
	uid := dm.Metadata.Uid

	{
		assert.Nil(t, env.ctrl.OnAdd(env.ctx, dm))

		w := env.ctrl.getWorker(uid)
		assert.NotNil(t, w)

		owner, ok := env.registry.GetOwner(uid)
		assert.True(t, ok)
		assert.Equal(t, dm.Metadata.Name, owner.Name())

		assert.Equal(t, []string{
			dm.Metadata.Name + ".hardware-uuid-linux",
			dm.Metadata.Name + ".hardware-uuid-macos",
			dm.Metadata.Name + ".hardware-uuid-windows",
		}, env.getProbeIDs(t))

		assert.Nil(t, env.ctrl.OnAdd(env.ctx, dm))
		assert.True(t, w == env.ctrl.getWorker(uid))

		assert.Nil(t, env.ctrl.Resync(env.ctx))
		assert.True(t, w == env.ctrl.getWorker(uid))
	}

	{
		w := env.ctrl.getWorker(uid)

		updated, old := env.updateSpec(t, dm, func(spec *enterprisev1.DeviceManager_Spec) {
			spec.GetFleetDM().TeamID = proto.Uint32(3)
		})
		assert.Nil(t, env.ctrl.OnUpdate(env.ctx, updated, old))

		replacement := env.ctrl.getWorker(uid)
		assert.NotNil(t, replacement)
		assert.False(t, w == replacement)
		assert.Equal(t, uint32(3), replacement.dm.Spec.GetFleetDM().GetTeamID())
		assert.NotNil(t, w.ctx.Err())
	}

	{
		updated, old := env.updateSpec(t, dm, func(spec *enterprisev1.DeviceManager_Spec) {
			spec.Linking = &enterprisev1.DeviceManager_Spec_Linking{
				VerificationInterval: &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 1}},
			}
		})
		assert.Nil(t, env.ctrl.OnUpdate(env.ctx, updated, old))
		assert.Len(t, env.getProbeIDs(t), 3)
	}

	{
		updated, old := env.updateSpec(t, dm, func(spec *enterprisev1.DeviceManager_Spec) {
			spec.Linking = nil
			spec.Polling = &enterprisev1.DeviceManager_Spec_Polling{
				IsDisabled: true,
			}
		})
		assert.Nil(t, env.ctrl.OnUpdate(env.ctx, updated, old))

		assert.Nil(t, env.ctrl.getWorker(uid))
		owner, ok := env.registry.GetOwner(uid)
		assert.True(t, ok)
		assert.True(t, devicemgrcommon.IsDisabled(owner.DM))
		assert.Nil(t, owner.Manager)
		assert.Empty(t, env.getProbeIDs(t))
		assert.Equal(t, int32(1), env.nudger.count.Load())

		dm := env.getDeviceManager(t, dm)
		assert.Equal(t, enterprisev1.DeviceManager_Status_DISABLED, dm.Status.State)
		assert.Equal(t, enterprisev1.DeviceManager_Status_FLEETDM, dm.Status.Type)

		assert.Nil(t, env.ctrl.Resync(env.ctx))
		assert.Equal(t, int32(1), env.nudger.count.Load())
	}

	{
		updated, old := env.updateSpec(t, dm, func(spec *enterprisev1.DeviceManager_Spec) {
			spec.Polling = nil
		})
		assert.Nil(t, env.ctrl.OnUpdate(env.ctx, updated, old))
		assert.NotNil(t, env.ctrl.getWorker(uid))
		assert.Len(t, env.getProbeIDs(t), 3)

		owner, ok := env.registry.GetOwner(uid)
		assert.True(t, ok)
		assert.False(t, devicemgrcommon.IsDisabled(owner.DM))
	}

	{
		_, err := env.octeliumC.EnterpriseC().DeleteDeviceManager(env.ctx, &rmetav1.DeleteOptions{Uid: uid})
		assert.Nil(t, err)

		assert.Nil(t, env.ctrl.Resync(env.ctx))

		assert.Nil(t, env.ctrl.getWorker(uid))
		_, ok := env.registry.GetOwner(uid)
		assert.False(t, ok)
		assert.Empty(t, env.getProbeIDs(t))
		assert.Equal(t, []string{uid}, env.resetter.getUIDs())
	}
}

func TestDeviceManagerBuildFailure(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	dm := env.createDeviceManager(t, secretName)
	uid := dm.Metadata.Uid

	{
		assert.Nil(t, env.ctrl.OnAdd(env.ctx, dm))
		assert.Nil(t, env.ctrl.getWorker(uid))

		owner, ok := env.registry.GetOwner(uid)
		assert.True(t, ok)
		assert.Nil(t, owner.Manager)
		assert.Nil(t, owner.Fleet)

		dm := env.getDeviceManager(t, dm)
		assert.Equal(t, enterprisev1.DeviceManager_Status_ERROR, dm.Status.State)
		assert.Equal(t, enterprisev1.DeviceManager_Status_FLEETDM, dm.Status.Type)
		assert.NotEmpty(t, dm.Status.Collection.LastError)

		assert.Empty(t, env.getProbeIDs(t))
	}

	env.createSecret(t, secretName)

	{
		assert.Nil(t, env.ctrl.Resync(env.ctx))
		assert.NotNil(t, env.ctrl.getWorker(uid))
		assert.Len(t, env.getProbeIDs(t), 3)
	}

	{
		assert.Nil(t, env.ctrl.OnDelete(env.ctx, dm))
		assert.Nil(t, env.ctrl.getWorker(uid))
		assert.Empty(t, env.getProbeIDs(t))
		assert.Equal(t, []string{uid}, env.resetter.getUIDs())
		assert.NotNil(t, env.ctrl.OnDelete(env.ctx, &enterprisev1.DeviceManager{}))
	}

	{
		assert.NotNil(t, env.ctrl.OnAdd(env.ctx, &enterprisev1.DeviceManager{}))
	}
}

func TestDeviceManagerSetStatus(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		name := "StaleResource"
		if concurrent {
			name = "ConcurrentUpdate"
		}
		t.Run(name, func(t *testing.T) {
			env := newTstEnv(t)
			dm := env.createDeviceManager(t, utilrand.GetRandomStringCanonical(8))
			successAt := pbutils.Now()
			linking := &enterprisev1.DeviceManager_Status_Linking{
				LastSweepAt:   pbutils.Now(),
				LinkedDevices: 3,
			}

			cur := env.getDeviceManager(t, dm)
			cur.Status.Collection = &enterprisev1.DeviceManager_Status_Collection{
				LastSuccessAt:  successAt,
				ManagedDevices: 7,
				LastError:      "FleetDM request failed",
			}
			_, err := env.octeliumC.EnterpriseC().UpdateDeviceManager(env.ctx, cur)
			assert.Nil(t, err)

			updateLinking := func() {
				cur := env.getDeviceManager(t, dm)
				cur.Spec.GetFleetDM().TeamID = proto.Uint32(42)
				cur.Status.Linking = linking
				_, err := env.octeliumC.EnterpriseC().UpdateDeviceManager(env.ctx, cur)
				assert.Nil(t, err)
			}

			client := &tstStatusEnterpriseClient{
				ResourceServiceClient: env.octeliumC.EnterpriseC(),
			}
			if concurrent {
				client.beforeUpdate = func() {
					if client.updateCalls == 1 {
						updateLinking()
					}
				}
			} else {
				updateLinking()
			}
			env.ctrl.octeliumC = &tstStatusClient{
				ClientInterface: env.octeliumC,
				enterpriseC:     client,
			}

			env.ctrl.setStatus(env.ctx, dm, enterprisev1.DeviceManager_Status_ERROR, "Secret does not exist")

			cur = env.getDeviceManager(t, dm)
			assert.Equal(t, enterprisev1.DeviceManager_Status_ERROR, cur.Status.State)
			assert.Equal(t, enterprisev1.DeviceManager_Status_FLEETDM, cur.Status.Type)
			assert.Equal(t, "Secret does not exist", cur.Status.Collection.LastError)
			assert.True(t, pbutils.IsEqual(successAt, cur.Status.Collection.LastSuccessAt))
			assert.Equal(t, uint32(7), cur.Status.Collection.ManagedDevices)
			assert.True(t, pbutils.IsEqual(linking, cur.Status.Linking))
			assert.Equal(t, uint32(42), cur.Spec.GetFleetDM().GetTeamID())
			calls := 1
			if concurrent {
				calls++
			}
			assert.Equal(t, calls, client.updateCalls)

			env.ctrl.setStatus(env.ctx, dm, enterprisev1.DeviceManager_Status_ERROR, "Secret does not exist")
			assert.Equal(t, calls, client.updateCalls)
		})
	}
}

func TestDeviceManagerSecretRotation(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	env.createSecret(t, secretName)

	dm := env.createDeviceManager(t, secretName)
	uid := dm.Metadata.Uid

	assert.Nil(t, env.ctrl.OnAdd(env.ctx, dm))
	w := env.ctrl.getWorker(uid)
	assert.NotNil(t, w)
	assert.NotEmpty(t, w.secretVersion)

	{
		assert.Nil(t, env.ctrl.Resync(env.ctx))
		assert.True(t, w == env.ctrl.getWorker(uid))
	}

	{
		sec, err := env.octeliumC.EnterpriseC().GetSecret(env.ctx, &rmetav1.GetOptions{Name: secretName})
		assert.Nil(t, err)
		sec.Data = &enterprisev1.Secret_Data{
			Type: &enterprisev1.Secret_Data_Value{
				Value: utilrand.GetRandomString(32),
			},
		}
		_, err = env.octeliumC.EnterpriseC().UpdateSecret(env.ctx, sec)
		assert.Nil(t, err)

		assert.Nil(t, env.ctrl.Resync(env.ctx))

		replacement := env.ctrl.getWorker(uid)
		assert.NotNil(t, replacement)
		assert.False(t, w == replacement)
		assert.NotEqual(t, w.secretVersion, replacement.secretVersion)
		assert.NotNil(t, w.ctx.Err())

		assert.Nil(t, env.ctrl.Resync(env.ctx))
		assert.True(t, replacement == env.ctrl.getWorker(uid))
	}

	{
		_, err := env.octeliumC.EnterpriseC().DeleteSecret(env.ctx, &rmetav1.DeleteOptions{Name: secretName})
		assert.Nil(t, err)

		assert.Nil(t, env.ctrl.Resync(env.ctx))
		assert.Nil(t, env.ctrl.getWorker(uid))

		owner, ok := env.registry.GetOwner(uid)
		assert.True(t, ok)
		assert.Nil(t, owner.Manager)

		dm := env.getDeviceManager(t, dm)
		assert.Equal(t, enterprisev1.DeviceManager_Status_ERROR, dm.Status.State)
		assert.NotEmpty(t, dm.Status.Collection.LastError)
	}

	{
		env.createSecret(t, secretName)
		assert.Nil(t, env.ctrl.Resync(env.ctx))
		assert.NotNil(t, env.ctrl.getWorker(uid))
	}
}

func TestWorkerPoll(t *testing.T) {
	env := newTstEnv(t)

	dm := env.createDeviceManager(t, utilrand.GetRandomStringCanonical(8))
	uid := dm.Metadata.Uid

	fleet := devicemgrcommon.NewFleet([]*devicemgrcommon.Entry{
		{ExternalID: "id-1"},
		{ExternalID: "id-2"},
	})
	mgr := &tstManager{fleet: fleet}
	w := newWorker(env.ctx, env.octeliumC, env.registry, env.nudger, dm, mgr, "")

	{
		w.poll()

		dm := env.getDeviceManager(t, dm)
		assert.Equal(t, enterprisev1.DeviceManager_Status_OK, dm.Status.State)
		assert.Equal(t, enterprisev1.DeviceManager_Status_FLEETDM, dm.Status.Type)
		assert.Empty(t, dm.Status.Collection.LastError)
		assert.Equal(t, uint32(2), dm.Status.Collection.ManagedDevices)
		assert.True(t, dm.Status.Collection.LastSuccessAt.IsValid())
		assert.True(t, dm.Status.Collection.LastAttemptAt.IsValid())

		owner, ok := env.registry.GetOwner(uid)
		assert.True(t, ok)
		assert.True(t, owner.Fresh(time.Now()))
		assert.Equal(t, 2, owner.Fleet.Len())
		assert.Equal(t, int32(1), env.nudger.count.Load())
	}

	{
		fleet.SetDegraded("partial collection")
		w.poll()

		dm := env.getDeviceManager(t, dm)
		assert.Equal(t, enterprisev1.DeviceManager_Status_DEGRADED, dm.Status.State)
		assert.Equal(t, "partial collection", dm.Status.Collection.LastError)
		assert.Equal(t, uint32(2), dm.Status.Collection.ManagedDevices)
		assert.Equal(t, int32(2), env.nudger.count.Load())
	}

	{
		mgr.err = errors.New("collection error")
		w.poll()

		dm := env.getDeviceManager(t, dm)
		assert.Equal(t, enterprisev1.DeviceManager_Status_ERROR, dm.Status.State)
		assert.Equal(t, "collection error", dm.Status.Collection.LastError)
		assert.Equal(t, uint32(2), dm.Status.Collection.ManagedDevices)
		assert.Equal(t, int32(2), env.nudger.count.Load())

		owner, ok := env.registry.GetOwner(uid)
		assert.True(t, ok)
		assert.Equal(t, 2, owner.Fleet.Len())
	}

	{
		w.cancel()
		mgr.err = nil
		w.poll()
		assert.Equal(t, int32(2), env.nudger.count.Load())
	}
}

func TestWorkerSetStatusConflict(t *testing.T) {
	env := newTstEnv(t)

	dm := env.createDeviceManager(t, utilrand.GetRandomStringCanonical(8))
	linking := &enterprisev1.DeviceManager_Status_Linking{
		LastSweepAt:   pbutils.Now(),
		LinkedDevices: 5,
	}

	client := &tstStatusEnterpriseClient{
		ResourceServiceClient: env.octeliumC.EnterpriseC(),
	}
	client.beforeUpdate = func() {
		if client.updateCalls != 1 {
			return
		}
		cur := env.getDeviceManager(t, dm)
		cur.Status.Linking = linking
		_, err := env.octeliumC.EnterpriseC().UpdateDeviceManager(env.ctx, cur)
		assert.Nil(t, err)
	}

	fleet := devicemgrcommon.NewFleet([]*devicemgrcommon.Entry{{ExternalID: "id-1"}})
	w := newWorker(env.ctx, &tstStatusClient{
		ClientInterface: env.octeliumC,
		enterpriseC:     client,
	}, env.registry, env.nudger, dm, &tstManager{fleet: fleet}, "")

	w.poll()

	cur := env.getDeviceManager(t, dm)
	assert.Equal(t, enterprisev1.DeviceManager_Status_OK, cur.Status.State)
	assert.Equal(t, uint32(1), cur.Status.Collection.ManagedDevices)
	assert.True(t, cur.Status.Collection.LastSuccessAt.IsValid())
	assert.True(t, pbutils.IsEqual(linking, cur.Status.Linking))
	assert.Equal(t, 2, client.updateCalls)

	_, err := env.octeliumC.EnterpriseC().DeleteDeviceManager(env.ctx, &rmetav1.DeleteOptions{Uid: dm.Metadata.Uid})
	assert.Nil(t, err)
	w.poll()
	assert.Equal(t, 2, client.updateCalls)
}

func TestPublishProbeConfigConflict(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	env.createSecret(t, secretName)
	dm := env.createDeviceManager(t, secretName)

	client := &tstStatusCoreClient{
		ResourceServiceClient: env.octeliumC.CoreC(),
	}
	client.beforeUpdate = func() {
		if client.updateCalls != 1 {
			return
		}
		cc, err := env.octeliumC.CoreV1Utils().GetClusterConfig(env.ctx)
		assert.Nil(t, err)
		if cc.Metadata.Labels == nil {
			cc.Metadata.Labels = map[string]string{}
		}
		cc.Metadata.Labels["concurrent"] = "true"
		_, err = env.octeliumC.CoreC().UpdateClusterConfig(env.ctx, cc)
		assert.Nil(t, err)
	}
	env.ctrl.octeliumC = &tstStatusClient{
		ClientInterface: env.octeliumC,
		enterpriseC: &tstStatusEnterpriseClient{
			ResourceServiceClient: env.octeliumC.EnterpriseC(),
		},
		coreC: client,
	}

	assert.Nil(t, env.ctrl.OnAdd(env.ctx, dm))
	assert.Equal(t, []string{
		dm.Metadata.Name + ".hardware-uuid-linux",
		dm.Metadata.Name + ".hardware-uuid-macos",
		dm.Metadata.Name + ".hardware-uuid-windows",
	}, env.getProbeIDs(t))
	assert.Equal(t, 2, client.updateCalls)

	cc, err := env.octeliumC.CoreV1Utils().GetClusterConfig(env.ctx)
	assert.Nil(t, err)
	assert.Equal(t, "true", cc.Metadata.Labels["concurrent"])

	assert.Nil(t, env.ctrl.publishProbeConfig(env.ctx))
	assert.Equal(t, 2, client.updateCalls)
}

func TestSyncSecretReadFailure(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	env.createSecret(t, secretName)
	dm := env.createDeviceManager(t, secretName)
	uid := dm.Metadata.Uid

	client := &tstStatusEnterpriseClient{
		ResourceServiceClient: env.octeliumC.EnterpriseC(),
		getSecretErr:          status.Error(codes.Unavailable, "unavailable"),
	}
	env.ctrl.octeliumC = &tstStatusClient{
		ClientInterface: env.octeliumC,
		enterpriseC:     client,
	}

	assert.NotNil(t, env.ctrl.OnAdd(env.ctx, dm))
	assert.Nil(t, env.ctrl.getWorker(uid))

	owner, ok := env.registry.GetOwner(uid)
	assert.True(t, ok)
	assert.Nil(t, owner.Manager)
	assert.False(t, owner.Fresh(time.Now()))

	fresh := devicemgrcommon.NewOwner(&tstManager{}, dm, devicemgrcommon.NewFleet(nil), time.Now(), time.Hour)
	env.registry.SetOwner(fresh)
	assert.NotNil(t, env.ctrl.OnAdd(env.ctx, dm))

	owner, ok = env.registry.GetOwner(uid)
	assert.True(t, ok)
	assert.True(t, owner == fresh)

	client.getSecretErr = nil
	assert.Nil(t, env.ctrl.OnAdd(env.ctx, dm))
	assert.NotNil(t, env.ctrl.getWorker(uid))
}

func TestToCoreProbe(t *testing.T) {
	dm := &enterprisev1.DeviceManager{
		Metadata: &metav1.Metadata{
			Uid:  "dm-uid",
			Name: "dm",
		},
		Spec: &enterprisev1.DeviceManager_Spec{
			Condition: &corev1.Condition{
				Type: &corev1.Condition_MatchAny{
					MatchAny: true,
				},
			},
		},
	}

	assert.Nil(t, toCoreProbe(dm, nil))
	assert.Nil(t, toCoreProbe(dm, &devicemgrcommon.Probe{ID: "probe", OSType: corev1.Device_Status_LINUX}))
	assert.Nil(t, toCoreProbe(dm, &devicemgrcommon.Probe{
		OSType:   corev1.Device_Status_LINUX,
		ReadFile: &devicemgrcommon.ReadFile{Path: "/etc/machine-id"},
	}))
	assert.Nil(t, toCoreProbe(dm, &devicemgrcommon.Probe{
		ID:       "no-os",
		ReadFile: &devicemgrcommon.ReadFile{Path: "/etc/machine-id"},
	}), "a Probe without an OSType must not be published")

	{
		ret := toCoreProbe(dm, &devicemgrcommon.Probe{
			ID:               "command",
			OSType:           corev1.Device_Status_LINUX,
			RequireElevation: true,
			RunCommand: &devicemgrcommon.RunCommand{
				Command:        "/usr/bin/tool",
				Args:           []string{"--id"},
				TimeoutSeconds: 5,
				MaxOutputBytes: 1024,
			},
		})
		assert.Equal(t, "dm.command", ret.Id)
		assert.Equal(t, "dm-uid", ret.OwnerRef.Uid)
		assert.Equal(t, corev1.Device_Status_LINUX, ret.OsType)
		assert.True(t, ret.RequireElevation)
		assert.True(t, ret.Condition.GetMatchAny())
		assert.Equal(t, "/usr/bin/tool", ret.GetRunCommand().Command)
		assert.Equal(t, []string{"--id"}, ret.GetRunCommand().Args)
		assert.Equal(t, uint32(5), ret.GetRunCommand().TimeoutSeconds)
		assert.Equal(t, uint32(1024), ret.GetRunCommand().MaxOutputBytes)
	}

	{
		ret := toCoreProbe(dm, &devicemgrcommon.Probe{
			ID:       "file",
			OSType:   corev1.Device_Status_LINUX,
			ReadFile: &devicemgrcommon.ReadFile{Path: "/etc/machine-id", MaxBytes: 64},
		})
		assert.Equal(t, corev1.Device_Status_LINUX, ret.OsType)
		assert.Equal(t, "/etc/machine-id", ret.GetReadFile().Path)
		assert.Equal(t, uint32(64), ret.GetReadFile().MaxBytes)
	}

	{
		ret := toCoreProbe(dm, &devicemgrcommon.Probe{
			ID:           "registry",
			OSType:       corev1.Device_Status_WINDOWS,
			ReadRegistry: &devicemgrcommon.ReadRegistry{Key: `HKLM\SOFTWARE\Vendor`, Name: "ID"},
		})
		assert.Equal(t, `HKLM\SOFTWARE\Vendor`, ret.GetReadRegistry().Key)
		assert.Equal(t, "ID", ret.GetReadRegistry().Name)
	}

	{
		ret := toCoreProbe(dm, &devicemgrcommon.Probe{
			ID:     "platform",
			OSType: corev1.Device_Status_MAC,
			PlatformIdentifier: &devicemgrcommon.PlatformIdentifier{
				Kind: corev1.ClusterConfig_Status_Device_Probe_PlatformIdentifier_HARDWARE_UUID,
			},
		})
		assert.Equal(t, corev1.ClusterConfig_Status_Device_Probe_PlatformIdentifier_HARDWARE_UUID,
			ret.GetPlatformIdentifier().Kind)
	}
}

func TestGetStatusType(t *testing.T) {
	for _, tc := range []struct {
		spec *enterprisev1.DeviceManager_Spec
		typ  enterprisev1.DeviceManager_Status_Type
	}{
		{&enterprisev1.DeviceManager_Spec{}, enterprisev1.DeviceManager_Status_TYPE_UNKNOWN},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_CrowdStrike_{
			CrowdStrike: &enterprisev1.DeviceManager_Spec_CrowdStrike{},
		}}, enterprisev1.DeviceManager_Status_CROWDSTRIKE},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_SentinelOne_{
			SentinelOne: &enterprisev1.DeviceManager_Spec_SentinelOne{},
		}}, enterprisev1.DeviceManager_Status_SENTINELONE},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_MicrosoftIntune_{
			MicrosoftIntune: &enterprisev1.DeviceManager_Spec_MicrosoftIntune{},
		}}, enterprisev1.DeviceManager_Status_MICROSOFT_INTUNE},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_Jamf_{
			Jamf: &enterprisev1.DeviceManager_Spec_Jamf{},
		}}, enterprisev1.DeviceManager_Status_JAMF_PRO},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_OnePassword_{
			OnePassword: &enterprisev1.DeviceManager_Spec_OnePassword{},
		}}, enterprisev1.DeviceManager_Status_ONEPASSWORD},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_FleetDM_{
			FleetDM: &enterprisev1.DeviceManager_Spec_FleetDM{},
		}}, enterprisev1.DeviceManager_Status_FLEETDM},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_Huntress_{
			Huntress: &enterprisev1.DeviceManager_Spec_Huntress{},
		}}, enterprisev1.DeviceManager_Status_HUNTRESS},
		{&enterprisev1.DeviceManager_Spec{Type: &enterprisev1.DeviceManager_Spec_Iru_{
			Iru: &enterprisev1.DeviceManager_Spec_Iru{},
		}}, enterprisev1.DeviceManager_Status_IRU},
	} {
		assert.Equal(t, tc.typ, getStatusType(&enterprisev1.DeviceManager{Spec: tc.spec}))
	}
}

func TestPollOptions(t *testing.T) {
	dm := &enterprisev1.DeviceManager{
		Spec: &enterprisev1.DeviceManager_Spec{},
	}
	assert.Equal(t, defaultPollInterval, pollInterval(dm))
	assert.Equal(t, defaultPollTimeout, pollTimeout(dm))

	dm.Spec.Polling = &enterprisev1.DeviceManager_Spec_Polling{
		Interval: &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 5}},
		Timeout:  &metav1.Duration{Type: &metav1.Duration_Seconds{Seconds: 45}},
	}
	assert.Equal(t, minPollInterval, pollInterval(dm))
	assert.Equal(t, 45*time.Second, pollTimeout(dm))
}

type stoppingTestManager struct {
	tstManager
	started chan struct{}
	closed  atomic.Int32
}

func (m *stoppingTestManager) Collect(ctx context.Context) (*devicemgrcommon.Fleet, error) {
	close(m.started)
	<-ctx.Done()
	return nil, ctx.Err()
}
func (m *stoppingTestManager) Close() error { m.closed.Add(1); return nil }

func TestWorkerStopCancelsCollectionAndClosesProvider(t *testing.T) {
	env := newTstEnv(t)
	dm := env.createDeviceManager(t, "unused")
	manager := &stoppingTestManager{started: make(chan struct{})}
	w := newWorker(env.ctx, env.octeliumC, env.registry, env.nudger, dm, manager, "version")
	w.interval = time.Hour
	go w.run()
	t.Cleanup(func() { w.cancel(); <-w.done })
	select {
	case <-manager.started:
	case <-time.After(2 * time.Second):
		t.Fatal("collection did not start")
	}
	done := make(chan struct{})
	go func() { defer close(done); w.stop() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop")
	}
	assert.EqualValues(t, 1, manager.closed.Load())
}

type failingResetter struct{ err error }

func (r *failingResetter) ResetBindingsForOwner(context.Context, string) error { return r.err }

func TestDeviceManagerDeletionReturnsResetFailure(t *testing.T) {
	env := newTstEnv(t)
	dm := env.createDeviceManager(t, "unused")
	env.registry.SetOwner(devicemgrcommon.NewPendingOwner(dm))
	failure := errors.New("binding reset unavailable")
	env.ctrl.resetter = &failingResetter{err: failure}
	_, err := env.octeliumC.EnterpriseC().DeleteDeviceManager(env.ctx, &rmetav1.DeleteOptions{Uid: dm.Metadata.Uid})
	require.NoError(t, err)
	assert.ErrorIs(t, env.ctrl.OnDelete(env.ctx, dm), failure)
	_, exists := env.registry.GetOwner(dm.Metadata.Uid)
	assert.False(t, exists)
	env.ctrl.resetter = &failingResetter{}
	require.NoError(t, env.ctrl.OnDelete(env.ctx, dm))
}

type tstListEnterpriseClient struct {
	renterprisev1.ResourceServiceClient
	isEmptyList bool
	onGetSecret func()
}

func (c *tstListEnterpriseClient) ListDeviceManager(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*enterprisev1.DeviceManagerList, error) {
	if c.isEmptyList {
		return &enterprisev1.DeviceManagerList{}, nil
	}
	return c.ResourceServiceClient.ListDeviceManager(ctx, req, opts...)
}

func (c *tstListEnterpriseClient) GetSecret(ctx context.Context,
	req *rmetav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.Secret, error) {
	if c.onGetSecret != nil {
		c.onGetSecret()
	}
	return c.ResourceServiceClient.GetSecret(ctx, req, opts...)
}

type tstListClient struct {
	octeliumc.ClientInterface
	enterpriseC *tstListEnterpriseClient
	coreC       *tstStatusCoreClient
}

func (c *tstListClient) EnterpriseC() renterprisev1.ResourceServiceClient {
	return c.enterpriseC
}

func (c *tstListClient) CoreC() rcorev1.ResourceServiceClient {
	return c.coreC
}

func newTstListClient(env *tstEnv) *tstListClient {
	ret := &tstListClient{
		ClientInterface: env.octeliumC,
		enterpriseC: &tstListEnterpriseClient{
			ResourceServiceClient: env.octeliumC.EnterpriseC(),
		},
		coreC: &tstStatusCoreClient{
			ResourceServiceClient: env.octeliumC.CoreC(),
		},
	}
	env.ctrl.octeliumC = ret
	return ret
}

func TestResyncKeepsUnlistedDeviceManager(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	env.createSecret(t, secretName)
	dm := env.createDeviceManager(t, secretName)
	uid := dm.Metadata.Uid

	client := newTstListClient(env)
	require.NoError(t, env.ctrl.Resync(env.ctx))
	w := env.ctrl.getWorker(uid)
	require.NotNil(t, w)

	client.enterpriseC.isEmptyList = true
	require.NoError(t, env.ctrl.Resync(env.ctx))
	assert.True(t, w == env.ctrl.getWorker(uid))
	assert.Empty(t, env.resetter.getUIDs(), "a DeviceManager that still exists must keep its Bindings")
	assert.Len(t, env.getProbeIDs(t), 3)

	_, err := env.octeliumC.EnterpriseC().DeleteDeviceManager(env.ctx, &rmetav1.DeleteOptions{Uid: uid})
	require.NoError(t, err)
	require.NoError(t, env.ctrl.Resync(env.ctx))
	assert.Nil(t, env.ctrl.getWorker(uid))
	assert.Equal(t, []string{uid}, env.resetter.getUIDs())
	assert.Empty(t, env.getProbeIDs(t))
}

func TestResyncLoadsAllDeviceManagers(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	env.createSecret(t, secretName)
	for range 3 {
		env.createDeviceManager(t, secretName)
	}

	client := newTstListClient(env)

	var registered []int
	client.enterpriseC.onGetSecret = func() {
		registered = append(registered, len(env.registry.ListOwners()))
	}

	require.NoError(t, env.ctrl.Resync(env.ctx))
	require.NotEmpty(t, registered)
	for _, count := range registered {
		assert.Equal(t, 3, count, "every DeviceManager must be registered before the first one is built")
	}
	assert.Equal(t, 1, client.coreC.updateCalls, "the probes of all the DeviceManagers must be published at once")
	assert.Len(t, env.getProbeIDs(t), 9)
}

func TestUpdateSpecKeepsInventory(t *testing.T) {
	env := newTstEnv(t)

	secretName := utilrand.GetRandomStringCanonical(8)
	env.createSecret(t, secretName)
	dm := env.createDeviceManager(t, secretName)
	uid := dm.Metadata.Uid

	fleet := devicemgrcommon.NewFleet([]*devicemgrcommon.Entry{{ExternalID: "id-1"}})
	collectedAt := time.Now().Add(-10 * time.Minute)
	env.registry.SetOwner(devicemgrcommon.NewOwner(&tstManager{}, dm, fleet, collectedAt, time.Hour))

	getOwner := func(fn func(spec *enterprisev1.DeviceManager_Spec)) *devicemgrcommon.Owner {
		updated, old := env.updateSpec(t, dm, fn)
		require.NoError(t, env.ctrl.OnUpdate(env.ctx, updated, old))
		owner, ok := env.registry.GetOwner(uid)
		require.True(t, ok)
		return owner
	}

	owner := getOwner(func(spec *enterprisev1.DeviceManager_Spec) {
		spec.Polling = &enterprisev1.DeviceManager_Spec_Polling{
			StaleAfter: &metav1.Duration{Type: &metav1.Duration_Minutes{Minutes: 30}},
		}
		spec.Linking = &enterprisev1.DeviceManager_Spec_Linking{
			VerificationInterval: &metav1.Duration{Type: &metav1.Duration_Hours{Hours: 1}},
		}
	})
	assert.True(t, owner.Fleet == fleet, "the inventory must not be dropped by a change that does not affect it")
	assert.True(t, owner.CollectedAt.Equal(collectedAt))
	assert.WithinDuration(t, collectedAt.Add(30*time.Minute), owner.ExpiresAt, time.Second)
	assert.NotNil(t, owner.DM.Spec.Linking)

	owner = getOwner(func(spec *enterprisev1.DeviceManager_Spec) {
		spec.GetFleetDM().BaseURL = "https://127.0.0.1:2"
	})
	assert.Nil(t, owner.Fleet)
	assert.False(t, owner.Fresh(time.Now()))
}

func TestWorkerRetryAfter(t *testing.T) {
	env := newTstEnv(t)

	dm := env.createDeviceManager(t, utilrand.GetRandomStringCanonical(8))
	mgr := &tstManager{
		err: errors.Wrap(&devicemgrcommon.RetryAfterError{Delay: 20 * time.Minute, StatusCode: 429}, "Could not list hosts"),
	}
	w := newWorker(env.ctx, env.octeliumC, env.registry, env.nudger, dm, mgr, "")

	assert.Equal(t, 20*time.Minute, w.poll())
	assert.Equal(t, enterprisev1.DeviceManager_Status_ERROR, env.getDeviceManager(t, dm).Status.State)

	mgr.err = errors.New("collection error")
	assert.Zero(t, w.poll())

	mgr.err = nil
	mgr.fleet = devicemgrcommon.NewFleet(nil)
	assert.Zero(t, w.poll())

	for _, tc := range []struct {
		interval   time.Duration
		elapsed    time.Duration
		retryAfter time.Duration
		expected   time.Duration
	}{
		{5 * time.Minute, 0, 0, 5 * time.Minute},
		{5 * time.Minute, time.Minute, 0, 4 * time.Minute},
		{5 * time.Minute, 10 * time.Minute, 0, minPollInterval},
		{5 * time.Minute, time.Minute, 20 * time.Minute, 20 * time.Minute},
		{5 * time.Minute, time.Minute, time.Second, 4 * time.Minute},
	} {
		w.interval = tc.interval
		assert.Equal(t, tc.expected, w.getPollDelay(tc.elapsed, tc.retryAfter))
	}
}

func TestWorkerSetStatusReplacedSpec(t *testing.T) {
	env := newTstEnv(t)

	dm := env.createDeviceManager(t, utilrand.GetRandomStringCanonical(8))
	w := newWorker(env.ctx, env.octeliumC, env.registry, env.nudger, dm,
		&tstManager{err: errors.New("previous credentials")}, "")

	env.updateSpec(t, dm, func(spec *enterprisev1.DeviceManager_Spec) {
		spec.GetFleetDM().BaseURL = "https://127.0.0.1:2"
	})
	w.poll()

	cur := env.getDeviceManager(t, dm)
	assert.Equal(t, enterprisev1.DeviceManager_Status_STATE_UNKNOWN, cur.Status.State)
	assert.Empty(t, cur.Status.Collection.GetLastError(), "a replaced worker must not set the status of the new spec")
}
