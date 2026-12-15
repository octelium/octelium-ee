// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/cordiumv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestEventID(t *testing.T) {
	uid := uuid.NewString()
	rv := vutils.UUIDv7()

	id := getEventID("com.octelium.core.v1.Service.updated", uid, rv)
	assert.Equal(t, id, getEventID("com.octelium.core.v1.Service.updated", uid, rv))

	parsed, err := uuid.Parse(id)
	require.Nil(t, err)
	assert.Equal(t, uuid.Version(5), parsed.Version())

	assert.NotEqual(t, id, getEventID("com.octelium.core.v1.Service.deleted", uid, rv))
	assert.NotEqual(t, id, getEventID("com.octelium.core.v1.Service.updated", uuid.NewString(), rv))
	assert.NotEqual(t, id, getEventID("com.octelium.core.v1.Service.updated", uid, vutils.UUIDv7()))

	assert.Equal(t,
		uuid.NewSHA1(uuid.NewSHA1(uuid.NameSpaceURL, []byte("https://octelium.com/notifications/v1")),
			[]byte("a/b/c")).String(),
		getEventID("a", "b", "c"))
}

func TestGetTimeFromUUID(t *testing.T) {
	u, err := uuid.NewV7()
	require.Nil(t, err)

	tm, ok := getTimeFromUUID(u.String())
	assert.True(t, ok)
	assert.WithinDuration(t, time.Now(), tm, 5*time.Second)
	assert.Equal(t, tm.Truncate(time.Millisecond), tm)

	_, ok = getTimeFromUUID(uuid.NewString())
	assert.False(t, ok)

	_, ok = getTimeFromUUID("invalid")
	assert.False(t, ok)
}

func TestFormatEventTime(t *testing.T) {
	assert.Equal(t, "2026-12-15T00:00:00Z", formatEventTime(time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)))
	assert.Equal(t, "2026-12-15T10:21:33.123Z",
		formatEventTime(time.Date(2026, 12, 15, 10, 21, 33, 123456789, time.UTC)))
	assert.Equal(t, "2026-12-15T10:21:33.1Z",
		formatEventTime(time.Date(2026, 12, 15, 10, 21, 33, 100000000, time.FixedZone("x", 3600)).Add(time.Hour)))
}

func TestCloudEventLayout(t *testing.T) {
	info := &eventInfo{
		id:      "id-1",
		typ:     "com.octelium.core.v1.Service.updated",
		subject: "core/v1/Service/svc.default",
		time:    testBase,
	}

	body, err := marshalCloudEvent(info, "https://example.com", []byte(`{"a":"<b>&"}`))
	require.Nil(t, err)

	assert.Equal(t, `{"specversion":"1.0","id":"id-1","source":"https://example.com",`+
		`"type":"com.octelium.core.v1.Service.updated","subject":"core/v1/Service/svc.default",`+
		`"time":"2026-12-15T10:00:00Z","datacontenttype":"application/json","data":{"a":"<b>&"}}`, string(body))
}

