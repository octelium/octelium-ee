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
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/encoding/protojson"
)

const customContentType = "application/json"

func (n *notification) getPayloadMode() enterprisev1.Notification_Spec_Webhook_Payload_Mode {
	return n.n.GetSpec().GetWebhook().GetPayload().GetMode()
}

func (n *notification) getPayloadEval() string {
	return n.n.GetSpec().GetWebhook().GetPayload().GetEval()
}

func newCELInput(event []byte) (map[string]any, error) {
	eventMap := make(map[string]any)
	if err := json.Unmarshal(event, &eventMap); err != nil {
		return nil, err
	}

	return map[string]any{
		"ctx": map[string]any{
			"event": eventMap,
		},
	}, nil
}

func (s *Server) evalPayload(ctx context.Context, exp string, input map[string]any) ([]byte, error) {
	ret, err := s.celEngine.EvalPolicyString(ctx, fmt.Sprintf("json.encode(\n%s\n)", exp), input)
	if err != nil {
		return nil, err
	}

	if !strings.HasPrefix(ret, "{") {
		return nil, errors.Errorf("The result must be a map")
	}

	if len(ret) > maxEventSize {
		return nil, errors.Errorf("The result is larger than %d bytes", maxEventSize)
	}

	return []byte(ret), nil
}

func (s *Server) setCustomPayload(ctx context.Context,
	d *delivery, exp string, event []byte, input map[string]any) error {
	payload, err := s.evalPayload(ctx, exp, input)
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if err != nil {
		d.state = enterprisev1.NotificationDelivery_FAILED
		d.nextAttemptAt = time.Time{}
		d.payload = []byte{}
		d.event = event
		d.err = truncateString(fmt.Sprintf("Could not evaluate the payload: %s", err), maxErrorLength)
		return nil
	}

	d.setPayload(payload, true)

	return nil
}

func (d *delivery) setPayload(payload []byte, isCustom bool) {
	d.payload = payload
	d.isCustom = isCustom
	d.event = nil
	d.err = ""
}

func (s *Server) newResourceDelivery(ctx context.Context,
	n *notification, in *filterInput, now time.Time) (*delivery, error) {
	rev := in.event

	exp := n.getPayloadEval()
	if exp == "" {
		payload, err := rev.getPayload(n.getPayloadMode())
		if err != nil {
			return nil, err
		}

		return newDelivery(n.uid(), &rev.eventInfo, payload, false, now), nil
	}

	event, err := rev.getEvent()
	if err != nil {
		return nil, err
	}

	input, err := in.getCELInput()
	if err != nil {
		return nil, err
	}

	ret := newDelivery(n.uid(), &rev.eventInfo, nil, false, now)
	if err := s.setCustomPayload(ctx, ret, exp, event, input); err != nil {
		return nil, err
	}

	return ret, nil
}

func (s *Server) newSystemDelivery(ctx context.Context,
	n *notification, info *eventInfo, event []byte, isTest bool, now time.Time) (*delivery, error) {
	ret := newDelivery(n.uid(), info, event, isTest, now)

	if exp := n.getPayloadEval(); exp != "" {
		input, err := newCELInput(event)
		if err != nil {
			return nil, err
		}

		if err := s.setCustomPayload(ctx, ret, exp, event, input); err != nil {
			return nil, err
		}
	}

	return ret, nil
}

func (s *Server) reevaluatePayload(ctx context.Context, n *notification, d *delivery) error {
	if exp := n.getPayloadEval(); exp != "" {
		input, err := newCELInput(d.event)
		if err != nil {
			return err
		}

		return s.setCustomPayload(ctx, d, exp, d.event, input)
	}

	payload, err := getStoredEventPayload(d, n.getPayloadMode())
	if err != nil {
		return err
	}

	d.setPayload(payload, false)

	return nil
}

func getStoredEventPayload(d *delivery, mode enterprisev1.Notification_Spec_Webhook_Payload_Mode) ([]byte, error) {
	if !slices.Contains(resourceActions, d.eventType[strings.LastIndex(d.eventType, ".")+1:]) {
		return d.event, nil
	}

	event := &cloudEvent{}
	if err := json.Unmarshal(d.event, event); err != nil {
		return nil, err
	}

	rev := &resourceEvent{
		eventInfo: eventInfo{
			id:      d.eventID,
			typ:     d.eventType,
			subject: d.eventSubject,
			time:    d.eventTime,
		},
		source: event.Source,
		data:   &enterprisev1.NotificationEvent_ResourceData{},
	}

	if err := protojson.Unmarshal(event.Data, rev.data); err != nil {
		return nil, err
	}

	return rev.getPayload(mode)
}
