// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"slices"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

type condResult int

const (
	condUnknown condResult = iota
	condFalse
	condTrue
)

func toCondResult(isMatched bool) condResult {
	if isMatched {
		return condTrue
	}

	return condFalse
}

type condInput struct {
	det   *riskv1.Detection
	usr   *corev1.User
	sess  *corev1.Session
	now   time.Time
	input map[string]any
}

func (c *condInput) get() map[string]any {
	if c.input != nil {
		return c.input
	}

	det := pbutils.Clone(c.det).(*riskv1.Detection)
	det.Status.Triage = nil
	det.Status.Responses = nil

	ret := map[string]any{
		"detection": pbutils.MustConvertToMap(det),
	}
	if c.usr != nil {
		ret["user"] = pbutils.MustConvertToMap(ucorev1.GetEffectiveUser(c.usr, c.now))
	}
	if c.sess != nil {
		ret["session"] = pbutils.MustConvertToMap(ucorev1.GetEffectiveSession(c.sess, c.now))
	}

	c.input = map[string]any{"ctx": ret}

	return c.input
}

func evalCondition(c *riskv1.ResponsePolicy_Spec_Condition,
	evalFn func(c *riskv1.ResponsePolicy_Spec_Condition) condResult) condResult {
	evalList := func(items []*riskv1.ResponsePolicy_Spec_Condition, decisive, ret condResult) condResult {
		for _, item := range items {
			switch evalCondition(item, evalFn) {
			case decisive:
				return decisive
			case condUnknown:
				ret = condUnknown
			}
		}
		return ret
	}

	switch c.Type.(type) {
	case *riskv1.ResponsePolicy_Spec_Condition_All_:
		return evalList(c.GetAll().GetOf(), condFalse, condTrue)
	case *riskv1.ResponsePolicy_Spec_Condition_Any_:
		return evalList(c.GetAny().GetOf(), condTrue, condFalse)
	case *riskv1.ResponsePolicy_Spec_Condition_Not:
		switch evalCondition(c.GetNot(), evalFn) {
		case condTrue:
			return condFalse
		case condFalse:
			return condTrue
		default:
			return condUnknown
		}
	default:
		return evalFn(c)
	}
}

func (s *Server) matchCondition(ctx context.Context,
	c *riskv1.ResponsePolicy_Spec_Condition, in *condInput) (bool, error) {
	if c == nil {
		return true, nil
	}

	status := in.det.Status

	var retErr error
	ret := evalCondition(c, func(c *riskv1.ResponsePolicy_Spec_Condition) condResult {
		switch c.Type.(type) {
		case *riskv1.ResponsePolicy_Spec_Condition_DetectionRuleRef:
			return toCondResult(status.DetectionRuleRef.GetUid() != "" &&
				status.DetectionRuleRef.GetUid() == c.GetDetectionRuleRef().GetUid())
		case *riskv1.ResponsePolicy_Spec_Condition_MinSeverity:
			return toCondResult(status.Severity >= c.GetMinSeverity())
		case *riskv1.ResponsePolicy_Spec_Condition_MinConfidence:
			if status.Confidence == 0 {
				return condUnknown
			}
			return toCondResult(status.Confidence >= c.GetMinConfidence())
		case *riskv1.ResponsePolicy_Spec_Condition_UserRef:
			return toCondResult(status.UserRef.GetUid() != "" && status.UserRef.GetUid() == c.GetUserRef().GetUid())
		case *riskv1.ResponsePolicy_Spec_Condition_UserType:
			if in.usr == nil {
				return condUnknown
			}
			return toCondResult(in.usr.GetSpec().GetType() == c.GetUserType())
		case *riskv1.ResponsePolicy_Spec_Condition_GroupRef:
			if in.usr == nil {
				return condUnknown
			}
			return toCondResult(slices.Contains(in.usr.GetSpec().GetGroups(), c.GetGroupRef().GetName()))
		case *riskv1.ResponsePolicy_Spec_Condition_Match:
			res, err := s.evalMatch(ctx, c.GetMatch(), in)
			if err != nil {
				retErr = err
			}
			return res
		default:
			return condUnknown
		}
	})

	return ret == condTrue, retErr
}

func (s *Server) evalMatch(ctx context.Context, exp string, in *condInput) (condResult, error) {
	input := in.get()

	res, err := s.celEngine.EvalPolicyAny(ctx, exp, input)
	if isMatched, ok := res.(bool); ok && err == nil {
		return toCondResult(isMatched), nil
	}

	_, err = s.celEngine.EvalPolicy(ctx, exp, input)

	return condUnknown, err
}
