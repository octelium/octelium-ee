// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package apiserver

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/stretchr/testify/assert"
)

func getMockMetricGenerator(at time.Time) *mockMetricGenerator {
	var svcList []*corev1.Service
	for mode := range corev1.Service_Spec_Mode_name {
		if mode == 0 {
			continue
		}
		for i := range 3 {
			svcList = append(svcList, &corev1.Service{
				Metadata: &metav1.Metadata{
					Name: fmt.Sprintf("svc-%d-%d.default", mode, i),
				},
				Spec: &corev1.Service_Spec{
					Mode: corev1.Service_Spec_Mode(mode),
				},
				Status: &corev1.Service_Status{
					NamespaceRef: &metav1.ObjectReference{
						Name: "default",
					},
				},
			})
		}
	}

	g := &mockMetricGenerator{
		lastAt: at,
	}
	g.addComponents(svcList)

	return g
}

func TestMockMetricsMatchTheirDefinitions(t *testing.T) {
	g := getMockMetricGenerator(time.Now().UTC())

	outcomes := []string{
		metrics.OutcomeSuccess, metrics.OutcomeRejected, metrics.OutcomeFailure, metrics.OutcomeCancelled,
	}

	for _, c := range g.components {
		seen := map[string]bool{}
		for _, series := range c.series {
			key := series.def.Name
			for _, attr := range series.attrs {
				assert.True(t, slices.Contains(series.def.Attributes, attr.Key), "%s: %s", series.def.Name, attr.Key)
				key = fmt.Sprintf("%s %s=%s", key, attr.Key, attr.Value.Emit())

				switch attr.Key {
				case metrics.AttrOutcome:
					assert.Contains(t, outcomes, attr.Value.AsString(), series.def.Name)
				case metrics.AttrAuthenticationType:
					_, ok := corev1.Session_Status_Authentication_Info_Type_value[attr.Value.AsString()]
					assert.True(t, ok, attr.Value.AsString())
				}
			}
			assert.False(t, seen[key], "%s: %s", c.typ, key)
			seen[key] = true
		}
	}
}

func TestMockMetricsGenerate(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	g := getMockMetricGenerator(start)

	times := []time.Time{start.Add(time.Minute), start.Add(2 * time.Minute)}
	for _, c := range g.components {
		data := c.generate(start, times)

		assert.Equal(t, 1, data.ResourceMetrics().Len())
		rm := data.ResourceMetrics().At(0)
		uid, ok := rm.Resource().Attributes().Get("service.instance.id")
		assert.True(t, ok)
		assert.Equal(t, c.uid, uid.Str())

		names := map[string]int{}
		for i := range rm.ScopeMetrics().At(0).Metrics().Len() {
			names[rm.ScopeMetrics().At(0).Metrics().At(i).Name()]++
		}
		for _, series := range c.series {
			if series.def.Kind == metrics.KindGauge {
				assert.NotZero(t, names[series.def.Name], series.def.Name)
			}
		}
	}
}

func TestConsoleMetricsAreDefined(t *testing.T) {
	content, err := os.ReadFile("../../console/console/web/package/src/components/Metrics/metrics.ts")
	assert.Nil(t, err)

	kinds := map[string]metrics.Kind{}
	for _, def := range metrics.ListDefinitions() {
		kinds[def.Name] = def.Kind
	}

	consoleKinds := map[string]metrics.Kind{
		"counter":         metrics.KindCounter,
		"serviceCounter":  metrics.KindCounter,
		"gauge":           metrics.KindGauge,
		"serviceGauge":    metrics.KindGauge,
		"upDown":          metrics.KindUpDownCounter,
		"serviceUpDown":   metrics.KindUpDownCounter,
		"duration":        metrics.KindHistogram,
		"serviceDuration": metrics.KindHistogram,
	}

	matches := regexp.MustCompile(`: (\w+)\(\s*"([a-z0-9_.]+)",?\s*\)`).FindAllStringSubmatch(string(content), -1)
	assert.Greater(t, len(matches), 50)
	for _, match := range matches {
		kind, ok := consoleKinds[match[1]]
		assert.True(t, ok, match[1])
		definedKind, ok := kinds[match[2]]
		assert.True(t, ok, match[2])
		assert.Equal(t, definedKind, kind, match[2])
	}
}
