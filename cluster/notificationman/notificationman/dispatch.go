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
	"database/sql"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

const (
	maxDispatchWorkers         = 64
	maxDispatchPerNotification = 16
	dispatchInterval           = 1 * time.Second
	dispatchBatchSize          = 2048
	dispatchPauseDuration      = 30 * time.Second
	sendTimeoutMargin          = 10 * time.Second
	maxResponseBody            = 4096
	maxDrainBody               = 64 * 1024
	maxErrorLength             = 1024
)

var retrySchedule = []time.Duration{
	5 * time.Second,
	5 * time.Minute,
	30 * time.Minute,
	2 * time.Hour,
	5 * time.Hour,
	10 * time.Hour,
	14 * time.Hour,
	20 * time.Hour,
	24 * time.Hour,
}

type attemptResult struct {
	statusCode   int
	responseBody string
	retryAfter   time.Duration
	err          error
}

func (r *attemptResult) isSuccess() bool {
	return r.err == nil && r.statusCode >= 200 && r.statusCode < 300
}

func (r *attemptResult) getError() string {
	switch {
	case r.err != nil:
		return truncateString(r.err.Error(), maxErrorLength)
	case r.isSuccess():
		return ""
	default:
		return fmt.Sprintf("The receiver returned the status code %d", r.statusCode)
	}
}

func truncateString(arg string, n int) string {
	if len(arg) <= n {
		return arg
	}

	arg = arg[:n]
	for len(arg) > 0 && !utf8.ValidString(arg) {
		arg = arg[:len(arg)-1]
	}

	return arg
}

func (s *Server) triggerDispatch() {
	select {
	case s.dispatchCh <- struct{}{}:
	default:
	}
}

func (s *Server) runDispatcher(ctx context.Context) {
	ticker := time.NewTicker(dispatchInterval)
	defer ticker.Stop()

	for {
		s.dispatchDue(ctx)

		select {
		case <-ctx.Done():
			s.dispatchWG.Wait()
			return
		case <-ticker.C:
		case <-s.dispatchCh:
		}
	}
}

func (s *Server) getDispatchableUIDs() []string {
	var ret []string
	for _, n := range s.getNotifications() {
		if s.isActive(n) && !n.isSuspended() {
			ret = append(ret, n.uid())
		}
	}

	return ret
}

func (s *Server) canDispatch() bool {
	if len(s.dispatchSem) >= cap(s.dispatchSem) {
		return false
	}

	s.dispatchMu.Lock()
	isPaused := s.now().Before(s.dispatchPausedUntil)
	s.dispatchMu.Unlock()

	return !isPaused && s.keys.isReady(s.now())
}

func (s *Server) pauseDispatch() {
	s.dispatchMu.Lock()
	s.dispatchPausedUntil = s.now().Add(dispatchPauseDuration)
	s.dispatchMu.Unlock()
}

func (s *Server) dispatchDue(ctx context.Context) {
	if !s.canDispatch() {
		return
	}

	uids := s.getDispatchableUIDs()
	if len(uids) == 0 {
		return
	}

	deliveries, err := listDueDeliveries(ctx, s.db, s.now(), uids, maxDispatchPerNotification, dispatchBatchSize)
	if err != nil {
		if ctx.Err() == nil {
			zap.L().Warn("Could not list due Notification deliveries", zap.Error(err))
		}
		return
	}

	for _, d := range deliveries {
		n := s.getNotification(d.notificationUID)
		if !s.isActive(n) || n.isSuspended() || !s.acquireDelivery(n, d.id) {
			continue
		}

		s.dispatchWG.Add(1)
		go func() {
			defer s.dispatchWG.Done()
			defer s.releaseDelivery(n.uid(), d.id)

			s.dispatchDelivery(ctx, n, d)
		}()
	}
}

func (s *Server) dispatchDelivery(ctx context.Context, n *notification, d *delivery) {
	cur, err := getDelivery(ctx, s.db, d.id)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, errDeliveryNotFound) {
			zap.L().Warn("Could not get Notification delivery", zap.String("id", d.id), zap.Error(err))
		}
		return
	}

	if !cur.isDue(d.attemptCount, s.now()) {
		return
	}

	if _, err := s.attemptDelivery(ctx, n, cur); err != nil && ctx.Err() == nil {
		zap.L().Warn("Could not attempt Notification delivery", zap.String("id", d.id), zap.Error(err))
		s.pauseDispatch()
	}
}