func TestNewResourceEvent(t *testing.T) {
	tst := newTestServer(t)
	kind := notificationutils.GetKind("core/v1", "Service")

	usrRef := &metav1.ObjectReference{
		ApiVersion: "core/v1",
		Kind:       "User",
		Uid:        uuid.NewString(),
		Name:       "alice",
	}

	sessRef := &metav1.ObjectReference{
		ApiVersion: "core/v1",
		Kind:       "Session",
		Uid:        uuid.NewString(),
		Name:       "alice-sess",
	}

	tst.coreC.sessions[sessRef.Uid] = &corev1.Session{
		Metadata: &metav1.Metadata{Uid: sessRef.Uid, Name: sessRef.Name},
		Status: &corev1.Session_Status{
			UserRef: usrRef,
		},
	}

	svc := newTestService("svc.default", map[string]string{"tier": "a"})
	svcNew := newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Spec.Port = 9090
		svc.Metadata.Labels["tier"] = "b"
		svc.Metadata.ActorRef = sessRef
		svc.Metadata.ActorOperation = "/octelium.api.main.core.v1.MainService/UpdateService"
	})

	t.Run("update", func(t *testing.T) {
		ev, err := tst.srv.newResourceEvent(tst.ctx, kind, newUpdateEvent(svcNew, svc))
		require.Nil(t, err)
		require.NotNil(t, ev)

		assert.Equal(t, "com.octelium.core.v1.Service.updated", ev.typ)
		assert.Equal(t, "core/v1/Service/svc.default", ev.subject)
		assert.Equal(t, getEventID(ev.typ, svc.Metadata.Uid, svcNew.Metadata.ResourceVersion), ev.id)
		assert.Equal(t, "https://example.com", ev.source)

		tm, ok := getTimeFromUUID(svcNew.Metadata.ResourceVersion)
		require.True(t, ok)
		assert.Equal(t, tm, ev.time)

		assert.True(t, proto.Equal(umetav1.GetObjectReference(svcNew), ev.data.ResourceRef))
		assert.Equal(t, svc.Metadata.ResourceVersion, ev.data.PreviousResourceVersion)
		assert.True(t, proto.Equal(sessRef, ev.data.Actor.SessionRef))
		assert.True(t, proto.Equal(usrRef, ev.data.Actor.UserRef))
		assert.Equal(t, svcNew.Metadata.ActorOperation, ev.data.Actor.Operation)
		assert.Equal(t, []string{"metadata.labels", "spec.port"}, ev.data.ChangedPaths)
		assert.Equal(t, float64(9090), ev.data.Object.AsMap()["spec"].(map[string]any)["port"])
		assert.Equal(t, float64(8080), ev.data.PreviousObject.AsMap()["spec"].(map[string]any)["port"])

		payload, err := ev.getPayload(enterprisev1.Notification_Spec_Webhook_Payload_MODE_UNSET)
		require.Nil(t, err)

		ce := &cloudEvent{}
		require.Nil(t, json.Unmarshal(payload, ce))
		assert.Equal(t, ev.id, ce.ID)
		assert.Equal(t, formatEventTime(ev.time), ce.Time)

		data := &enterprisev1.NotificationEvent_ResourceData{}
		require.Nil(t, protojson.Unmarshal(ce.Data, data))
		assert.True(t, proto.Equal(ev.data, data))

		thin, err := ev.getPayload(enterprisev1.Notification_Spec_Webhook_Payload_THIN)
		require.Nil(t, err)
		require.Nil(t, json.Unmarshal(thin, ce))

		thinData := &enterprisev1.NotificationEvent_ResourceData{}
		require.Nil(t, protojson.Unmarshal(ce.Data, thinData))
		assert.Nil(t, thinData.Object)
		assert.Nil(t, thinData.PreviousObject)
		assert.False(t, thinData.IsTruncated)
		assert.Equal(t, ev.data.ChangedPaths, thinData.ChangedPaths)
	})

	t.Run("create by the Cluster", func(t *testing.T) {
		ev, err := tst.srv.newResourceEvent(tst.ctx, kind, newCreateEvent(svc))
		require.Nil(t, err)
		assert.Equal(t, "com.octelium.core.v1.Service.created", ev.typ)
		assert.Nil(t, ev.data.Actor)
		assert.Empty(t, ev.data.PreviousResourceVersion)
		assert.Empty(t, ev.data.ChangedPaths)
		assert.Nil(t, ev.data.PreviousObject)
		assert.NotNil(t, ev.data.Object)
	})

	t.Run("delete with an unknown Session", func(t *testing.T) {
		deleted := newUpdatedService(svc, func(svc *corev1.Service) {
			svc.Metadata.ActorRef = &metav1.ObjectReference{Uid: uuid.NewString(), Name: "gone"}
		})

		ev, err := tst.srv.newResourceEvent(tst.ctx, kind, newDeleteEvent(deleted))
		require.Nil(t, err)
		assert.Equal(t, "com.octelium.core.v1.Service.deleted", ev.typ)
		assert.Equal(t, svc.Metadata.ResourceVersion, ev.data.PreviousResourceVersion)
		require.NotNil(t, ev.data.Actor)
		assert.Nil(t, ev.data.Actor.UserRef)
		assert.Equal(t, deleted.Metadata.ActorRef.Uid, ev.data.Actor.SessionRef.Uid)
	})

	t.Run("system hidden", func(t *testing.T) {
		hidden := proto.CloneOf(svc)
		hidden.Metadata.IsSystemHidden = true

		ev, err := tst.srv.newResourceEvent(tst.ctx, kind, newCreateEvent(hidden))
		require.Nil(t, err)
		assert.Nil(t, ev)

		ev, err = tst.srv.newResourceEvent(tst.ctx, kind, newUpdateEvent(svcNew, hidden))
		require.Nil(t, err)
		assert.Nil(t, ev)
	})

	t.Run("non v7 resourceVersion", func(t *testing.T) {
		old := proto.CloneOf(svc)
		old.Metadata.ResourceVersion = uuid.NewString()
		old.Metadata.UpdatedAt = pbutils.Timestamp(testBase.Add(time.Minute))

		ev, err := tst.srv.newResourceEvent(tst.ctx, kind, newCreateEvent(old))
		require.Nil(t, err)
		assert.Equal(t, testBase.Add(time.Minute), ev.time)
	})

	t.Run("invalid", func(t *testing.T) {
		_, err := tst.srv.newResourceEvent(tst.ctx, kind, newCreateEvent(&corev1.User{}))
		assert.NotNil(t, err)
	})
}

