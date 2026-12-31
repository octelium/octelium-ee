// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/otel/attribute"
)

func appendTestDefinition(sm pmetric.ScopeMetrics, definition *metrics.Definition, start, at time.Time,
	attrs map[string]any) {
	metric := sm.Metrics().AppendEmpty()
	metric.SetName(definition.Name)
	metric.SetUnit(definition.Unit)

	setPoint := func(point pmetric.NumberDataPoint) {
		point.SetStartTimestamp(pcommon.NewTimestampFromTime(start))
		point.SetTimestamp(pcommon.NewTimestampFromTime(at))
		point.SetIntValue(5)
		putTestAttributes(point.Attributes(), attrs)
	}

	switch definition.Kind {
	case metrics.KindGauge:
		setPoint(metric.SetEmptyGauge().DataPoints().AppendEmpty())

	case metrics.KindHistogram:
		histogram := metric.SetEmptyHistogram()
		histogram.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		point := histogram.DataPoints().AppendEmpty()
		point.SetStartTimestamp(pcommon.NewTimestampFromTime(start))
		point.SetTimestamp(pcommon.NewTimestampFromTime(at))
		point.ExplicitBounds().FromRaw([]float64{0.1, 1})
		point.BucketCounts().FromRaw([]uint64{2, 2, 1})
		point.SetCount(5)
		point.SetSum(4)
		putTestAttributes(point.Attributes(), attrs)

	default:
		sum := metric.SetEmptySum()
		sum.SetIsMonotonic(definition.Kind == metrics.KindCounter)
		sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		setPoint(sum.DataPoints().AppendEmpty())
	}
}

func TestMetricCatalogItemsAnswerWithTheirDefinitions(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Minute)
	ids := map[string]struct{}{}

	for _, entry := range getCatalogEntries() {
		t.Run(entry.id, func(t *testing.T) {
			_, ok := ids[entry.id]
			require.False(t, ok)
			ids[entry.id] = struct{}{}

			attrs := map[string]any{}
			for _, key := range entry.definition.Attributes {
				attrs[string(key)] = "value"
			}
			for _, filter := range entry.filters {
				require.Contains(t, attrs, filter.Key)
				attrs[filter.Key] = filter.Value.GetStringValue()

				values := entry.definition.GetAttributeValues(attribute.Key(filter.Key))
				if len(values) > 0 {
					assert.Contains(t, values, filter.Value.GetStringValue())
				}
			}
			for _, component := range entry.components {
				assert.True(t, slices.ContainsFunc(entry.definition.Components, func(itm string) bool {
					return strings.HasSuffix(itm, "/"+component)
				}), "%s does not emit %s", component, entry.definition.Name)
			}

			componentType := "vigil"
			if len(entry.components) > 0 {
				componentType = entry.components[0]
			}
			export := pmetric.NewMetrics()
			rm := export.ResourceMetrics().AppendEmpty()
			putTestAttributes(rm.Resource().Attributes(), map[string]any{
				"octelium.component.type":      componentType,
				"octelium.component.namespace": "octelium",
				"service.instance.id":          "octelium-1",
			})
			sm := rm.ScopeMetrics().AppendEmpty()
			sm.Scope().SetName(metrics.ScopeName)
			appendTestDefinition(sm, entry.definition, now.Add(-10*time.Minute), now.Add(-90*time.Second), attrs)

			s := newTestSrvMetric(t)
			storeTestMetrics(t, s, export)

			item := entry.toProto()
			assert.NotEmpty(t, item.DisplayName)
			assert.NotEmpty(t, item.Description)
			assert.NotEmpty(t, item.Unit)
			assert.Equal(t, entry.definition.Unit, item.Metric.Unit)
			assert.NotEqual(t, vmetricsv1.MetricDescriptor_KIND_UNSET, item.Metric.Kind)

			res, err := s.QueryMetrics(t.Context(), &vmetricsv1.QueryMetricsRequest{
				Metric:            item.Metric,
				Component:         &vmetricsv1.ComponentSelector{Type: componentType, Name: "octelium-1"},
				TimeRange:         testMetricTimeRange(now.Add(-15*time.Minute), now),
				Step:              item.DefaultStep,
				Operation:         item.DefaultOperation,
				GroupBy:           item.DefaultGroupBy,
				Filters:           item.DefaultFilters,
				SeriesAggregation: item.DefaultSeriesAggregation,
			})
			require.NoError(t, err)
			require.Len(t, res.Series, 1)
			assert.Len(t, res.Series[0].Labels, len(item.DefaultGroupBy))
			assert.NotEmpty(t, res.Series[0].GetNumber().Points)
		})
	}
}

func TestMetricCatalogComponentSelector(t *testing.T) {
	s := &srvMetric{}

	all, err := s.ListMetricCatalog(t.Context(), nil)
	require.NoError(t, err)
	assert.Len(t, all.Items, len(getCatalogEntries()))
	assert.Equal(t, "process_goroutines", all.Items[0].Id)
	assert.NotNil(t, all.Items[0].DefaultOperation.GetGauge())

	empty, err := s.ListMetricCatalog(t.Context(), &vmetricsv1.ListMetricCatalogRequest{
		Component: &vmetricsv1.ComponentSelector{},
	})
	require.NoError(t, err)
	assert.Len(t, empty.Items, len(all.Items))

	for _, tc := range []struct {
		componentType string
		included      string
		excluded      string
	}{
		{"vigil", "access_decisions", "authorization_p95_latency"},
		{"octovigil", "authorization_p95_latency", "access_decisions"},
		{"rscserver", "resource_operations_rate", "access_decisions"},
		{"authserver", "authentication_attempts", "tunnel_running"},
		{"gwagent", "tunnel_running", "authentication_attempts"},
		{"dnsserver", "resolver_queries_rate", "tunnel_running"},
		{"collector", "process_memory", "access_decisions"},
		{"collector", "telemetry_pipeline_degraded", "log_store_records"},
		{"riskman", "risk_detections", "risk_actions_overdue"},
		{"dirsync", "directory_changes", "secret_operations"},
	} {
		res, err := s.ListMetricCatalog(t.Context(), &vmetricsv1.ListMetricCatalogRequest{
			Component: &vmetricsv1.ComponentSelector{Type: tc.componentType},
		})
		require.NoError(t, err)

		var ids []string
		for _, item := range res.Items {
			ids = append(ids, item.Id)
		}
		assert.Contains(t, ids, "process_goroutines")
		assert.Contains(t, ids, tc.included, tc.componentType)
		assert.NotContains(t, ids, tc.excluded, tc.componentType)
	}
}
