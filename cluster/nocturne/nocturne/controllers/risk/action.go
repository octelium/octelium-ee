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
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	actionSweepInterval   = time.Minute
	actionCleanupInterval = time.Hour
	actionRetention       = 90 * 24 * time.Hour
)

type stateErr struct {
	state riskv1.ResponseAction_Status_State
	msg   string
}

func (e *stateErr) Error() string {
	return e.msg
}

func errFailed(format string, args ...any) error {
	return &stateErr{
		state: riskv1.ResponseAction_Status_FAILED,
		msg:   fmt.Sprintf(format, args...),
	}
}

func errCancelled(format string, args ...any) error {
	return &stateErr{
		state: riskv1.ResponseAction_Status_CANCELLED,
		msg:   fmt.Sprintf(format, args...),
	}
}

type ActionController struct {
	octeliumC octeliumc.ClientInterface
	c         riskv1.MainServiceClient
	mu        sync.Mutex
}

func NewActionController(ctx context.Context, octeliumC octeliumc.ClientInterface) (*ActionController, error) {
	c, err := newMainClient(ctx)
	if err != nil {
		return nil, err
	}

	return newActionController(octeliumC, c), nil
}

func newActionController(octeliumC octeliumc.ClientInterface, c riskv1.MainServiceClient) *ActionController {
	return &ActionController{
		octeliumC: octeliumC,
		c:         c,
	}
}

func (c *ActionController) OnAdd(ctx context.Context, itm *riskv1.ResponseAction) error {
	return c.Reconcile(ctx, itm, time.Now())
}

func (c *ActionController) OnUpdate(ctx context.Context, new, old *riskv1.ResponseAction) error {
	return c.Reconcile(ctx, new, time.Now())
}

func (c *ActionController) OnDelete(ctx context.Context, itm *riskv1.ResponseAction) error {
	return c.deletePolicyTrigger(ctx, itm)
}

func (c *ActionController) RunSweep(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(actionSweepInterval)
		defer ticker.Stop()

		cleanupTicker := time.NewTicker(actionCleanupInterval)
		defer cleanupTicker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := c.sweep(ctx, time.Now()); err != nil {
					zap.L().Warn("Could not sweep ResponseActions", zap.Error(err))
				}
			case <-cleanupTicker.C:
				if err := c.cleanup(ctx, time.Now()); err != nil {
					zap.L().Warn("Could not clean up ResponseActions", zap.Error(err))
				}
			}
		}
	}()
}

func (c *ActionController) sweep(ctx context.Context, now time.Time) error {
	var errs []error
	for _, state := range []riskv1.ResponseAction_Status_State{
		riskv1.ResponseAction_Status_PENDING_APPROVAL,
		riskv1.ResponseAction_Status_APPROVED,
		riskv1.ResponseAction_Status_APPLIED,
		riskv1.ResponseAction_Status_REVERTING,
	} {
		itemList, err := c.octeliumC.RiskC().ListResponseAction(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.state", state.String()),
			},
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}

		for _, itm := range itemList.Items {
			if err := c.Reconcile(ctx, itm, now); err != nil {
				zap.L().Warn("Could not reconcile ResponseAction", zap.String("name", itm.Metadata.Name), zap.Error(err))
			}
		}
	}

	return errors.Join(errs...)
}

func isEnded(itm *riskv1.ResponseAction) bool {
	switch itm.Status.GetState() {
	case riskv1.ResponseAction_Status_SIMULATED,
		riskv1.ResponseAction_Status_COMPLETED,
		riskv1.ResponseAction_Status_REJECTED,
		riskv1.ResponseAction_Status_EXPIRED,
		riskv1.ResponseAction_Status_REVERTED,
		riskv1.ResponseAction_Status_FAILED,
		riskv1.ResponseAction_Status_CANCELLED:
		return true
	default:
		return false
	}
}

func getEndedAt(itm *riskv1.ResponseAction) time.Time {
	if itm.Metadata.UpdatedAt != nil {
		return itm.Metadata.UpdatedAt.AsTime()
	}

	return itm.Metadata.CreatedAt.AsTime()
}

