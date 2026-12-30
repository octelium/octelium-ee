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
	"testing"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/metrics/metricstest"
	"github.com/stretchr/testify/assert"
)

func TestLicenseValidityRemaining(t *testing.T) {
	now := time.Now()

	for _, tt := range []struct {
		name     string
		validity *licenseValidity
		val      float64
		ok       bool
	}{
		{name: "none"},
		{name: "perpetual", validity: &licenseValidity{}},
		{name: "invalid", validity: &licenseValidity{isInvalid: true}, ok: true},
		{name: "active", validity: &licenseValidity{notAfter: now.Add(time.Hour)}, val: 3600, ok: true},
		{name: "expired", validity: &licenseValidity{notAfter: now.Add(-time.Hour)}, val: -3600, ok: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			val, ok := tt.validity.remaining(now)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.val, val)
		})
	}
}

func TestObserveMetrics(t *testing.T) {
	ctx := context.Background()
	tst, err := tests.Initialize(nil)
	assert.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	srv, err := NewServer(tst.C.OcteliumC)
	assert.Nil(t, err)

	signer, vkey := tstNewEd25519Signer(t)
	tstSetLicenseKeys(t, map[string]*licenseVerificationKey{
		tstLicenseKID: vkey,
	})

	{
		validity, err := srv.getLicenseValidity(ctx)
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, &licenseValidity{}, validity)
	}

	jwtStr, lic := tstValidLicense(t, signer)
	_, err = srv.SetLicense(ctx, &enterprisev1.SetLicenseRequest{
		Jwt: jwtStr,
	})
	assert.Nil(t, err, "%+v", err)

	{
		m := metricstest.New(t)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		srv.ObserveMetrics(ctx)

		assert.Eventually(t, func() bool {
			return len(m.ListPoints(metricsee.LicenseValidityRemaining.Definition)) == 1
		}, 5*time.Second, 10*time.Millisecond)
		assert.InDelta(t, time.Until(lic.NotAfter.AsTime()).Seconds(),
			m.GetValue(metricsee.LicenseValidityRemaining.Definition), 5)
	}

	{
		tstSetLicenseKeys(t, map[string]*licenseVerificationKey{})
		validity, err := srv.getLicenseValidity(ctx)
		assert.Nil(t, err, "%+v", err)
		assert.True(t, validity.isInvalid)
	}
}
