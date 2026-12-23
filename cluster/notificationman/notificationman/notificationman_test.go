// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"database/sql"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rcorev1"
	"github.com/octelium/octelium/apis/rsc/renterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

var testBase = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

type fakeCoreC struct {
	rcorev1.ResourceServiceClient
	mu         sync.Mutex
	sessions   map[string]*corev1.Session
	users      map[string]*corev1.User
	streams    chan *fakeWatchStream
	opts       chan *rmetav1.WatchOptions
	sessionErr error
}

func (c *fakeCoreC) GetSession(ctx context.Context,
	req *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.sessionErr != nil {
		return nil, c.sessionErr
	}

	if ret, ok := c.sessions[req.Uid]; ok {
		return ret, nil
	}

	return nil, status.Error(codes.NotFound, "not found")
}

func (c *fakeCoreC) GetUser(ctx context.Context,
	req *rmetav1.GetOptions, opts ...grpc.CallOption) (*corev1.User, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if ret, ok := c.users[req.Uid]; ok {
		return ret, nil
	}

	return nil, status.Error(codes.NotFound, "not found")
}

func (c *fakeCoreC) WatchService(ctx context.Context,
	req *rmetav1.WatchOptions, opts ...grpc.CallOption) (grpc.ServerStreamingClient[rmetav1.WatchEvent], error) {
	c.opts <- proto.CloneOf(req)

	select {
	case stream := <-c.streams:
		stream.ctx = ctx
		return stream, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type fakeWatchStream struct {
	grpc.ClientStream
	ctx    context.Context
	events chan *rmetav1.WatchEvent
	err    error
}

func newFakeWatchStream(err error, events ...*rmetav1.WatchEvent) *fakeWatchStream {
	ret := &fakeWatchStream{
		events: make(chan *rmetav1.WatchEvent, len(events)+100),
		err:    err,
	}

	for _, ev := range events {
		ret.events <- ev
	}

	if err != nil {
		close(ret.events)
	}

	return ret
}

func (s *fakeWatchStream) Recv() (*rmetav1.WatchEvent, error) {
	ret := &rmetav1.WatchEvent{}
	if err := s.RecvMsg(ret); err != nil {
		return nil, err
	}

	return ret, nil
}

func (s *fakeWatchStream) RecvMsg(m any) error {
	select {
	case ev, ok := <-s.events:
		if !ok {
			return s.err
		}
		proto.Merge(m.(*rmetav1.WatchEvent), ev)
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

type fakeEnterpriseC struct {
	renterprisev1.ResourceServiceClient
	mu            sync.Mutex
	notifications map[string]*enterprisev1.Notification
	secrets       map[string]*enterprisev1.Secret
	updates       int
	listExcluded  map[string]bool
	secretErrs    map[string]error
}

func (c *fakeEnterpriseC) GetNotification(ctx context.Context,
	req *rmetav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.Notification, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, n := range c.notifications {
		if (req.Uid == "" || n.Metadata.Uid == req.Uid) && (req.Name == "" || n.Metadata.Name == req.Name) {
			return proto.CloneOf(n), nil
		}
	}

	return nil, status.Error(codes.NotFound, "not found")
}

func (c *fakeEnterpriseC) ListNotification(ctx context.Context,
	req *rmetav1.ListOptions, opts ...grpc.CallOption) (*enterprisev1.NotificationList, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var items []*enterprisev1.Notification
	for _, n := range c.notifications {
		if !c.listExcluded[n.Metadata.Uid] {
			items = append(items, proto.CloneOf(n))
		}
	}

	if !req.Paginate {
		return &enterprisev1.NotificationList{Items: items}, nil
	}

	slices.SortFunc(items, func(a, b *enterprisev1.Notification) int {
		return strings.Compare(a.Metadata.Uid, b.Metadata.Uid)
	})

	start := min(int(req.Page*req.ItemsPerPage), len(items))
	end := min(start+int(req.ItemsPerPage), len(items))

	return &enterprisev1.NotificationList{
		Items: items[start:end],
		ListResponseMeta: &metav1.ListResponseMeta{
			TotalCount: uint32(len(items)),
			HasMore:    end < len(items),
		},
	}, nil
}

func (c *fakeEnterpriseC) UpdateNotification(ctx context.Context,
	req *enterprisev1.Notification, opts ...grpc.CallOption) (*enterprisev1.Notification, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cur, ok := c.notifications[req.Metadata.Uid]
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}

	if cur.Metadata.ResourceVersion != req.Metadata.ResourceVersion {
		return nil, status.Error(codes.InvalidArgument, "resource changed")
	}

	ret := proto.CloneOf(req)
	ret.Metadata.ResourceVersion = vutils.UUIDv7()
	c.notifications[req.Metadata.Uid] = ret
	c.updates++

	return proto.CloneOf(ret), nil
}

func (c *fakeEnterpriseC) GetSecret(ctx context.Context,
	req *rmetav1.GetOptions, opts ...grpc.CallOption) (*enterprisev1.Secret, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if ret, ok := c.secrets[req.Name]; ok {
		return proto.CloneOf(ret), nil
	}

	return nil, status.Error(codes.NotFound, "not found")
}

func (c *fakeEnterpriseC) CreateSecret(ctx context.Context,
	req *enterprisev1.Secret, opts ...grpc.CallOption) (*enterprisev1.Secret, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.secretErrs[req.Metadata.Name]; err != nil {
		return nil, err
	}

	if _, ok := c.secrets[req.Metadata.Name]; ok {
		return nil, status.Error(codes.AlreadyExists, "exists")
	}

	ret := proto.CloneOf(req)
	ret.Metadata.Uid = uuid.NewString()
	ret.Metadata.ResourceVersion = vutils.UUIDv7()
	c.secrets[req.Metadata.Name] = ret

	return proto.CloneOf(ret), nil
}

func (c *fakeEnterpriseC) UpdateSecret(ctx context.Context,
	req *enterprisev1.Secret, opts ...grpc.CallOption) (*enterprisev1.Secret, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.secretErrs[req.Metadata.Name]; err != nil {
		return nil, err
	}

	if _, ok := c.secrets[req.Metadata.Name]; !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}

	ret := proto.CloneOf(req)
	ret.Metadata.ResourceVersion = vutils.UUIDv7()
	c.secrets[req.Metadata.Name] = ret

	return proto.CloneOf(ret), nil
}

func (c *fakeEnterpriseC) getNotification(uid string) *enterprisev1.Notification {
	c.mu.Lock()
	defer c.mu.Unlock()

	return proto.CloneOf(c.notifications[uid])
}

func (c *fakeEnterpriseC) setSecretValue(name, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.secrets[name] = &enterprisev1.Secret{
		Metadata: &metav1.Metadata{
			Uid:             uuid.NewString(),
			Name:            name,
			ResourceVersion: vutils.UUIDv7(),
		},
		Data: &enterprisev1.Secret_Data{
			Type: &enterprisev1.Secret_Data_Value{
				Value: value,
			},
		},
	}
}

type fakeOcteliumC struct {
	octeliumc.ClientInterface
	coreC       *fakeCoreC
	enterpriseC *fakeEnterpriseC
}

func (c *fakeOcteliumC) CoreC() rcorev1.ResourceServiceClient {
	return c.coreC
}

func (c *fakeOcteliumC) EnterpriseC() renterprisev1.ResourceServiceClient {
	return c.enterpriseC
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) get() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

type testServer struct {
	ctx         context.Context
	srv         *Server
	clock       *testClock
	coreC       *fakeCoreC
	enterpriseC *fakeEnterpriseC
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()

	db, err := sql.Open("duckdb", "")
	require.Nil(t, err)
	t.Cleanup(func() {
		db.Close()
	})

	ret := &testServer{
		ctx:   context.Background(),
		clock: &testClock{now: testBase},
		coreC: &fakeCoreC{
			sessions: make(map[string]*corev1.Session),
			users:    make(map[string]*corev1.User),
			streams:  make(chan *fakeWatchStream, 10),
			opts:     make(chan *rmetav1.WatchOptions, 10),
		},
		enterpriseC: &fakeEnterpriseC{
			notifications: make(map[string]*enterprisev1.Notification),
			secrets:       make(map[string]*enterprisev1.Secret),
		},
	}

	ret.srv, err = newServer(ret.ctx, &fakeOcteliumC{
		coreC:       ret.coreC,
		enterpriseC: ret.enterpriseC,
	}, db)
	require.Nil(t, err)

	ret.srv.now = ret.clock.get
	ret.srv.cfg = &clusterConfig{
		domain: "example.com",
		allowed: []netip.Prefix{
			netip.MustParsePrefix("127.0.0.0/8"),
			netip.MustParsePrefix("::1/128"),
		},
	}

	require.Nil(t, ret.srv.initDB(ret.ctx))
	require.Nil(t, ret.srv.keys.reconcile(ret.ctx))

	return ret
}

func (s *testServer) addNotification(t *testing.T, name string, spec *enterprisev1.Notification_Spec) *notification {
	t.Helper()

	n := &enterprisev1.Notification{
		ApiVersion: "enterprise/v1",
		Kind:       "Notification",
		Metadata:   testMetadata(name),
		Spec:       spec,
		Status: &enterprisev1.Notification_Status{
			Type:  enterprisev1.Notification_Status_WEBHOOK,
			State: enterprisev1.Notification_Status_ACTIVE,
		},
	}
	n.Status.EndpointID = getEndpointID(n.Metadata.Uid)

	s.enterpriseC.mu.Lock()
	s.enterpriseC.notifications[n.Metadata.Uid] = proto.CloneOf(n)
	s.enterpriseC.mu.Unlock()

	s.srv.setNotification(n)

	return s.srv.getNotification(n.Metadata.Uid)
}

func testMetadata(name string) *metav1.Metadata {
	return &metav1.Metadata{
		Uid:             uuid.NewString(),
		Name:            name,
		ResourceVersion: vutils.UUIDv7(),
	}
}

func newWebhookSpec(url string, filter *enterprisev1.Notification_Spec_Filter) *enterprisev1.Notification_Spec {
	if filter == nil {
		filter = &enterprisev1.Notification_Spec_Filter{
			Type: &enterprisev1.Notification_Spec_Filter_MatchAny{
				MatchAny: true,
			},
		}
	}

	return &enterprisev1.Notification_Spec{
		Filter: filter,
		Type: &enterprisev1.Notification_Spec_Webhook_{
			Webhook: &enterprisev1.Notification_Spec_Webhook{
				Endpoint: &enterprisev1.Notification_Spec_Webhook_Endpoint{
					Type: &enterprisev1.Notification_Spec_Webhook_Endpoint_Url{Url: url},
				},
			},
		},
	}
}

func newTestService(name string, labels map[string]string) *corev1.Service {
	return &corev1.Service{
		ApiVersion: "core/v1",
		Kind:       "Service",
		Metadata: &metav1.Metadata{
			Uid:             uuid.NewString(),
			Name:            name,
			ResourceVersion: vutils.UUIDv7(),
			Labels:          labels,
			CreatedAt:       pbutils.Timestamp(testBase),
		},
		Spec: &corev1.Service_Spec{
			Port: 8080,
			Config: &corev1.Service_Spec_Config{
				Upstream: &corev1.Service_Spec_Config_Upstream{
					Type: &corev1.Service_Spec_Config_Upstream_Url{
						Url: "https://example.com",
					},
				},
			},
		},
		Status: &corev1.Service_Status{},
	}
}

func newUpdatedService(svc *corev1.Service, fn func(svc *corev1.Service)) *corev1.Service {
	ret := proto.CloneOf(svc)
	fn(ret)
	ret.Metadata.LastResourceVersion = svc.Metadata.ResourceVersion
	ret.Metadata.ResourceVersion = vutils.UUIDv7()
	ret.Metadata.UpdatedAt = pbutils.Now()

	return ret
}

func newCreateEvent(obj proto.Message) *rmetav1.WatchEvent_Event {
	return &rmetav1.WatchEvent_Event{
		Type: &rmetav1.WatchEvent_Event_Create_{
			Create: &rmetav1.WatchEvent_Event_Create{
				Item: pbutils.MessageToAnyMust(obj),
			},
		},
	}
}

func newUpdateEvent(newObj, oldObj proto.Message) *rmetav1.WatchEvent_Event {
	return &rmetav1.WatchEvent_Event{
		Type: &rmetav1.WatchEvent_Event_Update_{
			Update: &rmetav1.WatchEvent_Event_Update{
				NewItem: pbutils.MessageToAnyMust(newObj),
				OldItem: pbutils.MessageToAnyMust(oldObj),
			},
		},
	}
}

func newDeleteEvent(obj proto.Message) *rmetav1.WatchEvent_Event {
	return &rmetav1.WatchEvent_Event{
		Type: &rmetav1.WatchEvent_Event_Delete_{
			Delete: &rmetav1.WatchEvent_Event_Delete{
				Item: pbutils.MessageToAnyMust(obj),
			},
		},
	}
}

func listAllDeliveries(t *testing.T, s *testServer, uid string) []*delivery {
	t.Helper()

	items, err := listNotificationDeliveries(s.ctx, s.srv.db, uid, "", nil, 1000)
	require.Nil(t, err)

	var ret []*delivery
	for _, d := range items {
		ret = append(ret, getStoredDelivery(t, s, d.id))
	}

	return ret
}

func TestInitDB(t *testing.T) {
	tst := newTestServer(t)

	require.Nil(t, tst.srv.initDB(tst.ctx))

	_, err := tst.srv.db.ExecContext(tst.ctx, `UPDATE schema_meta SET value = '100' WHERE key = 'version'`)
	require.Nil(t, err)
	require.NotNil(t, tst.srv.initDB(tst.ctx))
}

func TestInitDBExisting(t *testing.T) {
	tst := newTestServer(t)

	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", nil))
	d := newDelivery(n.uid(), &eventInfo{id: uuid.NewString(), time: tst.clock.get()},
		[]byte("{}"), false, tst.clock.get())
	require.Nil(t, tst.srv.withTx(tst.ctx, func(tx *sql.Tx) error {
		_, err := insertDelivery(tst.ctx, tx, d)
		return err
	}))

	_, err := tst.srv.db.ExecContext(tst.ctx, `DELETE FROM schema_meta`)
	require.Nil(t, err)
	require.NotNil(t, tst.srv.initDB(tst.ctx))

	_, err = getDelivery(tst.ctx, tst.srv.db, d.id)
	require.Nil(t, err)

	_, err = tst.srv.db.ExecContext(tst.ctx, `INSERT INTO schema_meta (key, value) VALUES ('version', ?)`, schemaVersion)
	require.Nil(t, err)
	require.Nil(t, tst.srv.initDB(tst.ctx))

	_, err = tst.srv.db.ExecContext(tst.ctx, `DROP TABLE attempt`)
	require.Nil(t, err)
	require.NotNil(t, tst.srv.initDB(tst.ctx))
}

func TestInitDBMigrate(t *testing.T) {
	tst := newTestServer(t)

	db, err := sql.Open("duckdb", "")
	require.Nil(t, err)
	t.Cleanup(func() {
		db.Close()
	})

	const newColumns = "\tis_custom BOOLEAN NOT NULL,\n\tevent BLOB,\n\terror VARCHAR,\n"

	_, err = db.ExecContext(tst.ctx, `CREATE TABLE schema_meta (key VARCHAR PRIMARY KEY, value VARCHAR NOT NULL)`)
	require.Nil(t, err)
	_, err = db.ExecContext(tst.ctx, `INSERT INTO schema_meta (key, value) VALUES ('version', '1')`)
	require.Nil(t, err)
	require.Contains(t, schemaQueries[1], newColumns)
	for _, query := range schemaQueries {
		_, err = db.ExecContext(tst.ctx, strings.Replace(query, newColumns, "", 1))
		require.Nil(t, err)
	}

	n := tst.addNotification(t, "n1", newWebhookSpec("https://example.com", nil))
	_, err = db.ExecContext(tst.ctx, `INSERT INTO delivery (id, notification_uid, event_id, event_type, event_subject,
event_time, is_test, state, payload, attempt_count, next_attempt_at, created_at, updated_at)
VALUES ('msg_1', ?, 'e1', 't1', 's1', ?, false, 1, ?, 0, ?, ?, ?)`,
		n.uid(), testBase, []byte("{}"), testBase, testBase, testBase)
	require.Nil(t, err)

	tst.srv.db = db
	require.Nil(t, tst.srv.initDB(tst.ctx))
	require.Nil(t, tst.srv.initDB(tst.ctx))

	var version string
	require.Nil(t, db.QueryRowContext(tst.ctx, `SELECT value FROM schema_meta WHERE key = 'version'`).Scan(&version))
	assert.Equal(t, schemaVersion, version)

	d := getStoredDelivery(t, tst, "msg_1")
	assert.Equal(t, enterprisev1.NotificationDelivery_PENDING, d.state)
	assert.Equal(t, []byte("{}"), d.payload)
	assert.False(t, d.isCustom)
	assert.Empty(t, d.event)
	assert.Empty(t, d.err)

	inserted := insertTestDelivery(t, tst, n)
	assert.Equal(t, inserted.payload, getStoredDelivery(t, tst, inserted.id).payload)
}
