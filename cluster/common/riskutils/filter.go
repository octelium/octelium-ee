// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/pkg/errors"
)

const (
	MaxFilterDepth = 8
	MaxFilterNodes = 256

	maxFilterString = 256
	maxMatch        = 8192
	maxMatches      = 8
)

var rgxCountry = regexp.MustCompile(`^[A-Z]{2}$`)
var rgxNow = regexp.MustCompile(`\bnow\s*\(`)

type filterValidator struct {
	nodes int
}

func (v *filterValidator) validate(f *riskv1.DetectionRule_Spec_Condition, depth int) error {
	if f == nil {
		return errors.Errorf("The condition must be set")
	}
	if depth > MaxFilterDepth {
		return errors.Errorf("The condition nesting must not exceed %d", MaxFilterDepth)
	}

	v.nodes++
	if v.nodes > MaxFilterNodes {
		return errors.Errorf("The conditions of a DetectionRule must not exceed %d", MaxFilterNodes)
	}

	validateChildren := func(name string, children []*riskv1.DetectionRule_Spec_Condition) error {
		if len(children) == 0 {
			return errors.Errorf("Empty %s condition", name)
		}
		for _, child := range children {
			if err := v.validate(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	switch f.Type.(type) {
	case *riskv1.DetectionRule_Spec_Condition_All_:
		return validateChildren("all", f.GetAll().GetOf())
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		return validateChildren("any", f.GetAny().GetOf())
	case *riskv1.DetectionRule_Spec_Condition_Not:
		return v.validate(f.GetNot(), depth+1)
	case *riskv1.DetectionRule_Spec_Condition_Kind:
		return validateEnum("kind", f.GetKind(), riskv1.Event_Kind_name)
	case *riskv1.DetectionRule_Spec_Condition_Outcome:
		return validateEnum("outcome", f.GetOutcome(), riskv1.Event_Outcome_name)
	case *riskv1.DetectionRule_Spec_Condition_Mode:
		return validateEnum("mode", f.GetMode(), corev1.Service_Spec_Mode_name)
	case *riskv1.DetectionRule_Spec_Condition_ServiceCriticality:
		return validateEnum("serviceCriticality", f.GetServiceCriticality(), corev1.Service_Spec_Criticality_name)
	case *riskv1.DetectionRule_Spec_Condition_Flag:
		return validateEnum("flag", f.GetFlag(), riskv1.Event_Flag_name)
	case *riskv1.DetectionRule_Spec_Condition_UserType:
		return validateEnum("userType", f.GetUserType(), corev1.User_Spec_Type_name)
	case *riskv1.DetectionRule_Spec_Condition_Reason:
		return validateStringMatch("reason", f.GetReason())
	case *riskv1.DetectionRule_Spec_Condition_Code:
		if f.GetCode().GetMin() > f.GetCode().GetMax() {
			return errors.Errorf("The max code must not be lower than the min code")
		}
		return nil
	case *riskv1.DetectionRule_Spec_Condition_UserRef:
		return ValidateRef("userRef", f.GetUserRef(), ucorev1.KindUser)
	case *riskv1.DetectionRule_Spec_Condition_GroupRef:
		return ValidateRef("groupRef", f.GetGroupRef(), ucorev1.KindGroup)
	case *riskv1.DetectionRule_Spec_Condition_SessionRef:
		return ValidateRef("sessionRef", f.GetSessionRef(), ucorev1.KindSession)
	case *riskv1.DetectionRule_Spec_Condition_DeviceRef:
		return ValidateRef("deviceRef", f.GetDeviceRef(), ucorev1.KindDevice)
	case *riskv1.DetectionRule_Spec_Condition_ServiceRef:
		return ValidateRef("serviceRef", f.GetServiceRef(), ucorev1.KindService)
	case *riskv1.DetectionRule_Spec_Condition_NamespaceRef:
		return ValidateRef("namespaceRef", f.GetNamespaceRef(), ucorev1.KindNamespace)
	case *riskv1.DetectionRule_Spec_Condition_SourceNetwork:
		_, err := ParseNetwork(f.GetSourceNetwork())
		return err
	case *riskv1.DetectionRule_Spec_Condition_Country:
		if !rgxCountry.MatchString(f.GetCountry()) {
			return errors.Errorf("Invalid country code: %s", f.GetCountry())
		}
		return nil
	case *riskv1.DetectionRule_Spec_Condition_Asn:
		if f.GetAsn() <= 0 {
			return errors.Errorf("Invalid asn: %d", f.GetAsn())
		}
		return nil
	case *riskv1.DetectionRule_Spec_Condition_CreatedAt:
		return validateTimeRange(f.GetCreatedAt())
	case *riskv1.DetectionRule_Spec_Condition_Match:
		if strings.TrimSpace(f.GetMatch()) == "" {
			return errors.Errorf("The match expression must be set")
		}
		if len(f.GetMatch()) > maxMatch {
			return errors.Errorf("The match expression must not exceed %d bytes", maxMatch)
		}
		if rgxNow.MatchString(f.GetMatch()) {
			return errors.Errorf("The match expression must not depend on the current time")
		}
		return nil
	default:
		return errors.Errorf("The condition type must be set")
	}
}

func validateTimeRange(arg *riskv1.DetectionRule_Spec_Condition_TimeRange) error {
	if arg.GetFrom() == nil && arg.GetTo() == nil {
		return errors.Errorf("Either the from or the to of the createdAt must be set")
	}
	if arg.From != nil && !arg.From.IsValid() {
		return errors.Errorf("Invalid from of the createdAt")
	}
	if arg.To != nil && !arg.To.IsValid() {
		return errors.Errorf("Invalid to of the createdAt")
	}
	if arg.From != nil && arg.To != nil && !arg.From.AsTime().Before(arg.To.AsTime()) {
		return errors.Errorf("The to of the createdAt must be after its from")
	}

	return nil
}

func validateEnum[T ~int32](name string, arg T, names map[int32]string) error {
	if arg == 0 {
		return errors.Errorf("The %s must be set", name)
	}
	if _, ok := names[int32(arg)]; !ok {
		return errors.Errorf("Invalid %s: %d", name, arg)
	}

	return nil
}

func validateStringMatch(name string, arg *riskv1.DetectionRule_Spec_Condition_StringMatch) error {
	var val string
	switch arg.GetType().(type) {
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Exact:
		val = arg.GetExact()
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Prefix:
		val = arg.GetPrefix()
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Suffix:
		val = arg.GetSuffix()
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Contains:
		val = arg.GetContains()
	}

	if val == "" {
		return errors.Errorf("The value of the %s must be set", name)
	}
	if len(val) > maxFilterString {
		return errors.Errorf("The value of the %s must not exceed %d bytes", name, maxFilterString)
	}

	return nil
}

func ValidateRef(name string, ref *metav1.ObjectReference, kinds ...string) error {
	if ref.GetUid() == "" && ref.GetName() == "" {
		return errors.Errorf("Either the uid or the name of the %s must be set", name)
	}
	if len(ref.Uid) > maxFilterString || len(ref.Name) > maxFilterString {
		return errors.Errorf("Invalid %s", name)
	}
	if ref.Kind == "" && len(kinds) == 1 {
		return nil
	}

	for _, kind := range kinds {
		if ref.Kind == kind {
			return nil
		}
	}

	return errors.Errorf("Invalid kind of the %s: %s", name, ref.Kind)
}

func ParseNetwork(arg string) (netip.Prefix, error) {
	if prefix, err := netip.ParsePrefix(arg); err == nil {
		return prefix.Masked(), nil
	}

	addr, err := netip.ParseAddr(arg)
	if err != nil {
		return netip.Prefix{}, errors.Errorf("Invalid network: %s", arg)
	}

	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

type kindSet uint8

const (
	kindSetAccess         = kindSet(1 << riskv1.Event_ACCESS)
	kindSetAuthentication = kindSet(1 << riskv1.Event_AUTHENTICATION)
	kindSetAudit          = kindSet(1 << riskv1.Event_AUDIT)
	kindSetAll            = kindSetAccess | kindSetAuthentication | kindSetAudit
)

type filterKinds struct {
	may  kindSet
	must kindSet
}

func getFilterKinds(f *riskv1.DetectionRule_Spec_Condition) filterKinds {
	switch f.GetType().(type) {
	case *riskv1.DetectionRule_Spec_Condition_All_:
		ret := filterKinds{may: kindSetAll, must: kindSetAll}
		for _, child := range f.GetAll().GetOf() {
			cur := getFilterKinds(child)
			ret.may &= cur.may
			ret.must &= cur.must
		}
		return ret
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		var ret filterKinds
		for _, child := range f.GetAny().GetOf() {
			cur := getFilterKinds(child)
			ret.may |= cur.may
			ret.must |= cur.must
		}
		return ret
	case *riskv1.DetectionRule_Spec_Condition_Not:
		cur := getFilterKinds(f.GetNot())
		return filterKinds{may: kindSetAll &^ cur.must, must: kindSetAll &^ cur.may}
	case *riskv1.DetectionRule_Spec_Condition_Kind:
		ret := kindSet(1<<f.GetKind()) & kindSetAll
		return filterKinds{may: ret, must: ret}
	case *riskv1.DetectionRule_Spec_Condition_Outcome:
		switch f.GetOutcome() {
		case riskv1.Event_ALLOWED, riskv1.Event_DENIED:
			return filterKinds{may: kindSetAccess}
		case riskv1.Event_FAILURE:
			return filterKinds{may: kindSetAuthentication}
		default:
			return filterKinds{may: kindSetAuthentication | kindSetAudit}
		}
	case *riskv1.DetectionRule_Spec_Condition_Mode, *riskv1.DetectionRule_Spec_Condition_Code, *riskv1.DetectionRule_Spec_Condition_Flag,
		*riskv1.DetectionRule_Spec_Condition_ServiceCriticality, *riskv1.DetectionRule_Spec_Condition_ServiceRef,
		*riskv1.DetectionRule_Spec_Condition_NamespaceRef:
		return filterKinds{may: kindSetAccess}
	case *riskv1.DetectionRule_Spec_Condition_Reason, *riskv1.DetectionRule_Spec_Condition_SourceNetwork,
		*riskv1.DetectionRule_Spec_Condition_Country, *riskv1.DetectionRule_Spec_Condition_Asn:
		return filterKinds{may: kindSetAccess | kindSetAuthentication}
	default:
		return filterKinds{may: kindSetAll}
	}
}

func getFieldKinds(field riskv1.Event_Field) kindSet {
	switch field {
	case riskv1.Event_SERVICE, riskv1.Event_NAMESPACE:
		return kindSetAccess
	case riskv1.Event_SOURCE_IP, riskv1.Event_COUNTRY, riskv1.Event_ASN, riskv1.Event_REASON:
		return kindSetAccess | kindSetAuthentication
	default:
		return kindSetAll
	}
}

func getRuleKinds(spec *riskv1.DetectionRule_Spec) kindSet {
	ret := kindSetAll
	if spec.Condition != nil {
		ret = getFilterKinds(spec.Condition).may
	}

	for _, field := range GetGroupBy(spec) {
		ret &= getFieldKinds(field)
	}
	for _, field := range spec.GetNewValue().GetFields() {
		ret &= getFieldKinds(field)
	}

	if spec.GetImpossibleTravel() != nil {
		ret &= kindSetAuthentication
	}

	if len(spec.GetThreshold().GetSums()) > 0 {
		ret &= kindSetAccess
	}

	return ret
}

func GetKinds(spec *riskv1.DetectionRule_Spec) []riskv1.Event_Kind {
	kinds := getRuleKinds(spec)

	if seq := spec.GetSequence(); seq != nil {
		kinds &= getFilterKinds(seq.First).may | getFilterKinds(seq.Last).may
	}

	var ret []riskv1.Event_Kind
	for _, kind := range []riskv1.Event_Kind{
		riskv1.Event_ACCESS, riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT,
	} {
		if kinds&kindSet(1<<kind) != 0 {
			ret = append(ret, kind)
		}
	}

	return ret
}

func listFilterMatches(f *riskv1.DetectionRule_Spec_Condition) []string {
	switch f.GetType().(type) {
	case *riskv1.DetectionRule_Spec_Condition_Match:
		return []string{f.GetMatch()}
	case *riskv1.DetectionRule_Spec_Condition_All_:
		var ret []string
		for _, child := range f.GetAll().GetOf() {
			ret = append(ret, listFilterMatches(child)...)
		}
		return ret
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		var ret []string
		for _, child := range f.GetAny().GetOf() {
			ret = append(ret, listFilterMatches(child)...)
		}
		return ret
	case *riskv1.DetectionRule_Spec_Condition_Not:
		return listFilterMatches(f.GetNot())
	default:
		return nil
	}
}

func GetMatches(spec *riskv1.DetectionRule_Spec) []string {
	ret := slices.Concat(listFilterMatches(spec.GetCondition()),
		listFilterMatches(spec.GetSequence().GetFirst()), listFilterMatches(spec.GetSequence().GetLast()))
	slices.Sort(ret)

	return slices.Compact(ret)
}

func HasUserCondition(f *riskv1.DetectionRule_Spec_Condition) bool {
	switch f.GetType().(type) {
	case *riskv1.DetectionRule_Spec_Condition_GroupRef, *riskv1.DetectionRule_Spec_Condition_UserType:
		return true
	case *riskv1.DetectionRule_Spec_Condition_All_:
		for _, child := range f.GetAll().GetOf() {
			if HasUserCondition(child) {
				return true
			}
		}
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		for _, child := range f.GetAny().GetOf() {
			if HasUserCondition(child) {
				return true
			}
		}
	case *riskv1.DetectionRule_Spec_Condition_Not:
		return HasUserCondition(f.GetNot())
	}

	return false
}
