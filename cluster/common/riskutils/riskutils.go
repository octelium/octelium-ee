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
	"regexp"
	"slices"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/pkg/errors"
)

const (
	DefaultThresholdWindow = 5 * time.Minute
	DefaultSequenceWindow  = time.Hour
	MinWindow              = time.Minute
	MaxWindow              = 24 * time.Hour
	DefaultMergePeriod     = time.Hour
	MaxMergePeriod         = 24 * time.Hour
	DefaultLearningPeriod  = 14 * 24 * time.Hour
	MinLearningPeriod      = 24 * time.Hour
	MaxLearningPeriod      = 30 * 24 * time.Hour
	DefaultMinActiveDays   = 3
	MinRiskDuration        = 5 * time.Minute
	MaxRiskDuration        = 30 * 24 * time.Hour
	DefaultMaxSpeedKmh     = 1000
	DefaultMinDistanceKm   = 500

	maxGroupBy         = 3
	maxNewValueField   = 3
	maxDistinctCounts  = 4
	maxExceptions      = 16
	maxDescription     = 1024
	maxFirstCount      = 10000
	minSpeedKmh        = 100
	maxSpeedKmh        = 20000
	maxDistanceKm      = 20000
	maxMitreTechniques = 16

	maxEarthDistanceKm = 20016
)

var rgxMitreTechnique = regexp.MustCompile(`^T[0-9]{4}(\.[0-9]{3})?$`)

func toDuration(d *metav1.Duration, def time.Duration) time.Duration {
	if d == nil {
		return def
	}

	return umetav1.ToDuration(d).ToGo()
}

func GetWindow(spec *riskv1.DetectionRule_Spec) time.Duration {
	switch spec.Type.(type) {
	case *riskv1.DetectionRule_Spec_Threshold_:
		return toDuration(spec.GetThreshold().GetWindow(), DefaultThresholdWindow)
	case *riskv1.DetectionRule_Spec_Sequence_:
		return toDuration(spec.GetSequence().GetWindow(), DefaultSequenceWindow)
	default:
		return 0
	}
}

func GetMergePeriod(spec *riskv1.DetectionRule_Spec) time.Duration {
	return toDuration(spec.MergePeriod, max(DefaultMergePeriod, GetWindow(spec)))
}

func GetRiskDuration(spec *riskv1.DetectionRule_Spec) time.Duration {
	return toDuration(spec.GetRisk().GetDuration(), getDefaultRiskDuration(spec.Severity))
}

func getDefaultRiskDuration(severity riskv1.Severity) time.Duration {
	switch severity {
	case riskv1.Severity_LOW:
		return 4 * time.Hour
	case riskv1.Severity_CRITICAL:
		return 72 * time.Hour
	default:
		return 24 * time.Hour
	}
}

func GetLearningPeriod(spec *riskv1.DetectionRule_Spec_NewValue) time.Duration {
	return toDuration(spec.LearningPeriod, DefaultLearningPeriod)
}

func GetMinActiveDays(spec *riskv1.DetectionRule_Spec_NewValue) int {
	if spec.MinActiveDays == 0 {
		return DefaultMinActiveDays
	}

	return int(spec.MinActiveDays)
}

func GetMinFirstCount(spec *riskv1.DetectionRule_Spec_Sequence) int {
	return max(int(spec.MinFirstCount), 1)
}

func GetMaxSpeedKmh(spec *riskv1.DetectionRule_Spec_ImpossibleTravel) int {
	if spec.MaxSpeedKmh == 0 {
		return DefaultMaxSpeedKmh
	}

	return int(spec.MaxSpeedKmh)
}

func GetMinDistanceKm(spec *riskv1.DetectionRule_Spec_ImpossibleTravel) int {
	if spec.MinDistanceKm == 0 {
		return DefaultMinDistanceKm
	}

	return int(spec.MinDistanceKm)
}

func GetTravelLookback(spec *riskv1.DetectionRule_Spec_ImpossibleTravel) time.Duration {
	return time.Duration(math.Ceil(maxEarthDistanceKm*3600/float64(GetMaxSpeedKmh(spec)))) * time.Second
}

func GetGroupBy(spec *riskv1.DetectionRule_Spec) []riskv1.Event_Field {
	switch spec.Type.(type) {
	case *riskv1.DetectionRule_Spec_Threshold_:
		return spec.GetThreshold().GetGroupBy()
	case *riskv1.DetectionRule_Spec_NewValue_:
		return spec.GetNewValue().GetGroupBy()
	case *riskv1.DetectionRule_Spec_Sequence_:
		return spec.GetSequence().GetGroupBy()
	case *riskv1.DetectionRule_Spec_ImpossibleTravel_:
		if spec.GetRisk().GetTarget() == riskv1.EntityRisk_SESSION {
			return []riskv1.Event_Field{riskv1.Event_USER, riskv1.Event_SESSION}
		}
		return []riskv1.Event_Field{riskv1.Event_USER}
	default:
		return nil
	}
}