func (c *ActionController) cleanup(ctx context.Context, now time.Time) error {
	itemList, err := c.octeliumC.RiskC().ListResponseAction(ctx, &rmetav1.ListOptions{
		Paginate:     true,
		ItemsPerPage: 1000,
		OrderBy: []*rmetav1.ListOptions_OrderBy{
			{
				Type: rmetav1.ListOptions_OrderBy_TYPE_CREATED_AT,
			},
		},
	})
	if err != nil {
		return err
	}

	for _, itm := range itemList.Items {
		if !isEnded(itm) || now.Sub(getEndedAt(itm)) < actionRetention {
			continue
		}

		if _, err := c.octeliumC.RiskC().DeleteResponseAction(ctx, &rmetav1.DeleteOptions{
			Uid: itm.Metadata.Uid,
		}); err != nil && !grpcerr.IsNotFound(err) {
			return err
		}
	}

	return nil
}

func isExpired(arg interface{ AsTime() time.Time }, now time.Time) bool {
	return arg != nil && !now.Before(arg.AsTime())
}

func isActionable(itm *riskv1.ResponseAction, now time.Time) bool {
	switch itm.Status.GetState() {
	case riskv1.ResponseAction_Status_APPLIED:
		return isExpired(itm.Status.ExpiresAt, now)
	case riskv1.ResponseAction_Status_PENDING_APPROVAL, riskv1.ResponseAction_Status_APPROVED,
		riskv1.ResponseAction_Status_REVERTING:
		return true
	default:
		return false
	}
}

func (c *ActionController) Reconcile(ctx context.Context, itm *riskv1.ResponseAction, now time.Time) error {
	if !isActionable(itm, now) {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	itm, err := c.octeliumC.RiskC().GetResponseAction(ctx, &rmetav1.GetOptions{Uid: itm.Metadata.Uid})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil
		}
		return err
	}
	status := itm.Status

	switch status.State {
	case riskv1.ResponseAction_Status_PENDING_APPROVAL:
		if status.ApprovalExpiresAt != nil && isExpired(status.ApprovalExpiresAt, now) {
			status.State = riskv1.ResponseAction_Status_EXPIRED
			status.Message = "The approval timed out"
			break
		}
		if err := c.checkTrigger(ctx, itm); err != nil {
			var sErr *stateErr
			if !errors.As(err, &sErr) {
				return err
			}
			status.State = sErr.state
			status.Message = sErr.msg
			break
		}
		return nil
	case riskv1.ResponseAction_Status_APPROVED:
		if err := c.apply(ctx, itm, now); err != nil {
			var sErr *stateErr
			if !errors.As(err, &sErr) {
				return err
			}
			if err := c.deletePolicyTrigger(ctx, itm); err != nil {
				return err
			}
			status.State = sErr.state
			status.Message = sErr.msg
		}
	case riskv1.ResponseAction_Status_APPLIED:
		if status.ExpiresAt == nil || !isExpired(status.ExpiresAt, now) {
			return nil
		}
		if err := c.deletePolicyTrigger(ctx, itm); err != nil {
			return err
		}
		status.State = riskv1.ResponseAction_Status_COMPLETED
	case riskv1.ResponseAction_Status_REVERTING:
		if err := c.deletePolicyTrigger(ctx, itm); err != nil {
			return err
		}
		status.State = riskv1.ResponseAction_Status_REVERTED
	default:
		return nil
	}

	_, err = c.octeliumC.RiskC().UpdateResponseAction(ctx, itm)
	return err
}

