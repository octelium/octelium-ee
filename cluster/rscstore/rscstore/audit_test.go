// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package rscstore

import (
	"context"
	"database/sql"
	"net"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/auditutils"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
)

type auditCaptureServer struct {
	plogotlp.UnimplementedGRPCServer
	itemCh chan *enterprisev1.AuditLog
}

func (s *auditCaptureServer) Export(ctx context.Context, req plogotlp.ExportRequest) (plogotlp.ExportResponse, error) {
	logs := req.Logs()
	for i := range logs.ResourceLogs().Len() {
		scopeLogs := logs.ResourceLogs().At(i).ScopeLogs()
		for j := range scopeLogs.Len() {
			records := scopeLogs.At(j).LogRecords()
			for k := range records.Len() {
				ret := &enterprisev1.AuditLog{}
				if err := pbutils.UnmarshalFromMap(records.At(k).Body().Map().AsRaw(), ret); err != nil {
					return plogotlp.NewExportResponse(), err
				}

				select {
				case s.itemCh <- ret:
				case <-ctx.Done():
					return plogotlp.NewExportResponse(), ctx.Err()
				}
			}
		}
	}

	return plogotlp.NewExportResponse(), nil
}

func setAuditCaptureClient(t *testing.T, env *rscStoreTestEnv) *auditCaptureServer {
	t.Helper()

	listener := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	capture := &auditCaptureServer{
		itemCh: make(chan *enterprisev1.AuditLog, 10),
	}
	plogotlp.RegisterGRPCServer(grpcSrv, capture)

	go func() {
		_ = grpcSrv.Serve(listener)
	}()

	conn, err := grpc.NewClient("passthrough:///rscstore-audit-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.Dial()
		}),
	)
	assert.Nil(t, err, "%+v", err)
	if err != nil {
		grpcSrv.Stop()
		_ = listener.Close()
		return capture
	}

	env.srv.client = plogotlp.NewGRPCClient(conn)

	t.Cleanup(func() {
		assert.Nil(t, conn.Close())
		grpcSrv.Stop()
		assert.Nil(t, listener.Close())
	})

	return capture
}

func exportAuditLog(env *rscStoreTestEnv, rsc, oldRsc umetav1.ResourceObjectI) error {
	if err := env.srv.updateClusterConfig(env.ctx, rsc, oldRsc); err != nil {
		return err
	}

	return auditutils.ExportAuditLogs(env.ctx, env.srv.getAuditExportOpts())
}

func countPendingAuditLogs(t *testing.T, env *rscStoreTestEnv) int {
	t.Helper()

	var ret int
	require.NoError(t, env.srv.db.QueryRow(`SELECT COUNT(*) FROM pending_audit_log`).Scan(&ret))
	return ret
}

func newAuditActorCtx(t *testing.T, ctx context.Context, session *corev1.Session, method string) context.Context {
	t.Helper()

	refJSON, err := pbutils.MarshalJSON(umetav1.GetObjectReference(session), false)
	require.NoError(t, err)

	return metadata.AppendToOutgoingContext(ctx,
		"x-octelium-session-ref", string(refJSON),
		"x-octelium-req-path", method)
}

func insertAuditActorSession(t *testing.T, env *rscStoreTestEnv) (*corev1.Session, *metav1.ObjectReference, *metav1.ObjectReference) {
	t.Helper()

	userRef := &metav1.ObjectReference{Name: "actor-user", Uid: vutils.UUIDv4()}
	deviceRef := &metav1.ObjectReference{Name: "actor-device", Uid: vutils.UUIDv4()}
	session := &corev1.Session{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindSession,
		Metadata:   newRscStoreMetadata("actor-session", time.Now()),
		Spec:       &corev1.Session_Spec{State: corev1.Session_Spec_ACTIVE},
		Status: &corev1.Session_Status{
			Type:      corev1.Session_Status_CLIENT,
			UserRef:   userRef,
			DeviceRef: deviceRef,
		},
	}
	insertRscStoreObject(t, env, session)

	return session, userRef, deviceRef
}

