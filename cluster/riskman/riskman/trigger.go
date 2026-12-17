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
	"sync"
	"time"

	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
)

type triggerResult int

const (
	triggerUnknown triggerResult = iota
	triggerUnmatched
	triggerMatched
)

func toTriggerResult(isMatched bool) triggerResult {
	if isMatched {
		return triggerMatched
	}

	return triggerUnmatched
}

func getTriggerFilter(trigger *riskv1.ResponsePolicy_Spec_Trigger) *riskv1.ResponsePolicy_Spec_Trigger_Filter {
	if riskLevel := trigger.GetRiskLevel(); riskLevel != nil {
		return riskLevel.Filter
	}

	return trigger.GetDetection().GetFilter()
}

func evalTriggerFilter(f *riskv1.ResponsePolicy_Spec_Trigger_Filter,
	evalFn func(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) triggerResult) triggerResult {
	evalList := func(items []*riskv1.ResponsePolicy_Spec_Trigger_Filter, decisive, ret triggerResult) triggerResult {
		for _, item := range items {
			switch evalTriggerFilter(item, evalFn) {
			case decisive:
				return decisive
			case triggerUnknown:
				ret = triggerUnknown
			}
		}
		return ret
	}

	switch f.Type.(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_All_:
		return evalList(f.GetAll().GetOf(), triggerUnmatched, triggerMatched)
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Any_:
		return evalList(f.GetAny().GetOf(), triggerMatched, triggerUnmatched)
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Not:
		switch evalTriggerFilter(f.GetNot(), evalFn) {
		case triggerMatched:
			return triggerUnmatched
		case triggerUnmatched:
			return triggerMatched
		default:
			return triggerUnknown
		}
	default:
		return evalFn(f)
	}
}

func (e *responseEntity) evalRef(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) triggerResult {
	switch f.Type.(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_DetectionRuleRef:
		return toTriggerResult(e.detection.GetStatus().GetDetectionRuleRef().GetUid() == f.GetDetectionRuleRef().GetUid())
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_MinSeverity:
		return toTriggerResult(e.detection.GetStatus().GetSeverity() >= f.GetMinSeverity())
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_UserRef:
		return toTriggerResult(e.userRef.GetUid() == f.GetUserRef().GetUid())
	default:
		return triggerUnknown
	}
}

func canMatchTrigger(policy *riskv1.ResponsePolicy, ent *responseEntity) bool {
	filter := getTriggerFilter(policy.Spec.Trigger)

	return filter == nil || evalTriggerFilter(filter, ent.evalRef) != triggerUnmatched
}

func (s *Server) matchesTrigger(ctx context.Context,
	policy *riskv1.ResponsePolicy, ent *responseEntity, now time.Time) (bool, error) {
	filter := getTriggerFilter(policy.Spec.Trigger)
	if filter == nil {
		return true, nil
	}

	getInput := sync.OnceValues(func() (map[string]any, error) {
		return s.getTriggerInput(ctx, ent, now)
	})

	var retErr error
	ret := evalTriggerFilter(filter, func(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) triggerResult {
		switch f.Type.(type) {
		case *riskv1.ResponsePolicy_Spec_Trigger_Filter_UserType:
			return toTriggerResult(ent.usr.typ == f.GetUserType())
		case *riskv1.ResponsePolicy_Spec_Trigger_Filter_GroupRef:
			return toTriggerResult(slices.Contains(ent.usr.groups, f.GetGroupRef().GetName()))
		case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Match:
			ret, err := s.evalTriggerMatch(ctx, f.GetMatch(), getInput)
			if err != nil {
				retErr = err
			}
			return ret
		default:
			return ent.evalRef(f)
		}
	})
	if ret == triggerUnknown {
		return false, retErr
	}

	return ret == triggerMatched, nil
}

func (s *Server) evalTriggerMatch(ctx context.Context,
	exp string, getInput func() (map[string]any, error)) (triggerResult, error) {
	input, err := getInput()
	if err != nil {
		return triggerUnknown, err
	}

	res, err := s.celEngine.EvalPolicyAny(ctx, exp, input)
	if isMatched, ok := res.(bool); ok && err == nil {
		return toTriggerResult(isMatched), nil
	}

	_, err = s.celEngine.EvalPolicy(ctx, exp, input)

	return triggerUnknown, err
}

func (s *Server) getTriggerInput(ctx context.Context, ent *responseEntity, now time.Time) (map[string]any, error) {
	ret := make(map[string]any)

	usr, err := s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: ent.userRef.GetUid()})
	switch {
	case err == nil:
		ret["user"] = pbutils.MustConvertToMap(ucorev1.GetEffectiveUser(usr, now))
	case !grpcerr.IsNotFound(err):
		return nil, err
	}

	if ent.sessRef != nil {
		sess, err := s.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: ent.sessRef.Uid})
		switch {
		case err == nil:
			ret["session"] = pbutils.MustConvertToMap(ucorev1.GetEffectiveSession(sess, now))
		case !grpcerr.IsNotFound(err):
			return nil, err
		}
	}

	if ent.detection != nil {
		ret["detection"] = pbutils.MustConvertToMap(ent.detection)
	}

	if ent.risk != nil {
		risks, err := getEntityRisksProto(ctx, s.db, []*entityRisk{ent.risk}, now)
		if err != nil {
			return nil, err
		}
		ret["entityRisk"] = pbutils.MustConvertToMap(risks[0])
	}

	return map[string]any{"ctx": ret}, nil
}