func (c *ActionController) checkTrigger(ctx context.Context, itm *riskv1.ResponseAction) error {
	policyRef, triggerRef := itm.Status.ResponsePolicyRef, itm.Status.TriggerRef
	if policyRef == nil || triggerRef == nil {
		return nil
	}

	if triggerRef.Kind == uriskv1.KindDetection {
		det, err := c.c.GetDetection(ctx, &metav1.GetOptions{Uid: triggerRef.Uid})
		switch {
		case grpcerr.IsNotFound(err):
			return nil
		case err != nil:
			return err
		case det.Status.IsRetracted:
			return errCancelled("The Detection has been retracted")
		case riskutils.IsReviewDismissed(det.Status.GetReview().GetState()):
			return errCancelled("The Detection has been dismissed")
		default:
			return nil
		}
	}

	policy, err := c.octeliumC.RiskC().GetResponsePolicy(ctx, &rmetav1.GetOptions{Uid: policyRef.Uid})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil
		}
		return err
	}

	risk, err := c.c.GetEntityRisk(ctx, &riskv1.GetEntityRiskRequest{EntityRef: triggerRef})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil
		}
		return err
	}

	if risk.Level < policy.Spec.GetTrigger().GetRiskLevel().GetMinLevel() {
		return errCancelled("The risk of the %s has fallen below the level of the ResponsePolicy", triggerRef.Kind)
	}

	return nil
}

func isProtected(cc *riskv1.ClusterConfig, usr *corev1.User) bool {
	return slices.ContainsFunc(cc.Spec.GetResponse().GetProtectedUserRefs(), func(ref *metav1.ObjectReference) bool {
		return ref.Uid == usr.Metadata.Uid
	}) || slices.ContainsFunc(cc.Spec.GetResponse().GetProtectedGroupRefs(), func(ref *metav1.ObjectReference) bool {
		return slices.Contains(usr.Spec.Groups, ref.Name)
	})
}

func (c *ActionController) apply(ctx context.Context, itm *riskv1.ResponseAction, now time.Time) error {
	status := itm.Status

	usr, err := c.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: status.UserRef.GetUid()})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return errFailed("The User does not exist")
		}
		return err
	}

	cc, err := c.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return err
	}
	if isProtected(cc, usr) {
		return errFailed("The User is protected")
	}
	if status.ResponsePolicyRef != nil && cc.Spec.GetResponse().GetIsDisabled() {
		return errCancelled("The ResponsePolicies are disabled in the ClusterConfig")
	}

	if err := c.checkTrigger(ctx, itm); err != nil {
		return err
	}

	switch itm.Spec.Effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_:
		pt, err := c.buildPolicyTrigger(ctx, itm, now.Add(riskutils.GetRestrictDuration(itm.Spec.Effect.GetRestrictAccess())))
		if err != nil {
			return err
		}

		appliedAt := now
		created, err := c.octeliumC.CoreC().CreatePolicyTrigger(ctx, pt)
		switch {
		case err == nil:
		case grpcerr.AlreadyExists(err):
			created, err = c.octeliumC.CoreC().GetPolicyTrigger(ctx, &rmetav1.GetOptions{Name: pt.Metadata.Name})
			if err != nil {
				return err
			}
			if created.Metadata.CreatedAt != nil {
				appliedAt = created.Metadata.CreatedAt.AsTime()
			}
		default:
			return err
		}

		expiresAt := getPolicyTriggerExpiry(created)
		if expiresAt == nil {
			return errFailed("The PolicyTrigger has no expiry")
		}

		status.State = riskv1.ResponseAction_Status_APPLIED
		status.AppliedAt = pbutils.Timestamp(appliedAt)
		status.ExpiresAt = expiresAt
	case *riskv1.ResponseAction_Spec_Effect_RevokeSessions_:
		if err := c.revokeSessions(ctx, itm); err != nil {
			return err
		}

		status.State = riskv1.ResponseAction_Status_COMPLETED
		status.AppliedAt = pbutils.Timestamp(now)
	case *riskv1.ResponseAction_Spec_Effect_RequireReauthentication_:
		if err := c.requireReauthentication(ctx, itm, usr); err != nil {
			return err
		}

		status.State = riskv1.ResponseAction_Status_COMPLETED
		status.AppliedAt = pbutils.Timestamp(now)
	default:
		return errFailed("Unsupported effect type")
	}

	return nil
}

