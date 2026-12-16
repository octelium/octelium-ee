// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"context"
	"strings"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/cluster/common/grpcutils"
)

const (
	maxConditionDepth    = 16
	maxConditionNodes    = 128
	maxConditionCELBytes = 8192
)

type conditionValidator struct {
	celEngine *celengine.CELEngine
	nodes     int
}

func validateCondition(ctx context.Context, c *corev1.Condition) error {
	if c == nil {
		return nil
	}

	celEngine, err := celengine.New(ctx, &celengine.Opts{})
	if err != nil {
		return grpcutils.InternalWithErr(err)
	}

	v := &conditionValidator{
		celEngine: celEngine,
	}

	return v.validate(ctx, c, 0)
}

func (v *conditionValidator) validate(ctx context.Context, c *corev1.Condition, depth int) error {
	v.nodes++
	if depth > maxConditionDepth || v.nodes > maxConditionNodes {
		return grpcutils.InvalidArg("The condition is too large")
	}

	validateChildren := func(children []*corev1.Condition) error {
		if len(children) == 0 {
			return grpcutils.InvalidArg("The condition has an empty list")
		}
		for _, child := range children {
			if err := v.validate(ctx, child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	switch c.GetType().(type) {
	case *corev1.Condition_All_:
		return validateChildren(c.GetAll().GetOf())
	case *corev1.Condition_Any_:
		return validateChildren(c.GetAny().GetOf())
	case *corev1.Condition_None_:
		return validateChildren(c.GetNone().GetOf())
	case *corev1.Condition_Match:
		return v.validateCEL(ctx, c.GetMatch())
	case *corev1.Condition_Not:
		return v.validateCEL(ctx, c.GetNot())
	case *corev1.Condition_MatchAny:
		return nil
	case *corev1.Condition_Opa:
		return grpcutils.InvalidArg("OPA conditions are not supported in ResponsePolicies")
	default:
		return grpcutils.InvalidArg("Invalid condition type")
	}
}

func (v *conditionValidator) validateCEL(ctx context.Context, arg string) error {
	if strings.TrimSpace(arg) == "" {
		return grpcutils.InvalidArg("Empty CEL expression")
	}
	if len(arg) > maxConditionCELBytes {
		return grpcutils.InvalidArg("The CEL expression is too long")
	}
	if err := v.celEngine.AddPolicy(ctx, arg); err != nil {
		return grpcutils.InvalidArgWithErr(err)
	}

	return nil
}
