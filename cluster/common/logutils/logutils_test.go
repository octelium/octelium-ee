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
	"testing"
	"time"

	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/components"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"google.golang.org/grpc"
)

type fakeClient struct {
	plogotlp.GRPCClient
	err      error
	rejected int64
	reqs     []plog.Logs
}

func (c *fakeClient) Export(ctx context.Context, req plogotlp.ExportRequest,
	opts ...grpc.CallOption) (plogotlp.ExportResponse, error) {
	resp := plogotlp.NewExportResponse()
	resp.PartialSuccess().SetRejectedLogRecords(c.rejected)
	c.reqs = append(c.reqs, req.Logs())
	return resp, c.err
}

func TestExport(t *testing.T) {
	createdAt := time.Now().UTC().Truncate(time.Millisecond)
	newMetadata := func() *metav1.LogMetadata {
		return &metav1.LogMetadata{
			Id:        vutils.GenerateLogID(),
			CreatedAt: pbutils.Timestamp(createdAt),
		}
	}

	client := &fakeClient{}
	require.NoError(t, Export(t.Context(), client, []*enterprisev1.AuditLog{}))
	assert.Empty(t, client.reqs)

	auditLog := &enterprisev1.AuditLog{
		ApiVersion: uenterprisev1.APIVersion,
		Kind:       uenterprisev1.KindAuditLog,
		Metadata:   newMetadata(),
		Entry:      &enterprisev1.AuditLog_Entry{Operation: "test-operation", ChangedPaths: []string{"spec.type"}},
	}
	require.NoError(t, Export(t.Context(), client, []*enterprisev1.AuditLog{auditLog}))

	authLogs := []*enterprisev1.AuthenticationLog{
		{
			Kind:     uenterprisev1.KindAuthenticationLog,
			Metadata: newMetadata(),
			Entry:    &enterprisev1.AuthenticationLog_Entry{Status: enterprisev1.AuthenticationLog_Entry_SUCCESS},
		},
		{
			Kind:     uenterprisev1.KindAuthenticationLog,
			Metadata: newMetadata(),
			Entry:    &enterprisev1.AuthenticationLog_Entry{Status: enterprisev1.AuthenticationLog_Entry_FAILURE},
		},
	}
	require.NoError(t, Export(t.Context(), client, authLogs))
	require.Len(t, client.reqs, 2)

	attrs := client.reqs[0].ResourceLogs().At(0).Resource().Attributes().AsRaw()
	assert.Equal(t, "octelium", attrs["service.name"])
	assert.Equal(t, components.MyComponentType(), attrs["octelium.component.type"])
	assert.Equal(t, vutils.GetMyRegionName(), attrs["octelium.region.name"])

	records := client.reqs[0].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	require.Equal(t, 1, records.Len())
	assert.Equal(t, createdAt, records.At(0).Timestamp().AsTime())
	assert.Equal(t, createdAt, records.At(0).ObservedTimestamp().AsTime())
	assert.Equal(t, plog.SeverityNumberInfo, records.At(0).SeverityNumber())
	assert.Equal(t, plog.SeverityNumberInfo.String(), records.At(0).SeverityText())

	decoded := &enterprisev1.AuditLog{}
	require.NoError(t, pbutils.UnmarshalFromMap(records.At(0).Body().Map().AsRaw(), decoded))
	assert.True(t, pbutils.IsEqual(auditLog, decoded))

	records = client.reqs[1].ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	require.Equal(t, 2, records.Len())
	assert.Equal(t, plog.SeverityNumberInfo, records.At(0).SeverityNumber())
	assert.Equal(t, plog.SeverityNumberWarn, records.At(1).SeverityNumber())
	assert.Equal(t, plog.SeverityNumberWarn.String(), records.At(1).SeverityText())
}

func TestExportErrors(t *testing.T) {
	items := []*enterprisev1.AuditLog{{Metadata: &metav1.LogMetadata{CreatedAt: pbutils.Now()}}}

	client := &fakeClient{err: errors.New("The Collector is not available")}
	assert.ErrorIs(t, Export(t.Context(), client, items), client.err)

	client = &fakeClient{rejected: 1}
	assert.NoError(t, Export(t.Context(), client, items))
}

func TestNewClient(t *testing.T) {
	assert.Equal(t, "octelium-collector.octelium.svc:8080", collectorAddr)

	client, err := NewClient(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, client)
}