func (d *delivery) isDue(attemptCount uint32, now time.Time) bool {
	return d.state == enterprisev1.NotificationDelivery_PENDING && d.attemptCount == attemptCount &&
		!d.nextAttemptAt.IsZero() && !d.nextAttemptAt.After(now)
}

func (s *Server) acquireDelivery(n *notification, id string) bool {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()

	if _, ok := s.inflight[id]; ok {
		return false
	}

	if s.inflightNum[n.uid()] >= n.getMaxConcurrency() {
		return false
	}

	select {
	case s.dispatchSem <- struct{}{}:
	default:
		return false
	}

	s.inflight[id] = struct{}{}
	s.inflightNum[n.uid()]++

	return true
}

func (s *Server) releaseDelivery(uid, id string) {
	s.dispatchMu.Lock()
	delete(s.inflight, id)
	s.inflightNum[uid]--
	if s.inflightNum[uid] <= 0 {
		delete(s.inflightNum, uid)
	}
	s.dispatchMu.Unlock()

	<-s.dispatchSem
	s.triggerDispatch()
}

func getRetryDelay(attempt uint32) time.Duration {
	idx := min(int(attempt)-1, len(retrySchedule)-1)
	delay := retrySchedule[max(idx, 0)]
	jitter := int(delay / 10)
	if jitter <= 0 {
		return delay
	}

	return delay - time.Duration(jitter) + time.Duration(utilrand.GetRandomRangeMath(0, 2*jitter))
}

func parseRetryAfter(arg string, now time.Time) time.Duration {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return 0
	}

	if secs, err := strconv.ParseInt(arg, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(min(secs, int64(48*time.Hour/time.Second))) * time.Second
	}

	if t, err := http.ParseTime(arg); err == nil && t.After(now) {
		return min(t.Sub(now), 48*time.Hour)
	}

	return 0
}

func (s *Server) attemptDelivery(ctx context.Context, n *notification, d *delivery) (*attemptRecord, error) {
	startedAt := s.now()
	res := s.send(ctx, n, d, startedAt)
	finishedAt := s.now()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	d.attemptCount++
	d.updatedAt = finishedAt

	switch {
	case res.isSuccess():
		d.state = enterprisev1.NotificationDelivery_SUCCEEDED
		d.nextAttemptAt = time.Time{}
	case d.isTest, res.statusCode == http.StatusGone, d.attemptCount >= n.getMaxAttempts():
		d.state = enterprisev1.NotificationDelivery_FAILED
		d.nextAttemptAt = time.Time{}
	default:
		next := finishedAt.Add(getRetryDelay(d.attemptCount))
		if res.retryAfter > 0 &&
			(res.statusCode == http.StatusTooManyRequests || res.statusCode == http.StatusServiceUnavailable) {
			if retryAt := finishedAt.Add(res.retryAfter); retryAt.After(next) {
				next = retryAt
			}
		}

		if next.After(d.createdAt.Add(n.getRetryWindow())) {
			d.state = enterprisev1.NotificationDelivery_FAILED
			d.nextAttemptAt = time.Time{}
		} else {
			d.state = enterprisev1.NotificationDelivery_PENDING
			d.nextAttemptAt = next
		}
	}

	a := &attemptRecord{
		deliveryID:   d.id,
		attempt:      d.attemptCount,
		startedAt:    startedAt,
		duration:     finishedAt.Sub(startedAt),
		statusCode:   res.statusCode,
		err:          res.getError(),
		responseBody: res.responseBody,
	}

	var st *notificationState
	isUpdated := false

	dbCtx := context.WithoutCancel(ctx)

	if err := s.withTx(dbCtx, func(tx *sql.Tx) error {
		var err error
		st = nil

		isUpdated, err = updatePendingDelivery(dbCtx, tx, d)
		if err != nil || !isUpdated {
			return err
		}

		if err := insertAttempt(dbCtx, tx, a); err != nil {
			return err
		}

		if d.isTest {
			return nil
		}

		st, err = getNotificationState(dbCtx, tx, n.uid())
		if err != nil {
			return err
		}

		if res.isSuccess() {
			st.consecutiveFailures = 0
			st.failingSince = time.Time{}
			st.lastSuccessAt = startedAt
		} else {
			if isFailureStreakReset(n, st) {
				st.consecutiveFailures = 0
				st.failingSince = time.Time{}
			}
			st.consecutiveFailures++
			if st.failingSince.IsZero() {
				st.failingSince = startedAt
			}
			st.lastFailureAt = startedAt
			st.lastError = a.err
		}

		return saveNotificationState(dbCtx, tx, st)
	}); err != nil {
		return nil, err
	}

	if !isUpdated {
		return a, nil
	}

	if !d.isTest && d.state != enterprisev1.NotificationDelivery_PENDING {
		s.mu.Lock()
		if s.backlog[n.uid()] > 0 {
			s.backlog[n.uid()]--
		}
		s.mu.Unlock()

		addDeliveries(ctx, d.state, 1)
	}

	if st != nil {
		s.updateStateAfterAttempt(ctx, n, st, res, finishedAt)
	}

	return a, nil
}