func HasUser(spec *riskv1.DetectionRule_Spec) bool {
	groupBy := GetGroupBy(spec)
	return slices.Contains(groupBy, riskv1.Event_USER) || slices.Contains(groupBy, riskv1.Event_SESSION)
}

func HasSession(spec *riskv1.DetectionRule_Spec) bool {
	return slices.Contains(GetGroupBy(spec), riskv1.Event_SESSION)
}

func ValidateDetectionRuleSpec(spec *riskv1.DetectionRule_Spec) error {
	if spec == nil {
		return errors.Errorf("Nil spec")
	}

	if err := validateSeverity("severity", spec.Severity); err != nil {
		return err
	}
	if err := ValidateMitreTechniqueIDs(spec.MitreTechniqueIDs); err != nil {
		return err
	}

	v := &filterValidator{}

	if spec.Filter != nil {
		if err := v.validate(spec.Filter, 1); err != nil {
			return errors.Wrap(err, "filter")
		}
	}

	if len(spec.Exceptions) > maxExceptions {
		return errors.Errorf("The exceptions must not exceed %d", maxExceptions)
	}
	for _, exception := range spec.Exceptions {
		if err := v.validate(exception.GetFilter(), 1); err != nil {
			return errors.Wrap(err, "exception")
		}
		if len(exception.Description) > maxDescription {
			return errors.Errorf("The description of an exception must not exceed %d bytes", maxDescription)
		}
		if exception.ExpiresAt != nil && !exception.ExpiresAt.IsValid() {
			return errors.Errorf("Invalid expiresAt of an exception")
		}
	}

	var err error
	switch spec.Type.(type) {
	case *riskv1.DetectionRule_Spec_Threshold_:
		err = validateThreshold(spec.GetThreshold())
	case *riskv1.DetectionRule_Spec_NewValue_:
		err = validateNewValue(spec.GetNewValue())
	case *riskv1.DetectionRule_Spec_Sequence_:
		err = validateSequence(v, spec.GetSequence())
	case *riskv1.DetectionRule_Spec_ImpossibleTravel_:
		err = validateImpossibleTravel(spec.GetImpossibleTravel())
	default:
		err = errors.Errorf("The DetectionRule type must be set")
	}
	if err != nil {
		return err
	}

	if err := validateDuration("mergePeriod", spec.MergePeriod,
		max(MinWindow, GetWindow(spec)), MaxMergePeriod); err != nil {
		return err
	}

	if err := validateRisk(spec); err != nil {
		return err
	}

	if len(GetKinds(spec)) == 0 {
		return errors.Errorf("The DetectionRule can never match any Event")
	}

	if seq := spec.GetSequence(); seq != nil {
		for _, step := range []*riskv1.EventFilter{seq.First, seq.Last} {
			if getRuleKinds(spec)&getFilterKinds(step).may == 0 {
				return errors.Errorf("A step of the sequence can never match any Event")
			}
		}
	}

	return nil
}

func validateRisk(spec *riskv1.DetectionRule_Spec) error {
	if spec.Risk == nil {
		return nil
	}

	switch spec.Risk.Target {
	case riskv1.EntityRisk_USER:
		if !HasUser(spec) {
			return errors.Errorf("A USER risk target requires grouping by USER or SESSION")
		}
	case riskv1.EntityRisk_SESSION:
		if !HasSession(spec) {
			return errors.Errorf("A SESSION risk target requires grouping by SESSION")
		}
	default:
		return errors.Errorf("Invalid risk target: %d", spec.Risk.Target)
	}

	return validateDuration("risk duration", spec.Risk.Duration, MinRiskDuration, MaxRiskDuration)
}

func ValidateMitreTechniqueIDs(ids []string) error {
	if len(ids) > maxMitreTechniques {
		return errors.Errorf("The mitreTechniqueIDs must not exceed %d", maxMitreTechniques)
	}

	for i, id := range ids {
		if !rgxMitreTechnique.MatchString(id) {
			return errors.Errorf("Invalid MITRE ATT&CK technique ID: %s", id)
		}
		if slices.Contains(ids[:i], id) {
			return errors.Errorf("Duplicate MITRE ATT&CK technique ID: %s", id)
		}
	}

	return nil
}

