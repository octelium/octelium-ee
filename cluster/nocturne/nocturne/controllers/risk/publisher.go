// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"context"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/ovutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	oc "github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

const (
	publishInterval        = 10 * time.Second
	publishSyncInterval    = time.Hour
	publishExpiryTolerance = time.Minute
	publishScoreGrace      = 10 * time.Minute
	publishConfirmedPeriod = 30 * 24 * time.Hour
	maxPublishesPerTick    = 200
	publishPageSize        = 200
)

type Publisher struct {
	octeliumC octeliumc.ClientInterface
	c         riskv1.MainServiceClient
	published map[string]*publishedRisk
	syncedAt  time.Time
}

type publishedRisk struct {
	ref  *metav1.ObjectReference
	risk *corev1.RiskState
}

func newMainClient(ctx context.Context) (riskv1.MainServiceClient, error) {
	var host string
	switch {
	case ovutils.IsMockMode():
		host = "localhost:40002"
	case ldflags.IsTest():
		host = "localhost:32126"
	default:
		host = "octeliumee-riskman.octelium.svc:8080"
	}

	grpcOpts, err := oc.DefaultDialOpts(ctx)
	if err != nil {
		return nil, err
	}

	conn, err := grpc.NewClient(host, grpcOpts...)
	if err != nil {
		return nil, err
	}

	return riskv1.NewMainServiceClient(conn), nil
}

func NewPublisher(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Publisher, error) {
	c, err := newMainClient(ctx)
	if err != nil {
		return nil, err
	}

	return newPublisher(octeliumC, c), nil
}

func newPublisher(octeliumC octeliumc.ClientInterface, c riskv1.MainServiceClient) *Publisher {
	return &Publisher{
		octeliumC: octeliumC,
		c:         c,
		published: make(map[string]*publishedRisk),
	}
}

func (p *Publisher) Run(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(publishInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := p.publish(ctx, time.Now()); err != nil {
					zap.L().Warn("Could not publish risk", zap.Error(err))
				}
			}
		}
	}()
}

func (p *Publisher) getDesired(ctx context.Context) ([]*riskv1.EntityRisk, bool, error) {
	cc, err := p.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return nil, false, err
	}

	var ret []*riskv1.EntityRisk
	if cc.Spec.GetPublication().GetIsDisabled() {
		return ret, false, nil
	}

	for page := uint32(0); ; page++ {
		itemList, err := p.c.ListEntityRisk(ctx, &riskv1.ListEntityRiskOptions{
			Common: &metav1.CommonListOptions{
				Page:         page,
				ItemsPerPage: publishPageSize,
			},
		})
		if err != nil {
			return nil, false, err
		}

		for _, itm := range itemList.Items {
			if itm.Level != corev1.RiskState_LEVEL_UNSET && itm.Score > 0 {
				ret = append(ret, itm)
			}
		}

		if !itemList.ListResponseMeta.GetHasMore() {
			return ret, true, nil
		}
	}
}

func getKey(ref *metav1.ObjectReference) string {
	return ref.Kind + ":" + ref.Uid
}

func getRiskState(itm *riskv1.EntityRisk, now time.Time) *corev1.RiskState {
	expiresAt := now.Add(publishConfirmedPeriod)
	if itm.ExpiresAt != nil {
		expiresAt = itm.ExpiresAt.AsTime()
	}
	if len(itm.Contributions) > 0 && itm.Contributions[0].ScoreExpiresAt != nil {
		if scoreAt := itm.Contributions[0].ScoreExpiresAt.AsTime().Add(publishScoreGrace); scoreAt.Before(expiresAt) {
			expiresAt = scoreAt
		}
	}

	return &corev1.RiskState{
		Level:     itm.Level,
		Score:     itm.Score,
		UpdatedAt: pbutils.Timestamp(now),
		ExpiresAt: pbutils.Timestamp(expiresAt),
	}
}

func getPublishedOptions(level corev1.RiskState_Level, page uint32) *rmetav1.ListOptions {
	return &rmetav1.ListOptions{
		Paginate:     true,
		Page:         page,
		ItemsPerPage: publishPageSize,
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.risk.level", level.String()),
		},
		OrderBy: []*rmetav1.ListOptions_OrderBy{
			{
				Type: rmetav1.ListOptions_OrderBy_TYPE_CREATED_AT,
			},
		},
	}
}