func TestProcessAuditLogExportsEnrichedAuditLog(t *testing.T) {
	env := newRscStoreTestEnv(t)
	if env == nil {
		return
	}

	capture := setAuditCaptureClient(t, env)
	session, userRef, deviceRef := insertAuditActorSession(t, env)
	createdAt := time.Now().UTC().Add(-time.Minute)
	updatedAt := time.Now().UTC()

	resource := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata: &metav1.Metadata{
			Name:            "audit-target",
			Uid:             vutils.UUIDv4(),
			ResourceVersion: vutils.UUIDv7(),
			CreatedAt:       pbutils.Timestamp(createdAt),
			UpdatedAt:       pbutils.Timestamp(updatedAt),
			ActorRef:        &metav1.ObjectReference{Uid: session.Metadata.Uid},
			ActorOperation:  "octelium.api.main.core.v1.UserService/UpdateUser",
		},
		Spec:   &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
		Status: &corev1.User_Status{},
	}

	err := exportAuditLog(env, resource, nil)
	assert.Nil(t, err, "%+v", err)

	select {
	case auditLog := <-capture.itemCh:
		assert.Equal(t, resource.Metadata.Uid, auditLog.Entry.ResourceRef.Uid)
		assert.Equal(t, session.Metadata.Uid, auditLog.Entry.SessionRef.Uid)
		assert.Equal(t, userRef.Uid, auditLog.Entry.UserRef.Uid)
		assert.Equal(t, deviceRef.Uid, auditLog.Entry.DeviceRef.Uid)
		assert.Equal(t, resource.Metadata.ActorOperation, auditLog.Entry.Operation)
		assert.Equal(t, "octelium.api.main.core.v1", auditLog.Entry.Package)
		assert.Equal(t, "UserService", auditLog.Entry.Service)
		assert.Equal(t, "UpdateUser", auditLog.Entry.Method)
		assert.Equal(t, updatedAt.UnixNano(), auditLog.Metadata.CreatedAt.AsTime().UnixNano())
		assert.Equal(t, resource.Metadata.Uid, auditLog.Metadata.TargetRef.Uid)
	case <-time.After(3 * time.Second):
		assert.Fail(t, "Audit log was not exported")
	}
}

func TestProcessAuditLogMalformedOperationDoesNotPanic(t *testing.T) {
	env := newRscStoreTestEnv(t)
	if env == nil {
		return
	}

	capture := setAuditCaptureClient(t, env)
	session, _, _ := insertAuditActorSession(t, env)

	resource := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata: &metav1.Metadata{
			Name:            "malformed-operation",
			Uid:             vutils.UUIDv4(),
			ResourceVersion: vutils.UUIDv7(),
			CreatedAt:       pbutils.Now(),
			ActorRef:        &metav1.ObjectReference{Uid: session.Metadata.Uid},
			ActorOperation:  "UserService/UpdateUser",
		},
		Spec:   &corev1.User_Spec{},
		Status: &corev1.User_Status{},
	}

	var err error
	if !assert.NotPanics(t, func() {
		err = exportAuditLog(env, resource, nil)
	}) {
		return
	}
	assert.Nil(t, err, "%+v", err)

	select {
	case auditLog := <-capture.itemCh:
		assert.Equal(t, "UpdateUser", auditLog.Entry.Method)
		assert.Equal(t, resource.Metadata.ActorOperation, auditLog.Entry.Operation)
	case <-time.After(3 * time.Second):
		assert.Fail(t, "Audit log was not exported")
	}
}

func TestProcessAuditLogSkipsUserAPIResources(t *testing.T) {
	env := newRscStoreTestEnv(t)
	if env == nil {
		return
	}

	capture := setAuditCaptureClient(t, env)
	session, _, _ := insertAuditActorSession(t, env)

	resource := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata: &metav1.Metadata{
			Name:            "user-api-resource",
			Uid:             vutils.UUIDv4(),
			ResourceVersion: vutils.UUIDv7(),
			CreatedAt:       pbutils.Now(),
			ActorRef:        &metav1.ObjectReference{Uid: session.Metadata.Uid},
			ActorOperation:  "octelium.api.main.user.v1.UserService/UpdateUser",
		},
		Spec:   &corev1.User_Spec{},
		Status: &corev1.User_Status{},
	}

	err := exportAuditLog(env, resource, nil)
	assert.Nil(t, err, "%+v", err)

	select {
	case <-capture.itemCh:
		assert.Fail(t, "User API audit log must be skipped")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestProcessAuditLogMissingActorSessionStillExports(t *testing.T) {
	env := newRscStoreTestEnv(t)
	if env == nil {
		return
	}

	capture := setAuditCaptureClient(t, env)
	resource := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata: &metav1.Metadata{
			Name:            "missing-actor-session",
			Uid:             vutils.UUIDv4(),
			ResourceVersion: vutils.UUIDv7(),
			CreatedAt:       pbutils.Now(),
			ActorRef:        &metav1.ObjectReference{Uid: vutils.UUIDv4()},
			ActorOperation:  "octelium.api.main.core.v1.UserService/UpdateUser",
		},
		Spec:   &corev1.User_Spec{},
		Status: &corev1.User_Status{},
	}

	err := exportAuditLog(env, resource, nil)
	assert.Nil(t, err, "%+v", err)

	select {
	case auditLog := <-capture.itemCh:
		assert.Nil(t, auditLog.Entry.UserRef)
		assert.Nil(t, auditLog.Entry.DeviceRef)
		assert.Equal(t, resource.Metadata.ActorRef.Uid, auditLog.Entry.SessionRef.Uid)
	case <-time.After(3 * time.Second):
		assert.Fail(t, "Audit log was not exported")
	}
}

