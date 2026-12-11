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
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap"
)

func setTestInlineConfig(t *testing.T, p *provider, inline string) {
	t.Helper()

	cc, err := p.octeliumC.EnterpriseV1Utils().GetClusterConfig(t.Context())
	require.NoError(t, err)
	cc.Spec.Collector = &enterprisev1.ClusterConfig_Spec_Collector{AdditionalInlineConfig: inline}
	_, err = p.octeliumC.EnterpriseC().UpdateClusterConfig(t.Context(), cc)
	require.NoError(t, err)
}

func newTestSupervisor(t *testing.T, p *provider) *Server {
	t.Helper()

	s := &Server{p: p}
	t.Cleanup(func() {
		s.promoteMu.Lock()
		defer s.promoteMu.Unlock()
		if s.promoteTimer != nil {
			s.promoteTimer.Stop()
		}
	})

	return s
}

func TestProviderWatcherIsNotifiedOnce(t *testing.T) {
	p := &provider{updateDebounce: 5 * time.Millisecond}
	instance := newProviderInstance(p)

	changes := make(chan struct{}, 1)
	var calls atomic.Int32
	watcherID := p.registerWatcher(func(*confmap.ChangeEvent) {
		calls.Add(1)
		changes <- struct{}{}
	})
	instance.watcherIDs[watcherID] = struct{}{}

	for range 3 {
		p.sendUpdate()
		time.Sleep(30 * time.Millisecond)
	}

	assert.EqualValues(t, 1, calls.Load())

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, instance.closeWatcher(ctx, watcherID))
	require.NoError(t, instance.Shutdown(ctx))
}

func TestProviderSkipsUnchangedConfig(t *testing.T) {
	p := newCollectorProviderTest(t)
	p.updateDebounce = 5 * time.Millisecond
	instance := newProviderInstance(p)
	t.Cleanup(func() { instance.Shutdown(context.Background()) })

	var calls atomic.Int32
	retrieved, err := instance.Retrieve(t.Context(), "octelium-api:default", func(*confmap.ChangeEvent) { calls.Add(1) })
	require.NoError(t, err)
	served, level := p.getServed()
	assert.NotEmpty(t, served)
	assert.Equal(t, collectorLevelFull, level)

	for range 3 {
		p.sendUpdate()
	}
	time.Sleep(200 * time.Millisecond)
	assert.Zero(t, calls.Load())

	setTestInlineConfig(t, p, "processors:\n  batch/changed: {}\n")
	p.sendUpdate()
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, retrieved.Close(t.Context()))

	retrieved, err = instance.Retrieve(t.Context(), "octelium-api:default", func(*confmap.ChangeEvent) { calls.Add(1) })
	require.NoError(t, err)
	changed, _ := p.getServed()
	assert.NotEqual(t, served, changed)
	require.NoError(t, retrieved.Close(t.Context()))
}

func TestProviderRetrieveUsesLastConfigWhenTheAPIFails(t *testing.T) {
	p := newCollectorProviderTest(t)
	cfg, err := p.retrieveConfig(t.Context())
	require.NoError(t, err)
	served, _ := p.getServed()

	client := p.octeliumC
	p.octeliumC = &collectorErrorClient{ClientInterface: client,
		resources: &collectorErrorResources{err: errors.New("unavailable")}}

	last, err := p.retrieveConfig(t.Context())
	require.NoError(t, err)
	assert.Equal(t, cfg, last)
	assert.False(t, p.retrieveFailed.Load())
	assert.True(t, p.retryPending.Load())
	current, _ := p.getServed()
	assert.Equal(t, served, current)

	p.activeLevel.Store(collectorLevelWithoutInlineConfig)
	_, err = p.retrieveConfig(t.Context())
	require.Error(t, err)
	assert.True(t, p.retrieveFailed.Load())

	p.activeLevel.Store(collectorLevelInternal)
	_, err = p.retrieveConfig(t.Context())
	require.NoError(t, err)
	assert.False(t, p.retrieveFailed.Load())
	_, level := p.getServed()
	assert.Equal(t, collectorLevelInternal, level)
}

