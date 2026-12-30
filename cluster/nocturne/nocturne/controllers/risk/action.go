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
	startedAt time.Time

	trackMu sync.Mutex
	actions map[string]trackedAction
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
		startedAt: time.Now(),
		actions:   map[string]trackedAction{},
	}
}

func (c *ActionController) OnAdd(ctx context.Context, itm *riskv1.ResponseAction) error {
	c.trackAction(ctx, itm)

	return c.Reconcile(ctx, itm, time.Now())
}

func (c *ActionController) OnUpdate(ctx context.Context, new, old *riskv1.ResponseAction) error {
	c.trackAction(ctx, new)

	return c.Reconcile(ctx, new, time.Now())
}

func (c *ActionController) OnDelete(ctx context.Context, itm *riskv1.ResponseAction) error {
	c.untrackAction(itm)

	return c.deletePolicyTrigger(ctx, itm)
}

func (c *ActionController) RunSweep(ctx context.Context) {
	c.observeMetrics()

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
		riskv1.ResponseAction_Status_APPLYING,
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

func getUpdatedAt(itm *riskv1.ResponseAction) time.Time {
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
		if !isEnded(itm) || now.Sub(getUpdatedAt(itm)) < actionRetention {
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
		riskv1.ResponseAction_Status_APPLYING, riskv1.ResponseAction_Status_REVERTING:
		return true
	default:
		return false
	}
}

func setStateErr(status *riskv1.ResponseAction_Status, err error) error {
	var sErr *stateErr
	if !errors.As(err, &sErr) {
		return err
	}

	status.State = sErr.state
	status.Message = sErr.msg

	return nil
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
		if _, err := c.checkPolicy(ctx, itm); err != nil {
			if err := setStateErr(status, err); err != nil {
				return err
			}
			break
		}
		return nil
	case riskv1.ResponseAction_Status_APPROVED:
		return c.start(ctx, itm, now)
	case riskv1.ResponseAction_Status_APPLYING:
		return c.resume(ctx, itm, now)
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

func (c *ActionController) start(ctx context.Context, itm *riskv1.ResponseAction, now time.Time) error {
	status := itm.Status

	det, err := c.checkPolicy(ctx, itm)
	if err != nil {
		if err := setStateErr(status, err); err != nil {
			return err
		}
		_, err = c.octeliumC.RiskC().UpdateResponseAction(ctx, itm)
		return err
	}

	status.State = riskv1.ResponseAction_Status_APPLYING
	status.StartedAt = pbutils.Timestamp(now)
	itm, err = c.octeliumC.RiskC().UpdateResponseAction(ctx, itm)
	if err != nil {
		return err
	}
	status = itm.Status

	if itm.Spec.DetectionRef != nil && status.ResponsePolicyRef != nil {
		det, err = c.checkDetection(ctx, itm)
		if err != nil {
			if err := setStateErr(status, err); err != nil {
				return err
			}
			_, err = c.octeliumC.RiskC().UpdateResponseAction(ctx, itm)
			return err
		}
	}

	return c.finish(ctx, itm, det, false)
}

func (c *ActionController) resume(ctx context.Context, itm *riskv1.ResponseAction, now time.Time) error {
	if itm.Status.StartedAt == nil {
		itm.Status.StartedAt = pbutils.Timestamp(now)
	}

	return c.finish(ctx, itm, nil, true)
}

func (c *ActionController) finish(ctx context.Context,
	itm *riskv1.ResponseAction, det *riskv1.Detection, isResumed bool) error {
	if err := c.apply(ctx, itm, det, isResumed); err != nil {
		var sErr *stateErr
		if !errors.As(err, &sErr) {
			return err
		}
		if err := c.deletePolicyTrigger(ctx, itm); err != nil {
			return err
		}
		itm.Status.State = sErr.state
		itm.Status.Message = sErr.msg
	}

	_, err := c.octeliumC.RiskC().UpdateResponseAction(ctx, itm)
	return err
}

func (c *ActionController) checkPolicy(ctx context.Context, itm *riskv1.ResponseAction) (*riskv1.Detection, error) {
	policyRef := itm.Status.ResponsePolicyRef
	if policyRef == nil {
		return nil, nil
	}

	cc, err := c.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return nil, err
	}
	if cc.Spec.GetResponse().GetIsDisabled() {
		return nil, errCancelled("The ResponsePolicies are disabled in the ClusterConfig")
	}
	if enabledAt := cc.Status.GetResponseEnabledAt(); enabledAt != nil &&
		itm.Metadata.CreatedAt.AsTime().Before(enabledAt.AsTime()) {
		return nil, errCancelled("The ResponseAction was created before the ResponsePolicies were last enabled")
	}

	policy, err := c.octeliumC.RiskC().GetResponsePolicy(ctx, &rmetav1.GetOptions{Uid: policyRef.Uid})
	switch {
	case grpcerr.IsNotFound(err):
		return nil, errCancelled("The ResponsePolicy no longer exists")
	case err != nil:
		return nil, err
	case policy.Spec.IsDisabled:
		return nil, errCancelled("The ResponsePolicy is disabled")
	case policy.Metadata.ResourceVersion != policyRef.ResourceVersion:
		return nil, errCancelled("The ResponsePolicy has been updated")
	}

	if itm.Spec.DetectionRef == nil {
		return nil, nil
	}

	return c.checkDetection(ctx, itm)
}

func (c *ActionController) checkDetection(ctx context.Context, itm *riskv1.ResponseAction) (*riskv1.Detection, error) {
	det, err := c.c.GetDetection(ctx, &metav1.GetOptions{Uid: itm.Spec.DetectionRef.Uid})
	switch {
	case grpcerr.IsNotFound(err):
		return nil, errCancelled("The Detection no longer exists")
	case err != nil:
		return nil, err
	case det.Status.ClosedAt != nil:
		return nil, errCancelled("The Detection has been closed")
	case det.Status.State != riskv1.Detection_Status_ACTIVE:
		return nil, errCancelled("The Detection is %s", det.Status.State)
	default:
		return det, nil
	}
}

func isProtected(cc *riskv1.ClusterConfig, usr *corev1.User) bool {
	return slices.ContainsFunc(cc.Spec.GetResponse().GetProtectedUserRefs(), func(ref *metav1.ObjectReference) bool {
		return ref.Uid == usr.Metadata.Uid
	}) || slices.ContainsFunc(cc.Spec.GetResponse().GetProtectedGroupRefs(), func(ref *metav1.ObjectReference) bool {
		return slices.Contains(usr.Spec.Groups, ref.Name)
	})
}

func (c *ActionController) getOwnerSession(ctx context.Context,
	itm *riskv1.ResponseAction, det *riskv1.Detection) (*corev1.Session, error) {
	sessRef := itm.Spec.EntityRef
	if sessRef.GetKind() != ucorev1.KindSession {
		sessRef = det.GetStatus().GetSessionRef()
	}
	if sessRef == nil {
		return nil, nil
	}

	sess, err := c.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: sessRef.Uid})
	switch {
	case grpcerr.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	case sess.Status.UserRef.GetUid() != itm.Status.UserRef.GetUid():
		return nil, errFailed("The owner of the Session is not the User of the ResponseAction")
	default:
		return sess, nil
	}
}