func TestResourceEventSecretKinds(t *testing.T) {
	tst := newTestServer(t)

	newMD := func() *metav1.Metadata {
		return &metav1.Metadata{
			Uid:             uuid.NewString(),
			Name:            "sec-1",
			ResourceVersion: vutils.UUIDv7(),
			Labels:          map[string]string{"a": "b"},
		}
	}

	for _, tc := range []struct {
		apiVersion string
		kind       string
		obj        func() umetav1.ResourceObjectI
	}{
		{
			apiVersion: "core/v1",
			kind:       "Secret",
			obj: func() umetav1.ResourceObjectI {
				return &corev1.Secret{
					ApiVersion: "core/v1", Kind: "Secret", Metadata: newMD(),
					Spec: &corev1.Secret_Spec{},
					Data: &corev1.Secret_Data{Type: &corev1.Secret_Data_Value{Value: "top-secret"}},
				}
			},
		},
		{
			apiVersion: "enterprise/v1",
			kind:       "Secret",
			obj: func() umetav1.ResourceObjectI {
				return &enterprisev1.Secret{
					ApiVersion: "enterprise/v1", Kind: "Secret", Metadata: newMD(),
					Spec: &enterprisev1.Secret_Spec{
						Data: &enterprisev1.Secret_Spec_Data{
							Type: &enterprisev1.Secret_Spec_Data_Value{Value: "top-secret"},
						},
					},
					Data: &enterprisev1.Secret_Data{Type: &enterprisev1.Secret_Data_Value{Value: "top-secret"}},
				}
			},
		},
		{
			apiVersion: "access/v1",
			kind:       "Secret",
			obj: func() umetav1.ResourceObjectI {
				return &accessv1.Secret{
					ApiVersion: "access/v1", Kind: "Secret", Metadata: newMD(),
					Data: &accessv1.Secret_Data{Type: &accessv1.Secret_Data_Value{Value: "top-secret"}},
				}
			},
		},
		{
			apiVersion: "cordium/v1",
			kind:       "Secret",
			obj: func() umetav1.ResourceObjectI {
				return &cordiumv1.Secret{
					ApiVersion: "cordium/v1", Kind: "Secret", Metadata: newMD(),
					Data: &cordiumv1.Secret_Data{Type: &cordiumv1.Secret_Data_Value{Value: "top-secret"}},
				}
			},
		},
		{
			apiVersion: "cordium/v1",
			kind:       "UserSecret",
			obj: func() umetav1.ResourceObjectI {
				return &cordiumv1.UserSecret{
					ApiVersion: "cordium/v1", Kind: "UserSecret", Metadata: newMD(),
					Spec: &cordiumv1.UserSecret_Spec{},
				}
			},
		},
	} {
		t.Run(tc.apiVersion+"/"+tc.kind, func(t *testing.T) {
			kind := notificationutils.GetKind(tc.apiVersion, tc.kind)
			require.NotNil(t, kind)

			oldObj := tc.obj()
			newObj := proto.CloneOf(oldObj)
			newObj.GetMetadata().LastResourceVersion = oldObj.GetMetadata().ResourceVersion
			newObj.GetMetadata().ResourceVersion = vutils.UUIDv7()

			ev, err := tst.srv.newResourceEvent(tst.ctx, kind, newUpdateEvent(newObj, oldObj))
			require.Nil(t, err)

			for _, obj := range []map[string]any{ev.data.Object.AsMap(), ev.data.PreviousObject.AsMap()} {
				assert.Equal(t, tc.apiVersion, obj["apiVersion"])
				assert.Equal(t, tc.kind, obj["kind"])
				assert.Contains(t, obj, "metadata")
				assert.Len(t, obj, 3)
			}

			assert.Equal(t, []string{"data"}, ev.data.ChangedPaths)

			payload, err := ev.getPayload(enterprisev1.Notification_Spec_Webhook_Payload_FULL)
			require.Nil(t, err)
			assert.NotContains(t, string(payload), "top-secret")

			labeled := proto.CloneOf(newObj)
			labeled.GetMetadata().Labels["a"] = "c"

			ev, err = tst.srv.newResourceEvent(tst.ctx, kind, newUpdateEvent(labeled, oldObj))
			require.Nil(t, err)
			assert.Equal(t, []string{"metadata.labels"}, ev.data.ChangedPaths)
		})
	}
}

