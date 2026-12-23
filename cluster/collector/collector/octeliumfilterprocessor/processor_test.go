// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package octeliumfilterprocessor

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/processor/processortest"
	"google.golang.org/protobuf/proto"
)

const idAttribute = "id"

func newRef(name string) *metav1.ObjectReference {
	return &metav1.ObjectReference{Name: name}
}

func newAccessLog(user, service, namespace string, mode corev1.Service_Spec_Mode) *corev1.AccessLog {
	return &corev1.AccessLog{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindAccessLog,
		Metadata:   &metav1.LogMetadata{CreatedAt: pbutils.Now()},
		Entry: &corev1.AccessLog_Entry{
			Common: &corev1.AccessLog_Entry_Common{
				Mode:         mode,
				Status:       corev1.AccessLog_Entry_Common_ALLOWED,
				UserRef:      newRef(user),
				DeviceRef:    newRef("device-" + user),
				SessionRef:   newRef("session-" + user),
				ServiceRef:   newRef(service),
				NamespaceRef: newRef(namespace),
			},
			Info: &corev1.AccessLog_Entry_Info{
				Type: &corev1.AccessLog_Entry_Info_Http{
					Http: &corev1.AccessLog_Entry_Info_HTTP{
						Request:  &corev1.AccessLog_Entry_Info_HTTP_Request{Path: "/v1/orders"},
						Response: &corev1.AccessLog_Entry_Info_HTTP_Response{Code: 503},
					},
				},
			},
		},
	}
}

func addLogRecord(t testing.TB, logs plog.LogRecordSlice, id string, in proto.Message) {
	t.Helper()

	inMap, err := pbutils.ConvertToMap(in)
	require.NoError(t, err)

	lr := logs.AppendEmpty()
	lr.Attributes().PutStr(idAttribute, id)
	require.NoError(t, lr.Body().SetEmptyMap().FromRaw(inMap))
}

func addJSONLogRecord(t testing.TB, logs plog.LogRecordSlice, id string, in proto.Message) {
	t.Helper()

	inJSON, err := pbutils.MarshalJSON(in, false)
	require.NoError(t, err)

	lr := logs.AppendEmpty()
	lr.Attributes().PutStr(idAttribute, id)
	lr.Body().SetStr(string(inJSON))
}

func newTestLogs(t testing.TB) plog.Logs {
	t.Helper()

	ret := plog.NewLogs()
	vigil := ret.ResourceLogs().AppendEmpty().ScopeLogs()

	access := vigil.AppendEmpty().LogRecords()
	addLogRecord(t, access, "access-http",
		newAccessLog("alice", "api.default", "default", corev1.Service_Spec_HTTP))
	addLogRecord(t, access, "access-ssh",
		newAccessLog("bob", "vm.production", "production", corev1.Service_Spec_SSH))

	component := vigil.AppendEmpty().LogRecords()
	addJSONLogRecord(t, component, "component-error", &corev1.ComponentLog{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindComponentLog,
		Entry:      &corev1.ComponentLog_Entry{Level: corev1.ComponentLog_Entry_ERROR, Message: "Could not dial"},
	})
	addJSONLogRecord(t, component, "component-debug", &corev1.ComponentLog{
		ApiVersion: ucorev1.APIVersion,
		Kind:       ucorev1.KindComponentLog,
		Entry:      &corev1.ComponentLog_Entry{Level: corev1.ComponentLog_Entry_DEBUG, Message: "Dialing"},
	})

	cluster := ret.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	addLogRecord(t, cluster, "audit", &enterprisev1.AuditLog{
		ApiVersion: uenterprisev1.APIVersion,
		Kind:       uenterprisev1.KindAuditLog,
		Entry:      &enterprisev1.AuditLog_Entry{UserRef: newRef("alice"), Method: "DeleteService"},
	})
	addLogRecord(t, cluster, "authentication", &enterprisev1.AuthenticationLog{
		ApiVersion: uenterprisev1.APIVersion,
		Kind:       uenterprisev1.KindAuthenticationLog,
		Entry: &enterprisev1.AuthenticationLog_Entry{
			UserRef: newRef("bob"),
			Status:  enterprisev1.AuthenticationLog_Entry_FAILURE,
		},
	})

	return ret
}

var allLogIDs = []string{
	"access-http", "access-ssh", "component-error", "component-debug", "audit", "authentication",
}