func (p *Publisher) syncPublished(ctx context.Context, now time.Time) error {
	if !p.syncedAt.IsZero() && now.Sub(p.syncedAt) < publishSyncInterval {
		return nil
	}

	published := make(map[string]*publishedRisk)
	for level := range corev1.RiskState_Level_name {
		if level == int32(corev1.RiskState_LEVEL_UNSET) {
			continue
		}

		for page := uint32(0); ; page++ {
			usrList, err := p.octeliumC.CoreC().ListUser(ctx, getPublishedOptions(corev1.RiskState_Level(level), page))
			if err != nil {
				return err
			}
			for _, usr := range usrList.Items {
				ref := umetav1.GetObjectReference(usr)
				published[getKey(ref)] = &publishedRisk{ref: ref, risk: usr.Status.Risk}
			}
			if !usrList.ListResponseMeta.GetHasMore() {
				break
			}
		}

		for page := uint32(0); ; page++ {
			sessList, err := p.octeliumC.CoreC().ListSession(ctx, getPublishedOptions(corev1.RiskState_Level(level), page))
			if err != nil {
				return err
			}
			for _, sess := range sessList.Items {
				ref := umetav1.GetObjectReference(sess)
				published[getKey(ref)] = &publishedRisk{ref: ref, risk: sess.Status.Risk}
			}
			if !sessList.ListResponseMeta.GetHasMore() {
				break
			}
		}
	}

	p.published = published
	p.syncedAt = now

	return nil
}

func (p *Publisher) publish(ctx context.Context, now time.Time) error {
	desired, isEnabled, err := p.getDesired(ctx)
	if err != nil {
		return err
	}

	if err := p.syncPublished(ctx, now); err != nil {
		return err
	}

	writes := 0
	desiredKeys := make(map[string]struct{}, len(desired))

	for _, itm := range desired {
		desiredKeys[getKey(itm.EntityRef)] = struct{}{}
	}

	for _, itm := range desired {
		if writes >= maxPublishesPerTick {
			return nil
		}

		key := getKey(itm.EntityRef)
		risk := getRiskState(itm, now)

		if cur := p.published[key]; cur != nil && !needsRiskUpdate(cur.risk, risk, now) {
			continue
		}

		cur, isWritten, err := p.setRisk(ctx, itm.EntityRef, risk, now)
		if err != nil {
			zap.L().Warn("Could not publish risk", zap.String("key", key), zap.Error(err))
			continue
		}
		if isWritten {
			writes++
		}
		if cur != nil {
			p.published[key] = &publishedRisk{ref: itm.EntityRef, risk: cur}
		}
	}

	for key, itm := range p.published {
		if _, ok := desiredKeys[key]; ok {
			continue
		}
		if writes >= maxPublishesPerTick {
			return nil
		}

		if isEnabled {
			risk, err := p.c.GetEntityRisk(ctx, &riskv1.GetEntityRiskRequest{EntityRef: itm.ref})
			switch {
			case err == nil:
				if risk.Level != corev1.RiskState_LEVEL_UNSET && risk.Score > 0 {
					continue
				}
			case !grpcerr.IsNotFound(err):
				zap.L().Warn("Could not get entity risk", zap.String("key", key), zap.Error(err))
				continue
			}
		}

		_, isWritten, err := p.setRisk(ctx, itm.ref, nil, now)
		if err != nil {
			zap.L().Warn("Could not clear risk", zap.String("key", key), zap.Error(err))
			continue
		}
		if isWritten {
			writes++
		}
		delete(p.published, key)
	}

	return nil
}

func needsRiskUpdate(cur, desired *corev1.RiskState, now time.Time) bool {
	switch {
	case desired == nil:
		return cur != nil
	case cur == nil, cur.Level != desired.Level, cur.Score != desired.Score:
		return true
	}

	curAt, desiredAt := cur.ExpiresAt.AsTime(), desired.ExpiresAt.AsTime()
	if desiredAt.Before(curAt) {
		return curAt.Sub(desiredAt) > publishExpiryTolerance
	}

	return curAt.Sub(now) < desiredAt.Sub(now)/2
}

func (p *Publisher) setRisk(ctx context.Context,
	ref *metav1.ObjectReference, risk *corev1.RiskState, now time.Time) (*corev1.RiskState, bool, error) {
	opts := &rmetav1.GetOptions{Uid: ref.Uid}

	switch ref.Kind {
	case ucorev1.KindUser:
		usr, err := p.octeliumC.CoreC().GetUser(ctx, opts)
		if err != nil {
			if grpcerr.IsNotFound(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		if !needsRiskUpdate(usr.Status.Risk, risk, now) {
			return usr.Status.Risk, false, nil
		}
		usr.Status.Risk = risk
		_, err = p.octeliumC.CoreC().UpdateUser(ctx, usr)
		return risk, err == nil, err
	case ucorev1.KindSession:
		sess, err := p.octeliumC.CoreC().GetSession(ctx, opts)
		if err != nil {
			if grpcerr.IsNotFound(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		if !needsRiskUpdate(sess.Status.Risk, risk, now) {
			return sess.Status.Risk, false, nil
		}
		sess.Status.Risk = risk
		_, err = p.octeliumC.CoreC().UpdateSession(ctx, sess)
		return risk, err == nil, err
	default:
		return nil, false, nil
	}
}