func TestResourceEventSizeCap(t *testing.T) {
	tst := newTestServer(t)
	kind := notificationutils.GetKind("core/v1", "Service")

	svc := newTestService("svc.default", nil)
	svc.Metadata.Description = strings.Repeat("a", 150*1024)
	svcNew := newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Metadata.DisplayName = "new"
	})

	ev, err := tst.srv.newResourceEvent(tst.ctx, kind, newUpdateEvent(svcNew, svc))
	require.Nil(t, err)

	payload, err := ev.getPayload(enterprisev1.Notification_Spec_Webhook_Payload_FULL)
	require.Nil(t, err)
	assert.LessOrEqual(t, len(payload), maxEventSize)

	data := getPayloadData(t, payload)
	assert.True(t, data.IsTruncated)
	assert.NotNil(t, data.Object)
	assert.Nil(t, data.PreviousObject)

	svcHuge := newUpdatedService(svc, func(svc *corev1.Service) {
		svc.Metadata.Description = strings.Repeat("b", 300*1024)
	})

	ev, err = tst.srv.newResourceEvent(tst.ctx, kind, newUpdateEvent(svcHuge, svc))
	require.Nil(t, err)

	payload, err = ev.getPayload(enterprisev1.Notification_Spec_Webhook_Payload_FULL)
	require.Nil(t, err)
	assert.LessOrEqual(t, len(payload), maxEventSize)

	data = getPayloadData(t, payload)
	assert.True(t, data.IsTruncated)
	assert.Nil(t, data.Object)
	assert.Nil(t, data.PreviousObject)
	assert.Equal(t, []string{"metadata.description"}, data.ChangedPaths)

	small, err := tst.srv.newResourceEvent(tst.ctx, kind, newCreateEvent(newTestService("small", nil)))
	require.Nil(t, err)

	payload, err = small.getPayload(enterprisev1.Notification_Spec_Webhook_Payload_FULL)
	require.Nil(t, err)
	assert.False(t, getPayloadData(t, payload).IsTruncated)
}

func getPayloadData(t *testing.T, payload []byte) *enterprisev1.NotificationEvent_ResourceData {
	t.Helper()

	ce := &cloudEvent{}
	require.Nil(t, json.Unmarshal(payload, ce))

	ret := &enterprisev1.NotificationEvent_ResourceData{}
	require.Nil(t, protojson.Unmarshal(ce.Data, ret))

	return ret
}

func TestCELInput(t *testing.T) {
	tst := newTestServer(t)
	kind := notificationutils.GetKind("core/v1", "Service")

	ev, err := tst.srv.newResourceEvent(tst.ctx, kind,
		newCreateEvent(newTestService("svc.default", map[string]string{"tier": "critical"})))
	require.Nil(t, err)

	in, err := ev.getCELInput()
	require.Nil(t, err)

	event := in["ctx"].(map[string]any)["event"].(map[string]any)
	assert.Equal(t, ev.typ, event["type"])
	assert.Equal(t, "critical",
		event["data"].(map[string]any)["object"].(map[string]any)["metadata"].(map[string]any)["labels"].(map[string]any)["tier"])
}