func (c *ActionController) apply(ctx context.Context,
	itm *riskv1.ResponseAction, det *riskv1.Detection, isResumed bool) error {
	status := itm.Status
	startedAt := status.StartedAt.AsTime()

	if _, err := c.getOwnerSession(ctx, itm, det); err != nil {
		return err
	}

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
		if isResumed {
			return errFailed("The User became protected while the ResponseAction was applied, it might be partially applied")
		}
		return errFailed("The User is protected")
	}

	if requireStepUp := itm.Spec.Effect.GetRequireStepUp(); requireStepUp != nil {
		if err := c.checkStepUp(ctx, usr, requireStepUp.StepUp); err != nil {
			return err
		}
	}

	switch itm.Spec.Effect.GetType().(type) {
	case *riskv1.ResponseAction_Spec_Effect_RestrictAccess_,
		*riskv1.ResponseAction_Spec_Effect_RequireStepUp_:
		pt, err := c.buildPolicyTrigger(ctx, itm, startedAt)
		if err != nil {
			return err
		}

		created, err := c.octeliumC.CoreC().CreatePolicyTrigger(ctx, pt)
		switch {
		case err == nil:
		case grpcerr.AlreadyExists(err):
			created, err = c.octeliumC.CoreC().GetPolicyTrigger(ctx, &rmetav1.GetOptions{Name: pt.Metadata.Name})
			if err != nil {
				return err
			}
		default:
			return err
		}

		expiresAt := getPolicyTriggerExpiry(created)
		if expiresAt == nil {
			return errFailed("The PolicyTrigger has no expiry")
		}

		status.State = riskv1.ResponseAction_Status_APPLIED
		status.AppliedAt = pbutils.Timestamp(startedAt)
		status.ExpiresAt = expiresAt
	case *riskv1.ResponseAction_Spec_Effect_RevokeSessions_:
		if err := c.revokeSessions(ctx, itm); err != nil {
			return err
		}

		status.State = riskv1.ResponseAction_Status_COMPLETED
		status.AppliedAt = pbutils.Timestamp(startedAt)
	default:
		return errFailed("Unsupported effect type")
	}

	status.Message = ""

	return nil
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

	startedAt := itm.Status.StartedAt.AsTime()

	return slices.DeleteFunc(sessList.Items, func(sess *corev1.Session) bool {
		return sess.Metadata.CreatedAt.AsTime().After(startedAt)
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

func (c *ActionController) checkStepUp(ctx context.Context, usr *corev1.User,
	stepUp *corev1.Policy_Spec_Rule_Requirement_StepUp) error {
	if usr.Spec.Type != corev1.User_Spec_HUMAN {
		return errFailed("A step-up requires a HUMAN User. Use revokeSessions or restrictAccess instead")
	}

	authList, err := c.octeliumC.CoreC().ListAuthenticator(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.userRef.uid", usr.Metadata.Uid),
		},
	})
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(authList.Items, func(authn *corev1.Authenticator) bool {
		return isStepUpAuthenticator(authn, stepUp)
	}) {
		return errFailed("The User has no active Authenticator that satisfies the step-up. " +
			"Use revokeSessions or restrictAccess instead")
	}

	return nil
}

