// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package main

import (
	"os"

	"github.com/octelium/octelium-ee/cluster/common/components"
	_ "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

func main() {
	if err := doMain(); err != nil {
		zap.L().Fatal("Could not generate the metrics", zap.Error(err))
	}
}

func doMain() error {
	if len(os.Args) != 2 {
		return errors.Errorf("The output path must be set")
	}

	out, err := metrics.ExportDefinitions(components.ComponentNamespaceOcteliumEE)
	if err != nil {
		return err
	}

	return os.WriteFile(os.Args[1], out, 0644)
}
