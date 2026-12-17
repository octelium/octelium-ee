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

func listTriggerMatches(f *riskv1.ResponsePolicy_Spec_Trigger_Filter) []string {
	var ret []string

	switch f.GetType().(type) {
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_All_:
		for _, child := range f.GetAll().GetOf() {
			ret = append(ret, listTriggerMatches(child)...)
		}
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Any_:
		for _, child := range f.GetAny().GetOf() {
			ret = append(ret, listTriggerMatches(child)...)
		}
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Not:
		return listTriggerMatches(f.GetNot())
	case *riskv1.ResponsePolicy_Spec_Trigger_Filter_Match:
		return []string{f.GetMatch()}
	}

	return ret
}

func validateTriggerMatches(ctx context.Context, trigger *riskv1.ResponsePolicy_Spec_Trigger) error {
	return validateMatches(ctx, append(listTriggerMatches(trigger.GetRiskLevel().GetFilter()),
		listTriggerMatches(trigger.GetDetection().GetFilter())...))
}

func validateMatches(ctx context.Context, matches []string) error {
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
	}

	return nil
}