func isStepUpAuthenticator(authn *corev1.Authenticator,
	stepUp *corev1.Policy_Spec_Rule_Requirement_StepUp) bool {
	if !authn.Status.IsRegistered || authn.Spec.State != corev1.Authenticator_Spec_ACTIVE {
		return false
	}

	switch authn.Status.Type {
	case corev1.Authenticator_Status_FIDO:
	case corev1.Authenticator_Status_TOTP:
		if stepUp.GetRequireUserVerification() {
			return false
		}
	default:
		return false
	}

	types := stepUp.GetAuthenticatorTypes()
	return len(types) == 0 || slices.Contains(types, authn.Status.Type)
}

func getOwnerRef(itm *riskv1.ResponseAction) *metav1.ObjectReference {
	return &metav1.ObjectReference{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindResponseAction,
		Uid:        itm.Metadata.Uid,
		Name:       itm.Metadata.Name,
	}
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
	itm *riskv1.ResponseAction, startedAt time.Time) (*corev1.PolicyTrigger, error) {
	scope := riskutils.GetEffectScope(itm.Spec.Effect)
	expiresAt := startedAt.Add(riskutils.GetEffectDuration(itm.Spec.Effect))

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
	for _, ref := range scope.GetServiceRefs() {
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
	for _, ref := range scope.GetNamespaceRefs() {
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

	if !scope.GetAllServices() {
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
			OwnerRef: getOwnerRef(itm),
			PreCondition: &corev1.PolicyTrigger_Status_PreCondition{
				Type: &corev1.PolicyTrigger_Status_PreCondition_All_{
					All: &corev1.PolicyTrigger_Status_PreCondition_All{
						Of: preConditions,
					},
				},
			},
			InlinePolicies: []*corev1.InlinePolicy{
				buildInlinePolicy(itm.Spec.Effect, startedAt),
			},
		},
	}, nil
}

func buildInlinePolicy(effect *riskv1.ResponseAction_Spec_Effect, startedAt time.Time) *corev1.InlinePolicy {
	name := "risk-restrict"
	rule := &corev1.Policy_Spec_Rule{
		Effect: corev1.Policy_Spec_Rule_DENY,
		Condition: &corev1.Condition{
			Type: &corev1.Condition_MatchAny{
				MatchAny: true,
			},
		},
		Priority: -4,
	}

	if requireStepUp := effect.GetRequireStepUp(); requireStepUp != nil {
		stepUp := &corev1.Policy_Spec_Rule_Requirement_StepUp{}
		if requireStepUp.StepUp != nil {
			stepUp = pbutils.Clone(requireStepUp.StepUp).(*corev1.Policy_Spec_Rule_Requirement_StepUp)
		}
		stepUp.NotBefore = pbutils.Timestamp(startedAt)

		name = "risk-step-up"
		rule.Effect = corev1.Policy_Spec_Rule_REQUIRE
		rule.Condition = &corev1.Condition{
			Type: &corev1.Condition_Match{
				Match: `ctx.service.metadata.name != "dns.octelium"`,
			},
		}
		rule.Requirement = &corev1.Policy_Spec_Rule_Requirement{
			Type: &corev1.Policy_Spec_Rule_Requirement_StepUp_{
				StepUp: stepUp,
			},
		}
	}

	return &corev1.InlinePolicy{
		Name: name,
		Spec: &corev1.Policy_Spec{
			Rules: []*corev1.Policy_Spec_Rule{rule},
		},
	}
}

func (c *ActionController) deletePolicyTrigger(ctx context.Context, itm *riskv1.ResponseAction) error {
	if riskutils.GetEffectScope(itm.Spec.Effect) == nil {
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