func isFailureStreakReset(n *notification, st *notificationState) bool {
	status := n.n.GetStatus()

	return !st.failingSince.IsZero() &&
		status.GetState() == enterprisev1.Notification_Status_ACTIVE &&
		status.GetStateUpdatedAt() != nil &&
		st.failingSince.Before(status.GetStateUpdatedAt().AsTime())
}

func (s *Server) updateStateAfterAttempt(ctx context.Context,
	n *notification, st *notificationState, res *attemptResult, now time.Time) {
	cur := n.n.GetStatus().GetState()
	if latest := s.getNotification(n.uid()); latest != nil {
		cur = latest.n.GetStatus().GetState()
	}

	var state enterprisev1.Notification_Status_State
	var msg string

	switch {
	case res.isSuccess():
		state = enterprisev1.Notification_Status_ACTIVE
	case res.statusCode == http.StatusGone:
		state = enterprisev1.Notification_Status_SUSPENDED
		msg = "The receiver returned 410 Gone"
	case now.Sub(st.failingSince) >= suspendAfter:
		state = enterprisev1.Notification_Status_SUSPENDED
		msg = "No successful attempt for 72 hours"
	case isConfigError(res.err):
		state = enterprisev1.Notification_Status_ERROR
		msg = st.lastError
	case st.consecutiveFailures >= failingThreshold:
		state = enterprisev1.Notification_Status_FAILING
		msg = st.lastError
	default:
		return
	}

	if state == cur {
		return
	}

	if err := s.setStatus(ctx, n.uid(), state, msg,
		enterprisev1.Notification_Status_ACTIVE,
		enterprisev1.Notification_Status_FAILING,
		enterprisev1.Notification_Status_ERROR); err != nil && ctx.Err() == nil {
		zap.L().Warn("Could not set Notification state", zap.String("name", n.n.Metadata.Name), zap.Error(err))
	}
}

func (s *Server) send(ctx context.Context, n *notification, d *delivery, startedAt time.Time) *attemptResult {
	ctx, cancel := context.WithTimeout(ctx, n.getTimeout()+sendTimeoutMargin)
	defer cancel()

	req, err := s.newRequest(ctx, n, d, startedAt)
	if err != nil {
		return &attemptResult{err: err}
	}

	client, err := s.clients.get(n, req.URL.Scheme)
	if err != nil {
		return &attemptResult{err: err}
	}

	resp, err := client.Do(req)
	if err != nil {
		var cerr *configError
		if errors.As(err, &cerr) {
			return &attemptResult{err: cerr}
		}

		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return &attemptResult{err: err}
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBody))

	return &attemptResult{
		statusCode:   resp.StatusCode,
		responseBody: truncateString(strings.ToValidUTF8(string(body), ""), maxResponseBody),
		retryAfter:   parseRetryAfter(resp.Header.Get("Retry-After"), s.now()),
	}
}

