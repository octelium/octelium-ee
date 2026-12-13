// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"math"
	"net/netip"
	"regexp"
	"slices"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/pkg/errors"
)

const (
	DefaultInterval       = 5 * time.Minute
	MinInterval           = time.Minute
	MaxInterval           = 24 * time.Hour
	DefaultSuppression    = time.Hour
	MaxSuppression        = 7 * 24 * time.Hour
	DefaultLearningPeriod = 14 * 24 * time.Hour
	MinLearningPeriod     = 24 * time.Hour
	MaxLearningPeriod     = 30 * 24 * time.Hour
	DefaultMinActiveDays  = 3
	DefaultMaxSpan        = time.Hour
	MaxMaxSpan            = 24 * time.Hour
	DefaultMaxSpeedKmh    = 1000
	DefaultMinDistanceKm  = 500

	maxGroupBy       = 3
	maxNewValueField = 3
	maxConditions    = 4
	maxExceptions    = 16
	maxFilterItems   = 32
	maxFilterString  = 256
	maxThresholdMin  = 1000000000
	maxStepMinCount  = 10000
	maxSpeedKmh      = 20000
	maxDistanceKm    = 20000

	maxEarthDistanceKm = 20016
)

var allKinds = []riskv1.Event_Kind{
	riskv1.Event_ACCESS,
	riskv1.Event_AUTHENTICATION,
	riskv1.Event_AUDIT,
}

var rgxCountry = regexp.MustCompile(`^[A-Z]{2}$`)

func toDuration(d *metav1.Duration, def time.Duration) time.Duration {
	if d == nil {
		return def
	}

	return umetav1.ToDuration(d).ToGo()
}

func GetInterval(spec *riskv1.Detection_Spec) time.Duration {
	return toDuration(spec.Interval, DefaultInterval)
}

func GetSuppression(spec *riskv1.Detection_Spec) time.Duration {
	return toDuration(spec.Suppression, DefaultSuppression)
}

func GetLearningPeriod(spec *riskv1.Detection_Spec_NewValue) time.Duration {
	return toDuration(spec.LearningPeriod, DefaultLearningPeriod)
}

func GetMinActiveDays(spec *riskv1.Detection_Spec_NewValue) int {
	if spec.MinActiveDays == 0 {
		return DefaultMinActiveDays
	}

	return int(spec.MinActiveDays)
}

func GetMaxSpan(spec *riskv1.Detection_Spec_Sequence) time.Duration {
	return toDuration(spec.MaxSpan, DefaultMaxSpan)
}

func GetStepMinCount(step *riskv1.Detection_Spec_Sequence_Step) int {
	if step.MinCount == 0 {
		return 1
	}

	return int(step.MinCount)
}

func GetMaxSpeedKmh(spec *riskv1.Detection_Spec_ImpossibleTravel) int {
	if spec.MaxSpeedKmh == 0 {
		return DefaultMaxSpeedKmh
	}

	return int(spec.MaxSpeedKmh)
}

func GetMinDistanceKm(spec *riskv1.Detection_Spec_ImpossibleTravel) int {
	if spec.MinDistanceKm == 0 {
		return DefaultMinDistanceKm
	}

	return int(spec.MinDistanceKm)
}

func GetTravelLookback(spec *riskv1.Detection_Spec_ImpossibleTravel) time.Duration {
	return time.Duration(math.Ceil(maxEarthDistanceKm*3600/float64(GetMaxSpeedKmh(spec)))) * time.Second
}

func GetLookback(spec *riskv1.Detection_Spec) time.Duration {
	switch spec.Type.(type) {
	case *riskv1.Detection_Spec_Sequence_:
		return GetMaxSpan(spec.GetSequence())
	case *riskv1.Detection_Spec_NewValue_:
		return GetLearningPeriod(spec.GetNewValue())
	case *riskv1.Detection_Spec_ImpossibleTravel_:
		return GetTravelLookback(spec.GetImpossibleTravel())
	default:
		return 0
	}
}

func intersectKinds(kinds []riskv1.Event_Kind, f *riskv1.EventFilter) []riskv1.Event_Kind {
	if len(f.GetKinds()) == 0 {
		return kinds
	}

	var ret []riskv1.Event_Kind
	for _, kind := range kinds {
		if slices.Contains(f.Kinds, kind) {
			ret = append(ret, kind)
		}
	}

	return ret
}

