// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package suite

import (
	"context"
	"slices"
	"testing"
	"time"

	eeharness "github.com/octelium/octelium-ee/cluster/e2e/harness"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/visibilityv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vcorev1"
	"github.com/octelium/octelium/apis/main/visibilityv1/venterprisev1"
	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/octelium/octelium/cluster/e2e/suite"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	k8scorev1 "k8s.io/api/core/v1"
)

func phaseNames(phases []suite.Phase) []string {
	var ret []string
	for _, p := range phases {
		ret = append(ret, p.Name)
	}
	return ret
}

func TestAllSelectsTheSuite(t *testing.T) {
	multiRegion := phaseNames(MultiRegionPhases())
	require.NotEmpty(t, multiRegion)

	for _, tc := range []struct {
		val  string
		want []string
	}{
		{val: "", want: phaseNames(Enterprise())},
		{val: SuiteEnterprise, want: phaseNames(Enterprise())},
		{val: "unknown", want: phaseNames(Enterprise())},
		{val: SuiteAll, want: phaseNames(withCore())},
		{val: "ALL", want: phaseNames(withCore())},
		{val: SuiteSecretStores, want: phaseNames(SecretStores())},
		{val: " Secret-Stores ", want: phaseNames(SecretStores())},
		{val: SuiteMultiRegion, want: phaseNames(MultiRegion())},
		{val: " Multi-Region ", want: phaseNames(MultiRegion())},
		{val: SuiteReleaseUpgrade, want: phaseNames(ReleaseUpgrade())},
		{val: SuiteInstallRecovery, want: phaseNames(InstallRecovery())},
	} {
		t.Run(tc.val, func(t *testing.T) {
			t.Setenv(EnvSuite, tc.val)
			assert.Equal(t, tc.want, phaseNames(All()))
		})
	}
}

func TestAllIgnoresTheCoreSuiteEnv(t *testing.T) {
	require.NotEqual(t, harness.SuiteEnv, EnvSuite)

	for _, val := range []string{harness.SuiteBase, SuiteAll, SuiteMultiRegion} {
		t.Run(val, func(t *testing.T) {
			t.Setenv(EnvSuite, "")
			t.Setenv(harness.SuiteEnv, val)
			assert.Equal(t, phaseNames(Enterprise()), phaseNames(All()))
		})
	}
}

func TestSecretStorePhases(t *testing.T) {
	secretStores := phaseNames(SecretStorePhases())

	assert.Equal(t, []string{
		"SecretStoreAzureKeyVault",
		"SecretStoreAzureKeyVaultKeyRotation",
		"SecretStoreAzureKeyVaultKeyMove",
		"SecretStoreAzureKeyVaultFailure",
		"SecretStoreAWSKMS",
		"SecretStoreAWSKMSAliasRotation",
		"SecretStoreAWSKMSKeyMove",
		"SecretStoreAWSKMSFailure",
		"SecretStoreGCPKMS",
		"SecretStoreGCPKMSKeyRotation",
		"SecretStoreGCPKMSKeyMove",
		"SecretStoreGCPKMSFailure",
	}, secretStores)

	got := phaseNames(SecretStores())
	assert.Equal(t, []string{"ClusterReady", ReadyPhase().Name}, got[:2])
	assert.Equal(t, secretStores, got[2:])
	require.NoError(t, suite.Validate(SecretStores()))

	for _, phases := range [][]suite.Phase{Enterprise(), MultiRegion(), ClusterManager(), ReleaseUpgrade(), InstallRecovery()} {
		for _, name := range secretStores {
			assert.False(t, slices.Contains(phaseNames(phases), name), name)
		}
	}
}

func TestEnterpriseKeepsVaultAndSecretCoverage(t *testing.T) {
	enterprise := phaseNames(Enterprise())
	for _, name := range []string{
		"EnterpriseSecretAPI",
		"SecretDurability",
		"SecretLiveRotation",
		"SecretConcurrentUpdates",
		"SecretStoreVault",
		"SecretStoreVaultFailure",
		"SecretStoreVaultKeyRotation",
		"SecretStoreVaultKeyMove",
		"SecretConsumersAfterRotation",
		"SecretConsumerIsolation",
	} {
		assert.True(t, slices.Contains(enterprise, name), name)
	}
	require.NoError(t, suite.Validate(Enterprise()))
}

func TestAllKeepsSecretStoreCoverage(t *testing.T) {
	for _, skipApply := range []string{"", "true"} {
		t.Run(skipApply, func(t *testing.T) {
			t.Setenv(EnvSkipApply, skipApply)
			phases := withCore()
			require.NoError(t, suite.Validate(phases))
			all := phaseNames(phases)
			start := slices.Index(all, "SecretStoreVaultKeyMove")
			require.NotEqual(t, -1, start)
			start++
			secretStores := phaseNames(SecretStorePhases())
			require.Greater(t, len(all), start+len(secretStores))
			assert.Equal(t, secretStores, all[start:start+len(secretStores)])
			assert.Equal(t, "SecretConsumersAfterRotation", all[start+len(secretStores)])
		})
	}
}