func TestProcessAuditLogGetsSessionThatIsNotStoredYet(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)
	capture := setAuditCaptureClient(t, env)

	userRef := &metav1.ObjectReference{Uid: vutils.UUIDv4(), Name: "usr"}
	sess, err := env.srv.octeliumC.CoreC().CreateSession(env.ctx, &corev1.Session{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindSession,
		Metadata:   &metav1.Metadata{Name: "sess-" + utilrand.GetRandomStringCanonical(6)},
		Spec:       &corev1.Session_Spec{State: corev1.Session_Spec_ACTIVE},
		Status:     &corev1.Session_Status{UserRef: userRef},
	})
	require.NoError(t, err)

	grp := &corev1.Group{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindGroup,
		Metadata:   newRscStoreMetadata("group", time.Now()),
		Spec:       &corev1.Group_Spec{},
		Status:     &corev1.Group_Status{},
	}
	grp.Metadata.ActorRef = umetav1.GetObjectReference(sess)
	grp.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/CreateGroup"

	require.NoError(t, env.srv.insertResource(env.ctx, grp))
	require.NoError(t, auditutils.ExportAuditLogs(env.ctx, env.srv.getAuditExportOpts()))

	require.Len(t, capture.itemCh, 1)
	itm := <-capture.itemCh
	assert.Equal(t, grp.Metadata.Uid, itm.Entry.ResourceRef.Uid)
	assert.Equal(t, userRef.Uid, itm.Entry.UserRef.GetUid())
}

func TestProcessAuditLogWithoutActorDoesNothing(t *testing.T) {
	env := newRscStoreTestEnv(t)
	if env == nil {
		return
	}

	capture := setAuditCaptureClient(t, env)

	resource := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata:   newRscStoreMetadata("no-actor", time.Now()),
		Spec:       &corev1.User_Spec{},
		Status:     &corev1.User_Status{},
	}

	err := exportAuditLog(env, resource, nil)
	assert.Nil(t, err, "%+v", err)

	select {
	case <-capture.itemCh:
		assert.Fail(t, "Audit log without actor must not be exported")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestInsertAuditLogOnlyResourcesWithActor(t *testing.T) {
	env := newRscStoreTestEnv(t)
	if env == nil {
		return
	}

	withoutActor := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata:   newRscStoreMetadata("without-actor", time.Now()),
		Spec:       &corev1.User_Spec{},
		Status:     &corev1.User_Status{},
	}
	require.NoError(t, env.srv.insertResource(env.ctx, withoutActor))
	assert.Zero(t, countPendingAuditLogs(t, env))

	withActor := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata:   newRscStoreMetadata("with-actor", time.Now()),
		Spec:       &corev1.User_Spec{},
		Status:     &corev1.User_Status{},
	}
	withActor.Metadata.ActorRef = &metav1.ObjectReference{Uid: vutils.UUIDv4()}
	require.NoError(t, env.srv.insertResource(env.ctx, withActor))
	assert.Equal(t, 1, countPendingAuditLogs(t, env))
}

type rscStoreAuditExportClient struct {
	plogotlp.GRPCClient
	export func(context.Context, plogotlp.ExportRequest) (plogotlp.ExportResponse, error)
}

func (c *rscStoreAuditExportClient) Export(ctx context.Context, req plogotlp.ExportRequest,
	opts ...grpc.CallOption) (plogotlp.ExportResponse, error) {
	return c.export(ctx, req)
}

func TestAuditQueueProcessingLifecycle(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)
	capture := setAuditCaptureClient(t, env)
	session, userRef, _ := insertAuditActorSession(t, env)
	ctx, cancel := context.WithCancel(env.ctx)
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.srv.startExportAuditLogLoop(ctx)
	}()

	var want []string
	for _, name := range []string{"first-queued-user", "second-queued-user"} {
		usr := &corev1.User{
			ApiVersion: ucorev1.APIVersion,
			Kind:       ucorev1.KindUser,
			Metadata:   newRscStoreMetadata(name, time.Now()),
			Spec:       &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
			Status:     &corev1.User_Status{},
		}
		usr.Metadata.ActorRef = &metav1.ObjectReference{Uid: session.Metadata.Uid}
		usr.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/CreateUser"
		require.NoError(t, env.srv.insertResource(ctx, usr))
		want = append(want, usr.Metadata.Uid)
	}

	var got []string
	for range want {
		select {
		case itm := <-capture.itemCh:
			got = append(got, itm.Entry.ResourceRef.Uid)
			assert.Equal(t, userRef.Uid, itm.Entry.UserRef.Uid)
			assert.Equal(t, "CreateUser", itm.Entry.Method)
		case <-time.After(3 * time.Second):
			t.Fatal("Audit queue was not drained")
		}
	}
	assert.Equal(t, want, got)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Audit loop did not stop")
	}
}