func GetKinds(spec *riskv1.Detection_Spec) []riskv1.Event_Kind {
	kinds := intersectKinds(allKinds, spec.Filter)

	switch spec.Type.(type) {
	case *riskv1.Detection_Spec_ImpossibleTravel_:
		return intersectKinds(kinds, &riskv1.EventFilter{
			Kinds: []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
		})
	case *riskv1.Detection_Spec_Sequence_:
		var ret []riskv1.Event_Kind
		for _, kind := range kinds {
			for _, step := range spec.GetSequence().Steps {
				if slices.Contains(intersectKinds(kinds, step.GetFilter()), kind) {
					ret = append(ret, kind)
					break
				}
			}
		}
		return ret
	default:
		return kinds
	}
}

func GetGroupBy(spec *riskv1.Detection_Spec) []riskv1.Event_Field {
	switch spec.Type.(type) {
	case *riskv1.Detection_Spec_Threshold_:
		return spec.GetThreshold().GroupBy
	case *riskv1.Detection_Spec_NewValue_:
		return spec.GetNewValue().GroupBy
	case *riskv1.Detection_Spec_Sequence_:
		return spec.GetSequence().GroupBy
	case *riskv1.Detection_Spec_ImpossibleTravel_:
		return []riskv1.Event_Field{riskv1.Event_USER}
	default:
		return nil
	}
}

func HasUserSubject(spec *riskv1.Detection_Spec) bool {
	groupBy := GetGroupBy(spec)
	return slices.Contains(groupBy, riskv1.Event_USER) || slices.Contains(groupBy, riskv1.Event_SESSION)
}

func HasSessionSubject(spec *riskv1.Detection_Spec) bool {
	return slices.Contains(GetGroupBy(spec), riskv1.Event_SESSION)
}

func ValidateSpec(spec *riskv1.Detection_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if spec.Severity == riskv1.Severity_SEVERITY_UNSET {
		return errors.Errorf("Severity must be set")
	}
	if _, ok := riskv1.Severity_name[int32(spec.Severity)]; !ok {
		return errors.Errorf("Invalid severity: %d", spec.Severity)
	}
	if _, ok := riskv1.Detection_Spec_Category_name[int32(spec.Category)]; !ok {
		return errors.Errorf("Invalid category: %d", spec.Category)
	}
	if _, ok := riskv1.Detection_Spec_RiskTarget_name[int32(spec.RiskTarget)]; !ok {
		return errors.Errorf("Invalid riskTarget: %d", spec.RiskTarget)
	}

	if err := validateDuration("interval", spec.Interval, MinInterval, MaxInterval); err != nil {
		return err
	}
	if err := validateDuration("suppression", spec.Suppression, 0, MaxSuppression); err != nil {
		return err
	}

	if err := ValidateFilter(spec.Filter); err != nil {
		return errors.Wrap(err, "filter")
	}

	if len(spec.Exceptions) > maxExceptions {
		return errors.Errorf("Too many exceptions")
	}
	for _, exception := range spec.Exceptions {
		if exception == nil || isEmptyFilter(exception) {
			return errors.Errorf("Empty exception")
		}
		if err := ValidateFilter(exception); err != nil {
			return errors.Wrap(err, "exception")
		}
	}

	var err error
	switch spec.Type.(type) {
	case *riskv1.Detection_Spec_Threshold_:
		err = validateThreshold(spec.GetThreshold())
	case *riskv1.Detection_Spec_NewValue_:
		err = validateNewValue(spec.GetNewValue())
	case *riskv1.Detection_Spec_Sequence_:
		err = validateSequence(spec.GetSequence())
	case *riskv1.Detection_Spec_ImpossibleTravel_:
		err = validateImpossibleTravel(spec.GetImpossibleTravel())
	default:
		err = errors.Errorf("Detection type must be set")
	}
	if err != nil {
		return err
	}

	if len(GetKinds(spec)) == 0 {
		return errors.Errorf("The Detection cannot match any Event kind")
	}

	switch {
	case spec.RiskTarget == riskv1.Detection_Spec_USER && !HasUserSubject(spec):
		return errors.Errorf("A USER riskTarget requires grouping by USER or SESSION")
	case spec.RiskTarget == riskv1.Detection_Spec_SESSION && !HasSessionSubject(spec):
		return errors.Errorf("A SESSION riskTarget requires grouping by SESSION")
	}

	for _, step := range spec.GetSequence().GetSteps() {
		if len(intersectKinds(intersectKinds(allKinds, spec.Filter), step.Filter)) == 0 {
			return errors.Errorf("A sequence step cannot match any Event kind")
		}
	}

	return nil
}