func TestMultiRegionPhases(t *testing.T) {
	multiRegion := phaseNames(MultiRegionPhases())

	assert.Equal(t, []string{
		"MultiRegionJoin",
		"MultiRegionComponents",
		"MultiRegionTelemetry",
		"MultiRegionService",
		"MultiRegionUpgrade",
	}, multiRegion)

	got := phaseNames(MultiRegion())
	assert.Equal(t, []string{"ClusterReady", ReadyPhase().Name}, got[:2])
	assert.Equal(t, multiRegion, got[2:])

	for _, phases := range [][]suite.Phase{Enterprise(), withCore()} {
		for _, name := range multiRegion {
			assert.False(t, slices.Contains(phaseNames(phases), name), name)
		}
	}

	for _, p := range MultiRegion() {
		assert.NotNil(t, p.Run, p.Name)
	}
}

func TestClusterManagerPhases(t *testing.T) {
	clusterManager := phaseNames(ClusterManagerPhases())

	assert.Equal(t, []string{
		"ClusterManagerRestartDuringJoin",
		"ClusterManagerJobRetry",
		"ClusterManagerRestartDuringUpgrade",
	}, clusterManager)

	got := phaseNames(ClusterManager())
	assert.Equal(t, []string{"ClusterReady", ReadyPhase().Name}, got[:2])
	assert.Equal(t, clusterManager, got[2:])

	for _, phases := range [][]suite.Phase{Enterprise(), withCore(), MultiRegion()} {
		for _, name := range clusterManager {
			assert.False(t, slices.Contains(phaseNames(phases), name), name)
		}
	}

	for _, p := range ClusterManager() {
		assert.NotNil(t, p.Run, p.Name)
	}

	t.Setenv(EnvSuite, SuiteClusterManager)
	assert.Equal(t, phaseNames(ClusterManager()), phaseNames(All()))
}

func TestReleaseUpgradePhases(t *testing.T) {
	releaseUpgrade := phaseNames(ReleaseUpgradePhases())

	assert.Equal(t, []string{
		"ReleaseUpgradeSource",
		"MultiRegionJoin",
		"ReleaseUpgradeClusterConfigApply",
		"ReleaseUpgrade",
		"MultiRegionComponents",
		"MultiRegionService",
	}, releaseUpgrade)

	got := phaseNames(ReleaseUpgrade())
	assert.Equal(t, []string{"ClusterReady", ReadyPhase().Name}, got[:2])
	assert.Equal(t, releaseUpgrade, got[2:])

	for _, phases := range [][]suite.Phase{Enterprise(), withCore(), MultiRegion(), ClusterManager(), InstallRecovery()} {
		for _, name := range []string{"ReleaseUpgradeSource", "ReleaseUpgradeClusterConfigApply", "ReleaseUpgrade"} {
			assert.False(t, slices.Contains(phaseNames(phases), name), name)
		}
	}

	for _, p := range ReleaseUpgrade() {
		assert.NotNil(t, p.Run, p.Name)
	}
	require.NoError(t, suite.Validate(ReleaseUpgrade()))

	t.Setenv(EnvSuite, SuiteReleaseUpgrade)
	assert.Equal(t, phaseNames(ReleaseUpgrade()), phaseNames(All()))
}

func TestInstallRecoveryPhases(t *testing.T) {
	installRecovery := phaseNames(InstallRecoveryPhases())

	assert.Equal(t, []string{"InstallRecoveryRetries", "ClusterUpgrade"}, installRecovery)

	got := phaseNames(InstallRecovery())
	assert.Equal(t, []string{"ClusterReady", ReadyPhase().Name}, got[:2])
	assert.Equal(t, installRecovery, got[2:])

	for _, phases := range [][]suite.Phase{Enterprise(), withCore(), MultiRegion(), ClusterManager(), ReleaseUpgrade()} {
		assert.False(t, slices.Contains(phaseNames(phases), "InstallRecoveryRetries"))
	}

	for _, p := range InstallRecovery() {
		assert.NotNil(t, p.Run, p.Name)
	}
	require.NoError(t, suite.Validate(InstallRecovery()))

	t.Setenv(EnvSuite, SuiteInstallRecovery)
	assert.Equal(t, phaseNames(InstallRecovery()), phaseNames(All()))
}

