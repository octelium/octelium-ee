// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package collector

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestInlineConfigProvider(t *testing.T) *provider {
	return &provider{
		port:                        12345,
		internalLogstoreEndpoint:    "logs.internal:8080",
		internalMetricstoreEndpoint: "metrics.internal:8080",
		storageDir:                  t.TempDir(),
	}
}

func TestMergeInlineConfigKeepsGeneratedConfig(t *testing.T) {
	p := newTestInlineConfigProvider(t)

	generated, err := p.getInitConfigForLevel(collectorLevelFull)
	require.NoError(t, err)
	generatedDigest, err := getConfigDigest(generated)
	require.NoError(t, err)

	merged, err := p.mergeInlineConfig(t.Context(), generated, `
receivers:
  octelium_otlp:
    endpoint: ":1"
processors:
  memory_limiter:
    limit_mib: 1
  batch/extra: {}
exporters:
  octelium_otlp/logstore:
    endpoint: "other.example:1"
  otlp/extra:
    endpoint: "otel.example:4317"
extensions:
  file_storage/queue:
    directory: /nonexistent
service:
  extensions: []
  pipelines:
    logs:
      receivers: [octelium_otlp]
      exporters: [otlp/extra]
    logs/extra:
      receivers: [octelium_otlp]
      processors: [batch/extra]
      exporters: [otlp/extra]
    metrics/extra:
      receivers: [octelium_otlp]
      processors: [memory_limiter/exporters]
      exporters: [otlp/extra]
`)
	require.NoError(t, err)

	digest, err := getConfigDigest(generated)
	require.NoError(t, err)
	assert.Equal(t, generatedDigest, digest)

	assert.Equal(t, ":12345", collectorConfigValue(t, merged, "receivers.octelium_otlp.endpoint"))
	assert.Equal(t, collectorConfigValue(t, generated, "processors.memory_limiter"),
		collectorConfigValue(t, merged, "processors.memory_limiter"))
	assert.Equal(t, "logs.internal:8080", collectorConfigValue(t, merged, "exporters.octelium_otlp/logstore.endpoint"))
	assert.Equal(t, p.storageDir, collectorConfigValue(t, merged, "extensions.file_storage/queue.directory"))
	assert.Equal(t, []string{queueStorageExtension}, collectorConfigValue(t, merged, "service.extensions"))
	assert.Equal(t, collectorConfigValue(t, generated, "service.pipelines.logs"),
		collectorConfigValue(t, merged, "service.pipelines.logs"))
	assert.Equal(t, collectorConfigValue(t, generated, "service.pipelines.metrics"),
		collectorConfigValue(t, merged, "service.pipelines.metrics"))

	assert.Equal(t, "otel.example:4317", collectorConfigValue(t, merged, "exporters.otlp/extra.endpoint"))
	assert.Equal(t, []string{"octelium_decouple/inline-logs-extra", exportersMemoryLimiter, "batch/extra"},
		collectorConfigValue(t, merged, "service.pipelines.logs/extra.processors"))
	assert.Equal(t, []string{"octelium_decouple/inline-metrics-extra", exportersMemoryLimiter},
		collectorConfigValue(t, merged, "service.pipelines.metrics/extra.processors"))
	assert.Equal(t, p.getDecoupleProcessorConfig([]string{"otlp/extra"}),
		collectorConfigValue(t, merged, "processors.octelium_decouple/inline-logs-extra"))
}

func TestMergeInlineConfigRejectsInvalidConfig(t *testing.T) {
	p := newTestInlineConfigProvider(t)

	generated, err := p.getInitConfigForLevel(collectorLevelFull)
	require.NoError(t, err)

	for _, inline := range []string{
		"exporters: [",
		"exporters:\n  debug: {}\nservice:\n  pipelines:\n    logs/debug:\n      receivers: [octelium_otlp]\n      exporters: [debug]\n",
		"service:\n  pipelines:\n    logs/missing:\n      receivers: [octelium_otlp]\n      exporters: [otlp/missing]\n",
	} {
		_, err := p.mergeInlineConfig(t.Context(), generated, inline)
		assert.Error(t, err, inline)
	}

	merged, err := p.mergeInlineConfig(t.Context(), generated, "# no changes\n")
	require.NoError(t, err)
	assert.Equal(t, generated, merged)
}

func TestProtectGeneratedConfigLeavesOtherPipelines(t *testing.T) {
	p := newTestInlineConfigProvider(t)

	merged := map[string]any{
		"service": map[string]any{
			"extensions": []any{"custom"},
			"pipelines": map[string]any{
				"metrics/other": map[string]any{
					"receivers":  []any{"other"},
					"processors": []any{"batch"},
				},
				"logs/invalid": map[string]any{
					"receivers":  []any{"octelium_otlp"},
					"processors": []any{1},
				},
				"traces/extra": map[string]any{
					"receivers": []any{"octelium_otlp"},
				},
				"logs/plain": map[string]any{
					"receivers": []any{"octelium_otlp"},
				},
			},
		},
	}

	p.protectGeneratedConfig(map[string]any{
		"service": map[string]any{
			"extensions": []string{"generated"},
			"pipelines":  map[string]any{},
		},
	}, merged)

	assert.Equal(t, []string{"generated", "custom"}, collectorConfigValue(t, merged, "service.extensions"))
	assert.Equal(t, []any{"batch"}, collectorConfigValue(t, merged, "service.pipelines.metrics/other.processors"))
	assert.Equal(t, []any{1}, collectorConfigValue(t, merged, "service.pipelines.logs/invalid.processors"))
	assert.NotContains(t, collectorConfigValue(t, merged, "service.pipelines.traces/extra"), "processors")
	assert.Equal(t, []string{"octelium_decouple/inline-logs-plain", exportersMemoryLimiter},
		collectorConfigValue(t, merged, "service.pipelines.logs/plain.processors"))
	assert.Contains(t, collectorConfigValue(t, merged, "processors"), "octelium_decouple/inline-logs-plain")
}
