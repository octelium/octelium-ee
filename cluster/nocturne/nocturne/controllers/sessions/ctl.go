// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package sessioncontroller

import (
	"context"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/logutils"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
)

const (
	exportTimeout    = 10 * time.Second
	exportMinBackoff = 500 * time.Millisecond
	exportMaxBackoff = 15 * time.Second
)

type Controller struct {
	octeliumC octeliumc.ClientInterface
	client    plogotlp.GRPCClient
}

func NewController(
	ctx context.Context,
	octeliumC octeliumc.ClientInterface,
) (*Controller, error) {

	client, err := logutils.NewClient(ctx)
	if err != nil {
		return nil, err
	}

	return &Controller{
		octeliumC: octeliumC,
		client:    client,
	}, nil
}

func (c *Controller) OnAdd(ctx context.Context, sess *corev1.Session) error {

	if time.Now().After(sess.Metadata.CreatedAt.AsTime().Add(1*time.Minute)) || sess.Metadata.UpdatedAt != nil {
		return nil
	}

	return c.doAuthenticationLog(ctx, sess)
}

func (c *Controller) OnUpdate(ctx context.Context, new, old *corev1.Session) error {
	if pbutils.IsEqual(getLatestAuthentication(new), getLatestAuthentication(old)) {
		return nil
	}

	return c.doAuthenticationLog(ctx, new)
}

func (c *Controller) OnDelete(ctx context.Context, sess *corev1.Session) error {

	return nil
}

func getLatestAuthentication(sess *corev1.Session) *corev1.Session_Status_Authentication {
	ret := sess.Status.Authentication

	for _, auth := range sess.Status.LastAuthentications {
		if auth.GetSetAt().AsTime().After(ret.GetSetAt().AsTime()) {
			ret = auth
		}
	}

	return ret
}

func (c *Controller) doAuthenticationLog(ctx context.Context, sess *corev1.Session) error {
	auth := getLatestAuthentication(sess)
	lg := &enterprisev1.AuthenticationLog{
		ApiVersion: uenterprisev1.APIVersion,
		Kind:       uenterprisev1.KindAuthenticationLog,
		Metadata: &metav1.LogMetadata{
			Id:        vutils.GenerateLogID(),
			CreatedAt: auth.SetAt,
		},
		Entry: &enterprisev1.AuthenticationLog_Entry{
			SessionRef:     umetav1.GetObjectReference(sess),
			UserRef:        sess.Status.UserRef,
			DeviceRef:      sess.Status.DeviceRef,
			Authentication: auth,
			AuthenticationIndex: func() uint32 {
				if sess.Status.TotalAuthentications < 1 {
					return 0
				}
				return sess.Status.TotalAuthentications - 1
			}(),
			Status: enterprisev1.AuthenticationLog_Entry_SUCCESS,
		},
	}

	// zap.L().Debug("Created authenticationLog", zap.Any("log", lg))

	return c.exportLogsWithRetry(ctx, []*enterprisev1.AuthenticationLog{lg})
}

func (c *Controller) exportLogsWithRetry(ctx context.Context, items []*enterprisev1.AuthenticationLog) error {
	backoff := exportMinBackoff

	for {
		err := c.exportLogs(ctx, items)
		if err == nil {
			return nil
		}

		zap.L().Warn("Could not export the AuthenticationLogs. Trying again...",
			zap.Duration("backoff", backoff), zap.Error(err))

		select {
		case <-ctx.Done():
			return err
		case <-time.After(backoff):
		}

		backoff = min(backoff*2, exportMaxBackoff)
	}
}

func (c *Controller) exportLogs(ctx context.Context, items []*enterprisev1.AuthenticationLog) error {
	ctx, cancel := context.WithTimeout(ctx, exportTimeout)
	defer cancel()

	if err := logutils.Export(ctx, c.client, items); err != nil {
		addExportFailure(ctx, metricsee.AuthenticationExportFailureReasonExport)
		return err
	}

	return nil
}

func addExportFailure(ctx context.Context, reason string) {
	metricsee.AuthenticationEventExportFailures.Add(ctx, 1, metrics.AttrReason.String(reason))
}
