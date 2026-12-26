// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"slices"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/riskv1"
)

const maxMissingRatio = 10

func getMissing(gaps []*gapRange, from, to time.Time) time.Duration {
	sorted := slices.SortedFunc(slices.Values(gaps), func(a, b *gapRange) int {
		return a.from.Compare(b.from)
	})

	var ret time.Duration
	for _, gap := range sorted {
		gapFrom, gapTo := gap.from, gap.to
		if gapFrom.Before(from) {
			gapFrom = from
		}
		if gapTo.After(to) {
			gapTo = to
		}
		if gapFrom.Before(gapTo) {
			ret += gapTo.Sub(gapFrom)
			from = gapTo
		}
	}

	return ret
}

func isLearned(gaps []*gapRange, period time.Duration, at time.Time) bool {
	return getMissing(gaps, at.Add(-period), at) <= period/maxMissingRatio
}

func getLearningEnd(gaps []*gapRange, period time.Duration) time.Time {
	sorted := slices.SortedFunc(slices.Values(gaps), func(a, b *gapRange) int {
		return b.to.Compare(a.to)
	})

	allowed := period / maxMissingRatio
	var from time.Time
	for _, gap := range sorted {
		to := gap.to
		if !from.IsZero() && from.Before(to) {
			to = from
		}
		if !gap.from.Before(to) {
			continue
		}

		if gap.from.IsZero() || to.Sub(gap.from) > allowed {
			return to.Add(period - allowed)
		}

		allowed -= to.Sub(gap.from)
		from = gap.from
	}

	return time.Time{}
}

func (s *Server) getRuleGaps(ctx context.Context, q queryer,
	spec *riskv1.DetectionRule_Spec, mc *matchCtx, now time.Time) ([]*gapRange, error) {
	ret, err := s.getGaps(ctx, q, riskutils.GetKinds(spec), now)
	if err != nil {
		return nil, err
	}

	if gap := mc.getGap(); gap != nil {
		ret = append(ret, gap)
	}

	return ret, nil
}

func (s *Server) getRuleLearningEnd(ctx context.Context, q queryer,
	rule *riskv1.DetectionRule, mc *matchCtx, state *ruleState, now time.Time) (time.Time, error) {
	nv := rule.Spec.GetNewValue()
	if nv == nil || rule.Spec.IsDisabled || state.revision != getRuleRevision(rule) || state.evaluatedThrough.IsZero() {
		return time.Time{}, nil
	}

	if mc.hasExprs() {
		if state.matchID != mc.maxID {
			return time.Time{}, nil
		}
		mc.from = state.matchFrom
	}

	gaps, err := s.getRuleGaps(ctx, q, rule.Spec, mc, now)
	if err != nil {
		return time.Time{}, err
	}

	if ret := getLearningEnd(gaps, riskutils.GetLearningPeriod(nv)); ret.After(state.evaluatedThrough) {
		return ret, nil
	}

	return time.Time{}, nil
}
