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
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/metrics"
)

func (s *Server) observeMetrics() {
	metricsee.RiskSourceLag.Observe(func(observe metrics.ObserveFn[float64]) {
		now := time.Now()

		s.mu.Lock()
		defer s.mu.Unlock()

		for kind, watermark := range s.watermarks {
			observe(max(now.Sub(watermark).Seconds(), 0), metrics.AttrLogType.String(kind.String()))
		}
	})

	metricsee.RiskRuleBehindCount.Observe(func(observe metrics.ObserveFn[int64]) {
		observe(s.getBehindCount())
	})
}

func (s *Server) setWatermark(kind riskv1.Event_Kind, watermark time.Time) {
	if watermark.IsZero() {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.watermarks[kind] = watermark
}

func (s *Server) getBehindCount() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var ret int64
	for _, attempt := range s.attempts {
		if attempt.isBehind {
			ret++
		}
	}

	return ret
}

func addGaps(ctx context.Context, gaps []*coverageGap) {
	for _, gap := range gaps {
		metricsee.RiskSourceGaps.Add(ctx, 1,
			metrics.AttrLogType.String(gap.kind.String()),
			metrics.AttrReason.String(gap.reason.String()))
	}
}

func addDetections(ctx context.Context, items []*riskv1.Detection) {
	for _, item := range items {
		if item.Status.Mode != riskv1.DetectionRule_Spec_ALERT ||
			item.Status.Severity == riskv1.Severity_SEVERITY_UNSET {
			continue
		}

		metricsee.RiskDetections.Add(ctx, 1, metricsee.AttrRiskSeverity.String(item.Status.Severity.String()))
	}
}

func addRuleRun(ctx context.Context, startedAt time.Time, err error) {
	outcome := metrics.OutcomeSuccess
	if err != nil {
		outcome = metrics.OutcomeFailure
	}

	metricsee.RiskRuleRuns.Add(ctx, 1, metrics.AttrOutcome.String(outcome))
	metricsee.RiskRuleDuration.RecordSince(ctx, startedAt)
}

func (d *decision) addMetrics(ctx context.Context) {
	for _, response := range d.responses {
		reason := response.SkipReason.String()
		if response.SkipReason == riskv1.Detection_Status_Response_SKIP_REASON_UNSET {
			reason = d.getActionState(response).String()
		}

		metricsee.RiskResponseDecisions.Add(ctx, 1, metrics.AttrReason.String(reason))
	}
}

func (d *decision) getActionState(response *riskv1.Detection_Status_Response) riskv1.ResponseAction_Status_State {
	for _, action := range d.actions {
		for _, ref := range response.ResponseActionRefs {
			if ref.Name == action.Metadata.Name {
				return action.Status.State
			}
		}
	}

	return riskv1.ResponseAction_Status_STATE_UNSET
}