func TestAuditExportFailureAndRecovery(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)
	session, _, _ := insertAuditActorSession(t, env)
	usr := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata:   newRscStoreMetadata("audit-export-failure", time.Now()),
	}
	usr.Metadata.ActorRef = &metav1.ObjectReference{Uid: session.Metadata.Uid}
	usr.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/UpdateUser"

	wantErr := status.Error(codes.Unavailable, "collector unavailable")
	calls := 0
	env.srv.client = &rscStoreAuditExportClient{
		export: func(ctx context.Context, req plogotlp.ExportRequest) (plogotlp.ExportResponse, error) {
			calls++
			assert.Equal(t, 1, req.Logs().LogRecordCount())
			if calls == 1 {
				return plogotlp.NewExportResponse(), wantErr
			}
			return plogotlp.NewExportResponse(), nil
		},
	}
	assert.ErrorIs(t, exportAuditLog(env, usr, nil), wantErr)
	assert.Equal(t, 1, countPendingAuditLogs(t, env))
	assert.NoError(t, auditutils.ExportAuditLogs(env.ctx, env.srv.getAuditExportOpts()))
	assert.Zero(t, countPendingAuditLogs(t, env))
	assert.Equal(t, 2, calls)
}

func TestProcessAuditLogChangedPaths(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	capture := setAuditCaptureClient(t, env)
	session, _, _ := insertAuditActorSession(t, env)

	getAuditLog := func() *enterprisev1.AuditLog {
		t.Helper()
		select {
		case itm := <-capture.itemCh:
			return itm
		case <-time.After(3 * time.Second):
			t.Fatal("Audit log was not exported")
			return nil
		}
	}

	usr := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata:   newRscStoreMetadata("changed-paths-user", time.Now()),
		Spec:       &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Groups: []string{"dev"}},
		Status:     &corev1.User_Status{},
	}
	usr.Metadata.ActorRef = &metav1.ObjectReference{Uid: session.Metadata.Uid}
	usr.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/CreateUser"

	updated := proto.Clone(usr).(*corev1.User)
	updated.Metadata.LastResourceVersion = usr.Metadata.ResourceVersion
	updated.Metadata.ResourceVersion = vutils.UUIDv7()
	updated.Metadata.UpdatedAt = pbutils.Now()
	updated.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/UpdateUser"
	updated.Spec.Groups = append(updated.Spec.Groups, "admins")
	updated.Spec.Authorization = &corev1.User_Spec_Authorization{Policies: []string{"allow-all"}}

	require.NoError(t, exportAuditLog(env, usr, nil))
	assert.Empty(t, getAuditLog().Entry.ChangedPaths)

	require.NoError(t, exportAuditLog(env, updated, usr))
	auditLog := getAuditLog()
	assert.Equal(t, "UpdateUser", auditLog.Entry.Method)
	assert.Equal(t, []string{"spec.groups", "spec.authorization.policies"}, auditLog.Entry.ChangedPaths)

	sec := &corev1.Secret{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindSecret,
		Metadata:   newRscStoreMetadata("changed-paths-secret", time.Now()),
		Spec:       &corev1.Secret_Spec{},
		Data:       &corev1.Secret_Data{Type: &corev1.Secret_Data_Value{Value: "old-s3cr3t"}},
	}
	sec.Metadata.ActorRef = &metav1.ObjectReference{Uid: session.Metadata.Uid}
	sec.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/UpdateSecret"

	secUpdated := proto.Clone(sec).(*corev1.Secret)
	secUpdated.Metadata.ResourceVersion = vutils.UUIDv7()
	secUpdated.Data.Type = &corev1.Secret_Data_Value{Value: "new-s3cr3t"}

	require.NoError(t, exportAuditLog(env, secUpdated, sec))
	auditLog = getAuditLog()
	assert.Equal(t, []string{"data"}, auditLog.Entry.ChangedPaths)
	logJSON, err := pbutils.MarshalJSON(auditLog, false)
	require.NoError(t, err)
	assert.NotContains(t, string(logJSON), "s3cr3t")
}

