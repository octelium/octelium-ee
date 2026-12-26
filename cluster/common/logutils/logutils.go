// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package logutils

import (
	"context"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/components"
	"github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

const (
	collectorAddr = "octelium-collector.octelium.svc:8080"
	tstAddr       = "localhost:54321"
)

type Log interface {
	proto.Message
	GetMetadata() *metav1.LogMetadata
}

func getCollectorAddr() string {
	if ldflags.IsTest() {
		return tstAddr
	}

	return collectorAddr
}

func NewClient(ctx context.Context) (plogotlp.GRPCClient, error) {
	grpcOpts, err := octeliumc.DefaultDialOpts(ctx)
	if err != nil {
		return nil, err
	}

	conn, err := grpc.NewClient(getCollectorAddr(), grpcOpts...)
	if err != nil {
		return nil, err
	}

	return plogotlp.NewGRPCClient(conn), nil
}

func Export[T Log](ctx context.Context, client plogotlp.GRPCClient, items []T) error {
	if len(items) == 0 {
		return nil
	}

	logs := plog.NewLogs()
	resourceLogs := logs.ResourceLogs().AppendEmpty()
	setResource(resourceLogs.Resource())

	logRecords := resourceLogs.ScopeLogs().AppendEmpty().LogRecords()
	for _, item := range items {
		setLogRecord(item, logRecords.AppendEmpty())
	}

	resp, err := client.Export(ctx, plogotlp.NewExportRequestFromLogs(logs))
	if err != nil {
		return err
	}

	if rejected := resp.PartialSuccess().RejectedLogRecords(); rejected > 0 {
		zap.L().Warn("The Collector rejected some of the logs",
			zap.Int64("rejected", rejected), zap.String("message", resp.PartialSuccess().ErrorMessage()))
	}

	return nil
}

func setResource(res pcommon.Resource) {
	attrs := res.Attributes()
	attrs.PutStr("service.name", "octelium")
	attrs.PutStr("service.version", "1.0.0")
	attrs.PutStr("octelium.component.type", components.MyComponentType())
	attrs.PutStr("octelium.component.uid", components.MyComponentUID())
	attrs.PutStr("octelium.component.namespace", components.MyComponentNamespace())
	attrs.PutStr("octelium.component.version", ldflags.GetVersion())
	attrs.PutStr("octelium.region.name", vutils.GetMyRegionName())
}

func setLogRecord(item Log, record plog.LogRecord) {
	createdAt := pcommon.NewTimestampFromTime(item.GetMetadata().GetCreatedAt().AsTime())
	severity := getSeverity(item)

	record.SetTimestamp(createdAt)
	record.SetObservedTimestamp(createdAt)
	record.SetSeverityNumber(severity)
	record.SetSeverityText(severity.String())
	record.Body().SetEmptyMap().FromRaw(pbutils.MustConvertToMap(item))
}

func getSeverity(item Log) plog.SeverityNumber {
	if lg, ok := item.(*enterprisev1.AuthenticationLog); ok &&
		lg.GetEntry().GetStatus() == enterprisev1.AuthenticationLog_Entry_FAILURE {
		return plog.SeverityNumberWarn
	}

	return plog.SeverityNumberInfo
}