func TestHasImageVersion(t *testing.T) {
	dep := &appsv1.Deployment{
		Spec: appsv1.DeploymentSpec{
			Template: k8scorev1.PodTemplateSpec{
				Spec: k8scorev1.PodSpec{
					Containers: []k8scorev1.Container{{Image: "ghcr.io/octelium/octelium-nocturne:main"}},
				},
			},
		},
	}

	assert.True(t, hasImageVersion(dep, "main"))
	assert.False(t, hasImageVersion(dep, "0.49.0"))
	assert.False(t, hasImageVersion(&appsv1.Deployment{}, "main"))
}

func TestGetGenesisContainers(t *testing.T) {
	newJob := func(name string, conditionType batchv1.JobConditionType) batchv1.Job {
		return batchv1.Job{
			Spec: batchv1.JobSpec{
				Template: k8scorev1.PodTemplateSpec{
					Spec: k8scorev1.PodSpec{Containers: []k8scorev1.Container{{Name: name}}},
				},
			},
			Status: batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{Type: conditionType, Status: k8scorev1.ConditionTrue}},
			},
		}
	}

	assert.Equal(t, []string{"octelium-genesis", "cordium-genesis"}, getGenesisContainers([]batchv1.Job{
		newJob("octelium-genesis", batchv1.JobComplete),
		newJob("octeliumee-genesis", batchv1.JobFailed),
		newJob("cordium-genesis", batchv1.JobComplete),
	}))
	assert.Empty(t, getGenesisContainers(nil))
}

type secretStoreSynchronizationClient struct {
	enterprisev1.MainServiceClient
	t        *testing.T
	ss       *enterprisev1.SecretStore
	requests int
	calls    int
}

func (c *secretStoreSynchronizationClient) SynchronizeSecretStore(ctx context.Context,
	req *enterprisev1.SynchronizeSecretStoreRequest, opts ...grpc.CallOption) (*enterprisev1.SynchronizeSecretStoreResponse, error) {
	require.Nil(c.t, ctx.Err())
	deadline, ok := ctx.Deadline()
	require.True(c.t, ok)
	assert.True(c.t, time.Until(deadline) <= 30*time.Second)
	assert.Equal(c.t, c.ss.Metadata.Uid, req.GetSecretStoreRef().GetUid())
	c.requests++
	return &enterprisev1.SynchronizeSecretStoreResponse{}, nil
}

func (c *secretStoreSynchronizationClient) GetSecretStore(ctx context.Context,
	req *metav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.SecretStore, error) {
	require.Nil(c.t, ctx.Err())
	_, ok := ctx.Deadline()
	require.True(c.t, ok)
	require.Equal(c.t, 1, c.requests)
	assert.Equal(c.t, c.ss.Metadata.Uid, req.Uid)
	c.calls++
	ret := pbutils.Clone(c.ss).(*enterprisev1.SecretStore)
	if c.calls > 1 {
		ret.Status.Synchronization.CreatedAt = timestamppb.New(
			c.ss.Status.Synchronization.CreatedAt.AsTime().Add(time.Second))
		ret.Status.Synchronization.CompletedAt = pbutils.Now()
	}
	return ret, nil
}

func TestSynchronizeSecretStoreDuringCleanup(t *testing.T) {
	h := eeharness.Wrap(&harness.H{})
	c := &secretStoreSynchronizationClient{
		t: t,
		ss: &enterprisev1.SecretStore{
			Metadata: &metav1.Metadata{Uid: "default-store", Name: "default"},
			Status: &enterprisev1.SecretStore_Status{
				Type:  enterprisev1.SecretStore_Status_KUBERNETES,
				State: enterprisev1.SecretStore_Status_OK,
				Synchronization: &enterprisev1.SecretStore_Status_Synchronization{
					State:       enterprisev1.SecretStore_Status_Synchronization_SUCCESS,
					CreatedAt:   timestamppb.New(time.Now().Add(-time.Minute)),
					CompletedAt: pbutils.Now(),
				},
			},
		},
	}

	t.Run("Restore", func(t *testing.T) {
		t.Cleanup(func() {
			require.NotNil(t, t.Context().Err())
			synchronizeSecretStore(t, h, c, c.ss)
		})
	})
	assert.Equal(t, 1, c.requests)
	assert.Equal(t, 2, c.calls)
}

type clusterSummaryClient struct {
	visibilityv1.ClusterServiceClient
	t           *testing.T
	users       []*corev1.User
	secrets     []*enterprisev1.Secret
	unavailable visibilityv1.GetClusterSummaryRequest_Kind
	err         error
}

