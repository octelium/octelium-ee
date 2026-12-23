// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package logcondition

import (
	"strings"
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate(t *testing.T) {
	celEngine, err := celengine.New(t.Context(), &celengine.Opts{})
	require.NoError(t, err)

	match := func(exp string) *corev1.Condition {
		return &corev1.Condition{Type: &corev1.Condition_Match{Match: exp}}
	}
	not := func(exp string) *corev1.Condition {
		return &corev1.Condition{Type: &corev1.Condition_Not{Not: exp}}
	}
	all := func(of ...*corev1.Condition) *corev1.Condition {
		return &corev1.Condition{Type: &corev1.Condition_All_{All: &corev1.Condition_All{Of: of}}}
	}
	anyOf := func(of ...*corev1.Condition) *corev1.Condition {
		return &corev1.Condition{Type: &corev1.Condition_Any_{Any: &corev1.Condition_Any{Of: of}}}
	}
	none := func(of ...*corev1.Condition) *corev1.Condition {
		return &corev1.Condition{Type: &corev1.Condition_None_{None: &corev1.Condition_None{Of: of}}}
	}
	opa := func(script string) *corev1.Condition {
		return &corev1.Condition{Type: &corev1.Condition_Opa{Opa: &corev1.Condition_OPA{
			Type: &corev1.Condition_OPA_Inline{Inline: script},
		}}}
	}
	nest := func(depth int) *corev1.Condition {
		ret := match("true")
		for range depth {
			ret = all(ret)
		}
		return ret
	}
	tooMany := make([]*corev1.Condition, maxChildren+1)
	for i := range tooMany {
		tooMany[i] = match("true")
	}

	validMatch := match(`ctx.accessLog.entry.common.serviceRef.name == "api.default"`)
	validNot := not(`ctx.componentLog.entry.level == "DEBUG"`)
	validOPA := opa("package octelium.condition\n\nmatch if {\n\tinput.ctx.auditLog.entry.method == \"DeleteUser\"\n}\n")

	for name, c := range map[string]*corev1.Condition{
		"Match":    validMatch,
		"Not":      validNot,
		"OPA":      validOPA,
		"MatchAny": {Type: &corev1.Condition_MatchAny{MatchAny: true}},
		"All":      all(validMatch, validNot),
		"Any":      anyOf(validMatch, validOPA),
		"None":     none(validMatch, all(validNot, validOPA)),
		"MaxDepth": nest(maxDepth),
		"MaxItems": anyOf(tooMany[1:]...),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, Validate(t.Context(), celEngine, c))
		})
	}

	for name, c := range map[string]*corev1.Condition{
		"Nil":           nil,
		"NoType":        {},
		"EmptyMatch":    match(" "),
		"EmptyNot":      not(""),
		"InvalidMatch":  match("ctx.accessLog.entry =="),
		"InvalidNot":    not("("),
		"NotBool":       match(`"api.default"`),
		"UnknownVar":    match("accessLog.entry.common.mode == 'HTTP'"),
		"TooLong":       match("true || " + strings.Repeat("a", 10000)),
		"EmptyAll":      all(),
		"EmptyAny":      anyOf(),
		"EmptyNone":     none(),
		"NilAll":        {Type: &corev1.Condition_All_{}},
		"NilChild":      all(validMatch, nil),
		"InvalidChild":  none(validMatch, anyOf(validNot, match(")"))),
		"EmptyOPA":      opa("\n"),
		"NilOPA":        {Type: &corev1.Condition_Opa{}},
		"InvalidOPA":    opa("invalid"),
		"TooDeep":       nest(maxDepth + 1),
		"TooManyInAll":  all(tooMany...),
		"TooManyInAny":  anyOf(tooMany...),
		"TooManyInNone": none(tooMany...),
	} {
		t.Run(name, func(t *testing.T) {
			assert.Error(t, Validate(t.Context(), celEngine, c))
		})
	}
}
