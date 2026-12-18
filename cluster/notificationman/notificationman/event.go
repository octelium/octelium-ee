// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/octelium/octelium-ee/cluster/common/diffutils"
	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	specVersion      = "1.0"
	dataContentType  = "application/json"
	contentType      = "application/cloudevents+json; charset=utf-8"
	userAgent        = "Octelium-Notification/1.0"
	maxEventSize     = 256 * 1024
	eventTimeFormat  = "2006-01-02T15:04:05.999Z07:00"
	eventIDNamespace = "https://octelium.com/notifications/v1"
)

var eventIDNS = uuid.NewSHA1(uuid.NameSpaceURL, []byte(eventIDNamespace))

type cloudEvent struct {
	SpecVersion     string          `json:"specversion"`
	ID              string          `json:"id"`
	Source          string          `json:"source"`
	Type            string          `json:"type"`
	Subject         string          `json:"subject"`
	Time            string          `json:"time"`
	DataContentType string          `json:"datacontenttype"`
	Data            json.RawMessage `json:"data"`
}

type eventInfo struct {
	id      string
	typ     string
	subject string
	time    time.Time
}

type resourceEvent struct {
	eventInfo
	kind   *notificationutils.Kind
	action string
	source string
	obj    umetav1.ResourceObjectI
	oldObj umetav1.ResourceObjectI
	data   *enterprisev1.NotificationEvent_ResourceData

	actorErr     error
	changedPaths []string

	fullPayload []byte
	thinPayload []byte
}

func getEventID(typ, uid, resourceVersion string) string {
	return uuid.NewSHA1(eventIDNS, []byte(fmt.Sprintf("%s/%s/%s", typ, uid, resourceVersion))).String()
}

func getTimeFromUUID(arg string) (time.Time, bool) {
	u, err := uuid.Parse(arg)
	if err != nil || u.Version() != 7 {
		return time.Time{}, false
	}

	sec, nsec := u.Time().UnixTime()
	return time.Unix(sec, nsec).UTC(), true
}

func formatEventTime(t time.Time) string {
	return t.UTC().Truncate(time.Millisecond).Format(eventTimeFormat)
}

func marshalData(msg proto.Message) ([]byte, error) {
	jsonBytes, err := protojson.MarshalOptions{}.Marshal(msg)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := json.Compact(&buf, jsonBytes); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func marshalCloudEvent(info *eventInfo, source string, data []byte) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)

	if err := enc.Encode(&cloudEvent{
		SpecVersion:     specVersion,
		ID:              info.id,
		Source:          source,
		Type:            info.typ,
		Subject:         info.subject,
		Time:            formatEventTime(info.time),
		DataContentType: dataContentType,
		Data:            data,
	}); err != nil {
		return nil, err
	}

	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func getSource(domain string) string {
	return fmt.Sprintf("https://%s", domain)
}

func decodeObject(kind *notificationutils.Kind, arg *anypb.Any) (umetav1.ResourceObjectI, error) {
	if arg == nil {
		return nil, errors.Errorf("Nil watch event item")
	}

	obj, err := ovutils.NewResourceObject(kind.API, kind.Version, kind.Kind)
	if err != nil {
		return nil, err
	}

	if err := pbutils.AnyToMessage(arg, obj); err != nil {
		return nil, err
	}

	return obj, nil
}

func (s *Server) newResourceEvent(ctx context.Context,
	kind *notificationutils.Kind, arg *rmetav1.WatchEvent_Event) (*resourceEvent, error) {
	ret := &resourceEvent{
		kind:   kind,
		source: getSource(s.getClusterConfig().domain),
	}

	var err error

	switch arg.Type.(type) {
	case *rmetav1.WatchEvent_Event_Create_:
		ret.action = notificationutils.ActionCreated
		ret.obj, err = decodeObject(kind, arg.GetCreate().GetItem())
	case *rmetav1.WatchEvent_Event_Update_:
		ret.action = notificationutils.ActionUpdated
		ret.obj, err = decodeObject(kind, arg.GetUpdate().GetNewItem())
		if err == nil {
			ret.oldObj, err = decodeObject(kind, arg.GetUpdate().GetOldItem())
		}
	case *rmetav1.WatchEvent_Event_Delete_:
		ret.action = notificationutils.ActionDeleted
		ret.obj, err = decodeObject(kind, arg.GetDelete().GetItem())
	default:
		return nil, errors.Errorf("Unknown watch event type")
	}
	if err != nil {
		return nil, err
	}

	md := ret.obj.GetMetadata()
	if md == nil {
		return nil, errors.Errorf("Nil watch event item metadata")
	}

	if md.IsSystemHidden || (ret.oldObj != nil && ret.oldObj.GetMetadata().GetIsSystemHidden()) {
		return nil, nil
	}

	ret.typ = notificationutils.GetEventType(kind.APIVersion(), kind.Kind, ret.action)
	ret.subject = notificationutils.GetSubject(kind.APIVersion(), kind.Kind, md.Name)
	ret.id = getEventID(ret.typ, md.Uid, md.ResourceVersion)

	if t, ok := getTimeFromUUID(md.ResourceVersion); ok {
		ret.time = t
	} else if md.UpdatedAt.IsValid() {
		ret.time = md.UpdatedAt.AsTime()
	} else {
		ret.time = s.now()
	}

	ret.data = &enterprisev1.NotificationEvent_ResourceData{
		ResourceRef: umetav1.GetObjectReference(ret.obj),
	}

	if ret.action != notificationutils.ActionCreated {
		ret.data.PreviousResourceVersion = md.LastResourceVersion
	}

	if md.ActorRef != nil && (md.ActorRef.Uid != "" || md.ActorRef.Name != "") {
		ret.data.Actor = &enterprisev1.NotificationEvent_Actor{
			SessionRef: md.ActorRef,
			Operation:  md.ActorOperation,
		}
		ret.data.Actor.UserRef, ret.actorErr = s.actors.getSessionUserRef(ctx, md.ActorRef)
	}

	if ret.action == notificationutils.ActionUpdated {
		ret.changedPaths = diffutils.GetChangedPaths(ret.oldObj, ret.obj)
		ret.data.ChangedPaths = diffutils.CollapseChangedPaths(ret.changedPaths)
	}

	if ret.data.Object, err = getEventObject(kind, ret.obj); err != nil {
		return nil, err
	}

	if ret.oldObj != nil {
		if ret.data.PreviousObject, err = getEventObject(kind, ret.oldObj); err != nil {
			return nil, err
		}
	}

	return ret, nil
}

