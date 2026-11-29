// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/visibilityv1/vmetricsv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDescriptorIDIdentityFields(t *testing.T) {
	base := &descriptorRecord{
		name:            "req.duration",
		kind:            vmetricsv1.MetricDescriptor_HISTOGRAM,
		numberValueType: vmetricsv1.MetricDescriptor_DOUBLE,
		unit:            "ms",
		temporality:     vmetricsv1.MetricDescriptor_DELTA,
		scopeName:       "octelium",
		scopeVersion:    "1.0.0",
		scopeSchemaURL:  "https://opentelemetry.io/schemas/1.30.0",
		explicitBounds:  []float64{10, 100, 1000},
	}

	id := descriptorID(base)
	base.description = "Changed description"
	assert.Equal(t, id, descriptorID(base))

	base.explicitBounds = []float64{10, 100, 500}
	assert.NotEqual(t, id, descriptorID(base))
}

func TestAttributesFromMapsPrecedence(t *testing.T) {
	resource := pcommon.NewMap()
	resource.PutStr("shared", "resource")
	resource.PutStr("resource-only", "value")

	scope := pcommon.NewMap()
	scope.PutStr("shared", "scope")
	scope.PutInt("scope-only", 10)

	point := pcommon.NewMap()
	point.PutStr("shared", "point")
	point.PutBool("point-only", true)

	attributes, err := attributesFromMaps(resource, scope, point)
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, attributes, 4)

	shared := findStoredAttribute(attributes, "shared")
	assert.NotNil(t, shared)
	assert.Equal(t, "point", shared.StringValue)
	assert.Equal(t, attributeSourceResource|attributeSourceScope|attributeSourceDataPoint, shared.SourceMask)
}

func TestMetricWriteBatchDeduplicatesPoints(t *testing.T) {
	now := normalizeMetricTime(time.Now())
	seriesID := "series"
	pointID := pointID("NUMBER", seriesID, now, nil)

	batch := newMetricWriteBatch()
	batch.numberPoints = []numberPointRecord{
		{pointID: pointID, seriesID: seriesID, timestamp: now, ingestedAt: now},
		{pointID: pointID, seriesID: seriesID, timestamp: now, ingestedAt: now.Add(time.Second)},
	}
	batch.normalize()

	assert.Len(t, batch.numberPoints, 1)
	assert.Equal(t, now, batch.numberPoints[0].ingestedAt)
}

func TestDuckDBTimeNormalization(t *testing.T) {
	value := time.Date(2026, time.July, 30, 12, 0, 0, 123456789, time.FixedZone("test", 2*60*60))

	ret := normalizeMetricTime(value)
	assert.Equal(t, time.UTC, ret.Location())
	assert.Equal(t, 123456789, ret.Nanosecond())
	assert.Equal(t, value.UnixNano(), ret.UnixNano())
}

func TestSeriesAndPointIDsAreStable(t *testing.T) {
	resource := pcommon.NewMap()
	resource.PutStr("octelium.component.type", "vigil")
	resource.PutStr("octelium.component.uid", "octelium-vigil-1")
	resource.PutStr("long", strings.Repeat("x", 300))
	scope := pcommon.NewMap()
	scope.PutBool("scoped", true)
	point := pcommon.NewMap()
	point.PutInt("attempt", 2)
	point.PutDouble("ratio", 0.5)
	point.PutStr("octelium.component.uid", "override")

	labels, err := attributesFromMaps(resource, scope, point)
	require.NoError(t, err)

	var expected bytes.Buffer
	for _, attr := range labels {
		for _, val := range []string{attr.Key, attr.Kind, attr.canonicalValue()} {
			require.NoError(t, binary.Write(&expected, binary.BigEndian, uint32(len(val))))
			expected.WriteString(val)
		}
	}
	key := storedAttributesKey(labels)
	assert.Equal(t, expected.String(), key)

	id := seriesID("v1:sha256:descriptor", key)
	assert.Equal(t, "v1:sha256:2fc7cbe210c12bc73bfa4974583f106892bec81ba4432553693db0ca91723572", id)

	at := time.Unix(1764000000, 123).UTC()
	assert.Equal(t, "v1:sha256:90ca98446b9bd3a034713cdb78b1664daac5b32e9c8d16ae4e7d80339fda3b5d",
		pointID("NUMBER", id, at, &at))
}

func TestStoredAttributesJSONSizeBound(t *testing.T) {
	for _, attrs := range [][]storedAttribute{
		nil,
		{{Key: "state", Kind: "STRING", StringValue: "ok", SourceMask: attributeSourceDataPoint}},
		{{Key: strings.Repeat("<", maxAttributeKeyBytes), Kind: "STRING",
			StringValue: strings.Repeat("\x01", maxAttributeValueBytes/4), SourceMask: 7}},
		{{Key: "invalid", Kind: "STRING", StringValue: strings.Repeat("\xff", 64), SourceMask: 7}},
		{{Key: "\u2028", Kind: "STRING", StringValue: strings.Repeat("\u2029&", 32), SourceMask: 7}},
		{
			{Key: "int", Kind: "INT64", IntValue: new(int64(math.MinInt64)), SourceMask: 7},
			{Key: "double", Kind: "DOUBLE", DoubleValue: new(-math.MaxFloat64), SourceMask: 7},
			{Key: "small", Kind: "DOUBLE", DoubleValue: new(-math.SmallestNonzeroFloat64), SourceMask: 7},
			{Key: "bool", Kind: "BOOL", BoolValue: new(false), SourceMask: 7},
		},
		{{Key: "all", Kind: "STRING", StringValue: "\"", BoolValue: new(true),
			IntValue: new(int64(math.MinInt64)), DoubleValue: new(-math.MaxFloat64), SourceMask: 7}},
	} {
		labelsJSON, err := storedAttributesJSON(attrs)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(labelsJSON), storedAttributesJSONSizeBound(attrs), labelsJSON)
	}
}

func TestSeriesLabelsSizeLimit(t *testing.T) {
	newMetrics := func(attributes, valueBytes int) pmetric.Metrics {
		metrics := pmetric.NewMetrics()
		metric := metrics.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
		metric.SetName("test")
		point := metric.SetEmptyGauge().DataPoints().AppendEmpty()
		point.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
		point.SetIntValue(1)
		for i := 0; i < attributes; i++ {
			point.Attributes().PutStr(strings.Repeat(string(rune('a'+i)), 8), strings.Repeat("v", valueBytes))
		}
		return metrics
	}

	_, err := buildMetricWriteBatch(newMetrics(20, maxAttributeValueBytes))
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, err.Error(), "metric series labels are too large")

	batch, err := buildMetricWriteBatch(newMetrics(12, 1000))
	require.NoError(t, err)
	require.Len(t, batch.series, 1)
	for _, series := range batch.series {
		assert.Greater(t, storedAttributesJSONSizeBound(series.labels), maxSeriesLabelsBytes)
		assert.NotEmpty(t, series.labelsJSON)
		labelsJSON, err := series.storedLabelsJSON()
		require.NoError(t, err)
		assert.Equal(t, series.labelsJSON, labelsJSON)
	}

	batch, err = buildMetricWriteBatch(newMetrics(4, 10))
	require.NoError(t, err)
	for _, series := range batch.series {
		assert.Empty(t, series.labelsJSON)
		labelsJSON, err := series.storedLabelsJSON()
		require.NoError(t, err)
		expected, err := storedAttributesJSON(series.labels)
		require.NoError(t, err)
		assert.Equal(t, expected, labelsJSON)
	}
}