func TestSupervisorFallsBackAndPromotes(t *testing.T) {
	p := newCollectorProviderTest(t)
	p.storageDir = t.TempDir()
	s := newTestSupervisor(t, p)

	setTestInlineConfig(t, p, "processors:\n  batch/inline: {}\n")

	_, err := p.retrieveConfig(t.Context())
	require.NoError(t, err)

	s.onCollectorExit(t.Context(), errors.New("failed"))
	assert.Equal(t, collectorLevelWithoutInlineConfig, p.targetLevel.Load())
	assert.Equal(t, collectorLevelWithoutInlineConfig, p.getActiveLevel())
	assert.Equal(t, 2*collectorPromoteMinDelay, s.promoteDelay)

	changed, err := p.checkChanged(t.Context())
	require.NoError(t, err)
	assert.True(t, changed)

	_, err = p.retrieveConfig(t.Context())
	require.NoError(t, err)
	s.onCollectorExit(t.Context(), errors.New("failed"))
	assert.Equal(t, collectorLevelInternalMemoryQueue, p.getActiveLevel())
	assert.Equal(t, 4*collectorPromoteMinDelay, s.promoteDelay)

	_, err = p.retrieveConfig(t.Context())
	require.NoError(t, err)
	s.onCollectorExit(t.Context(), errors.New("failed"))
	assert.Equal(t, collectorLevelInternalMemoryQueue, p.getActiveLevel())
	assert.Equal(t, 8*collectorPromoteMinDelay, s.promoteDelay)

	changed, err = p.checkChanged(t.Context())
	require.NoError(t, err)
	assert.False(t, changed)

	setTestInlineConfig(t, p, "processors:\n  batch/fixed: {}\n")
	changed, err = p.checkChanged(t.Context())
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, collectorLevelFull, p.targetLevel.Load())
	assert.Equal(t, collectorLevelFull, p.getActiveLevel())

	_, err = p.retrieveConfig(t.Context())
	require.NoError(t, err)
	_, level := p.getServed()
	assert.Equal(t, collectorLevelFull, level)
}

func TestSupervisorSkipsLevelsWithTheSameConfig(t *testing.T) {
	p := newCollectorProviderTest(t)
	s := newTestSupervisor(t, p)

	_, err := p.retrieveConfig(t.Context())
	require.NoError(t, err)

	s.onCollectorExit(t.Context(), errors.New("failed"))
	assert.Equal(t, collectorLevelInternalMemoryQueue, p.getActiveLevel())

	sink := newOTLPSink(t)
	t.Cleanup(sink.close)
	exp := createOTLPHTTPExporter(t.Context(), t, p.octeliumC, sink.endpoint(), nil, false)
	setCollectorPipelines(t.Context(), t, p.octeliumC, []*enterprisev1.ClusterConfig_Spec_Collector_Pipeline{
		{
			Name:      "pipeline-logs",
			Type:      enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS,
			Exporters: []string{exp.Metadata.Name},
		},
	})

	p.storageDir = t.TempDir()
	p.activeLevel.Store(collectorLevelFull)
	p.targetLevel.Store(collectorLevelFull)
	_, err = p.retrieveConfig(t.Context())
	require.NoError(t, err)

	s.onCollectorExit(t.Context(), errors.New("failed"))
	assert.Equal(t, collectorLevelInternal, p.getActiveLevel())

	_, err = p.retrieveConfig(t.Context())
	require.NoError(t, err)
	s.onCollectorExit(t.Context(), errors.New("failed"))
	assert.Equal(t, collectorLevelInternalMemoryQueue, p.getActiveLevel())
}

func TestCloneConfigKeepsTypes(t *testing.T) {
	cfg := map[string]any{
		"int":     4 << 20,
		"strings": []string{"a"},
		"any":     []any{"b", mt{"c": 1}},
		"maps":    []map[string]any{{"d": int64(2)}},
		"headers": map[string]string{"e": "f"},
		"nested":  mt{"duration": time.Second, "nil": nil},
	}

	ret := cloneConfig(cfg)
	assert.Equal(t, cfg, ret)

	ret["strings"].([]string)[0] = "changed"
	ret["any"].([]any)[1].(map[string]any)["c"] = 2
	ret["maps"].([]map[string]any)[0]["d"] = int64(3)
	ret["headers"].(map[string]string)["e"] = "changed"
	ret["nested"].(map[string]any)["duration"] = time.Minute

	assert.Equal(t, []string{"a"}, cfg["strings"])
	assert.Equal(t, 1, cfg["any"].([]any)[1].(map[string]any)["c"])
	assert.Equal(t, int64(2), cfg["maps"].([]map[string]any)[0]["d"])
	assert.Equal(t, "f", cfg["headers"].(map[string]string)["e"])
	assert.Equal(t, time.Second, cfg["nested"].(map[string]any)["duration"])
}

func TestSupervisorRunsInternalPipelinesWhenRetrieveFails(t *testing.T) {
	p := newCollectorProviderTest(t)
	s := newTestSupervisor(t, p)

	p.octeliumC = &collectorErrorClient{ClientInterface: p.octeliumC,
		resources: &collectorErrorResources{err: errors.New("unavailable")}}

	_, err := p.retrieveConfig(t.Context())
	require.Error(t, err)

	s.onCollectorExit(t.Context(), err)
	assert.Equal(t, collectorLevelInternal, p.getActiveLevel())
	assert.Equal(t, collectorLevelFull, p.targetLevel.Load())
	assert.True(t, p.retryPending.Load())

	_, err = p.retrieveConfig(t.Context())
	require.NoError(t, err)
	_, level := p.getServed()
	assert.Equal(t, collectorLevelInternal, level)

	s.onCollectorExit(t.Context(), nil)
	assert.Equal(t, collectorLevelInternal, p.getActiveLevel())
}
