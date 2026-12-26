// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"google.golang.org/protobuf/proto"
)

func toCanonicalDuration(d time.Duration) *metav1.Duration {
	return &metav1.Duration{
		Type: &metav1.Duration_Milliseconds{
			Milliseconds: uint32(d.Milliseconds()),
		},
	}
}

func toCanonicalRef(ref *metav1.ObjectReference) *metav1.ObjectReference {
	if ref.GetUid() != "" {
		return &metav1.ObjectReference{Uid: ref.Uid}
	}

	return &metav1.ObjectReference{Name: ref.GetName()}
}

func toCanonicalFields(fields []riskv1.Event_Field) []riskv1.Event_Field {
	ret := slices.Clone(fields)
	slices.Sort(ret)

	return ret
}

func toCanonicalConditions(of []*riskv1.DetectionRule_Spec_Condition) []*riskv1.DetectionRule_Spec_Condition {
	ret := make([]*riskv1.DetectionRule_Spec_Condition, 0, len(of))
	for _, child := range of {
		ret = append(ret, toCanonicalCondition(child))
	}

	return ret
}

func toCanonicalCondition(c *riskv1.DetectionRule_Spec_Condition) *riskv1.DetectionRule_Spec_Condition {
	if c == nil {
		return nil
	}

	switch c.Type.(type) {
	case *riskv1.DetectionRule_Spec_Condition_All_:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_All_{
				All: &riskv1.DetectionRule_Spec_Condition_All{
					Of: toCanonicalConditions(c.GetAll().GetOf()),
				},
			},
		}
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_Any_{
				Any: &riskv1.DetectionRule_Spec_Condition_Any{
					Of: toCanonicalConditions(c.GetAny().GetOf()),
				},
			},
		}
	case *riskv1.DetectionRule_Spec_Condition_Not:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_Not{
				Not: toCanonicalCondition(c.GetNot()),
			},
		}
	case *riskv1.DetectionRule_Spec_Condition_UserRef:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_UserRef{UserRef: toCanonicalRef(c.GetUserRef())},
		}
	case *riskv1.DetectionRule_Spec_Condition_GroupRef:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_GroupRef{GroupRef: toCanonicalRef(c.GetGroupRef())},
		}
	case *riskv1.DetectionRule_Spec_Condition_SessionRef:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_SessionRef{SessionRef: toCanonicalRef(c.GetSessionRef())},
		}
	case *riskv1.DetectionRule_Spec_Condition_DeviceRef:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_DeviceRef{DeviceRef: toCanonicalRef(c.GetDeviceRef())},
		}
	case *riskv1.DetectionRule_Spec_Condition_ServiceRef:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_ServiceRef{ServiceRef: toCanonicalRef(c.GetServiceRef())},
		}
	case *riskv1.DetectionRule_Spec_Condition_NamespaceRef:
		return &riskv1.DetectionRule_Spec_Condition{
			Type: &riskv1.DetectionRule_Spec_Condition_NamespaceRef{
				NamespaceRef: toCanonicalRef(c.GetNamespaceRef()),
			},
		}
	default:
		return proto.Clone(c).(*riskv1.DetectionRule_Spec_Condition)
	}
}

func getCanonicalLogic(spec *riskv1.DetectionRule_Spec) *riskv1.DetectionRule_Spec {
	ret := &riskv1.DetectionRule_Spec{
		Condition: toCanonicalCondition(spec.GetCondition()),
	}

	switch spec.Type.(type) {
	case *riskv1.DetectionRule_Spec_Threshold_:
		cur := spec.GetThreshold()
		distinctCounts := make([]*riskv1.DetectionRule_Spec_Threshold_DistinctCount, 0, len(cur.DistinctCounts))
		for _, itm := range cur.DistinctCounts {
			distinctCounts = append(distinctCounts, &riskv1.DetectionRule_Spec_Threshold_DistinctCount{
				Field: itm.GetField(),
				Min:   itm.GetMin(),
			})
		}
		slices.SortFunc(distinctCounts, func(a, b *riskv1.DetectionRule_Spec_Threshold_DistinctCount) int {
			return int(a.Field) - int(b.Field)
		})
		sums := make([]*riskv1.DetectionRule_Spec_Threshold_Sum, 0, len(cur.Sums))
		for _, itm := range cur.Sums {
			sums = append(sums, &riskv1.DetectionRule_Spec_Threshold_Sum{
				Measure: itm.GetMeasure(),
				Min:     itm.GetMin(),
			})
		}
		slices.SortFunc(sums, func(a, b *riskv1.DetectionRule_Spec_Threshold_Sum) int {
			return int(a.Measure) - int(b.Measure)
		})
		ret.Type = &riskv1.DetectionRule_Spec_Threshold_{
			Threshold: &riskv1.DetectionRule_Spec_Threshold{
				GroupBy:        toCanonicalFields(cur.GroupBy),
				Window:         toCanonicalDuration(GetWindow(spec)),
				MinCount:       cur.MinCount,
				DistinctCounts: distinctCounts,
				Sums:           sums,
			},
		}
	case *riskv1.DetectionRule_Spec_NewValue_:
		cur := spec.GetNewValue()
		ret.Type = &riskv1.DetectionRule_Spec_NewValue_{
			NewValue: &riskv1.DetectionRule_Spec_NewValue{
				GroupBy:        toCanonicalFields(cur.GroupBy),
				Fields:         toCanonicalFields(cur.Fields),
				LearningPeriod: toCanonicalDuration(GetLearningPeriod(cur)),
				MinActiveDays:  uint32(GetMinActiveDays(cur)),
			},
		}
	case *riskv1.DetectionRule_Spec_Sequence_:
		cur := spec.GetSequence()
		ret.Type = &riskv1.DetectionRule_Spec_Sequence_{
			Sequence: &riskv1.DetectionRule_Spec_Sequence{
				GroupBy:       toCanonicalFields(cur.GroupBy),
				First:         toCanonicalCondition(cur.First),
				MinFirstCount: uint32(GetMinFirstCount(cur)),
				Last:          toCanonicalCondition(cur.Last),
				Window:        toCanonicalDuration(GetWindow(spec)),
			},
		}
	case *riskv1.DetectionRule_Spec_ImpossibleTravel_:
		cur := spec.GetImpossibleTravel()
		ret.Type = &riskv1.DetectionRule_Spec_ImpossibleTravel_{
			ImpossibleTravel: &riskv1.DetectionRule_Spec_ImpossibleTravel{
				MaxSpeedKmh:   uint32(GetMaxSpeedKmh(cur)),
				MinDistanceKm: uint32(GetMinDistanceKm(cur)),
			},
		}
	}

	return ret
}

func GetLogicHash(spec *riskv1.DetectionRule_Spec) (string, error) {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(getCanonicalLogic(spec))
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256(b)

	return hex.EncodeToString(sum[:]), nil
}