func getLogIDs(items ...plog.Logs) []string {
	var ret []string
	for _, ld := range items {
		for _, rl := range ld.ResourceLogs().All() {
			for _, sl := range rl.ScopeLogs().All() {
				for _, lr := range sl.LogRecords().All() {
					id, _ := lr.Attributes().Get(idAttribute)
					ret = append(ret, id.Str())
				}
			}
		}
	}
	return ret
}

func matchCondition(exp string) *corev1.Condition {
	return &corev1.Condition{Type: &corev1.Condition_Match{Match: exp}}
}

func notCondition(exp string) *corev1.Condition {
	return &corev1.Condition{Type: &corev1.Condition_Not{Not: exp}}
}

func anyCondition(of ...*corev1.Condition) *corev1.Condition {
	return &corev1.Condition{Type: &corev1.Condition_Any_{Any: &corev1.Condition_Any{Of: of}}}
}

func allCondition(of ...*corev1.Condition) *corev1.Condition {
	return &corev1.Condition{Type: &corev1.Condition_All_{All: &corev1.Condition_All{Of: of}}}
}

func noneCondition(of ...*corev1.Condition) *corev1.Condition {
	return &corev1.Condition{Type: &corev1.Condition_None_{None: &corev1.Condition_None{Of: of}}}
}

func opaCondition(script string) *corev1.Condition {
	return &corev1.Condition{Type: &corev1.Condition_Opa{Opa: &corev1.Condition_OPA{
		Type: &corev1.Condition_OPA_Inline{Inline: script},
	}}}
}

var matchAnyCondition = &corev1.Condition{Type: &corev1.Condition_MatchAny{MatchAny: true}}

func newTestConfig(t testing.TB, condition *corev1.Condition) *Config {
	t.Helper()

	conditionMap, err := pbutils.ConvertToMap(condition)
	require.NoError(t, err)

	return &Config{
		LogCondition: conditionMap,
	}
}

func newTestProcessor(t testing.TB, condition *corev1.Condition) *logsProcessor {
	t.Helper()

	set := processortest.NewNopSettings(componentType)
	set.ID = component.NewIDWithName(componentType, strings.ReplaceAll(t.Name(), "/", "-"))
	ret, err := newLogsProcessor(t.Context(), set, newTestConfig(t, condition))
	require.NoError(t, err)
	return ret
}

func TestConfig(t *testing.T) {
	require.NoError(t, componenttest.CheckConfigStruct(NewFactory().CreateDefaultConfig()))

	cfg := &Config{}
	require.NoError(t, confmap.NewFromStringMap(map[string]any{
		"log_condition": map[string]any{
			"any": map[string]any{
				"of": []any{
					map[string]any{"match": `ctx.accessLog.entry.common.mode == "SSH"`},
					map[string]any{"not": `has(ctx.accessLog)`},
				},
			},
		},
	}).Unmarshal(cfg))
	require.NoError(t, cfg.Validate())

	condition, err := cfg.getLogCondition(t.Context())
	require.NoError(t, err)
	assert.True(t, pbutils.IsEqual(anyCondition(
		matchCondition(`ctx.accessLog.entry.common.mode == "SSH"`),
		notCondition(`has(ctx.accessLog)`),
	), condition))

	for name, condition := range map[string]map[string]any{
		"Unset":       nil,
		"Empty":       {},
		"UnknownType": {"matches": "true"},
		"InvalidType": {"match": 1},
		"InvalidCEL":  {"match": "("},
		"NotBool":     {"match": "1 + 1"},
		"InvalidOPA":  {"opa": map[string]any{"inline": "invalid"}},
		"EmptyAll":    {"all": map[string]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &Config{LogCondition: condition}
			assert.Error(t, cfg.Validate())

			_, err := NewFactory().CreateLogs(t.Context(),
				processortest.NewNopSettings(componentType), cfg, consumertest.NewNop())
			assert.Error(t, err)
		})
	}
}

