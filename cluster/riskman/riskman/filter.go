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
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/pkg/errors"
)

type builder struct {
	args      []any
	userConds []string
	mc        *matchCtx
	tsLo      time.Time
	tsHi      time.Time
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

func getEquality(f *riskv1.DetectionRule_Spec_Condition) (string, any, bool) {
	exact := func(col string, arg *riskv1.DetectionRule_Spec_Condition_StringMatch) (string, any, bool) {
		if val, ok := arg.GetType().(*riskv1.DetectionRule_Spec_Condition_StringMatch_Exact); ok {
			return col, val.Exact, true
		}
		return "", nil, false
	}

	ref := func(col string, arg *metav1.ObjectReference) (string, any, bool) {
		return col, arg.GetUid(), arg.GetUid() != ""
	}

	switch f.GetType().(type) {
	case *riskv1.DetectionRule_Spec_Condition_Kind:
		return "e.kind", int32(f.GetKind()), true
	case *riskv1.DetectionRule_Spec_Condition_Outcome:
		return "e.outcome", int32(f.GetOutcome()), true
	case *riskv1.DetectionRule_Spec_Condition_Mode:
		return "e.mode", int32(f.GetMode()), true
	case *riskv1.DetectionRule_Spec_Condition_ServiceCriticality:
		return "e.service_criticality", int32(f.GetServiceCriticality()), true
	case *riskv1.DetectionRule_Spec_Condition_Reason:
		return exact("e.reason", f.GetReason())
	case *riskv1.DetectionRule_Spec_Condition_UserRef:
		return ref("e.user_uid", f.GetUserRef())
	case *riskv1.DetectionRule_Spec_Condition_SessionRef:
		return ref("e.session_uid", f.GetSessionRef())
	case *riskv1.DetectionRule_Spec_Condition_DeviceRef:
		return ref("e.device_uid", f.GetDeviceRef())
	case *riskv1.DetectionRule_Spec_Condition_ServiceRef:
		return ref("e.service_uid", f.GetServiceRef())
	case *riskv1.DetectionRule_Spec_Condition_NamespaceRef:
		return ref("e.namespace_uid", f.GetNamespaceRef())
	case *riskv1.DetectionRule_Spec_Condition_Country:
		return "e.country", f.GetCountry(), true
	case *riskv1.DetectionRule_Spec_Condition_Asn:
		return "e.asn", f.GetAsn(), true
	default:
		return "", nil, false
	}
}

func (b *builder) stringMatch(col string, arg *riskv1.DetectionRule_Spec_Condition_StringMatch) (string, error) {
	switch arg.GetType().(type) {
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Prefix:
		return fmt.Sprintf("starts_with(%s, %s)", col, b.p(arg.GetPrefix())), nil
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Suffix:
		return fmt.Sprintf("ends_with(%s, %s)", col, b.p(arg.GetSuffix())), nil
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Contains:
		return fmt.Sprintf("contains(%s, %s)", col, b.p(arg.GetContains())), nil
	default:
		return "", errors.Errorf("Invalid string match type")
	}
}

func (b *builder) filterAny(children []*riskv1.DetectionRule_Spec_Condition) (string, error) {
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

func (b *builder) filter(f *riskv1.DetectionRule_Spec_Condition) (string, error) {
	if col, val, ok := getEquality(f); ok {
		return fmt.Sprintf("%s = %s", col, b.p(val)), nil
	}

	switch f.GetType().(type) {
	case *riskv1.DetectionRule_Spec_Condition_All_:
		var conds []string
		for _, child := range f.GetAll().GetOf() {
			cond, err := b.filter(child)
			if err != nil {
				return "", err
			}
			conds = append(conds, cond)
		}
		return "(" + strings.Join(conds, " AND ") + ")", nil
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		return b.filterAny(f.GetAny().GetOf())
	case *riskv1.DetectionRule_Spec_Condition_Not:
		cond, err := b.filter(f.GetNot())
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("NOT COALESCE(%s, false)", cond), nil
	case *riskv1.DetectionRule_Spec_Condition_Reason:
		return b.stringMatch("e.reason", f.GetReason())
	case *riskv1.DetectionRule_Spec_Condition_Code:
		return fmt.Sprintf("(e.code BETWEEN %s AND %s)",
			b.p(f.GetCode().GetMin()), b.p(f.GetCode().GetMax())), nil
	case *riskv1.DetectionRule_Spec_Condition_Flag:
		return fmt.Sprintf("(e.flags & %s) <> 0",
			b.p(getFlagsMask([]riskv1.Event_Flag{f.GetFlag()}))), nil
	case *riskv1.DetectionRule_Spec_Condition_UserType:
		return b.userCond(fmt.Sprintf("type = %s", b.p(int32(f.GetUserType())))), nil
	case *riskv1.DetectionRule_Spec_Condition_GroupRef:
		if f.GetGroupRef().GetName() == "" {
			return "", errors.Errorf("The name of the groupRef must be set")
		}
		return b.userCond(fmt.Sprintf("list_contains(groups, %s)", b.p(f.GetGroupRef().GetName()))), nil
	case *riskv1.DetectionRule_Spec_Condition_UserRef, *riskv1.DetectionRule_Spec_Condition_SessionRef, *riskv1.DetectionRule_Spec_Condition_DeviceRef,
		*riskv1.DetectionRule_Spec_Condition_ServiceRef, *riskv1.DetectionRule_Spec_Condition_NamespaceRef:
		return "", errors.Errorf("The uid of the reference must be set")
	case *riskv1.DetectionRule_Spec_Condition_SourceNetwork:
		prefix, err := riskutils.ParseNetwork(f.GetSourceNetwork())
		if err != nil {
			return "", err
		}
		lo, hi := getNetworkKeyRange(prefix)
		return fmt.Sprintf("(e.ip_key BETWEEN %s AND %s)", b.p(lo), b.p(hi)), nil
	case *riskv1.DetectionRule_Spec_Condition_CreatedAt:
		var conds []string
		if from := f.GetCreatedAt().GetFrom(); from != nil {
			conds = append(conds, fmt.Sprintf("e.ts >= %s", b.p(from.AsTime().UTC())))
		}
		if to := f.GetCreatedAt().GetTo(); to != nil {
			conds = append(conds, fmt.Sprintf("e.ts < %s", b.p(to.AsTime().UTC())))
		}
		if len(conds) == 0 {
			return "", errors.Errorf("Either the from or the to of the createdAt must be set")
		}
		return "(" + strings.Join(conds, " AND ") + ")", nil
	case *riskv1.DetectionRule_Spec_Condition_Match:
		return b.match(f.GetMatch())
	default:
		return "", errors.Errorf("Unsupported filter type")
	}
}

func (b *builder) match(exp string) (string, error) {
	id, ok := b.mc.getID(exp)
	if !ok {
		return "", errors.Errorf("The match expression is not evaluated: %s", exp)
	}

	conds := []string{fmt.Sprintf("expr = %s", b.p(id))}
	if !b.tsLo.IsZero() {
		conds = append(conds, fmt.Sprintf("ts >= %s", b.p(b.tsLo.UTC())))
	}
	if !b.tsHi.IsZero() {
		conds = append(conds, fmt.Sprintf("ts < %s", b.p(b.tsHi.UTC())))
	}

	return fmt.Sprintf("e.id IN (SELECT id FROM event_match WHERE %s)", strings.Join(conds, " AND ")), nil
}

func (b *builder) necessary(f *riskv1.DetectionRule_Spec_Condition) (string, error) {
	join := func(children []*riskv1.DetectionRule_Spec_Condition, op string) (string, error) {
		conds := make([]string, 0, len(children))
		for _, child := range children {
			cond, err := b.necessary(child)
			if err != nil {
				return "", err
			}
			conds = append(conds, cond)
		}
		return "(" + strings.Join(conds, op) + ")", nil
	}

	switch f.GetType().(type) {
	case nil, *riskv1.DetectionRule_Spec_Condition_Not, *riskv1.DetectionRule_Spec_Condition_Match,
		*riskv1.DetectionRule_Spec_Condition_UserType, *riskv1.DetectionRule_Spec_Condition_GroupRef:
		return "true", nil
	case *riskv1.DetectionRule_Spec_Condition_All_:
		return join(f.GetAll().GetOf(), " AND ")
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		return join(f.GetAny().GetOf(), " OR ")
	default:
		return b.filter(f)
	}
}

func (b *builder) ruleNecessary(spec *riskv1.DetectionRule_Spec) (string, error) {
	cond, err := b.necessary(spec.Condition)
	if err != nil {
		return "", err
	}

	if seq := spec.GetSequence(); seq != nil {
		first, err := b.necessary(seq.First)
		if err != nil {
			return "", err
		}
		last, err := b.necessary(seq.Last)
		if err != nil {
			return "", err
		}
		cond = fmt.Sprintf("%s AND (%s OR %s)", cond, first, last)
	}

	return cond, nil
}

func (b *builder) ruleFilter(spec *riskv1.DetectionRule_Spec) (string, error) {
	var conds []string

	if spec.Condition != nil {
		cond, err := b.filter(spec.Condition)
		if err != nil {
			return "", err
		}
		conds = append(conds, cond)
	}

	if len(spec.Exceptions) > 0 && spec.GetNewValue() == nil {
		cond, err := b.exceptions(spec)
		if err != nil {
			return "", err
		}
		conds = append(conds, "NOT "+cond)
	}

	if b.mc.hasExprs() {
		cond := fmt.Sprintf("COALESCE(e.expr_through, 0) >= %s", b.p(b.mc.maxID))
		if !b.mc.from.IsZero() {
			cond = fmt.Sprintf("(%s OR e.ts >= %s)", cond, b.p(b.mc.from.UTC()))
		}
		conds = append(conds, cond)
	}

	if len(conds) == 0 {
		return "true", nil
	}

	return strings.Join(conds, " AND "), nil
}

func (b *builder) exceptions(spec *riskv1.DetectionRule_Spec) (string, error) {
	if len(spec.Exceptions) == 0 {
		return "false", nil
	}

	conds := make([]string, 0, len(spec.Exceptions))
	for _, exception := range spec.Exceptions {
		cond, err := b.filter(exception.Condition)
		if err != nil {
			return "", err
		}
		if exception.ExpiresAt != nil {
			cond = fmt.Sprintf("(%s AND e.ts < %s)", cond, b.p(exception.ExpiresAt.AsTime().UTC()))
		}
		conds = append(conds, cond)
	}

	return fmt.Sprintf("COALESCE(%s, false)", strings.Join(conds, " OR ")), nil
}

func usesUsers(spec *riskv1.DetectionRule_Spec) bool {
	return riskutils.HasUserCondition(spec.Condition) ||
		riskutils.HasUserCondition(spec.GetSequence().GetFirst()) ||
		riskutils.HasUserCondition(spec.GetSequence().GetLast()) ||
		slices.ContainsFunc(spec.Exceptions, func(exception *riskv1.DetectionRule_Spec_Exception) bool {
			return riskutils.HasUserCondition(exception.Condition)
		})
}