func (c *clusterSummaryClient) GetClusterSummary(ctx context.Context,
	req *visibilityv1.GetClusterSummaryRequest, opts ...grpc.CallOption) (*visibilityv1.GetClusterSummaryResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.err != nil {
		return nil, c.err
	}
	assert.Equal(c.t, []visibilityv1.GetClusterSummaryRequest_Kind{
		visibilityv1.GetClusterSummaryRequest_CORE_USER,
		visibilityv1.GetClusterSummaryRequest_ENTERPRISE_SECRET,
	}, req.Kinds)
	inWindow := func(metadata *metav1.Metadata) bool {
		createdAt := metadata.CreatedAt.AsTime().Truncate(time.Microsecond)
		return (req.GetCommon().GetFrom() == nil || !createdAt.Before(req.Common.From.AsTime())) &&
			(req.GetCommon().GetTo() == nil || !createdAt.After(req.Common.To.AsTime()))
	}
	users := &vcorev1.GetUserSummaryResponse{}
	for _, usr := range c.users {
		if inWindow(usr.Metadata) {
			users.TotalNumber++
			if usr.Spec.GetType() == corev1.User_Spec_WORKLOAD {
				users.TotalWorkload++
			}
		}
	}
	secrets := &venterprisev1.GetSecretSummaryResponse{}
	for _, sec := range c.secrets {
		if inWindow(sec.Metadata) {
			secrets.TotalNumber++
		}
	}
	ret := &visibilityv1.GetClusterSummaryResponse{
		Core:       &visibilityv1.GetClusterSummaryResponse_Core{User: users},
		Enterprise: &visibilityv1.GetClusterSummaryResponse_Enterprise{Secret: secrets},
	}
	if c.unavailable != visibilityv1.GetClusterSummaryRequest_KIND_UNSET {
		ret.Unavailables = []*visibilityv1.GetClusterSummaryResponse_Unavailable{{Kind: c.unavailable}}
	}
	return ret, nil
}

func TestClusterSummaryResources(t *testing.T) {
	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 123456789, time.UTC)
	usr := &corev1.User{
		Metadata: &metav1.Metadata{CreatedAt: timestamppb.New(createdAt)},
		Spec:     &corev1.User_Spec{Type: corev1.User_Spec_WORKLOAD},
	}
	sec := &enterprisev1.Secret{
		Metadata: &metav1.Metadata{CreatedAt: timestamppb.New(createdAt.Add(time.Millisecond))},
	}
	for _, name := range []string{"EarlierResourcesRemain", "EarlierResourcesAreDeleted"} {
		t.Run(name, func(t *testing.T) {
			oldMetadata := &metav1.Metadata{CreatedAt: timestamppb.New(createdAt.Add(-time.Minute))}
			c := &clusterSummaryClient{
				t: t,
				users: []*corev1.User{
					{Metadata: oldMetadata, Spec: usr.Spec},
					{Metadata: oldMetadata, Spec: usr.Spec},
				},
				secrets: []*enterprisev1.Secret{{Metadata: oldMetadata}, {Metadata: oldMetadata}},
			}
			require.Error(t, clusterSummaryResources(t.Context(), c, usr, sec))
			if name == "EarlierResourcesAreDeleted" {
				c.users = nil
				c.secrets = nil
			}
			c.users = append(c.users, usr)
			c.secrets = append(c.secrets, sec)
			require.NoError(t, clusterSummaryResources(t.Context(), c, usr, sec))
		})
	}
	for _, tc := range []struct {
		name        string
		users       []*corev1.User
		secrets     []*enterprisev1.Secret
		unavailable visibilityv1.GetClusterSummaryRequest_Kind
		err         error
	}{
		{name: "UserNotMirrored", secrets: []*enterprisev1.Secret{sec}},
		{name: "SecretNotMirrored", users: []*corev1.User{usr}},
		{name: "UserIsHuman", users: []*corev1.User{{Metadata: usr.Metadata,
			Spec: &corev1.User_Spec{Type: corev1.User_Spec_HUMAN}}}, secrets: []*enterprisev1.Secret{sec}},
		{name: "UserUnavailable", users: []*corev1.User{usr}, secrets: []*enterprisev1.Secret{sec},
			unavailable: visibilityv1.GetClusterSummaryRequest_CORE_USER},
		{name: "SecretUnavailable", users: []*corev1.User{usr}, secrets: []*enterprisev1.Secret{sec},
			unavailable: visibilityv1.GetClusterSummaryRequest_ENTERPRISE_SECRET},
		{name: "RPCError", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &clusterSummaryClient{
				t: t, users: tc.users, secrets: tc.secrets, unavailable: tc.unavailable, err: tc.err,
			}
			err := clusterSummaryResources(t.Context(), c, usr, sec)
			require.Error(t, err)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
			}
		})
	}
	t.Run("ContextCancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, clusterSummaryResources(ctx, &clusterSummaryClient{t: t}, usr, sec), context.Canceled)
	})
}
