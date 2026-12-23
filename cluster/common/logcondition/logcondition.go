// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package logcondition

import (
	"context"
	"strings"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/pkg/errors"
)

const (
	maxDepth    = 32
	maxChildren = 64
)

func Validate(ctx context.Context, celEngine *celengine.CELEngine, c *corev1.Condition) error {
	return validate(ctx, celEngine, c, 0)
}

func validate(ctx context.Context,
	celEngine *celengine.CELEngine, c *corev1.Condition, depth int) error {
	if c == nil {
		return errors.Errorf("Nil Condition")
	}

	if depth > maxDepth {
		return errors.Errorf("Condition nesting is too deep")
	}

	validateChildren := func(children []*corev1.Condition, field string) error {
		if len(children) == 0 {
			return errors.Errorf("Empty %s Condition", field)
		}
		if len(children) > maxChildren {
			return errors.Errorf("%s Condition has too many children", field)
		}
		for _, child := range children {
			if err := validate(ctx, celEngine, child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	validateCEL := func(exp string) error {
		if strings.TrimSpace(exp) == "" {
			return errors.Errorf("Empty CEL expression")
		}
		return celEngine.AddPolicy(ctx, exp)
	}

	switch c.Type.(type) {
	case *corev1.Condition_All_:
		return validateChildren(c.GetAll().GetOf(), "all")
	case *corev1.Condition_Any_:
		return validateChildren(c.GetAny().GetOf(), "any")
	case *corev1.Condition_None_:
		return validateChildren(c.GetNone().GetOf(), "none")
	case *corev1.Condition_Match:
		return validateCEL(c.GetMatch())
	case *corev1.Condition_Not:
		return validateCEL(c.GetNot())
	case *corev1.Condition_MatchAny:
		return nil
	case *corev1.Condition_Opa:
		if strings.TrimSpace(c.GetOpa().GetInline()) == "" {
			return errors.Errorf("Empty OPA script")
		}
		return celEngine.AddPolicyOPA(ctx, c.GetOpa().GetInline())
	default:
		return errors.Errorf("Invalid Condition type")
	}
}
