// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"fmt"
	"strings"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/pkg/errors"
)

type builder struct {
	args      []any
	userConds []string
}

func (b *builder) p(arg any) string {
	b.args = append(b.args, arg)
	return fmt.Sprintf("$%d", len(b.args))
}

func (b *builder) in(col string, vals []any) string {
	items := make([]string, 0, len(vals))
	for _, val := range vals {
		items = append(items, b.p(val))
	}

	return fmt.Sprintf("%s IN (%s)", col, strings.Join(items, ", "))
}

func (b *builder) userCond(cond string) string {
	b.userConds = append(b.userConds, cond)
	return fmt.Sprintf("u.p%d", len(b.userConds)-1)
}

func (b *builder) from() string {
	if len(b.userConds) == 0 {
		return "event e"
	}

	cols := make([]string, 0, len(b.userConds))
	for i, cond := range b.userConds {
		cols = append(cols, fmt.Sprintf("%s AS p%d", cond, i))
	}

	return fmt.Sprintf("event e LEFT JOIN (SELECT uid, %s FROM dim_user) u ON u.uid = e.user_uid",
		strings.Join(cols, ", "))
}

func enumArgs[T ~int32](vals []T) []any {
	ret := make([]any, 0, len(vals))
	for _, val := range vals {
		ret = append(ret, int32(val))
	}

	return ret
}

func getEquality(f *riskv1.EventFilter) (string, any, bool) {
	exact := func(col string, arg *riskv1.EventFilter_StringMatch) (string, any, bool) {
		if val, ok := arg.GetType().(*riskv1.EventFilter_StringMatch_Exact); ok {
			return col, val.Exact, true
		}
		return "", nil, false
	}

	ref := func(col string, arg *metav1.ObjectReference) (string, any, bool) {
		return col, arg.GetUid(), arg.GetUid() != ""
	}

	switch f.GetType().(type) {
	case *riskv1.EventFilter_Kind:
		return "e.kind", int32(f.GetKind()), true
	case *riskv1.EventFilter_Outcome:
		return "e.outcome", int32(f.GetOutcome()), true
	case *riskv1.EventFilter_Mode:
		return "e.mode", int32(f.GetMode()), true
	case *riskv1.EventFilter_Reason:
		return exact("e.reason", f.GetReason())
	case *riskv1.EventFilter_Action:
		return exact("e.action", f.GetAction())
	case *riskv1.EventFilter_Target:
		return exact("e.target", f.GetTarget())
	case *riskv1.EventFilter_UserRef:
		return ref("e.user_uid", f.GetUserRef())
	case *riskv1.EventFilter_SessionRef:
		return ref("e.session_uid", f.GetSessionRef())
	case *riskv1.EventFilter_DeviceRef:
		return ref("e.device_uid", f.GetDeviceRef())
	case *riskv1.EventFilter_ServiceRef:
		return ref("e.service_uid", f.GetServiceRef())
	case *riskv1.EventFilter_NamespaceRef:
		return ref("e.namespace_uid", f.GetNamespaceRef())
	case *riskv1.EventFilter_Country:
		return "e.country", f.GetCountry(), true
	case *riskv1.EventFilter_Asn:
		return "e.asn", f.GetAsn(), true
	default:
		return "", nil, false
	}
}

func (b *builder) stringMatch(col string, arg *riskv1.EventFilter_StringMatch) (string, error) {
	switch arg.GetType().(type) {
	case *riskv1.EventFilter_StringMatch_Prefix:
		return fmt.Sprintf("starts_with(%s, %s)", col, b.p(arg.GetPrefix())), nil
	case *riskv1.EventFilter_StringMatch_Suffix:
		return fmt.Sprintf("ends_with(%s, %s)", col, b.p(arg.GetSuffix())), nil
	case *riskv1.EventFilter_StringMatch_Contains:
		return fmt.Sprintf("contains(%s, %s)", col, b.p(arg.GetContains())), nil
	default:
		return "", errors.Errorf("Invalid string match type")
	}
}

func (b *builder) filterAny(children []*riskv1.EventFilter) (string, error) {
	var conds, cols []string
	vals := make(map[string][]any)

	for _, child := range children {
		if col, val, ok := getEquality(child); ok {
			if _, ok := vals[col]; !ok {
				cols = append(cols, col)
			}
			vals[col] = append(vals[col], val)
			continue
		}

		cond, err := b.filter(child)
		if err != nil {
			return "", err
		}
		conds = append(conds, cond)
	}

	for _, col := range cols {
		conds = append(conds, b.in(col, vals[col]))
	}

	return "(" + strings.Join(conds, " OR ") + ")", nil
}

