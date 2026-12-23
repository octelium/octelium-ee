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
	"slices"
	"strings"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/pkg/errors"
)

type compiledFilter struct {
	f *enterprisev1.Notification_Spec_Filter
}

type filterInput struct {
	event *resourceEvent

	celInput map[string]any
	celErr   error
	celDone  bool
}

var errFilterOPA = errors.New("OPA conditions are not supported in Notification filters")

var resourceActions = []string{
	notificationutils.ActionCreated, notificationutils.ActionUpdated, notificationutils.ActionDeleted,
}

func (i *filterInput) getCELInput() (map[string]any, error) {
	if !i.celDone {
		i.celDone = true
		i.celInput, i.celErr = i.event.getCELInput()
	}

	return i.celInput, i.celErr
}

func compileFilter(f *enterprisev1.Notification_Spec_Filter) *compiledFilter {
	return &compiledFilter{
		f: f,
	}
}

func (c *compiledFilter) getKinds() map[string]struct{} {
	return getFilterKinds(c.f)
}

func getFilterKinds(f *enterprisev1.Notification_Spec_Filter) map[string]struct{} {
	switch f.GetType().(type) {
	case *enterprisev1.Notification_Spec_Filter_Resource_:
		k := notificationutils.GetKind(f.GetResource().ApiVersion, f.GetResource().Kind)
		if k == nil {
			return map[string]struct{}{}
		}
		return map[string]struct{}{k.Key(): {}}
	case *enterprisev1.Notification_Spec_Filter_EventType_:
		ret := map[string]struct{}{}
		for _, pattern := range f.GetEventType().Types {
			for _, k := range notificationutils.GetKinds() {
				for _, action := range resourceActions {
					if notificationutils.MatchEventType(pattern,
						notificationutils.GetEventType(k.APIVersion(), k.Kind, action)) {
						ret[k.Key()] = struct{}{}
					}
				}
			}
		}
		return ret
	case *enterprisev1.Notification_Spec_Filter_All_:
		var ret map[string]struct{}
		for _, child := range f.GetAll().Of {
			childKinds := getFilterKinds(child)
			if childKinds == nil {
				continue
			}
			if ret == nil {
				ret = childKinds
				continue
			}
			for k := range ret {
				if _, ok := childKinds[k]; !ok {
					delete(ret, k)
				}
			}
		}
		return ret
	case *enterprisev1.Notification_Spec_Filter_Any_:
		ret := map[string]struct{}{}
		for _, child := range f.GetAny().Of {
			childKinds := getFilterKinds(child)
			if childKinds == nil {
				return nil
			}
			for k := range childKinds {
				ret[k] = struct{}{}
			}
		}
		return ret
	case nil:
		return map[string]struct{}{}
	default:
		return nil
	}
}

func (s *Server) matchFilter(ctx context.Context, n *notification, in *filterInput) (bool, error) {
	return s.evalFilter(ctx, n.filter.f, in)
}

func (s *Server) evalFilter(ctx context.Context, f *enterprisev1.Notification_Spec_Filter, in *filterInput) (bool, error) {
	ev := in.event

	switch f.GetType().(type) {
	case *enterprisev1.Notification_Spec_Filter_MatchAny:
		return f.GetMatchAny(), nil
	case *enterprisev1.Notification_Spec_Filter_All_:
		if len(f.GetAll().Of) == 0 {
			return false, nil
		}
		for _, child := range f.GetAll().Of {
			matched, err := s.evalFilter(ctx, child, in)
			if err != nil || !matched {
				return false, err
			}
		}
		return true, nil
	case *enterprisev1.Notification_Spec_Filter_Any_:
		for _, child := range f.GetAny().Of {
			matched, err := s.evalFilter(ctx, child, in)
			if err != nil {
				return false, err
			}
			if matched {
				return true, nil
			}
		}
		return false, nil
	case *enterprisev1.Notification_Spec_Filter_Not:
		if f.GetNot() == nil {
			return false, nil
		}
		matched, err := s.evalFilter(ctx, f.GetNot(), in)
		if err != nil {
			return false, err
		}
		return !matched, nil
	case *enterprisev1.Notification_Spec_Filter_EventType_:
		for _, pattern := range f.GetEventType().Types {
			if notificationutils.MatchEventType(pattern, ev.typ) {
				return true, nil
			}
		}
		return false, nil
	case *enterprisev1.Notification_Spec_Filter_Resource_:
		return matchFilterResource(f.GetResource(), ev), nil
	case *enterprisev1.Notification_Spec_Filter_Actor_:
		return s.matchFilterActor(ctx, f.GetActor(), ev)
	case *enterprisev1.Notification_Spec_Filter_Changed_:
		if ev.action != notificationutils.ActionUpdated {
			return false, nil
		}
		for _, pth := range f.GetChanged().Paths {
			for _, changed := range ev.changedPaths {
				if notificationutils.IsPathPrefixMatch(pth, changed) {
					return true, nil
				}
			}
		}
		return false, nil
	case *enterprisev1.Notification_Spec_Filter_Condition:
		return s.matchFilterCondition(ctx, f.GetCondition(), in)
	default:
		return false, nil
	}
}

