// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumotlpexporter

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

type Config struct {
	TimeoutConfig exporterhelper.TimeoutConfig                             `mapstructure:",squash"`
	QueueConfig   configoptional.Optional[exporterhelper.QueueBatchConfig] `mapstructure:"sending_queue"`
	RetryConfig   configretry.BackOffConfig                                `mapstructure:"retry_on_failure"`

	Endpoint              string            `mapstructure:"endpoint"`
	Headers               map[string]string `mapstructure:"headers"`
	Compression           string            `mapstructure:"compression"`
	WaitForReady          bool              `mapstructure:"wait_for_ready"`
	MaxCallRecvMsgSizeMiB int               `mapstructure:"max_call_recv_msg_size_mib"`
	MaxCallSendMsgSizeMiB int               `mapstructure:"max_call_send_msg_size_mib"`
	Remote                bool              `mapstructure:"remote"`
	Keepalive             *KeepaliveConfig  `mapstructure:"keepalive"`
	ShutdownTimeout       time.Duration     `mapstructure:"shutdown_timeout"`

	_ struct{}
}

type KeepaliveConfig struct {
	Time                time.Duration `mapstructure:"time"`
	Timeout             time.Duration `mapstructure:"timeout"`
	PermitWithoutStream bool          `mapstructure:"permit_without_stream"`

	_ struct{}
}

var (
	_ component.Config  = (*Config)(nil)
	_ confmap.Validator = (*Config)(nil)
)

func (c *Config) Validate() error {
	if c.sanitizedEndpoint() == "" {
		return errors.New(`requires a non-empty "endpoint"`)
	}

	if c.MaxCallRecvMsgSizeMiB < 0 {
		return errors.New("max_call_recv_msg_size_mib cannot be negative")
	}

	if c.MaxCallSendMsgSizeMiB < 0 {
		return errors.New("max_call_send_msg_size_mib cannot be negative")
	}

	switch c.Compression {
	case "", "gzip":
	default:
		return errors.New(`compression must be empty or "gzip"`)
	}

	if c.ShutdownTimeout < 0 {
		return errors.New("shutdown_timeout cannot be negative")
	}

	if c.Keepalive != nil {
		if c.Keepalive.Time <= 0 {
			return errors.New("keepalive time must be positive")
		}

		if c.Keepalive.Timeout <= 0 {
			return errors.New("keepalive timeout must be positive")
		}
	}

	return nil
}

func (c *Config) sanitizedEndpoint() string {
	switch {
	case strings.HasPrefix(c.Endpoint, "http://"):
		return strings.TrimPrefix(c.Endpoint, "http://")
	case strings.HasPrefix(c.Endpoint, "https://"):
		return strings.TrimPrefix(c.Endpoint, "https://")
	case strings.HasPrefix(c.Endpoint, "dns://"):
		r := regexp.MustCompile(`^dns:///?`)
		return r.ReplaceAllString(c.Endpoint, "")
	default:
		return c.Endpoint
	}
}