func getEventObject(kind *notificationutils.Kind, obj umetav1.ResourceObjectI) (*structpb.Struct, error) {
	if !notificationutils.IsSecretKind(kind.Kind) {
		return pbutils.MessageToStruct(obj)
	}

	md, err := pbutils.MessageToStruct(obj.GetMetadata())
	if err != nil {
		return nil, err
	}

	return &structpb.Struct{
		Fields: map[string]*structpb.Value{
			"apiVersion": structpb.NewStringValue(kind.APIVersion()),
			"kind":       structpb.NewStringValue(kind.Kind),
			"metadata":   structpb.NewStructValue(md),
		},
	}, nil
}

func (e *resourceEvent) getPayload(mode enterprisev1.Notification_Spec_Webhook_Payload_Mode) ([]byte, error) {
	if mode == enterprisev1.Notification_Spec_Webhook_Payload_THIN {
		if e.thinPayload == nil {
			data := proto.CloneOf(e.data)
			data.Object = nil
			data.PreviousObject = nil

			payload, err := e.marshal(data)
			if err != nil {
				return nil, err
			}
			e.thinPayload = payload
		}

		return e.thinPayload, nil
	}

	if e.fullPayload == nil {
		data := proto.CloneOf(e.data)

		payload, err := e.marshal(data)
		if err != nil {
			return nil, err
		}

		if len(payload) > maxEventSize && data.PreviousObject != nil {
			data.PreviousObject = nil
			data.IsTruncated = true
			if payload, err = e.marshal(data); err != nil {
				return nil, err
			}
		}

		if len(payload) > maxEventSize && data.Object != nil {
			data.Object = nil
			data.IsTruncated = true
			if payload, err = e.marshal(data); err != nil {
				return nil, err
			}
		}

		e.fullPayload = payload
	}

	return e.fullPayload, nil
}

func (e *resourceEvent) marshal(data *enterprisev1.NotificationEvent_ResourceData) ([]byte, error) {
	dataBytes, err := marshalData(data)
	if err != nil {
		return nil, err
	}

	return marshalCloudEvent(&e.eventInfo, e.source, dataBytes)
}

func (e *resourceEvent) getCELInput() (map[string]any, error) {
	dataBytes, err := marshalData(e.data)
	if err != nil {
		return nil, err
	}

	envelope, err := marshalCloudEvent(&e.eventInfo, e.source, dataBytes)
	if err != nil {
		return nil, err
	}

	eventMap := make(map[string]any)
	if err := json.Unmarshal(envelope, &eventMap); err != nil {
		return nil, err
	}

	return map[string]any{
		"ctx": map[string]any{
			"event": eventMap,
		},
	}, nil
}

func newSystemEventInfo(n *enterprisev1.Notification, action string, now time.Time) *eventInfo {
	return &eventInfo{
		id:      uuid.Must(uuid.NewV7()).String(),
		typ:     notificationutils.GetEventType(uenterprisev1.APIVersion, uenterprisev1.KindNotification, action),
		subject: notificationutils.GetSubject(uenterprisev1.APIVersion, uenterprisev1.KindNotification, n.Metadata.Name),
		time:    now,
	}
}

func getNotificationRef(n *enterprisev1.Notification) *metav1.ObjectReference {
	return &metav1.ObjectReference{
		ApiVersion: uenterprisev1.APIVersion,
		Kind:       uenterprisev1.KindNotification,
		Uid:        n.Metadata.Uid,
		Name:       n.Metadata.Name,
	}
}

func getTestPayload(info *eventInfo, source string, n *enterprisev1.Notification) ([]byte, error) {
	data, err := marshalData(&enterprisev1.NotificationEvent_TestData{
		NotificationRef: getNotificationRef(n),
	})
	if err != nil {
		return nil, err
	}

	return marshalCloudEvent(info, source, data)
}

func getEventsDroppedPayload(info *eventInfo, source string,
	data *enterprisev1.NotificationEvent_EventsDroppedData) ([]byte, error) {
	dataBytes, err := marshalData(data)
	if err != nil {
		return nil, err
	}

	return marshalCloudEvent(info, source, dataBytes)
}
