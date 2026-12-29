// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeltaExplicitHistogramPoint(t *testing.T) {
	now := time.Now().UTC()
	start := now.Add(-time.Hour)
	previous := explicitHistogramRawPoint{
		timestamp:      now.Add(-time.Minute),
		startTimestamp: &start,
		count:          10,
		hasSum:         true,
		sum:            50,
		bucketCounts:   []uint64{3, 4, 3},
	}
	current := explicitHistogramRawPoint{
		timestamp:      now,
		startTimestamp: &start,
		count:          20,
		hasSum:         true,
		sum:            120,
		bucketCounts:   []uint64{5, 8, 7},
	}

	delta := deltaExplicitHistogramPoint(previous, current)
	assert.Equal(t, uint64(10), delta.count)
	assert.Equal(t, float64(70), delta.sum)
	assert.Equal(t, []uint64{2, 4, 4}, delta.bucketCounts)
	assert.Nil(t, delta.min)
	assert.Nil(t, delta.max)
}

func TestDeltaExplicitHistogramResetIsAtomic(t *testing.T) {
	previous := explicitHistogramRawPoint{count: 20, bucketCounts: []uint64{5, 10, 5}}
	current := explicitHistogramRawPoint{count: 4, bucketCounts: []uint64{1, 2, 1}}

	delta := deltaExplicitHistogramPoint(previous, current)
	assert.Equal(t, current.count, delta.count)
	assert.Equal(t, current.bucketCounts, delta.bucketCounts)
}

func TestExplicitHistogramQuantile(t *testing.T) {
	value, isLowerBound, ok := explicitHistogramQuantile(0.5, []float64{10, 100}, []uint64{5, 3, 2}, 10)
	assert.True(t, ok)
	assert.False(t, isLowerBound)
	assert.Equal(t, float64(10), value)

	value, isLowerBound, ok = explicitHistogramQuantile(0.8, []float64{10, 100}, []uint64{5, 3, 2}, 10)
	assert.True(t, ok)
	assert.False(t, isLowerBound)
	assert.Equal(t, float64(100), value)

	value, isLowerBound, ok = explicitHistogramQuantile(0.95, []float64{10, 100}, []uint64{5, 3, 2}, 10)
	assert.True(t, ok)
	assert.True(t, isLowerBound)
	assert.Equal(t, float64(100), value)
}

func TestDeltaExponentialHistogramResetOnScaleChange(t *testing.T) {
	previous := exponentialHistogramRawPoint{
		count:    10,
		scale:    2,
		positive: map[int32]uint64{0: 10},
		negative: map[int32]uint64{},
	}
	current := exponentialHistogramRawPoint{
		count:    4,
		scale:    1,
		positive: map[int32]uint64{0: 4},
		negative: map[int32]uint64{},
	}

	delta := deltaExponentialHistogramPoint(previous, current)
	assert.Equal(t, current.count, delta.count)
	assert.Equal(t, current.scale, delta.scale)
	assert.Equal(t, current.positive, delta.positive)
}

func TestExplicitHistogramQuantileBoundaryBuckets(t *testing.T) {
	for _, tc := range []struct{ quantile, want float64 }{{0, 10}, {0.5, 10}, {1, 100}} {
		value, _, ok := explicitHistogramQuantile(tc.quantile, []float64{10, 100}, []uint64{1, 0, 1}, 2)
		assert.True(t, ok)
		assert.Equal(t, tc.want, value)
	}
	_, _, ok := explicitHistogramQuantile(0.5, []float64{1}, []uint64{0, 0}, 0)
	assert.False(t, ok)
	_, _, ok = explicitHistogramQuantile(0.5, []float64{1}, []uint64{1}, 1)
	assert.False(t, ok)
	buckets := cumulativeExplicitBuckets([]float64{1, 2}, []uint64{1, 2, 3})
	require.Len(t, buckets, 3)
	assert.EqualValues(t, 6, buckets[2].Count)
	assert.True(t, buckets[2].IsInf)
	assert.Nil(t, cumulativeExplicitBuckets([]float64{1}, []uint64{math.MaxUint64, 1}))
}

func TestExplicitHistogramRestartDoesNotSubtractPreviousProcess(t *testing.T) {
	start := time.Now().UTC().Add(-time.Hour)
	restarted := start.Add(time.Minute)
	minimum, maximum := float64(1), float64(20)
	previous := explicitHistogramRawPoint{startTimestamp: &start, count: 10, hasSum: true, sum: 50, bucketCounts: []uint64{3, 7}}
	current := explicitHistogramRawPoint{startTimestamp: &restarted, count: 20, hasSum: true, sum: 120, bucketCounts: []uint64{8, 12}, min: &minimum, max: &maximum}
	for _, from := range []*time.Time{&restarted, nil} {
		current.startTimestamp = from
		delta := deltaExplicitHistogramPoint(previous, current)
		assert.EqualValues(t, 20, delta.count)
		assert.Equal(t, []uint64{8, 12}, delta.bucketCounts)
		assert.Equal(t, float64(120), delta.sum)
		assert.True(t, delta.hasSum)
		assert.Nil(t, delta.min)
		assert.Nil(t, delta.max)
	}
	current.startTimestamp = &start
	current.bucketCounts = []uint64{2, 18}
	delta := deltaExplicitHistogramPoint(previous, current)
	assert.EqualValues(t, 20, delta.count)
	assert.Equal(t, []uint64{2, 18}, delta.bucketCounts)
	assert.Equal(t, []uint64{3, 7}, previous.bucketCounts)
}

func TestExponentialHistogramDeltaKeepsNegativeAndZeroBuckets(t *testing.T) {
	previous := exponentialHistogramRawPoint{count: 10, zeroCount: 2, scale: 2, hasSum: true, sum: -5,
		positive: map[int32]uint64{1: 3}, negative: map[int32]uint64{-2: 5}}
	current := exponentialHistogramRawPoint{count: 18, zeroCount: 4, scale: 2, hasSum: true, sum: -12,
		positive: map[int32]uint64{1: 3, 2: 2}, negative: map[int32]uint64{-2: 9}}
	delta := deltaExponentialHistogramPoint(previous, current)
	assert.EqualValues(t, 8, delta.count)
	assert.EqualValues(t, 2, delta.zeroCount)
	assert.Equal(t, map[int32]uint64{2: 2}, delta.positive)
	assert.Equal(t, map[int32]uint64{-2: 4}, delta.negative)
	assert.Equal(t, float64(-7), delta.sum)
	delta.positive[2] = 99
	delta.negative[-2] = 99
	assert.EqualValues(t, 2, current.positive[2])
	assert.EqualValues(t, 9, current.negative[-2])
	current.hasSum = false
	delta = deltaExponentialHistogramPoint(previous, current)
	assert.False(t, delta.hasSum)
	assert.Zero(t, delta.sum)
	current.negative = map[int32]uint64{-2: 4}
	delta = deltaExponentialHistogramPoint(previous, current)
	assert.EqualValues(t, current.count, delta.count)
	assert.Equal(t, current.positive, delta.positive)
	assert.Equal(t, current.negative, delta.negative)
}