func validateSeverity(name string, arg riskv1.Severity) error {
	if arg == riskv1.Severity_SEVERITY_UNSET {
		return errors.Errorf("The %s must be set", name)
	}
	if _, ok := riskv1.Severity_name[int32(arg)]; !ok {
		return errors.Errorf("Invalid %s: %d", name, arg)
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
	if secs < min.Seconds() || secs > max.Seconds() {
		return errors.Errorf("%s must be between %s and %s", name, min, max)
	}

	return nil
}

func validateThreshold(spec *riskv1.DetectionRule_Spec_Threshold) error {
	if spec == nil {
		return errors.Errorf("Nil threshold")
	}

	if err := validateFields("groupBy", spec.GroupBy, 1, maxGroupBy); err != nil {
		return err
	}
	if err := validateDuration("window", spec.Window, MinWindow, MaxWindow); err != nil {
		return err
	}

	if spec.MinCount == 0 && len(spec.DistinctCounts) == 0 {
		return errors.Errorf("Either minCount or distinctCounts must be set")
	}
	if len(spec.DistinctCounts) > maxDistinctCounts {
		return errors.Errorf("The distinctCounts must not exceed %d", maxDistinctCounts)
	}

	for i, item := range spec.DistinctCounts {
		if err := validateField(item.GetField()); err != nil {
			return err
		}
		if item.Min == 0 {
			return errors.Errorf("The min of a distinctCount must be set")
		}
		if slices.Contains(spec.GroupBy, item.Field) {
			return errors.Errorf("The field of a distinctCount must not be in groupBy")
		}
		if slices.ContainsFunc(spec.DistinctCounts[:i], func(o *riskv1.DetectionRule_Spec_Threshold_DistinctCount) bool {
			return o.Field == item.Field
		}) {
			return errors.Errorf("Duplicate distinctCount field: %s", item.Field)
		}
	}

	return nil
}

func validateNewValue(spec *riskv1.DetectionRule_Spec_NewValue) error {
	if spec == nil {
		return errors.Errorf("Nil newValue")
	}

	if err := validateFields("groupBy", spec.GroupBy, 1, maxGroupBy); err != nil {
		return err
	}
	if err := validateFields("fields", spec.Fields, 1, maxNewValueField); err != nil {
		return err
	}

	for _, field := range spec.Fields {
		if slices.Contains(spec.GroupBy, field) {
			return errors.Errorf("The fields of a newValue must not be in groupBy")
		}
	}

	if err := validateDuration("learningPeriod", spec.LearningPeriod, MinLearningPeriod, MaxLearningPeriod); err != nil {
		return err
	}

	if GetMinActiveDays(spec) > int(GetLearningPeriod(spec)/(24*time.Hour)) {
		return errors.Errorf("minActiveDays must not exceed the days of the learningPeriod")
	}

	return nil
}

func validateSequence(v *filterValidator, spec *riskv1.DetectionRule_Spec_Sequence) error {
	if spec == nil {
		return errors.Errorf("Nil sequence")
	}

	if err := validateFields("groupBy", spec.GroupBy, 1, maxGroupBy); err != nil {
		return err
	}
	if err := v.validate(spec.First, 1); err != nil {
		return errors.Wrap(err, "first")
	}
	if err := v.validate(spec.Last, 1); err != nil {
		return errors.Wrap(err, "last")
	}
	if spec.MinFirstCount > maxFirstCount {
		return errors.Errorf("minFirstCount must not exceed %d", maxFirstCount)
	}

	return validateDuration("window", spec.Window, MinWindow, MaxWindow)
}

func validateImpossibleTravel(spec *riskv1.DetectionRule_Spec_ImpossibleTravel) error {
	if spec == nil {
		return errors.Errorf("Nil impossibleTravel")
	}

	if spec.MaxSpeedKmh != 0 && (spec.MaxSpeedKmh < minSpeedKmh || spec.MaxSpeedKmh > maxSpeedKmh) {
		return errors.Errorf("maxSpeedKmh must be between %d and %d", minSpeedKmh, maxSpeedKmh)
	}
	if spec.MinDistanceKm > maxDistanceKm {
		return errors.Errorf("minDistanceKm must not exceed %d", maxDistanceKm)
	}

	return nil
}

func validateField(field riskv1.Event_Field) error {
	if field == riskv1.Event_FIELD_UNSET {
		return errors.Errorf("The field must be set")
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
			return errors.Errorf("Duplicate %s field: %s", name, field)
		}
	}

	return nil
}
