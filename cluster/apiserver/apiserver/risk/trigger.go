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

	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/cluster/common/grpcutils"
)

func listConditionMatches(c *riskv1.ResponsePolicy_Spec_Condition) []string {
	var ret []string

	switch c.GetType().(type) {
	case *riskv1.ResponsePolicy_Spec_Condition_All_:
		for _, child := range c.GetAll().GetOf() {
			ret = append(ret, listConditionMatches(child)...)
		}
	case *riskv1.ResponsePolicy_Spec_Condition_Any_:
		for _, child := range c.GetAny().GetOf() {
			ret = append(ret, listConditionMatches(child)...)
		}
	case *riskv1.ResponsePolicy_Spec_Condition_Not:
		return listConditionMatches(c.GetNot())
	case *riskv1.ResponsePolicy_Spec_Condition_Match:
		return []string{c.GetMatch()}
	}

	return ret
}

func validateMatches(ctx context.Context, matches []string, input *matchInput) error {
	if len(matches) == 0 {
		return nil
	}

	celEngine, err := celengine.New(ctx, &celengine.Opts{})
	if err != nil {
		return grpcutils.InternalWithErr(err)
	}

	for _, match := range matches {
		if err := celEngine.AddPolicy(ctx, match); err != nil {
			return grpcutils.InvalidArgWithErr(err)
		}
		if err := input.check(match); err != nil {
			return grpcutils.InvalidArgWithErr(err)
		}
	}

	return nil
}