func getAuthorizedAt(itm *riskv1.ResponseAction) time.Time {
	if approval := itm.Status.GetApproval(); approval.GetCreatedAt() != nil {
		return approval.CreatedAt.AsTime()
	}

	return itm.Metadata.CreatedAt.AsTime()
}

func hasReauthenticated(sess *corev1.Session, since time.Time) bool {
	isAfter := func(itm *corev1.Session_Status_Authentication) bool {
		return itm.GetInfo().GetAuthenticator() != nil && itm.GetSetAt() != nil && itm.SetAt.AsTime().After(since)
	}

	return isAfter(sess.Status.Authentication) || slices.ContainsFunc(sess.Status.LastAuthentications, isAfter)
}

func (c *ActionController) getSessions(ctx context.Context, itm *riskv1.ResponseAction) ([]*corev1.Session, error) {
	if itm.Spec.EntityRef.GetKind() == ucorev1.KindSession {
		sess, err := c.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: itm.Spec.EntityRef.Uid})
		if err != nil {
			if grpcerr.IsNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
		return []*corev1.Session{sess}, nil
	}

	sessList, err := c.octeliumC.CoreC().ListSession(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.userRef.uid", itm.Status.UserRef.GetUid()),
		},
	})
	if err != nil {
		return nil, err
	}

	authorizedAt := getAuthorizedAt(itm)

	return slices.DeleteFunc(sessList.Items, func(sess *corev1.Session) bool {
		return sess.Metadata.CreatedAt.AsTime().After(authorizedAt)
	}), nil
}

