// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/otelcol"
)

func TestServerHangingCollectorExporterDoesNotBlockInternalPipelines(t *testing.T) {
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })

	release := make(chan struct{})
	var hanging atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hanging.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(destination.Close)
	t.Cleanup(func() { close(release) })

	logs := newOTLPGRPCSink(t)
	t.Cleanup(logs.close)
	metrics := newOTLPGRPCSink(t)
	t.Cleanup(metrics.close)

	ctx, cancel := context.WithCancel(context.Background())
	srv := &Server{
		octeliumC:                   tst.C.OcteliumC,
		receiverPort:                tests.GetPort(),
		internalLogstoreEndpoint:    logs.endpoint(),
		internalMetricstoreEndpoint: metrics.endpoint(),
	}
	require.NoError(t, srv.Run(ctx))
	t.Cleanup(func() {
		cancel()
		srv.waitCollector(collectorStopTimeout)
	})

	exp := createOTLPHTTPExporter(ctx, t, tst.C.OcteliumC, destination.URL, nil, false)
	setCollectorPipelines(ctx, t, tst.C.OcteliumC, []*enterprisev1.ClusterConfig_Spec_Collector_Pipeline{
		{
			Name:      "hanging-logs",
			Type:      enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS,
			Exporters: []string{exp.Metadata.Name},
		},
	})
	srv.p.sendUpdate()

	require.Eventually(t, func() bool {
		_, level := srv.p.getServed()
		return level == collectorLevelFull && srv.getCollector().GetState() == otelcol.StateRunning &&
			exportTestLog(ctx, srv.receiverPort) == nil && hanging.Load() > 0
	}, 20*time.Second, 100*time.Millisecond)

	before := logs.logRecordCount()

	const producers, perProducer = 8, 50
	var wg sync.WaitGroup
	var failed atomic.Int32
	for range producers {
		wg.Go(func() {
			for range perProducer {
				requestCtx, done := context.WithTimeout(ctx, 5*time.Second)
				if err := exportTestLog(requestCtx, srv.receiverPort); err != nil {
					failed.Add(1)
				}
				done()
			}
		})
	}
	wg.Wait()

	assert.Zero(t, failed.Load())
	require.Eventually(t, func() bool {
		return logs.logRecordCount()-before >= producers*perProducer
	}, 10*time.Second, 50*time.Millisecond)
}
