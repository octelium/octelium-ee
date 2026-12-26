// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskutils

import (
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestValidateExceptions(t *testing.T) {
	validate := func(fn func(exception *riskv1.DetectionRule_Spec_Exception)) error {
		spec := newThresholdSpec()
		exception := &riskv1.DetectionRule_Spec_Exception{
			Condition: outcomeFilter(riskv1.Event_FAILURE),
			Reason:    "The nightly scanner",
		}
		fn(exception)
		spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{exception}
		return ValidateDetectionRuleSpec(spec)
	}

	for name, fn := range map[string]func(exception *riskv1.DetectionRule_Spec_Exception){
		"valid": func(exception *riskv1.DetectionRule_Spec_Exception) {},
		"expires": func(e *riskv1.DetectionRule_Spec_Exception) {
			e.ExpiresAt = pbutils.Timestamp(time.Now().Add(time.Hour))
		},
		"expired": func(e *riskv1.DetectionRule_Spec_Exception) {
			e.ExpiresAt = pbutils.Timestamp(time.Now().Add(-time.Hour))
		},
		"negated":     func(e *riskv1.DetectionRule_Spec_Exception) { e.Condition = notFilter(e.Condition) },
		"long reason": func(e *riskv1.DetectionRule_Spec_Exception) { e.Reason = strings.Repeat("é", MaxReason) },
	} {
		assert.Nil(t, validate(fn), name)
	}

	for name, fn := range map[string]func(exception *riskv1.DetectionRule_Spec_Exception){
		"no condition":    func(e *riskv1.DetectionRule_Spec_Exception) { e.Condition = nil },
		"empty condition": func(e *riskv1.DetectionRule_Spec_Exception) { e.Condition = &riskv1.DetectionRule_Spec_Condition{} },
		"empty all":       func(e *riskv1.DetectionRule_Spec_Exception) { e.Condition = matchAll() },
		"match": func(e *riskv1.DetectionRule_Spec_Exception) {
			e.Condition = matchCEL(`ctx.accessLog.entry.info.http.path == "/a"`)
		},
		"nested match": func(e *riskv1.DetectionRule_Spec_Exception) {
			e.Condition = matchAll(e.Condition, notFilter(matchCEL(`ctx.accessLog.entry.info.http.path == "/a"`)))
		},
		"no reason":         func(e *riskv1.DetectionRule_Spec_Exception) { e.Reason = "" },
		"blank reason":      func(e *riskv1.DetectionRule_Spec_Exception) { e.Reason = " \n" },
		"too long reason":   func(e *riskv1.DetectionRule_Spec_Exception) { e.Reason = strings.Repeat("a", MaxReason+1) },
		"invalid expiresAt": func(e *riskv1.DetectionRule_Spec_Exception) { e.ExpiresAt = &timestamppb.Timestamp{Nanos: -1} },
	} {
		assert.NotNil(t, validate(fn), name)
	}

	spec := newThresholdSpec()
	spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{nil}
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))

	spec.Exceptions = nil
	for range MaxFilterNodes {
		spec.Exceptions = append(spec.Exceptions, &riskv1.DetectionRule_Spec_Exception{
			Condition: outcomeFilter(riskv1.Event_FAILURE),
			Reason:    "Known",
		})
	}
	assert.Nil(t, ValidateDetectionRuleSpec(spec))
	spec.Condition = kindFilter(riskv1.Event_AUTHENTICATION)
	assert.NotNil(t, ValidateDetectionRuleSpec(spec))
}

func TestExceptionLogicHash(t *testing.T) {
	for _, tpl := range templates {
		spec := pbutils.Clone(tpl.Spec).(*riskv1.DetectionRule_Spec)
		hash, err := GetLogicHash(spec)
		assert.Nil(t, err)

		spec.Exceptions = []*riskv1.DetectionRule_Spec_Exception{
			{
				Condition: outcomeFilter(riskv1.Event_FAILURE),
				Reason:    "Known",
				ExpiresAt: pbutils.Now(),
			},
		}
		assert.Nil(t, ValidateDetectionRuleSpec(spec), tpl.Name)
		excepted, err := GetLogicHash(spec)
		assert.Nil(t, err)
		assert.Equal(t, hash, excepted, tpl.Name)
	}
}