func TestAuditLogChangedPathsFromWatch(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	capture := setAuditCaptureClient(t, env)
	session, userRef, _ := insertAuditActorSession(t, env)

	ctx, cancel := context.WithCancel(env.ctx)
	t.Cleanup(cancel)
	go env.srv.startExportAuditLogLoop(ctx)
	require.NoError(t, env.srv.setResources(ctx))

	refJSON, err := pbutils.MarshalJSON(umetav1.GetObjectReference(session), false)
	require.NoError(t, err)

	actorCtx := func(method string) context.Context {
		return metadata.AppendToOutgoingContext(ctx,
			"x-octelium-session-ref", string(refJSON),
			"x-octelium-req-path", "/octelium.api.main.core.v1.MainService/"+method)
	}

	getAuditLog := func(uid string) *enterprisev1.AuditLog {
		t.Helper()
		for {
			select {
			case itm := <-capture.itemCh:
				if itm.Entry.ResourceRef.GetUid() == uid {
					return itm
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Audit log was not exported")
				return nil
			}
		}
	}

	core := env.srv.octeliumC.CoreC()

	plcy, err := core.CreatePolicy(actorCtx("CreatePolicy"), &corev1.Policy{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindPolicy,
		Metadata:   &metav1.Metadata{Name: "audit-changed-paths-" + utilrand.GetRandomStringCanonical(6)},
		Spec: &corev1.Policy_Spec{
			Rules: []*corev1.Policy_Spec_Rule{
				{
					Effect: corev1.Policy_Spec_Rule_DENY,
					Condition: &corev1.Condition{
						Type: &corev1.Condition_Match{Match: `ctx.user.spec.type == "WORKLOAD"`},
					},
				},
			},
		},
		Status: &corev1.Policy_Status{},
	})
	require.NoError(t, err)
	uid := plcy.Metadata.Uid

	auditLog := getAuditLog(uid)
	assert.Equal(t, "CreatePolicy", auditLog.Entry.Method)
	assert.Equal(t, userRef.Uid, auditLog.Entry.UserRef.GetUid())
	assert.Empty(t, auditLog.Entry.ChangedPaths)

	plcy.Spec.Rules[0].Effect = corev1.Policy_Spec_Rule_ALLOW
	plcy, err = core.UpdatePolicy(actorCtx("UpdatePolicy"), plcy)
	require.NoError(t, err)

	auditLog = getAuditLog(uid)
	assert.Equal(t, "UpdatePolicy", auditLog.Entry.Method)
	assert.Equal(t, []string{"spec.rules"}, auditLog.Entry.ChangedPaths)

	plcy.Metadata.Description = "new description"
	plcy, err = core.UpdatePolicy(actorCtx("UpdatePolicy"), plcy)
	require.NoError(t, err)

	assert.Equal(t, []string{"metadata.description"}, getAuditLog(uid).Entry.ChangedPaths)

	plcy.Metadata.Description = ""
	_, err = core.UpdatePolicy(ctx, plcy)
	require.NoError(t, err)

	_, err = core.DeletePolicy(actorCtx("DeletePolicy"), &rmetav1.DeleteOptions{Uid: uid})
	require.NoError(t, err)

	auditLog = getAuditLog(uid)
	assert.Equal(t, "DeletePolicy", auditLog.Entry.Method)
	assert.Empty(t, auditLog.Entry.ChangedPaths)
}

func TestAuditLogRiskClusterConfigFromWatch(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	capture := setAuditCaptureClient(t, env)
	session, userRef, _ := insertAuditActorSession(t, env)

	ctx, cancel := context.WithCancel(env.ctx)
	t.Cleanup(cancel)
	go env.srv.startExportAuditLogLoop(ctx)
	require.NoError(t, env.srv.setResources(ctx))

	refJSON, err := pbutils.MarshalJSON(umetav1.GetObjectReference(session), false)
	require.NoError(t, err)

	risk := env.srv.octeliumC.RiskC()
	cfg, err := risk.GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	require.NoError(t, err)

	cfg.Spec.Scoring = &riskv1.ClusterConfig_Spec_Scoring{IsHighestOnly: true}
	cfg, err = risk.UpdateClusterConfig(ctx, cfg)
	require.NoError(t, err)

	cfg.Spec.Response = &riskv1.ClusterConfig_Spec_Response{IsDisabled: true}
	cfg, err = risk.UpdateClusterConfig(metadata.AppendToOutgoingContext(ctx,
		"x-octelium-session-ref", string(refJSON),
		"x-octelium-req-path", "/octelium.api.main.risk.v1.MainService/UpdateClusterConfig"), cfg)
	require.NoError(t, err)

	select {
	case auditLog := <-capture.itemCh:
		assert.Equal(t, uriskv1.KindClusterConfig, auditLog.Entry.ResourceRef.Kind)
		assert.Equal(t, cfg.Metadata.Uid, auditLog.Entry.ResourceRef.Uid)
		assert.Equal(t, "octelium.api.main.risk.v1", auditLog.Entry.Package)
		assert.Equal(t, "UpdateClusterConfig", auditLog.Entry.Method)
		assert.Equal(t, userRef.Uid, auditLog.Entry.UserRef.GetUid())
		assert.Equal(t, []string{"spec.response.isDisabled"}, auditLog.Entry.ChangedPaths)
	case <-time.After(10 * time.Second):
		assert.Fail(t, "Audit log was not exported")
	}

	var count int
	require.NoError(t, env.srv.db.QueryRow(
		`SELECT COUNT(*) FROM resources WHERE rsc->>'$.metadata.uid' = ?`, cfg.Metadata.Uid).Scan(&count))
	assert.Equal(t, 0, count)
}

func TestAuditLogsSurviveRestartAndCollectorOutage(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)
	session, userRef, _ := insertAuditActorSession(t, env)

	env.srv.client = &rscStoreAuditExportClient{
		export: func(ctx context.Context, req plogotlp.ExportRequest) (plogotlp.ExportResponse, error) {
			return plogotlp.NewExportResponse(), status.Error(codes.Unavailable, "collector unavailable")
		},
	}

	var want []string
	for _, name := range []string{"first", "second", "third"} {
		usr := &corev1.User{
			ApiVersion: ucorev1.APIVersion,
			Kind:       ucorev1.KindUser,
			Metadata:   newRscStoreMetadata(name, time.Now()),
			Spec:       &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
			Status:     &corev1.User_Status{},
		}
		usr.Metadata.ActorRef = &metav1.ObjectReference{Uid: session.Metadata.Uid}
		usr.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/CreateUser"
		require.NoError(t, env.srv.insertResource(env.ctx, usr))
		want = append(want, usr.Metadata.Uid)
	}

	assert.Error(t, auditutils.ExportAuditLogs(env.ctx, env.srv.getAuditExportOpts()))
	assert.Equal(t, len(want), countPendingAuditLogs(t, env))

	require.NoError(t, env.srv.initDB(env.ctx))
	assert.Equal(t, len(want), countPendingAuditLogs(t, env))

	capture := setAuditCaptureClient(t, env)
	require.NoError(t, auditutils.ExportAuditLogs(env.ctx, env.srv.getAuditExportOpts()))
	assert.Zero(t, countPendingAuditLogs(t, env))

	require.Len(t, capture.itemCh, len(want))
	for _, uid := range want {
		itm := <-capture.itemCh
		assert.Equal(t, uid, itm.Entry.ResourceRef.Uid)
		assert.Equal(t, userRef.Uid, itm.Entry.UserRef.GetUid())
	}
}