func TestProcessorFiltersLogs(t *testing.T) {
	for _, tc := range []struct {
		name      string
		condition *corev1.Condition
		want      []string
	}{
		{"MatchAny", matchAnyCondition, allLogIDs},
		{"MatchAnyFalse", &corev1.Condition{Type: &corev1.Condition_MatchAny{}}, nil},
		{"Service", matchCondition(`ctx.accessLog.entry.common.serviceRef.name == "api.default"`), []string{"access-http"}},
		{"Namespace", matchCondition(`ctx.accessLog.entry.common.namespaceRef.name == "production"`), []string{"access-ssh"}},
		{"User", matchCondition(`ctx.accessLog.entry.common.userRef.name == "alice"`), []string{"access-http"}},
		{"Device", matchCondition(`ctx.accessLog.entry.common.deviceRef.name == "device-bob"`), []string{"access-ssh"}},
		{"Session", matchCondition(`ctx.accessLog.entry.common.sessionRef.name in ["session-alice", "session-bob"]`), []string{"access-http", "access-ssh"}},
		{"Mode", matchCondition(`ctx.accessLog.entry.common.mode == "SSH"`), []string{"access-ssh"}},
		{"Number", matchCondition(`ctx.accessLog.entry.info.http.response.code >= 500`), []string{"access-http", "access-ssh"}},
		{"Regex", matchCondition(`ctx.accessLog.entry.info.http.request.path.matches("^/v[0-9]+/orders$") && ctx.accessLog.entry.common.mode == "HTTP"`), []string{"access-http"}},
		{"AccessLogs", matchCondition(`has(ctx.accessLog)`), []string{"access-http", "access-ssh"}},
		{"ComponentLogs", matchCondition(`ctx.componentLog.entry.level in ["WARN", "ERROR"]`), []string{"component-error"}},
		{"AuditLogs", matchCondition(`ctx.auditLog.entry.method.startsWith("Delete")`), []string{"audit"}},
		{"AuthenticationLogs", matchCondition(`ctx.authenticationLog.entry.status == "FAILURE"`), []string{"authentication"}},
		{"MissingField", matchCondition(`ctx.accessLog.entry.common.isPublic == false`), nil},
		{"UnknownInput", matchCondition(`ctx.request.http.path == "/v1/orders"`), nil},
		{"Not", notCondition(`ctx.accessLog.entry.common.userRef.name == "alice"`), []string{"access-ssh", "component-error", "component-debug", "audit", "authentication"}},
		{"All", allCondition(
			matchCondition(`has(ctx.accessLog)`),
			notCondition(`ctx.accessLog.entry.common.userRef.name == "alice"`),
		), []string{"access-ssh"}},
		{"Any", anyCondition(
			matchCondition(`ctx.accessLog.entry.common.userRef.name == "alice"`),
			matchCondition(`ctx.auditLog.entry.userRef.name == "alice"`),
			matchCondition(`ctx.authenticationLog.entry.userRef.name == "alice"`),
		), []string{"access-http", "audit"}},
		{"None", noneCondition(
			matchCondition(`has(ctx.componentLog)`),
			matchCondition(`has(ctx.accessLog)`),
		), []string{"audit", "authentication"}},
		{"OPA", opaCondition("package octelium.condition\n\nmatch if {\n\tinput.ctx.accessLog.entry.common.namespaceRef.name == \"production\"\n}\n"), []string{"access-ssh"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink := &consumertest.LogsSink{}
			p, err := NewFactory().CreateLogs(t.Context(),
				processortest.NewNopSettings(componentType), newTestConfig(t, tc.condition), sink)
			require.NoError(t, err)
			assert.True(t, p.Capabilities().MutatesData)
			require.NoError(t, p.Start(t.Context(), componenttest.NewNopHost()))

			require.NoError(t, p.ConsumeLogs(t.Context(), newTestLogs(t)))
			require.NoError(t, p.ConsumeLogs(t.Context(), plog.NewLogs()))
			require.NoError(t, p.Shutdown(t.Context()))

			assert.Equal(t, tc.want, getLogIDs(sink.AllLogs()...))
			if len(tc.want) == 0 {
				assert.Empty(t, sink.AllLogs())
			}
		})
	}
}

func TestProcessorRemovesEmptyScopesAndResources(t *testing.T) {
	p := newTestProcessor(t, matchCondition(`has(ctx.auditLog)`))

	ld, err := p.processLogs(t.Context(), newTestLogs(t))
	require.NoError(t, err)
	assert.Equal(t, 1, ld.ResourceLogs().Len())
	assert.Equal(t, 1, ld.ResourceLogs().At(0).ScopeLogs().Len())
	assert.Equal(t, 1, ld.LogRecordCount())
	assert.Zero(t, p.failed.Load())
}

