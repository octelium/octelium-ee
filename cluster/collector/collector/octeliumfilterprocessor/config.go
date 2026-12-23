// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumfilterprocessor

import (
	"context"
	"sync"

	"github.com/octelium/octelium-ee/cluster/common/logcondition"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"go.opentelemetry.io/collector/component"
)

type Config struct {
	LogCondition map[string]any `mapstructure:"log_condition"`

	_ struct{}
}

var _ component.Config = (*Config)(nil)

var getCELEngine = sync.OnceValues(func() (*celengine.CELEngine, error) {
	return celengine.New(context.Background(), &celengine.Opts{})
})

func (c *Config) Validate() error {
	_, err := c.getLogCondition(context.Background())
	return err
}

func (c *Config) getLogCondition(ctx context.Context) (*corev1.Condition, error) {
	if len(c.LogCondition) == 0 {
		return nil, errors.Errorf("log_condition must be set")
	}

	ret := &corev1.Condition{}
	if err := pbutils.UnmarshalFromMapStrict(c.LogCondition, ret); err != nil {
		return nil, errors.Wrap(err, "Invalid log_condition")
	}

	celEngine, err := getCELEngine()
	if err != nil {
		return nil, err
	}

	if err := logcondition.Validate(ctx, celEngine, ret); err != nil {
		return nil, errors.Wrap(err, "Invalid log_condition")
	}

	return ret, nil
}