func TestAuditLogsAreNotRepeatedAfterRestart(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	session, _, _ := insertAuditActorSession(t, env)
	core := env.srv.octeliumC.CoreC()

	createGroup := func() *corev1.Group {
		t.Helper()
		ret, err := core.CreateGroup(newAuditActorCtx(t, env.ctx, session,
			"/octelium.api.main.core.v1.MainService/CreateGroup"), &corev1.Group{
			ApiVersion: ucorev1.APIVersion,
			Kind:       ucorev1.KindGroup,
			Metadata:   &metav1.Metadata{Name: "audit-restart-" + utilrand.GetRandomStringCanonical(6)},
			Spec:       &corev1.Group_Spec{},
			Status:     &corev1.Group_Status{},
		})
		require.NoError(t, err)
		return ret
	}

	getMethods := func(uid string) []string {
		t.Helper()
		var ret []string
		rows, err := env.srv.db.Query(`SELECT log FROM pending_audit_log ORDER BY uid`)
		require.NoError(t, err)
		defer rows.Close()
		for rows.Next() {
			var logBytes []byte
			require.NoError(t, rows.Scan(&logBytes))
			itm := &enterprisev1.AuditLog{}
			require.NoError(t, pbutils.Unmarshal(logBytes, itm))
			if itm.Entry.ResourceRef.GetUid() == uid {
				ret = append(ret, itm.Entry.Method)
			}
		}
		require.NoError(t, rows.Err())
		return ret
	}

	start := func() context.CancelFunc {
		t.Helper()
		ctx, cancel := context.WithCancel(env.ctx)
		require.NoError(t, env.srv.initDB(ctx))
		require.NoError(t, env.srv.setResources(ctx))
		return cancel
	}

	waitFor := func(grp *corev1.Group) {
		t.Helper()
		require.Eventually(t, func() bool {
			var count int
			require.NoError(t, env.srv.db.QueryRow(
				`SELECT COUNT(*) FROM resources WHERE uid = ? AND resource_version = ?`,
				grp.Metadata.Uid, grp.Metadata.ResourceVersion).Scan(&count))
			return count == 1
		}, 10*time.Second, 20*time.Millisecond)
	}

	unchanged, changed := createGroup(), createGroup()

	stop := start()
	waitFor(unchanged)
	waitFor(changed)
	assert.Equal(t, []string{"CreateGroup"}, getMethods(unchanged.Metadata.Uid))
	assert.Equal(t, []string{"CreateGroup"}, getMethods(changed.Metadata.Uid))
	stop()

	changed.Metadata.Description = "changed while RscStore was down"
	changed, err := core.UpdateGroup(newAuditActorCtx(t, env.ctx, session,
		"/octelium.api.main.core.v1.MainService/UpdateGroup"), changed)
	require.NoError(t, err)
	created := createGroup()

	for range 2 {
		stop = start()
		waitFor(changed)
		waitFor(created)
		last := createGroup()
		waitFor(last)

		assert.Equal(t, []string{"CreateGroup"}, getMethods(unchanged.Metadata.Uid))
		assert.Equal(t, []string{"CreateGroup", "UpdateGroup"}, getMethods(changed.Metadata.Uid))
		assert.Equal(t, []string{"CreateGroup"}, getMethods(created.Metadata.Uid))
		assert.Equal(t, []string{"CreateGroup"}, getMethods(last.Metadata.Uid))
		stop()
	}

	stop = start()
	defer stop()
	waitFor(unchanged)
	waitFor(createGroup())
	_, err = core.DeleteGroup(newAuditActorCtx(t, env.ctx, session,
		"/octelium.api.main.core.v1.MainService/DeleteGroup"), &rmetav1.DeleteOptions{Uid: unchanged.Metadata.Uid})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return len(getMethods(unchanged.Metadata.Uid)) > 1
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{"CreateGroup", "DeleteGroup"}, getMethods(unchanged.Metadata.Uid))
}

