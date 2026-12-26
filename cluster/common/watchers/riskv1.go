// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package watchers

import (
	"context"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/watchers"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
)

type RiskV1Watcher struct {
	octeliumC octeliumc.ClientInterface
}

func NewRiskV1(octeliumC octeliumc.ClientInterface) *RiskV1Watcher {
	return &RiskV1Watcher{
		octeliumC: octeliumC,
	}
}

func (c *RiskV1Watcher) ClusterConfig(
	ctx context.Context,
	opts *watchers.Opts,
	onUpdate func(ctx context.Context, new, old *riskv1.ClusterConfig) error,
) error {
	return runWatcherRiskV1(ctx, c.octeliumC, opts, uriskv1.KindClusterConfig, nil, onUpdate, nil)
}

func (c *RiskV1Watcher) DetectionRule(
	ctx context.Context,
	opts *watchers.Opts,
	onCreate func(ctx context.Context, item *riskv1.DetectionRule) error,
	onUpdate func(ctx context.Context, new, old *riskv1.DetectionRule) error,
	onDelete func(ctx context.Context, item *riskv1.DetectionRule) error,
) error {
	return runWatcherRiskV1(ctx, c.octeliumC, opts, uriskv1.KindDetectionRule, onCreate, onUpdate, onDelete)
}

func (c *RiskV1Watcher) ResponsePolicy(
	ctx context.Context,
	opts *watchers.Opts,
	onCreate func(ctx context.Context, item *riskv1.ResponsePolicy) error,
	onUpdate func(ctx context.Context, new, old *riskv1.ResponsePolicy) error,
	onDelete func(ctx context.Context, item *riskv1.ResponsePolicy) error,
) error {
	return runWatcherRiskV1(ctx, c.octeliumC, opts, uriskv1.KindResponsePolicy, onCreate, onUpdate, onDelete)
}

func (c *RiskV1Watcher) ResponseAction(
	ctx context.Context,
	opts *watchers.Opts,
	onCreate func(ctx context.Context, item *riskv1.ResponseAction) error,
	onUpdate func(ctx context.Context, new, old *riskv1.ResponseAction) error,
	onDelete func(ctx context.Context, item *riskv1.ResponseAction) error,
) error {
	return runWatcherRiskV1(ctx, c.octeliumC, opts, uriskv1.KindResponseAction, onCreate, onUpdate, onDelete)
}

func runWatcherRiskV1[T uriskv1.ResourceObjectRefG](
	ctx context.Context, octeliumC octeliumc.ClientInterface,
	opts *watchers.Opts,
	kind string,
	onCreate func(ctx context.Context, item T) error,
	onUpdate func(ctx context.Context, new, old T) error,
	onDelete func(ctx context.Context, item T) error,
) error {

	var doOnCreate func(ctx context.Context, itm umetav1.ResourceObjectI) error
	var doOnUpdate func(ctx context.Context, new, old umetav1.ResourceObjectI) error
	var doOnDelete func(ctx context.Context, itm umetav1.ResourceObjectI) error

	if onCreate != nil {
		doOnCreate = func(ctx context.Context, itm umetav1.ResourceObjectI) error {
			return onCreate(ctx, itm.(T))
		}
	}

	if onUpdate != nil {
		doOnUpdate = func(ctx context.Context, new, old umetav1.ResourceObjectI) error {
			return onUpdate(ctx, new.(T), old.(T))
		}
	}

	if onDelete != nil {
		doOnDelete = func(ctx context.Context, itm umetav1.ResourceObjectI) error {
			return onDelete(ctx, itm.(T))
		}
	}

	watcher, err := watchers.NewWatcher(uriskv1.API, uriskv1.Version, kind,
		doOnCreate, doOnUpdate, doOnDelete,
		octeliumC.RiskC(), func() (umetav1.ResourceObjectI, error) {
			return uriskv1.NewObject(kind)
		},
	)
	if err != nil {
		return err
	}
	return watcher.Run(ctx)
}