func TestProcessorDoesNotExportInvalidLogs(t *testing.T) {
	newInvalidLogs := func() plog.Logs {
		ret := plog.NewLogs()
		logs := ret.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
		logs.AppendEmpty()
		logs.AppendEmpty().Body().SetInt(1)
		logs.AppendEmpty().Body().SetStr("")
		logs.AppendEmpty().Body().SetStr("not JSON")
		logs.AppendEmpty().Body().SetStr("[]")
		logs.AppendEmpty().Body().SetStr("null")
		logs.AppendEmpty().Body().SetStr(`{"kind": 1}`)
		logs.AppendEmpty().Body().SetEmptyMap()
		logs.AppendEmpty().Body().SetEmptyMap().PutStr("kind", "Unknown")
		return ret
	}

	for name, condition := range map[string]*corev1.Condition{
		"MatchAny": matchAnyCondition,
		"Not":      notCondition(`has(ctx.accessLog)`),
		"None":     noneCondition(matchCondition(`has(ctx.accessLog)`)),
	} {
		t.Run(name, func(t *testing.T) {
			p := newTestProcessor(t, condition)

			ld := newInvalidLogs()
			count := ld.LogRecordCount()
			valid := newTestLogs(t)
			valid.ResourceLogs().MoveAndAppendTo(ld.ResourceLogs())

			ld, err := p.processLogs(t.Context(), ld)
			require.NoError(t, err)
			assert.NotContains(t, getLogIDs(ld), "")
			assert.NotZero(t, ld.LogRecordCount())
			assert.EqualValues(t, count, p.failed.Load())
		})
	}
}

func TestProcessorDoesNotExportOnEvaluationErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		condition *corev1.Condition
		failed    int
	}{
		"Match": {matchCondition(`ctx.accessLog.entry.common.userRef.name > 1`), 2},
		"Not":   {notCondition(`ctx.accessLog.entry.common.userRef.name > 1`), 2},
		"None":  {noneCondition(matchCondition(`1 / int(size(ctx) - 1) == 1`)), 6},
		"OPA":   {opaCondition("package octelium.condition\n\nmatch := \"yes\"\n"), 6},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTestProcessor(t, tc.condition)

			ld, _ := p.processLogs(t.Context(), newTestLogs(t))
			assert.NotContains(t, getLogIDs(ld), "access-http")
			assert.NotContains(t, getLogIDs(ld), "access-ssh")
			assert.EqualValues(t, tc.failed, p.failed.Load())
		})
	}
}

func TestProcessorReturnsContextError(t *testing.T) {
	p := newTestProcessor(t, matchAnyCondition)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := p.processLogs(ctx, newTestLogs(t))
	assert.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, p.failed.Load())
}

func TestProcessorConcurrentUse(t *testing.T) {
	sink := &consumertest.LogsSink{}
	p, err := NewFactory().CreateLogs(t.Context(), processortest.NewNopSettings(componentType),
		newTestConfig(t, anyCondition(
			matchCondition(`ctx.accessLog.entry.common.userRef.name == "alice"`),
			opaCondition("package octelium.condition\n\nmatch if {\n\tinput.ctx.auditLog.entry.userRef.name == \"alice\"\n}\n"),
		)), sink)
	require.NoError(t, err)
	require.NoError(t, p.Start(t.Context(), componenttest.NewNopHost()))

	const producers, perProducer = 8, 20
	var wg sync.WaitGroup
	for range producers {
		wg.Go(func() {
			for range perProducer {
				assert.NoError(t, p.ConsumeLogs(t.Context(), newTestLogs(t)))
			}
		})
	}
	wg.Wait()
	require.NoError(t, p.Shutdown(t.Context()))

	ids := getLogIDs(sink.AllLogs()...)
	slices.Sort(ids)
	assert.Len(t, ids, producers*perProducer*2)
	assert.Equal(t, []string{"access-http", "audit"}, slices.Compact(ids))
}

func BenchmarkProcessor(b *testing.B) {
	for name, condition := range map[string]*corev1.Condition{
		"Match": matchCondition(`ctx.accessLog.entry.common.serviceRef.name == "api.default"`),
		"OPA":   opaCondition("package octelium.condition\n\nmatch if {\n\tinput.ctx.accessLog.entry.common.serviceRef.name == \"api.default\"\n}\n"),
	} {
		b.Run(name, func(b *testing.B) {
			p := newTestProcessor(b, condition)
			logs := plog.NewLogs()
			addLogRecord(b, logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords(), "access",
				newAccessLog("alice", "api.default", "default", corev1.Service_Spec_HTTP))
			lr := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)

			b.ReportAllocs()
			for b.Loop() {
				require.True(b, p.isMatched(b.Context(), lr))
			}
		})
	}
}
