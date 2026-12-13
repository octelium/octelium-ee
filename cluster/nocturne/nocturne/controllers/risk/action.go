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

const actionSweepInterval = time.Minute

type failedErr struct {
	msg string
}

func (e *failedErr) Error() string {
	return e.msg
}

func errFailed(format string, args ...any) error {
	return &failedErr{msg: fmt.Sprintf(format, args...)}
}

type ActionController struct {
	octeliumC octeliumc.ClientInterface
	mu        sync.Mutex
}

func NewActionController(octeliumC octeliumc.ClientInterface) *ActionController {
	return &ActionController{
		octeliumC: octeliumC,
	}
}

func (c *ActionController) OnAdd(ctx context.Context, itm *riskv1.Action) error {
	return c.Reconcile(ctx, itm, time.Now())
}

func (c *ActionController) OnUpdate(ctx context.Context, new, old *riskv1.Action) error {
	return c.Reconcile(ctx, new, time.Now())
}

func (c *ActionController) OnDelete(ctx context.Context, itm *riskv1.Action) error {
	return c.deletePolicyTrigger(ctx, itm)
}

func (c *ActionController) RunSweep(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(actionSweepInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := c.sweep(ctx, time.Now()); err != nil {
					zap.L().Warn("Could not sweep risk Actions", zap.Error(err))
				}
			}
		}
	}()
}

func (c *ActionController) sweep(ctx context.Context, now time.Time) error {
	for _, state := range []riskv1.Action_Status_State{
		riskv1.Action_Status_PENDING_APPROVAL,
		riskv1.Action_Status_APPROVED,
		riskv1.Action_Status_APPLIED,
		riskv1.Action_Status_REVERTING,
	} {
		itemList, err := c.octeliumC.RiskC().ListAction(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.state", state.String()),
			},
		})
		if err != nil {
			return err
		}

		for _, itm := range itemList.Items {
			if err := c.Reconcile(ctx, itm, now); err != nil {
				zap.L().Warn("Could not reconcile risk Action", zap.String("name", itm.Metadata.Name), zap.Error(err))
			}
		}
	}

	return nil
}

func isExpired(arg interface{ AsTime() time.Time }, now time.Time) bool {
	return arg != nil && !now.Before(arg.AsTime())
}

func isActionable(itm *riskv1.Action, now time.Time) bool {
	switch itm.Status.GetState() {
	case riskv1.Action_Status_PENDING_APPROVAL:
		return isExpired(itm.Status.ApprovalExpiresAt, now)
	case riskv1.Action_Status_APPLIED:
		return isExpired(itm.Status.ExpiresAt, now)
	case riskv1.Action_Status_APPROVED, riskv1.Action_Status_REVERTING:
		return true
	default:
		return false
	}
}

func (c *ActionController) Reconcile(ctx context.Context, itm *riskv1.Action, now time.Time) error {
	if !isActionable(itm, now) {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	itm, err := c.octeliumC.RiskC().GetAction(ctx, &rmetav1.GetOptions{Uid: itm.Metadata.Uid})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil
		}
		return err
	}
	status := itm.Status

	switch status.State {
	case riskv1.Action_Status_PENDING_APPROVAL:
		if status.ApprovalExpiresAt == nil || !isExpired(status.ApprovalExpiresAt, now) {
			return nil
		}
		status.State = riskv1.Action_Status_EXPIRED
		status.Message = "The approval timed out"
	case riskv1.Action_Status_APPROVED:
		if err := c.apply(ctx, itm, now); err != nil {
			var fErr *failedErr
			if !errors.As(err, &fErr) {
				return err
			}
			status.State = riskv1.Action_Status_FAILED
			status.Message = fErr.msg
		}
	case riskv1.Action_Status_APPLIED:
		if status.ExpiresAt == nil || !isExpired(status.ExpiresAt, now) {
			return nil
		}
		if err := c.deletePolicyTrigger(ctx, itm); err != nil {
			return err
		}
		status.State = riskv1.Action_Status_EXPIRED
	case riskv1.Action_Status_REVERTING:
		if err := c.deletePolicyTrigger(ctx, itm); err != nil {
			return err
		}
		status.State = riskv1.Action_Status_REVERTED
	default:
		return nil
	}

	_, err = c.octeliumC.RiskC().UpdateAction(ctx, itm)
	return err
}

func (c *ActionController) isProtected(ctx context.Context, usr *corev1.User) (bool, error) {
	cc, err := c.octeliumC.RiskC().GetClusterConfig(ctx, &rmetav1.GetOptions{Name: "default"})
	if err != nil {
		return false, err
	}

	return slices.Contains(cc.Spec.ProtectedUsers, usr.Metadata.Name) ||
		slices.ContainsFunc(usr.Spec.Groups, func(g string) bool {
			return slices.Contains(cc.Spec.ProtectedGroups, g)
		}), nil
}

