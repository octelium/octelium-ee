// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package secretman

import (
	"bytes"
	"context"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"k8s.io/client-go/util/retry"
)

const secretStoreStatusTimeout = 1 * time.Minute

func (s *server) onSecretManCreate(ctx context.Context, item *enterprisev1.SecretStore) error {
	if !isSecretStoreSyncPending(item) {
		return nil
	}

	return s.runSync(ctx, item)
}

func (s *server) onSecretManUpdate(ctx context.Context, new, old *enterprisev1.SecretStore) error {
	if !s.shouldSync(new, old) {
		return nil
	}

	return s.runSync(ctx, new)
}

func (s *server) runSync(ctx context.Context, ss *enterprisev1.SecretStore) error {
	err := s.doSync(ctx, ss)
	if err == nil {
		return nil
	}

	if ctx.Err() == context.Canceled {
		zap.L().Warn("Synchronization interrupted. It will be resumed by the next run",
			zap.Any("ss", ss), zap.Error(err))
		return err
	}

	zap.L().Warn("Could not synchronize", zap.Any("ss", ss), zap.Error(err))
	if updateErr := s.markSyncFinished(ctx, ss.Metadata.Uid, err); updateErr != nil {
		zap.L().Warn("Could not record synchronization failure",
			zap.Any("ss", ss), zap.Error(updateErr))
		return updateErr
	}

	return nil
}

func (s *server) shouldSync(new, old *enterprisev1.SecretStore) bool {
	return new.GetStatus().GetSynchronization().GetState() ==
		enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED &&
		!pbutils.IsEqual(new.GetStatus().GetSynchronization(), old.GetStatus().GetSynchronization())
}

func isSecretStoreSyncPending(ss *enterprisev1.SecretStore) bool {
	switch ss.GetStatus().GetSynchronization().GetState() {
	case enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
		enterprisev1.SecretStore_Status_Synchronization_SYNCING:
		return true
	default:
		return false
	}
}

func (s *server) doSync(ctx context.Context, new *enterprisev1.SecretStore) error {
	ss, err := s.claimSync(ctx, new.Metadata.Uid)
	if err != nil {
		return err
	}
	if ss == nil {
		zap.L().Debug("No pending synchronization", zap.String("uid", new.Metadata.Uid))
		return nil
	}

	err = s.doRotateDEKs(ctx, ss)
	addOperation(ctx, metricsee.SecretOperationSync, err)

	return err
}

func (s *server) doRotateDEKs(ctx context.Context, ss *enterprisev1.SecretStore) error {
	zap.L().Info("Starting rotating DEKs")

	store, err := s.getKEKFromSecretStore(ctx, ss)
	if err != nil {
		return err
	}
	defer store.Close()

	if err := func() error {
		s.deks.RLock()
		deks := make([]*dek, 0, len(s.deks.dekMap))
		for _, dek := range s.deks.dekMap {
			deks = append(deks, dek)
		}
		s.deks.RUnlock()

		for _, dek := range deks {
			enc, err := store.Encrypt(ctx, dek.uid, dek.key)
			if err != nil {
				return err
			}

			dec, err := store.Decrypt(ctx, dek.uid, enc)
			if err != nil {
				return err
			}
			if !bytes.Equal(dec, dek.key) {
				return errors.Errorf("Could not verify the encrypted DEK: %s", dek.uid)
			}

			if err := s.doUpdateDEK(ctx, dek.uid, enc, "", store.UID()); err != nil {
				return err
			}
		}

		return nil
	}(); err != nil {
		return err
	}

	if err := s.markSyncFinished(ctx, ss.Metadata.Uid, nil); err != nil {
		return err
	}

	zap.L().Info("Successfully rotated DEKs")

	return nil
}

func (s *server) claimSync(ctx context.Context, uid string) (*enterprisev1.SecretStore, error) {
	var ret *enterprisev1.SecretStore

	err := retry.OnError(retry.DefaultRetry, grpcerr.IsResourceChanged, func() error {
		ret = nil

		ss, err := s.octeliumC.EnterpriseC().GetSecretStore(ctx, &rmetav1.GetOptions{Uid: uid})
		if err != nil {
			return err
		}

		if !isSecretStoreSyncPending(ss) {
			return nil
		}

		ss.Status.Synchronization.State = enterprisev1.SecretStore_Status_Synchronization_SYNCING

		ret, err = s.octeliumC.EnterpriseC().UpdateSecretStore(ctx, ss)
		return err
	})
	if err != nil {
		return nil, err
	}

	return ret, nil
}

func (s *server) markSyncFinished(ctx context.Context, uid string, syncErr error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), secretStoreStatusTimeout)
	defer cancel()

	return retry.OnError(retry.DefaultRetry, grpcerr.IsResourceChanged, func() error {
		ss, err := s.octeliumC.EnterpriseC().GetSecretStore(ctx, &rmetav1.GetOptions{Uid: uid})
		if err != nil {
			return err
		}

		if ss.Status == nil {
			ss.Status = &enterprisev1.SecretStore_Status{}
		}
		if ss.Status.Synchronization == nil {
			ss.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
				CreatedAt: pbutils.Now(),
			}
		}

		sync := ss.Status.Synchronization
		sync.State = enterprisev1.SecretStore_Status_Synchronization_SUCCESS
		if syncErr != nil {
			sync.State = enterprisev1.SecretStore_Status_Synchronization_FAILED
		} else {
			ss.Status.State = enterprisev1.SecretStore_Status_OK
		}
		sync.CompletedAt = pbutils.Now()

		ss.Status.LastSynchronizations = appendSecretStoreSync(
			ss.Status.LastSynchronizations, sync)

		_, err = s.octeliumC.EnterpriseC().UpdateSecretStore(ctx, ss)
		return err
	})
}

const maxLastSecretStoreSynchronizations = 100

func appendSecretStoreSync(
	history []*enterprisev1.SecretStore_Status_Synchronization,
	rec *enterprisev1.SecretStore_Status_Synchronization,
) []*enterprisev1.SecretStore_Status_Synchronization {
	entry := &enterprisev1.SecretStore_Status_Synchronization{
		State:       rec.State,
		CreatedAt:   rec.CreatedAt,
		CompletedAt: rec.CompletedAt,
	}
	history = append([]*enterprisev1.SecretStore_Status_Synchronization{entry}, history...)
	if len(history) > maxLastSecretStoreSynchronizations {
		history = history[:maxLastSecretStoreSynchronizations]
	}
	return history
}
