// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package cluster

import (
	"context"
	"sync/atomic"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"go.uber.org/zap"
)

const licenseMetricsRefreshInterval = 5 * time.Minute

type licenseValidity struct {
	isInvalid bool
	notAfter  time.Time
}

func (v *licenseValidity) remaining(now time.Time) (float64, bool) {
	switch {
	case v == nil:
		return 0, false
	case v.isInvalid:
		return 0, true
	case v.notAfter.IsZero():
		return 0, false
	default:
		return v.notAfter.Sub(now).Seconds(), true
	}
}

func (s *Server) getLicenseValidity(ctx context.Context) (*licenseValidity, error) {
	resp, err := s.GetLicense(ctx, &enterprisev1.GetLicenseRequest{})
	if err != nil {
		return nil, err
	}

	ret := &licenseValidity{
		isInvalid: resp.State == enterprisev1.ClusterConfig_Status_LicenseInfo_INVALID,
	}
	if notAfter := resp.GetLicense().GetNotAfter(); notAfter.IsValid() {
		ret.notAfter = notAfter.AsTime()
	}

	return ret, nil
}

func (s *Server) ObserveMetrics(ctx context.Context) {
	validity := &atomic.Pointer[licenseValidity]{}

	metricsee.LicenseValidityRemaining.Observe(func(observe metrics.ObserveFn[float64]) {
		if remaining, ok := validity.Load().remaining(time.Now()); ok {
			observe(remaining)
		}
	})

	go func() {
		tickerCh := time.NewTicker(licenseMetricsRefreshInterval)
		defer tickerCh.Stop()

		for {
			res, err := s.getLicenseValidity(ctx)
			if err != nil {
				zap.L().Warn("Could not get the License validity", zap.Error(err))
			} else {
				validity.Store(res)
			}

			select {
			case <-ctx.Done():
				return
			case <-tickerCh.C:
			}
		}
	}()
}
