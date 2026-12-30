// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricutils

import (
	"context"
	"slices"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

func GetUserOperation(new, old *corev1.User) string {
	switch {
	case new.Spec.IsDisabled && !old.Spec.IsDisabled:
		return metricsee.DirectoryChangeDeactivate
	case !isSameGroups(new.Spec.Groups, old.Spec.Groups):
		return metricsee.DirectoryChangeMembership
	case !pbutils.IsEqual(new.Spec, old.Spec),
		new.Metadata.DisplayName != old.Metadata.DisplayName,
		new.Metadata.PicURL != old.Metadata.PicURL:
		return metricsee.DirectoryChangeUpdate
	default:
		return ""
	}
}

func GetGroupOperation(new, old *corev1.Group) string {
	if new.Metadata.DisplayName == old.Metadata.DisplayName {
		return ""
	}

	return metricsee.DirectoryChangeUpdate
}

func isSameGroups(a, b []string) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(a))),
		slices.Compact(slices.Sorted(slices.Values(b))))
}

func AddChange(ctx context.Context, operation string, err error) {
	if operation == "" {
		return
	}

	metricsee.DirectoryChanges.Add(ctx, 1,
		metrics.AttrOperation.String(operation), metrics.AttrOutcome.String(getOutcome(ctx, err)))
}

func AddSync(ctx context.Context, err error) {
	metricsee.DirectorySyncs.Add(ctx, 1, metrics.AttrOutcome.String(getOutcome(ctx, err)))
}

func getOutcome(ctx context.Context, err error) string {
	switch {
	case err == nil:
		return metrics.OutcomeSuccess
	case ctx.Err() == context.Canceled:
		return metrics.OutcomeCancelled
	default:
		return metrics.OutcomeFailure
	}
}
