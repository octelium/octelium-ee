// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package metricstore

import (
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	metadataRefreshInterval = 10 * time.Minute
	maxCachedDescriptors    = 10000
	maxCachedSeries         = 50000
	maxCachedAttributeKeys  = 20000
)

type metadataCache struct {
	mu sync.Mutex

	descriptors map[string]*cachedDescriptor
	series      map[string]*cachedSeries
	attributes  map[string]*cachedAttributeKey
}

type cachedDescriptor struct {
	record      descriptorRecord
	refreshedAt time.Time
}

type cachedSeries struct {
	sourceMasks []uint8
	refreshedAt time.Time
}

type cachedAttributeKey struct {
	valueKind   string
	sourceMask  int
	refreshedAt time.Time
}

type metadataCacheStats struct {
	descriptors int
	series      int
	attributes  int
}

func newMetadataCache() *metadataCache {
	return &metadataCache{
		descriptors: map[string]*cachedDescriptor{},
		series:      map[string]*cachedSeries{},
		attributes:  map[string]*cachedAttributeKey{},
	}
}

func (c *metadataCache) pending(batch *metricWriteBatch, now time.Time) (*metricWriteBatch, error) {
	if c == nil {
		return batch, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	ret := newMetricWriteBatch()

	for key, attr := range batch.attributes {
		cached := c.attributes[key]
		if cached != nil && cached.valueKind != attr.valueKind {
			return nil, status.Errorf(codes.InvalidArgument,
				"metric attribute %s changed value kind from %s to %s", attr.key, cached.valueKind, attr.valueKind)
		}
		if cached != nil && isMetadataFresh(cached.refreshedAt, now) && cached.sourceMask|attr.sourceMask == cached.sourceMask {
			continue
		}
		ret.attributes[key] = attr
	}

	for id, descriptor := range batch.descriptors {
		cached := c.descriptors[id]
		if cached != nil && isMetadataFresh(cached.refreshedAt, now) && descriptorRecordCovers(&cached.record, descriptor) {
			continue
		}
		ret.descriptors[id] = descriptor
	}

	for id, series := range batch.series {
		cached := c.series[id]
		if cached != nil && isMetadataFresh(cached.refreshedAt, now) && seriesSourceMasksCover(cached.sourceMasks, series.labels) {
			continue
		}
		ret.series[id] = series
	}

	return ret, nil
}

func (c *metadataCache) commit(written *metricWriteBatch, now time.Time) {
	if c == nil {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	pruneMetadata(c.attributes, maxCachedAttributeKeys, now,
		func(item *cachedAttributeKey) time.Time { return item.refreshedAt })
	pruneMetadata(c.descriptors, maxCachedDescriptors, now,
		func(item *cachedDescriptor) time.Time { return item.refreshedAt })
	pruneMetadata(c.series, maxCachedSeries, now,
		func(item *cachedSeries) time.Time { return item.refreshedAt })

	for key, attr := range written.attributes {
		if cached := c.attributes[key]; cached != nil && cached.valueKind == attr.valueKind {
			cached.sourceMask |= attr.sourceMask
			cached.refreshedAt = now
			continue
		}
		if len(c.attributes) >= maxCachedAttributeKeys {
			continue
		}
		c.attributes[key] = &cachedAttributeKey{
			valueKind:   attr.valueKind,
			sourceMask:  attr.sourceMask,
			refreshedAt: now,
		}
	}

	for id, descriptor := range written.descriptors {
		if cached := c.descriptors[id]; cached != nil {
			mergeDescriptorRecord(&cached.record, descriptor)
			cached.refreshedAt = now
			continue
		}
		if len(c.descriptors) >= maxCachedDescriptors {
			continue
		}
		c.descriptors[id] = &cachedDescriptor{
			record:      copyDescriptorRecord(descriptor),
			refreshedAt: now,
		}
	}

	for id, series := range written.series {
		if cached := c.series[id]; cached != nil && len(cached.sourceMasks) == len(series.labels) {
			for i, attr := range series.labels {
				cached.sourceMasks[i] |= uint8(attr.SourceMask)
			}
			cached.refreshedAt = now
			continue
		}
		if len(c.series) >= maxCachedSeries {
			continue
		}
		masks := make([]uint8, len(series.labels))
		for i, attr := range series.labels {
			masks[i] = uint8(attr.SourceMask)
		}
		c.series[id] = &cachedSeries{
			sourceMasks: masks,
			refreshedAt: now,
		}
	}
}

func (c *metadataCache) reset() {
	if c == nil {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.descriptors = map[string]*cachedDescriptor{}
	c.series = map[string]*cachedSeries{}
	c.attributes = map[string]*cachedAttributeKey{}
}

func (c *metadataCache) stats() metadataCacheStats {
	if c == nil {
		return metadataCacheStats{}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return metadataCacheStats{
		descriptors: len(c.descriptors),
		series:      len(c.series),
		attributes:  len(c.attributes),
	}
}

func isMetadataFresh(refreshedAt, now time.Time) bool {
	return now.Sub(refreshedAt) < metadataRefreshInterval
}

func pruneMetadata[T any](items map[string]T, limit int, now time.Time, refreshedAt func(T) time.Time) {
	if len(items) < limit {
		return
	}

	for key, item := range items {
		if !isMetadataFresh(refreshedAt(item), now) {
			delete(items, key)
		}
	}
}

func descriptorRecordCovers(cached, incoming *descriptorRecord) bool {
	if incoming.description != "" && incoming.description != cached.description {
		return false
	}

	return int32RangeCovers(cached.expMinimumScale, cached.expMaximumScale,
		incoming.expMinimumScale, incoming.expMaximumScale) &&
		float64RangeCovers(cached.expMinimumThreshold, cached.expMaximumThreshold,
			incoming.expMinimumThreshold, incoming.expMaximumThreshold)
}

func int32RangeCovers(cachedMin, cachedMax, incomingMin, incomingMax *int32) bool {
	if incomingMin != nil && (cachedMin == nil || *incomingMin < *cachedMin) {
		return false
	}
	if incomingMax != nil && (cachedMax == nil || *incomingMax > *cachedMax) {
		return false
	}
	return true
}

func float64RangeCovers(cachedMin, cachedMax, incomingMin, incomingMax *float64) bool {
	if incomingMin != nil && (cachedMin == nil || *incomingMin < *cachedMin) {
		return false
	}
	if incomingMax != nil && (cachedMax == nil || *incomingMax > *cachedMax) {
		return false
	}
	return true
}

func seriesSourceMasksCover(cached []uint8, labels []storedAttribute) bool {
	if len(cached) != len(labels) {
		return false
	}

	for i, attr := range labels {
		mask := uint8(attr.SourceMask)
		if cached[i]|mask != cached[i] {
			return false
		}
	}
	return true
}

func copyDescriptorRecord(record *descriptorRecord) descriptorRecord {
	ret := *record
	ret.explicitBounds = nil
	ret.expMinimumScale = nil
	ret.expMaximumScale = nil
	ret.expMinimumThreshold = nil
	ret.expMaximumThreshold = nil
	mergeInt32Range(&ret.expMinimumScale, &ret.expMaximumScale, record.expMinimumScale, record.expMaximumScale)
	mergeFloat64Range(&ret.expMinimumThreshold, &ret.expMaximumThreshold,
		record.expMinimumThreshold, record.expMaximumThreshold)
	return ret
}