func (b *builder) filter(f *riskv1.EventFilter) (string, error) {
	if col, val, ok := getEquality(f); ok {
		return fmt.Sprintf("%s = %s", col, b.p(val)), nil
	}

	switch f.GetType().(type) {
	case *riskv1.EventFilter_All_:
		var conds []string
		for _, child := range f.GetAll().GetOf() {
			cond, err := b.filter(child)
			if err != nil {
				return "", err
			}
			conds = append(conds, cond)
		}
		return "(" + strings.Join(conds, " AND ") + ")", nil
	case *riskv1.EventFilter_Any_:
		return b.filterAny(f.GetAny().GetOf())
	case *riskv1.EventFilter_Not:
		cond, err := b.filter(f.GetNot())
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("NOT COALESCE(%s, false)", cond), nil
	case *riskv1.EventFilter_Reason:
		return b.stringMatch("e.reason", f.GetReason())
	case *riskv1.EventFilter_Action:
		return b.stringMatch("e.action", f.GetAction())
	case *riskv1.EventFilter_Target:
		return b.stringMatch("e.target", f.GetTarget())
	case *riskv1.EventFilter_Code:
		return fmt.Sprintf("(e.code BETWEEN %s AND %s)",
			b.p(f.GetCode().GetMin()), b.p(f.GetCode().GetMax())), nil
	case *riskv1.EventFilter_Flag:
		return fmt.Sprintf("(e.flags & %s) <> 0",
			b.p(getFlagsMask([]riskv1.Event_Flag{f.GetFlag()}))), nil
	case *riskv1.EventFilter_UserType:
		return b.userCond(fmt.Sprintf("type = %s", b.p(int32(f.GetUserType())))), nil
	case *riskv1.EventFilter_GroupRef:
		if f.GetGroupRef().GetName() == "" {
			return "", errors.Errorf("The name of the groupRef must be set")
		}
		return b.userCond(fmt.Sprintf("list_contains(groups, %s)", b.p(f.GetGroupRef().GetName()))), nil
	case *riskv1.EventFilter_UserRef, *riskv1.EventFilter_SessionRef, *riskv1.EventFilter_DeviceRef,
		*riskv1.EventFilter_ServiceRef, *riskv1.EventFilter_NamespaceRef:
		return "", errors.Errorf("The uid of the reference must be set")
	case *riskv1.EventFilter_SourceNetwork:
		prefix, err := riskutils.ParseNetwork(f.GetSourceNetwork())
		if err != nil {
			return "", err
		}
		lo, hi := getNetworkKeyRange(prefix)
		return fmt.Sprintf("(e.ip_key BETWEEN %s AND %s)", b.p(lo), b.p(hi)), nil
	default:
		return "", errors.Errorf("Unsupported filter type")
	}
}

func (b *builder) ruleFilter(spec *riskv1.DetectionRule_Spec) (string, error) {
	var conds []string

	if spec.Filter != nil {
		cond, err := b.filter(spec.Filter)
		if err != nil {
			return "", err
		}
		conds = append(conds, cond)
	}

	for _, exception := range spec.Exceptions {
		cond, err := b.filter(exception.Filter)
		if err != nil {
			return "", err
		}
		if exception.ExpiresAt != nil {
			cond = fmt.Sprintf("%s AND e.ts < %s", cond, b.p(exception.ExpiresAt.AsTime()))
		}
		conds = append(conds, fmt.Sprintf("NOT COALESCE(%s, false)", cond))
	}

	if len(conds) == 0 {
		return "true", nil
	}

	return strings.Join(conds, " AND "), nil
}

func usesUsers(spec *riskv1.DetectionRule_Spec) bool {
	if riskutils.HasUserCondition(spec.Filter) {
		return true
	}

	for _, exception := range spec.Exceptions {
		if riskutils.HasUserCondition(exception.Filter) {
			return true
		}
	}

	return riskutils.HasUserCondition(spec.GetSequence().GetFirst()) ||
		riskutils.HasUserCondition(spec.GetSequence().GetLast())
}