func (c *ActionController) apply(ctx context.Context, itm *riskv1.Action, now time.Time) error {
	status := itm.Status

	usr, err := c.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: status.UserRef.GetUid()})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return errFailed("The User does not exist")
		}
		return err
	}

	isProtected, err := c.isProtected(ctx, usr)
	if err != nil {
		return err
	}
	if isProtected {
		return errFailed("The User is protected")
	}

	switch itm.Spec.Type.(type) {
	case *riskv1.Action_Spec_RestrictAccess_:
		pt, err := c.buildPolicyTrigger(ctx, itm, now.Add(riskutils.GetRestrictDuration(itm.Spec.GetRestrictAccess())))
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

		status.State = riskv1.Action_Status_APPLIED
		status.AppliedAt = pbutils.Timestamp(appliedAt)
		status.ExpiresAt = expiresAt
		status.PolicyTriggerRef = &metav1.ObjectReference{
			ApiVersion: ucorev1.APIVersion,
			Kind:       ucorev1.KindPolicyTrigger,
			Uid:        created.Metadata.Uid,
			Name:       created.Metadata.Name,
		}
	case *riskv1.Action_Spec_RevokeSession_:
		if _, err := c.octeliumC.CoreC().DeleteSession(ctx, &rmetav1.DeleteOptions{
			Uid: status.SessionRef.GetUid(),
		}); err != nil && !grpcerr.IsNotFound(err) {
			return err
		}

		status.State = riskv1.Action_Status_COMPLETED
		status.AppliedAt = pbutils.Timestamp(now)
	case *riskv1.Action_Spec_RequireReauthentication_:
		if err := c.requireReauthentication(ctx, usr, status.SessionRef); err != nil {
			return err
		}

		status.State = riskv1.Action_Status_COMPLETED
		status.AppliedAt = pbutils.Timestamp(now)
	default:
		return errFailed("Unsupported Action type")
	}

	return nil
}

func (c *ActionController) requireReauthentication(ctx context.Context,
	usr *corev1.User, sessRef *metav1.ObjectReference) error {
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

	sess, err := c.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: sessRef.GetUid()})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return errFailed("The Session does not exist")
		}
		return err
	}

	sess.Status.AuthenticatorAction = corev1.Session_Status_AUTHENTICATION_REQUIRED
	_, err = c.octeliumC.CoreC().UpdateSession(ctx, sess)
	return err
}

func getPolicyTriggerExpiry(pt *corev1.PolicyTrigger) *timestamppb.Timestamp {
	for _, cond := range pt.Status.GetPreCondition().GetAll().GetOf() {
		if notAfter := cond.GetNotAfter(); notAfter != nil {
			return notAfter
		}
	}

	return nil
}

func getPolicyTriggerName(itm *riskv1.Action) string {
	return "risk-action-" + itm.Metadata.Uid
}

func (c *ActionController) buildPolicyTrigger(ctx context.Context,
	itm *riskv1.Action, expiresAt time.Time) (*corev1.PolicyTrigger, error) {
	restrict := itm.Spec.GetRestrictAccess()

	subject := &corev1.PolicyTrigger_Status_PreCondition{
		Type: &corev1.PolicyTrigger_Status_PreCondition_UserRef{
			UserRef: itm.Status.UserRef,
		},
	}
	if itm.Status.SessionRef != nil {
		subject.Type = &corev1.PolicyTrigger_Status_PreCondition_SessionRef{
			SessionRef: itm.Status.SessionRef,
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

	var services []*corev1.PolicyTrigger_Status_PreCondition
	for _, name := range restrict.Services {
		svc, err := c.octeliumC.CoreC().GetService(ctx, &rmetav1.GetOptions{Name: name})
		if err != nil {
			if grpcerr.IsNotFound(err) {
				return nil, errFailed("The Service %s does not exist", name)
			}
			return nil, err
		}
		services = append(services, &corev1.PolicyTrigger_Status_PreCondition{
			Type: &corev1.PolicyTrigger_Status_PreCondition_ServiceRef{
				ServiceRef: umetav1.GetObjectReference(svc),
			},
		})
	}

	if len(services) > 0 {
		preConditions = append(preConditions, &corev1.PolicyTrigger_Status_PreCondition{
			Type: &corev1.PolicyTrigger_Status_PreCondition_Any_{
				Any: &corev1.PolicyTrigger_Status_PreCondition_Any{
					Of: services,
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
				Kind:       uriskv1.KindAction,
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

func (c *ActionController) deletePolicyTrigger(ctx context.Context, itm *riskv1.Action) error {
	if itm.Spec.GetRestrictAccess() == nil {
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