func matchFilterResource(arg *enterprisev1.Notification_Spec_Filter_Resource, ev *resourceEvent) bool {
	if arg.ApiVersion != ev.kind.APIVersion() || arg.Kind != ev.kind.Kind {
		return false
	}

	md := ev.obj.GetMetadata()

	if arg.Name != "" && arg.Name != md.GetName() {
		return false
	}

	if arg.Uid != "" && arg.Uid != md.GetUid() {
		return false
	}

	if arg.Namespace != "" {
		svc, ok := ev.obj.(*corev1.Service)
		if !ok || getServiceNamespace(svc) != arg.Namespace {
			return false
		}
	}

	if len(arg.Labels) > 0 && !hasLabels(ev.obj, arg.Labels) &&
		(ev.oldObj == nil || !hasLabels(ev.oldObj, arg.Labels)) {
		return false
	}

	if len(arg.Operations) > 0 && !slices.Contains(arg.Operations, getFilterOperation(ev.action)) {
		return false
	}

	return true
}

func getServiceNamespace(svc *corev1.Service) string {
	if ret := svc.GetStatus().GetNamespaceRef().GetName(); ret != "" {
		return ret
	}

	_, ret, _ := strings.Cut(svc.GetMetadata().GetName(), ".")

	return ret
}

func hasLabels(obj umetav1.ResourceObjectI, labels map[string]string) bool {
	objLabels := obj.GetMetadata().GetLabels()
	for k, v := range labels {
		if val, ok := objLabels[k]; !ok || val != v {
			return false
		}
	}

	return true
}

func getFilterOperation(action string) enterprisev1.Notification_Spec_Filter_Resource_Operation {
	switch action {
	case notificationutils.ActionCreated:
		return enterprisev1.Notification_Spec_Filter_Resource_CREATE
	case notificationutils.ActionUpdated:
		return enterprisev1.Notification_Spec_Filter_Resource_UPDATE
	case notificationutils.ActionDeleted:
		return enterprisev1.Notification_Spec_Filter_Resource_DELETE
	default:
		return enterprisev1.Notification_Spec_Filter_Resource_OPERATION_UNSET
	}
}

func (s *Server) matchFilterActor(ctx context.Context,
	arg *enterprisev1.Notification_Spec_Filter_Actor, ev *resourceEvent) (bool, error) {
	actor := ev.data.Actor

	switch arg.Type.(type) {
	case *enterprisev1.Notification_Spec_Filter_Actor_Cluster_:
		return actor == nil, nil
	case *enterprisev1.Notification_Spec_Filter_Actor_SessionRef:
		return actor != nil && actor.SessionRef.GetUid() != "" &&
			actor.SessionRef.GetUid() == arg.GetSessionRef().GetUid(), nil
	case *enterprisev1.Notification_Spec_Filter_Actor_UserRef:
		if ev.actorErr != nil {
			return false, ev.actorErr
		}
		return actor != nil && actor.UserRef.GetUid() != "" &&
			actor.UserRef.GetUid() == arg.GetUserRef().GetUid(), nil
	case *enterprisev1.Notification_Spec_Filter_Actor_GroupRef:
		if ev.actorErr != nil {
			return false, ev.actorErr
		}
		if actor == nil || actor.UserRef.GetUid() == "" {
			return false, nil
		}
		groups, err := s.actors.getUserGroups(ctx, actor.UserRef.GetUid())
		if err != nil {
			return false, err
		}
		return slices.Contains(groups, arg.GetGroupRef().GetName()), nil
	default:
		return false, nil
	}
}

func (s *Server) matchFilterCondition(ctx context.Context, cond *corev1.Condition, in *filterInput) (bool, error) {
	if hasOPACondition(cond) {
		return false, errFilterOPA
	}

	input, err := in.getCELInput()
	if err != nil {
		return false, err
	}

	return s.celEngine.EvalCondition(ctx, cond, input)
}

func hasOPACondition(cond *corev1.Condition) bool {
	switch cond.GetType().(type) {
	case *corev1.Condition_Opa:
		return true
	case *corev1.Condition_All_:
		return slices.ContainsFunc(cond.GetAll().Of, hasOPACondition)
	case *corev1.Condition_Any_:
		return slices.ContainsFunc(cond.GetAny().Of, hasOPACondition)
	case *corev1.Condition_None_:
		return slices.ContainsFunc(cond.GetNone().Of, hasOPACondition)
	default:
		return false
	}
}