func getDurationSeconds(d *metav1.Duration) float64 {
	switch d.Type.(type) {
	case *metav1.Duration_Milliseconds:
		return float64(d.GetMilliseconds()) / 1000
	case *metav1.Duration_Seconds:
		return float64(d.GetSeconds())
	case *metav1.Duration_Minutes:
		return float64(d.GetMinutes()) * 60
	case *metav1.Duration_Hours:
		return float64(d.GetHours()) * 3600
	case *metav1.Duration_Days:
		return float64(d.GetDays()) * 86400
	case *metav1.Duration_Weeks:
		return float64(d.GetWeeks()) * 7 * 86400
	case *metav1.Duration_Months:
		return float64(d.GetMonths()) * 30 * 86400
	default:
		return -1
	}
}

func validateDuration(name string, d *metav1.Duration, min, max time.Duration) error {
	if d == nil {
		return nil
	}

	secs := getDurationSeconds(d)
	if secs < 0 {
		return errors.Errorf("%s must set a unit", name)
	}
	if secs <= 0 && min > 0 {
		return errors.Errorf("Invalid %s", name)
	}
	if secs < min.Seconds() || secs > max.Seconds() {
		return errors.Errorf("%s must be between %s and %s", name, min, max)
	}

	return nil
}

func validateThreshold(spec *riskv1.Detection_Spec_Threshold) error {
	if spec == nil {
		return errors.Errorf("Nil threshold")
	}

	if err := validateFields("groupBy", spec.GroupBy, 0, maxGroupBy); err != nil {
		return err
	}

	if len(spec.Conditions) == 0 || len(spec.Conditions) > maxConditions {
		return errors.Errorf("Threshold conditions must be between 1 and %d", maxConditions)
	}

	for i, cond := range spec.Conditions {
		if cond == nil {
			return errors.Errorf("Nil condition")
		}
		for _, other := range spec.Conditions[:i] {
			if other.Aggregation == cond.Aggregation && other.Field == cond.Field {
				return errors.Errorf("Duplicate threshold condition")
			}
		}
		if cond.Min == 0 || cond.Min > maxThresholdMin {
			return errors.Errorf("Invalid condition min: %d", cond.Min)
		}

		switch cond.Aggregation {
		case riskv1.Detection_Spec_Threshold_Condition_COUNT:
			if cond.Field != riskv1.Event_FIELD_UNSET {
				return errors.Errorf("COUNT conditions must not set a field")
			}
		case riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT:
			if err := validateField(cond.Field); err != nil {
				return err
			}
			if slices.Contains(spec.GroupBy, cond.Field) {
				return errors.Errorf("DISTINCT_COUNT field must not be in groupBy")
			}
		default:
			return errors.Errorf("Invalid aggregation: %d", cond.Aggregation)
		}
	}

	return nil
}

func validateNewValue(spec *riskv1.Detection_Spec_NewValue) error {
	if spec == nil {
		return errors.Errorf("Nil newValue")
	}

	if err := validateFields("groupBy", spec.GroupBy, 0, maxGroupBy); err != nil {
		return err
	}
	if err := validateFields("fields", spec.Fields, 1, maxNewValueField); err != nil {
		return err
	}

	for _, field := range spec.Fields {
		if slices.Contains(spec.GroupBy, field) {
			return errors.Errorf("newValue fields must not be in groupBy")
		}
	}

	if err := validateDuration("learningPeriod", spec.LearningPeriod, MinLearningPeriod, MaxLearningPeriod); err != nil {
		return err
	}

	if GetMinActiveDays(spec) > int(GetLearningPeriod(spec)/(24*time.Hour)) {
		return errors.Errorf("minActiveDays must not exceed the learningPeriod days")
	}

	return nil
}

func validateSequence(spec *riskv1.Detection_Spec_Sequence) error {
	if spec == nil {
		return errors.Errorf("Nil sequence")
	}

	if err := validateFields("groupBy", spec.GroupBy, 1, maxGroupBy); err != nil {
		return err
	}

	if len(spec.Steps) != 2 {
		return errors.Errorf("Sequence must have exactly 2 steps")
	}

	for _, step := range spec.Steps {
		if step == nil || step.Filter == nil || isEmptyFilter(step.Filter) {
			return errors.Errorf("Sequence step filter must be set")
		}
		if err := ValidateFilter(step.Filter); err != nil {
			return errors.Wrap(err, "step")
		}
		if step.MinCount > maxStepMinCount {
			return errors.Errorf("Invalid step minCount: %d", step.MinCount)
		}
	}

	if spec.Steps[1].MinCount > 1 {
		return errors.Errorf("The last step minCount must not be greater than 1")
	}

	return validateDuration("maxSpan", spec.MaxSpan, MinInterval, MaxMaxSpan)
}