func (s *Server) getEndpointURL(ctx context.Context,
	endpoint *enterprisev1.Notification_Spec_Webhook_Endpoint) (*url.URL, error) {
	switch endpoint.GetType().(type) {
	case *enterprisev1.Notification_Spec_Webhook_Endpoint_Url:
		ret, err := notificationutils.ParseWebhookURL(endpoint.GetUrl())
		if err != nil {
			return nil, &configError{err: err}
		}

		return ret, nil
	case *enterprisev1.Notification_Spec_Webhook_Endpoint_FromSecret:
		value, err := s.secrets.get(ctx, endpoint.GetFromSecret())
		if err != nil {
			return nil, err
		}

		ret, err := notificationutils.ParseWebhookURL(strings.TrimSpace(value))
		if err != nil {
			return nil, newConfigError("Invalid Secret %s: %s", endpoint.GetFromSecret(), err)
		}

		return ret, nil
	default:
		return nil, newConfigError("The webhook endpoint is not set")
	}
}

func (s *Server) newRequest(ctx context.Context,
	n *notification, d *delivery, startedAt time.Time) (*http.Request, error) {
	webhook := n.n.GetSpec().GetWebhook()
	if webhook == nil {
		return nil, newConfigError("The Notification has no webhook")
	}

	signers := s.keys.getSigners(startedAt)
	if len(signers) == 0 {
		return nil, errors.Errorf("The Notification signing keys are not ready yet")
	}

	u, err := s.getEndpointURL(ctx, webhook.Endpoint)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(d.payload))
	if err != nil {
		return nil, newConfigError("Invalid webhook URL")
	}

	for _, hdr := range webhook.Headers {
		if hdr.Key == "" || notificationutils.IsReservedHeader(hdr.Key) {
			continue
		}
		req.Header.Set(hdr.Key, hdr.Value)
	}

	timestamp := startedAt.Unix()
	endpointID := getEndpointID(n.uid())

	var signatures []string
	for _, key := range signers {
		signatures = append(signatures, signV2a(key, endpointID, d.id, timestamp, d.payload))
	}

	if hmacCfg := webhook.GetSignature().GetHmac(); hmacCfg != nil {
		for _, ref := range []*enterprisev1.Notification_Spec_SecretRef{hmacCfg.Secret, hmacCfg.PreviousSecret} {
			if ref.GetFromSecret() == "" {
				continue
			}

			value, err := s.secrets.get(ctx, ref.GetFromSecret())
			if err != nil {
				return nil, err
			}

			secret, err := parseHMACSecret(value)
			if err != nil {
				return nil, newConfigError("Invalid HMAC secret %s: %s", ref.GetFromSecret(), err)
			}

			signatures = append(signatures, signV1(secret, d.id, timestamp, d.payload))
		}
	}

	if err := s.setAuthHeader(ctx, req, webhook.Auth); err != nil {
		return nil, err
	}

	if d.isCustom {
		req.Header.Set("Content-Type", customContentType)
	} else {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Webhook-Id", d.id)
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(timestamp, 10))
	req.Header.Set("Webhook-Signature", strings.Join(signatures, " "))

	return req, nil
}

func getEndpointID(uid string) string {
	return "ep_" + uid
}

func (s *Server) setAuthHeader(ctx context.Context, req *http.Request, auth *enterprisev1.Notification_Spec_Webhook_Auth) error {
	switch auth.GetType().(type) {
	case *enterprisev1.Notification_Spec_Webhook_Auth_Bearer_:
		value, err := s.secrets.get(ctx, auth.GetBearer().GetFromSecret())
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(value))
	case *enterprisev1.Notification_Spec_Webhook_Auth_Basic_:
		value, err := s.secrets.get(ctx, auth.GetBasic().GetPassword().GetFromSecret())
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Basic "+
			base64.StdEncoding.EncodeToString([]byte(auth.GetBasic().Username+":"+value)))
	case *enterprisev1.Notification_Spec_Webhook_Auth_Custom_:
		custom := auth.GetCustom()
		if custom.Header == "" || notificationutils.IsReservedHeader(custom.Header) {
			return newConfigError("Invalid custom auth header: %s", custom.Header)
		}
		value, err := s.secrets.get(ctx, custom.GetValue().GetFromSecret())
		if err != nil {
			return err
		}
		req.Header.Set(custom.Header, strings.TrimSpace(value))
	}

	return nil
}
