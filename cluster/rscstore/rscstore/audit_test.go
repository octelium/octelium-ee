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
	"net"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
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

	err := env.srv.processAuditLog(env.ctx, resource, nil)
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
		err = env.srv.processAuditLog(env.ctx, resource, nil)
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

	err := env.srv.processAuditLog(env.ctx, resource, nil)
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

	err := env.srv.processAuditLog(env.ctx, resource, nil)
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

	err := env.srv.processAuditLog(env.ctx, resource, nil)
	assert.Nil(t, err, "%+v", err)

	select {
	case <-capture.itemCh:
		assert.Fail(t, "Audit log without actor must not be exported")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestSetAuditLogQueuesOnlyResourcesWithActor(t *testing.T) {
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
	env.srv.setAuditLog(env.ctx, withoutActor, nil)
	assert.Zero(t, len(env.srv.auditLogItem))

	withActor := &corev1.User{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindUser,
		Metadata:   newRscStoreMetadata("with-actor", time.Now()),
		Spec:       &corev1.User_Spec{},
		Status:     &corev1.User_Status{},
	}
	withActor.Metadata.ActorRef = &metav1.ObjectReference{Uid: vutils.UUIDv4()}
	env.srv.setAuditLog(env.ctx, withActor, nil)
	assert.Equal(t, 1, len(env.srv.auditLogItem))
}

func TestConvertLogRecord(t *testing.T) {
	createdAt := time.Now().UTC().Truncate(time.Millisecond)
	auditLog := &enterprisev1.AuditLog{
		Metadata: &metav1.LogMetadata{
			Id:        vutils.GenerateLogID(),
			CreatedAt: pbutils.Timestamp(createdAt),
		},
		Entry: &enterprisev1.AuditLog_Entry{
			Operation: "test-operation",
		},
	}

	record := plog.NewLogRecord()
	convertLogRecord(auditLog, record)

	assert.Equal(t, createdAt.UnixNano(), record.Timestamp().AsTime().UnixNano())
	assert.Equal(t, createdAt.UnixNano(), record.ObservedTimestamp().AsTime().UnixNano())
	assert.Equal(t, plog.SeverityNumberInfo, record.SeverityNumber())
	assert.Equal(t, plog.SeverityNumberInfo.String(), record.SeverityText())

	decoded := &enterprisev1.AuditLog{}
	err := pbutils.UnmarshalFromMap(record.Body().Map().AsRaw(), decoded)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, auditLog.Entry.Operation, decoded.Entry.Operation)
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
		env.srv.startProcessAuditLogLoop(ctx)
	}()

	env.srv.auditLogItem <- auditLogResource{}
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
	assert.ErrorIs(t, env.srv.processAuditLog(env.ctx, usr, nil), wantErr)
	assert.NoError(t, env.srv.processAuditLog(env.ctx, usr, nil))
	assert.Equal(t, 2, calls)
}

func TestAuditQueueBackpressure(t *testing.T) {
	usr := &corev1.User{
		Kind:     ucorev1.KindUser,
		Metadata: newRscStoreMetadata("queued-actor", time.Now()),
	}
	usr.Metadata.ActorRef = &metav1.ObjectReference{Uid: vutils.UUIDv4()}
	srv := &Server{auditLogItem: make(chan auditLogResource, 1)}

	for _, itm := range []umetav1.ResourceObjectI{nil, &corev1.User{},
		&corev1.User{Metadata: &metav1.Metadata{}}} {
		srv.setAuditLog(context.Background(), itm, nil)
	}
	assert.Empty(t, srv.auditLogItem)
	srv.auditLogItem <- auditLogResource{rsc: usr}

	t.Run("Canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			srv.setAuditLog(ctx, usr, nil)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("Canceled enqueue did not return")
		}
		assert.Len(t, srv.auditLogItem, 1)
	})

	t.Run("Full", func(t *testing.T) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			srv.setAuditLog(context.Background(), usr, nil)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Full audit queue blocked indefinitely")
		}
		assert.Same(t, usr, (<-srv.auditLogItem).rsc)
		assert.Empty(t, srv.auditLogItem)
	})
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

	require.NoError(t, env.srv.processAuditLog(env.ctx, usr, nil))
	assert.Empty(t, getAuditLog().Entry.ChangedPaths)

	require.NoError(t, env.srv.processAuditLog(env.ctx, updated, usr))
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

	require.NoError(t, env.srv.processAuditLog(env.ctx, secUpdated, sec))
	auditLog = getAuditLog()
	assert.Equal(t, []string{"data"}, auditLog.Entry.ChangedPaths)
	logJSON, err := pbutils.MarshalJSON(auditLog, false)
	require.NoError(t, err)
	assert.NotContains(t, string(logJSON), "s3cr3t")
}

func TestSetAuditLogQueuesOldResource(t *testing.T) {
	srv := &Server{auditLogItem: make(chan auditLogResource, 2)}

	usr := &corev1.User{
		Kind:     ucorev1.KindUser,
		Metadata: newRscStoreMetadata("queued-old", time.Now()),
	}
	usr.Metadata.ActorRef = &metav1.ObjectReference{Uid: vutils.UUIDv4()}
	old := proto.Clone(usr).(*corev1.User)

	srv.setAuditLog(context.Background(), usr, old)
	srv.setAuditLog(context.Background(), usr, nil)

	itm := <-srv.auditLogItem
	assert.Same(t, usr, itm.rsc)
	assert.Same(t, old, itm.oldRsc)

	itm = <-srv.auditLogItem
	assert.Same(t, usr, itm.rsc)
	assert.Nil(t, itm.oldRsc)
}

func TestAuditLogChangedPathsFromWatch(t *testing.T) {
	env := newRscStoreTestEnv(t)
	require.NotNil(t, env)

	capture := setAuditCaptureClient(t, env)
	session, userRef, _ := insertAuditActorSession(t, env)

	ctx, cancel := context.WithCancel(env.ctx)
	t.Cleanup(cancel)
	go env.srv.startProcessAuditLogLoop(ctx)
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
	go env.srv.startProcessAuditLogLoop(ctx)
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
