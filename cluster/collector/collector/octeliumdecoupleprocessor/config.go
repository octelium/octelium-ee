// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumdecoupleprocessor

import (
	"errors"
	"time"

	"go.opentelemetry.io/collector/component"
)

type Config struct {
	QueueSize       int           `mapstructure:"queue_size"`
	MaxQueuedBytes  int64         `mapstructure:"max_queued_bytes"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	Destinations    []string      `mapstructure:"destinations"`

	_ struct{}
}

var _ component.Config = (*Config)(nil)

func (c *Config) Validate() error {
	if c.QueueSize < 1 {
		return errors.New("queue_size must be positive")
	}

	if c.MaxQueuedBytes < 1 {
		return errors.New("max_queued_bytes must be positive")
	}

	if c.ShutdownTimeout <= 0 {
		return errors.New("shutdown_timeout must be positive")
	}

	return nil
}
