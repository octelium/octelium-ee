// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package ovutils

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"go.uber.org/zap"
)

const (
	storageHistoryHighRatio   = 0.7
	storageHistoryTargetRatio = 0.65
	storageFullHighRatio      = 0.9
	storageFullTargetRatio    = 0.8
	storageSharedReserveRatio = 0.05

	storageTrimMinRatio = 0.05
	storageTrimMaxRatio = 0.5
	storageTrimMinRows  = 122880
	storageTrimMaxSteps = 6
)

type StorageTrim struct {
	Bytes  uint64
	IsFull bool
}

func (u *StorageUsage) GetTrim() *StorageTrim {
	ratio := u.UsedRatio()
	if u.DataBytes() == 0 || ratio < storageHistoryHighRatio {
		return nil
	}

	ret := &StorageTrim{
		IsFull: ratio >= storageFullHighRatio,
	}

	if u.IsShared() {
		reserve := uint64(float64(u.DataBytes()) * storageSharedReserveRatio)
		if u.ReusableBytes >= reserve {
			return nil
		}
		ret.Bytes = reserve - u.ReusableBytes
		return ret
	}

	target := storageHistoryTargetRatio
	if ret.IsFull {
		target = storageFullTargetRatio
	}
	ret.Bytes = uint64(u.UsedBytes()) - uint64(float64(u.TotalBytes)*target)

	return ret
}

func ReadStorageTrimCutoff(ctx context.Context, db *sql.DB,
	column string, tables []string, ratio float64, cutoff any) (bool, error) {
	queries := make([]string, 0, len(tables))
	for _, table := range tables {
		queries = append(queries, fmt.Sprintf(`SELECT %s FROM %s`, column, table))
	}
	source := strings.Join(queries, " UNION ALL ")

	var count int64
	if err := db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(%s) FROM (%s)`, column, source)).Scan(&count); err != nil {
		return false, err
	}

	if count < 2*storageTrimMinRows {
		return false, nil
	}

	ratio = max(ratio, float64(storageTrimMinRows)/float64(count))
	if err := db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT approx_quantile(%s, %f) FROM (%s)`, column, ratio, source)).Scan(cutoff); err != nil {
		return false, err
	}

	return true, nil
}

type TrimStorageOpts struct {
	ReadUsage  func(ctx context.Context) (*StorageUsage, error)
	Trim       func(ctx context.Context, ratio float64, isFull bool) (int64, error)
	Checkpoint func(ctx context.Context) error
}

func TrimStorage(ctx context.Context, o *TrimStorageOpts) (int64, error) {
	usage, err := o.ReadUsage(ctx)
	if err != nil {
		return 0, err
	}

	trim := usage.GetTrim()
	if trim == nil {
		return 0, nil
	}

	initialBytes := usage.DataBytes()
	freedBytes := uint64(0)
	total := int64(0)

	for range storageTrimMaxSteps {
		ratio := float64(trim.Bytes-freedBytes) / float64(max(usage.DataBytes(), 1))
		ratio = min(max(ratio, storageTrimMinRatio), storageTrimMaxRatio)

		deleted, err := o.Trim(ctx, ratio, trim.IsFull)
		if err != nil {
			return total, err
		}
		if deleted == 0 {
			break
		}
		total += deleted

		if err := o.Checkpoint(ctx); err != nil {
			return total, err
		}

		usage, err = o.ReadUsage(ctx)
		if err != nil {
			return total, err
		}

		previousBytes := freedBytes
		freedBytes = initialBytes - min(usage.DataBytes(), initialBytes)
		if freedBytes >= trim.Bytes || freedBytes <= previousBytes {
			break
		}
	}

	switch {
	case total > 0:
		zap.L().Info("Trimmed the oldest stored records", append([]zap.Field{
			zap.Int64("deletedRecords", total),
			zap.Uint64("freedBytes", freedBytes),
			zap.Uint64("storageDatabaseBytes", usage.DatabaseBytes),
			zap.Bool("isFull", trim.IsFull),
		}, usage.ZapFields()...)...)
	case trim.IsFull:
		zap.L().Warn("The storage is nearly full and there are no stored records to trim", usage.ZapFields()...)
	}

	return total, nil
}