func TestAuditLogIsStoredWithItsResource(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)
	session, _, _ := insertAuditActorSession(t, env)

	usr := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata:   newRscStoreMetadata("atomic", time.Now()),
		Spec:       &corev1.User_Spec{Type: corev1.User_Spec_HUMAN},
		Status:     &corev1.User_Status{},
	}
	usr.Metadata.ActorRef = &metav1.ObjectReference{Uid: session.Metadata.Uid}
	usr.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/CreateUser"

	countResources := func() int {
		t.Helper()
		var ret int
		require.NoError(t, env.srv.db.QueryRow(
			`SELECT COUNT(*) FROM resources WHERE uid = ?`, usr.Metadata.Uid).Scan(&ret))
		return ret
	}

	_, err := env.srv.db.Exec(`ALTER TABLE pending_audit_log RENAME TO tmp_audit_log`)
	require.NoError(t, err)
	assert.Error(t, env.srv.insertResource(env.ctx, usr))
	assert.Zero(t, countResources())

	_, err = env.srv.db.Exec(`ALTER TABLE tmp_audit_log RENAME TO pending_audit_log`)
	require.NoError(t, err)
	_, err = env.srv.db.Exec(`ALTER TABLE resources RENAME TO tmp_resources`)
	require.NoError(t, err)
	assert.Error(t, env.srv.insertResource(env.ctx, usr))
	assert.Zero(t, countPendingAuditLogs(t, env))

	_, err = env.srv.db.Exec(`ALTER TABLE tmp_resources RENAME TO resources`)
	require.NoError(t, err)
	require.NoError(t, env.srv.insertResource(env.ctx, usr))
	assert.Equal(t, 1, countResources())
	assert.Equal(t, 1, countPendingAuditLogs(t, env))

	removed := proto.Clone(usr).(*corev1.User)
	removed.Metadata.ResourceVersion = vutils.UUIDv7()
	removed.Metadata.ActorOperation = "octelium.api.main.core.v1.MainService/DeleteUser"
	require.NoError(t, env.srv.removeResource(env.ctx, removed))
	assert.Zero(t, countResources())
	assert.Equal(t, 2, countPendingAuditLogs(t, env))

	late := proto.Clone(usr).(*corev1.User)
	late.Metadata.ResourceVersion = vutils.UUIDv7()
	require.NoError(t, env.srv.updateResource(env.ctx, late, usr))
	assert.Zero(t, countResources())
	assert.Equal(t, 3, countPendingAuditLogs(t, env))
}