func (c *ActionController) revokeSessions(ctx context.Context, itm *riskv1.ResponseAction) error {
	sessions, err := c.getSessions(ctx, itm)
	if err != nil {
		return err
	}

	var errs []error
	for _, sess := range sessions {
		if _, err := c.octeliumC.CoreC().DeleteSession(ctx, &rmetav1.DeleteOptions{
			Uid: sess.Metadata.Uid,
		}); err != nil && !grpcerr.IsNotFound(err) {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func (c *ActionController) requireReauthentication(ctx context.Context,
	itm *riskv1.ResponseAction, usr *corev1.User) error {
	if usr.Spec.Type != corev1.User_Spec_HUMAN {
		return errFailed("Re-authentication requires a HUMAN User")
	}

	authList, err := c.octeliumC.CoreC().ListAuthenticator(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.userRef.uid", usr.Metadata.Uid),
		},
	})
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(authList.Items, func(itm *corev1.Authenticator) bool {
		return itm.Status.IsRegistered
	}) {
		return errFailed("The User has no registered Authenticator")
	}

	sessions, err := c.getSessions(ctx, itm)
	if err != nil {
		return err
	}
	if len(sessions) == 0 && itm.Spec.EntityRef.GetKind() == ucorev1.KindSession {
		return errFailed("The Session does not exist")
	}

	authorizedAt := getAuthorizedAt(itm)

	var errs []error
	for _, sess := range sessions {
		if sess.Status.AuthenticatorAction == corev1.Session_Status_AUTHENTICATION_REQUIRED ||
			hasReauthenticated(sess, authorizedAt) {
			continue
		}

		sess.Status.AuthenticatorAction = corev1.Session_Status_AUTHENTICATION_REQUIRED
		if _, err := c.octeliumC.CoreC().UpdateSession(ctx, sess); err != nil && !grpcerr.IsNotFound(err) {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func getPolicyTriggerExpiry(pt *corev1.PolicyTrigger) *timestamppb.Timestamp {
	for _, cond := range pt.Status.GetPreCondition().GetAll().GetOf() {
		if notAfter := cond.GetNotAfter(); notAfter != nil {
			return notAfter
		}
	}

	return nil
}

func getPolicyTriggerName(itm *riskv1.ResponseAction) string {
	return "risk-action-" + itm.Metadata.Uid
}

func (c *ActionController) buildPolicyTrigger(ctx context.Context,
	itm *riskv1.ResponseAction, expiresAt time.Time) (*corev1.PolicyTrigger, error) {
	restrict := itm.Spec.Effect.GetRestrictAccess()

	subject := &corev1.PolicyTrigger_Status_PreCondition{
		Type: &corev1.PolicyTrigger_Status_PreCondition_UserRef{
			UserRef: itm.Status.UserRef,
		},
	}
	if itm.Spec.EntityRef.GetKind() == ucorev1.KindSession {
		subject.Type = &corev1.PolicyTrigger_Status_PreCondition_SessionRef{
			SessionRef: itm.Spec.EntityRef,
		}
	}

	preConditions := []*corev1.PolicyTrigger_Status_PreCondition{
		subject,
		{
			Type: &corev1.PolicyTrigger_Status_PreCondition_NotAfter{
				NotAfter: pbutils.Timestamp(expiresAt),
			},
		},
	}

	var targets []*corev1.PolicyTrigger_Status_PreCondition
	for _, ref := range restrict.ServiceRefs {
		svc, err := c.octeliumC.CoreC().GetService(ctx, &rmetav1.GetOptions{Uid: ref.Uid})
		if err != nil {
			if grpcerr.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		targets = append(targets, &corev1.PolicyTrigger_Status_PreCondition{
			Type: &corev1.PolicyTrigger_Status_PreCondition_ServiceRef{
				ServiceRef: umetav1.GetObjectReference(svc),
			},
		})
	}
	for _, ref := range restrict.NamespaceRefs {
		ns, err := c.octeliumC.CoreC().GetNamespace(ctx, &rmetav1.GetOptions{Uid: ref.Uid})
		if err != nil {
			if grpcerr.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		targets = append(targets, &corev1.PolicyTrigger_Status_PreCondition{
			Type: &corev1.PolicyTrigger_Status_PreCondition_NamespaceRef{
				NamespaceRef: umetav1.GetObjectReference(ns),
			},
		})
	}

	if !restrict.AllServices {
		if len(targets) == 0 {
			return nil, errFailed("The Services and the Namespaces do not exist")
		}
		preConditions = append(preConditions, &corev1.PolicyTrigger_Status_PreCondition{
			Type: &corev1.PolicyTrigger_Status_PreCondition_Any_{
				Any: &corev1.PolicyTrigger_Status_PreCondition_Any{
					Of: targets,
				},
			},
		})
	}

	return &corev1.PolicyTrigger{
		Metadata: &metav1.Metadata{
			Name:           getPolicyTriggerName(itm),
			IsSystem:       true,
			IsSystemHidden: true,
		},
		Spec: &corev1.PolicyTrigger_Spec{},
		Status: &corev1.PolicyTrigger_Status{
			OwnerRef: &metav1.ObjectReference{
				ApiVersion: uriskv1.APIVersion,
				Kind:       uriskv1.KindResponseAction,
				Uid:        itm.Metadata.Uid,
				Name:       itm.Metadata.Name,
			},
			PreCondition: &corev1.PolicyTrigger_Status_PreCondition{
				Type: &corev1.PolicyTrigger_Status_PreCondition_All_{
					All: &corev1.PolicyTrigger_Status_PreCondition_All{
						Of: preConditions,
					},
				},
			},
			InlinePolicies: []*corev1.InlinePolicy{
				{
					Name: "risk-restrict",
					Spec: &corev1.Policy_Spec{
						Rules: []*corev1.Policy_Spec_Rule{
							{
								Effect: corev1.Policy_Spec_Rule_DENY,
								Condition: &corev1.Condition{
									Type: &corev1.Condition_MatchAny{
										MatchAny: true,
									},
								},
								Priority: -4,
							},
						},
					},
				},
			},
		},
	}, nil
}

func (c *ActionController) deletePolicyTrigger(ctx context.Context, itm *riskv1.ResponseAction) error {
	if itm.Spec.Effect.GetRestrictAccess() == nil {
		return nil
	}

	_, err := c.octeliumC.CoreC().DeletePolicyTrigger(ctx, &rmetav1.DeleteOptions{
		Name: getPolicyTriggerName(itm),
	})
	if err != nil && !grpcerr.IsNotFound(err) {
		return err
	}

	return nil
}