func validateImpossibleTravel(spec *riskv1.Detection_Spec_ImpossibleTravel) error {
	if spec == nil {
		return errors.Errorf("Nil impossibleTravel")
	}

	if spec.MaxSpeedKmh != 0 && (spec.MaxSpeedKmh < 100 || spec.MaxSpeedKmh > maxSpeedKmh) {
		return errors.Errorf("Invalid maxSpeedKmh: %d", spec.MaxSpeedKmh)
	}
	if spec.MinDistanceKm > maxDistanceKm {
		return errors.Errorf("Invalid minDistanceKm: %d", spec.MinDistanceKm)
	}

	return nil
}

func validateField(field riskv1.Event_Field) error {
	if field == riskv1.Event_FIELD_UNSET {
		return errors.Errorf("Field must be set")
	}
	if _, ok := riskv1.Event_Field_name[int32(field)]; !ok {
		return errors.Errorf("Invalid field: %d", field)
	}

	return nil
}

func validateFields(name string, fields []riskv1.Event_Field, min, max int) error {
	if len(fields) < min || len(fields) > max {
		return errors.Errorf("%s must have between %d and %d fields", name, min, max)
	}

	for i, field := range fields {
		if err := validateField(field); err != nil {
			return err
		}
		if slices.Contains(fields[:i], field) {
			return errors.Errorf("Duplicate %s field: %s", name, field.String())
		}
	}

	return nil
}

func isEmptyFilter(f *riskv1.EventFilter) bool {
	return len(f.Kinds) == 0 && len(f.Outcomes) == 0 && len(f.Modes) == 0 &&
		len(f.Actions) == 0 && len(f.Targets) == 0 && len(f.Reasons) == 0 &&
		len(f.Flags) == 0 && len(f.Users) == 0 && len(f.Groups) == 0 &&
		len(f.UserTypes) == 0 && len(f.Services) == 0 && len(f.Namespaces) == 0 &&
		len(f.Countries) == 0 && len(f.SourceNetworks) == 0
}

func ValidateFilter(f *riskv1.EventFilter) error {
	if f == nil {
		return nil
	}

	if err := validateEnums("kinds", f.Kinds, riskv1.Event_Kind_name); err != nil {
		return err
	}
	if err := validateEnums("outcomes", f.Outcomes, riskv1.Event_Outcome_name); err != nil {
		return err
	}
	if err := validateEnums("modes", f.Modes, corev1.Service_Spec_Mode_name); err != nil {
		return err
	}
	if err := validateEnums("flags", f.Flags, riskv1.Event_Flag_name); err != nil {
		return err
	}
	if err := validateEnums("userTypes", f.UserTypes, corev1.User_Spec_Type_name); err != nil {
		return err
	}

	for name, items := range map[string][]string{
		"actions":    f.Actions,
		"targets":    f.Targets,
		"reasons":    f.Reasons,
		"users":      f.Users,
		"groups":     f.Groups,
		"services":   f.Services,
		"namespaces": f.Namespaces,
	} {
		if err := validateStrings(name, items); err != nil {
			return err
		}
	}

	if err := validateStrings("countries", f.Countries); err != nil {
		return err
	}
	for _, country := range f.Countries {
		if !rgxCountry.MatchString(country) {
			return errors.Errorf("Invalid country code: %s", country)
		}
	}

	if err := validateStrings("sourceNetworks", f.SourceNetworks); err != nil {
		return err
	}
	for _, network := range f.SourceNetworks {
		if _, err := ParseNetwork(network); err != nil {
			return err
		}
	}

	return nil
}

func validateEnums[T ~int32](name string, items []T, names map[int32]string) error {
	if len(items) > maxFilterItems {
		return errors.Errorf("Too many %s", name)
	}

	for _, item := range items {
		if item == 0 {
			return errors.Errorf("Unset value in %s", name)
		}
		if _, ok := names[int32(item)]; !ok {
			return errors.Errorf("Invalid value in %s: %d", name, item)
		}
	}

	return nil
}

func validateStrings(name string, items []string) error {
	if len(items) > maxFilterItems {
		return errors.Errorf("Too many %s", name)
	}

	for _, item := range items {
		if item == "" || len(item) > maxFilterString {
			return errors.Errorf("Invalid value in %s", name)
		}
	}

	return nil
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