func TestAuditLogClusterConfigsFromWatch(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	capture := setAuditCaptureClient(t, env)
	session, userRef, _ := insertAuditActorSession(t, env)

	ctx, cancel := context.WithCancel(env.ctx)
	t.Cleanup(cancel)
	go env.srv.startExportAuditLogLoop(ctx)
	require.NoError(t, env.srv.setResources(ctx))
	require.NoError(t, env.srv.watchCordiumResources(ctx))

	getOpts := &rmetav1.GetOptions{Name: "default"}
	octeliumC := env.srv.octeliumC

	getAuditLog := func(uid string) *enterprisev1.AuditLog {
		for {
			select {
			case itm := <-capture.itemCh:
				if itm.Entry.ResourceRef.GetUid() == uid {
					return itm
				}
			case <-time.After(2 * time.Second):
				return nil
			}
		}
	}

	for _, tc := range []struct {
		pkg    string
		update func(ctx context.Context, description string) (umetav1.ResourceObjectI, error)
	}{
		{
			pkg: "octelium.api.main.core.v1",
			update: func(ctx context.Context, description string) (umetav1.ResourceObjectI, error) {
				cc, err := octeliumC.CoreC().GetClusterConfig(ctx, getOpts)
				if err != nil {
					return nil, err
				}
				cc.Metadata.Description = description
				return octeliumC.CoreC().UpdateClusterConfig(ctx, cc)
			},
		},
		{
			pkg: "octelium.api.main.enterprise.v1",
			update: func(ctx context.Context, description string) (umetav1.ResourceObjectI, error) {
				cc, err := octeliumC.EnterpriseC().GetClusterConfig(ctx, getOpts)
				if err != nil {
					return nil, err
				}
				cc.Metadata.Description = description
				return octeliumC.EnterpriseC().UpdateClusterConfig(ctx, cc)
			},
		},
		{
			pkg: "octelium.api.main.access.v1",
			update: func(ctx context.Context, description string) (umetav1.ResourceObjectI, error) {
				cc, err := octeliumC.AccessC().GetClusterConfig(ctx, getOpts)
				if err != nil {
					return nil, err
				}
				cc.Metadata.Description = description
				return octeliumC.AccessC().UpdateClusterConfig(ctx, cc)
			},
		},
		{
			pkg: "octelium.api.main.cordium.v1",
			update: func(ctx context.Context, description string) (umetav1.ResourceObjectI, error) {
				cc, err := octeliumC.CordiumC().GetClusterConfig(ctx, getOpts)
				if err != nil {
					return nil, err
				}
				cc.Metadata.Description = description
				return octeliumC.CordiumC().UpdateClusterConfig(ctx, cc)
			},
		},
	} {
		t.Run(tc.pkg, func(t *testing.T) {
			actorCtx := newAuditActorCtx(t, ctx, session, "/"+tc.pkg+".MainService/UpdateClusterConfig")

			var cc umetav1.ResourceObjectI
			var itm *enterprisev1.AuditLog
			for range 10 {
				var err error
				cc, err = tc.update(actorCtx, utilrand.GetRandomStringCanonical(8))
				require.NoError(t, err)
				if itm = getAuditLog(cc.GetMetadata().Uid); itm != nil {
					break
				}
			}
			require.NotNil(t, itm)

			assert.Equal(t, cc.GetKind(), itm.Entry.ResourceRef.Kind)
			assert.Equal(t, cc.GetApiVersion(), itm.Entry.ResourceRef.ApiVersion)
			assert.Equal(t, tc.pkg, itm.Entry.Package)
			assert.Equal(t, "UpdateClusterConfig", itm.Entry.Method)
			assert.Equal(t, userRef.Uid, itm.Entry.UserRef.GetUid())
			assert.Equal(t, []string{"metadata.description"}, itm.Entry.ChangedPaths)

			var count int
			require.NoError(t, env.srv.db.QueryRow(
				`SELECT COUNT(*) FROM resources WHERE uid = ?`, cc.GetMetadata().Uid).Scan(&count))
			assert.Zero(t, count)
		})
	}
}

type auditUnavailableClient struct {
	plogotlp.GRPCClient
}

func (c *auditUnavailableClient) Export(context.Context, plogotlp.ExportRequest,
	...grpc.CallOption) (plogotlp.ExportResponse, error) {
	return plogotlp.NewExportResponse(), status.Error(codes.Unavailable, "unavailable")
}

func TestAuditExportMetrics(t *testing.T) {
	env := newRscStoreTestEnv(t)
	if env == nil {
		return
	}

	require.NoError(t, env.srv.withTx(env.ctx, func(tx *sql.Tx) error {
		var items []*enterprisev1.AuditLog
		for range 3 {
			items = append(items, auditutils.NewAuditLog(&auditutils.Opts{
				Resource:  &corev1.User{Metadata: &metav1.Metadata{Uid: vutils.UUIDv4()}},
				Operation: "octelium.api.main.core.v1.MainService/CreateUser",
			}))
		}
		return auditutils.InsertAuditLogs(env.ctx, tx, items...)
	}))

	doRun := func(t *testing.T, client plogotlp.GRPCClient, pending, failures int) {
		m := metricstest.New(t)
		env.srv.client = client

		ctx, cancel := context.WithCancel(env.ctx)
		doneCh := make(chan struct{})
		go func() {
			defer close(doneCh)
			env.srv.startExportAuditLogLoop(ctx)
		}()

		assert.Eventually(t, func() bool {
			return len(m.ListPoints(metricsee.AuditPendingCount.Definition)) == 1 &&
				countPendingAuditLogs(t, env) == pending &&
				int(m.GetValue(metricsee.AuditPendingCount.Definition)) == pending
		}, 5*time.Second, 10*time.Millisecond)

		cancel()
		<-doneCh
		assert.EqualValues(t, failures, m.GetValue(metricsee.AuditExportFailures.Definition))
	}

	t.Run("unavailable", func(t *testing.T) {
		doRun(t, &auditUnavailableClient{}, 3, 1)
	})

	t.Run("available", func(t *testing.T) {
		setAuditCaptureClient(t, env)
		doRun(t, env.srv.client, 0, 0)
	})
}
