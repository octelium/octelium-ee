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
)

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

func GetLookback(spec *riskv1.Detection_Spec) time.Duration {
	switch spec.Type.(type) {
	case *riskv1.Detection_Spec_Sequence_:
		return GetMaxSpan(spec.GetSequence())
	case *riskv1.Detection_Spec_NewValue_:
		return GetLearningPeriod(spec.GetNewValue())
	case *riskv1.Detection_Spec_ImpossibleTravel_:
		return 24 * time.Hour
	default:
		return 0
	}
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

	switch spec.Type.(type) {
	case *riskv1.Detection_Spec_Threshold_:
		return validateThreshold(spec.GetThreshold())
	case *riskv1.Detection_Spec_NewValue_:
		return validateNewValue(spec.GetNewValue())
	case *riskv1.Detection_Spec_Sequence_:
		return validateSequence(spec.GetSequence())
	case *riskv1.Detection_Spec_ImpossibleTravel_:
		return validateImpossibleTravel(spec.GetImpossibleTravel())
	default:
		return errors.Errorf("Detection type must be set")
	}
}

func validateDuration(name string, d *metav1.Duration, min, max time.Duration) error {
	if d == nil {
		return nil
	}

	val := umetav1.ToDuration(d).ToGo()
	if val <= 0 && min > 0 {
		return errors.Errorf("Invalid %s", name)
	}
	if val < min || val > max {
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

	for _, cond := range spec.Conditions {
		if cond == nil {
			return errors.Errorf("Nil condition")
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
