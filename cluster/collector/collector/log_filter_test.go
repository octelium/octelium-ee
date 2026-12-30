// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package collector

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/collector/collector/octeliumfilterprocessor"
	otests "github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/tests"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/otelcol"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
)

func matchCondition(exp string) *corev1.Condition {
	return &corev1.Condition{Type: &corev1.Condition_Match{Match: exp}}
}

func createLogConditionExporter(t *testing.T, p *provider, name, spec string,
	condition *corev1.Condition) *enterprisev1.CollectorExporter {
	t.Helper()

	exp := collectorExporterFromJSON(t, spec)
	exp.Metadata = &metav1.Metadata{Name: name}
	exp.Spec.LogCondition = condition
	exp, err := p.octeliumC.EnterpriseC().CreateCollectorExporter(t.Context(), exp)
	require.NoError(t, err)
	return exp
}

func TestLogConditionPipelines(t *testing.T) {
	p := newCollectorProviderTest(t)

	const otlp = `{"otlp":{"endpoint":"otel.example:4317"}}`

	plain := createLogConditionExporter(t, p, "plain", otlp, nil)
	filtered := createLogConditionExporter(t, p, "filtered", otlp,
		matchCondition(`ctx.accessLog.entry.common.mode == "SSH"`))
	other := createLogConditionExporter(t, p, "other", otlp,
		matchCondition(`has(ctx.auditLog)`))
	createLogConditionExporter(t, p, "invalid", otlp, matchCondition(`ctx.accessLog ==`))
	createLogConditionExporter(t, p, "no-type", otlp, &corev1.Condition{})
	metricsOnly := createLogConditionExporter(t, p, "metrics-only",
		`{"prometheusRemoteWrite":{"endpoint":"https://metrics.example/api/v1/write"}}`,
		matchCondition(`has(ctx.auditLog)`))

	setPipelines := func(pipelines ...*enterprisev1.ClusterConfig_Spec_Collector_Pipeline) map[string]any {
		setCollectorPipelines(t.Context(), t, p.octeliumC, pipelines)
		ret, err := p.getConfig(t.Context())
		require.NoError(t, err)
		return ret
	}

	cfg := setPipelines(
		&enterprisev1.ClusterConfig_Spec_Collector_Pipeline{
			Name: "mixed", Type: enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS,
			Exporters: []string{"plain", "filtered", "other", "invalid", "no-type", "metrics-only"},
		},
		&enterprisev1.ClusterConfig_Spec_Collector_Pipeline{
			Name: "only-filtered", Type: enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS,
			Exporters: []string{"filtered"},
		},
		&enterprisev1.ClusterConfig_Spec_Collector_Pipeline{
			Name: "metrics", Type: enterprisev1.ClusterConfig_Spec_Collector_Pipeline_METRICS,
			Exporters: []string{"plain", "filtered", "invalid", "metrics-only"},
		},
	)

	filteredUID, otherUID := filtered.Metadata.Uid, other.Metadata.Uid
	assert.Equal(t, map[string]any{
		"logs":    collectorConfigValue(t, cfg, "service.pipelines.logs"),
		"metrics": collectorConfigValue(t, cfg, "service.pipelines.metrics"),
		"logs/mixed": map[string]any{
			"receivers":  []string{"octelium_otlp"},
			"processors": []string{"octelium_decouple/logs-mixed", exportersMemoryLimiter, "batch"},
			"exporters":  []string{p.getTypeName(plain)},
		},
		"logs/mixed/" + filteredUID: map[string]any{
			"receivers": []string{"octelium_otlp"},
			"processors": []string{
				"octelium_decouple/logs-mixed/" + filteredUID, exportersMemoryLimiter,
				"octelium_filter/" + filteredUID, "batch",
			},
			"exporters": []string{p.getTypeName(filtered)},
		},
		"logs/mixed/" + otherUID: map[string]any{
			"receivers": []string{"octelium_otlp"},
			"processors": []string{
				"octelium_decouple/logs-mixed/" + otherUID, exportersMemoryLimiter,
				"octelium_filter/" + otherUID, "batch",
			},
			"exporters": []string{p.getTypeName(other)},
		},
		"logs/only-filtered/" + filteredUID: map[string]any{
			"receivers": []string{"octelium_otlp"},
			"processors": []string{
				"octelium_decouple/logs-only-filtered/" + filteredUID, exportersMemoryLimiter,
				"octelium_filter/" + filteredUID, "batch",
			},
			"exporters": []string{p.getTypeName(filtered)},
		},
		"metrics/metrics": map[string]any{
			"receivers":  []string{"octelium_otlp"},
			"processors": []string{"octelium_decouple/metrics-metrics", exportersMemoryLimiter, "batch"},
			"exporters":  []string{p.getTypeName(plain), p.getTypeName(filtered), p.getTypeName(metricsOnly)},
		},
	}, collectorConfigValue(t, cfg, "service.pipelines"))
	assert.Equal(t, map[string]any{
		"log_condition": map[string]any{"match": `has(ctx.auditLog)`},
	}, collectorConfigValue(t, cfg, "processors.octelium_filter/"+otherUID))
	assert.Equal(t, p.getDecoupleProcessorConfig([]string{p.getTypeName(filtered)}),
		collectorConfigValue(t, cfg, "processors.octelium_decouple/logs-mixed/"+filteredUID))

	digest, err := getConfigDigest(cfg)
	require.NoError(t, err)

	filtered.Spec.LogCondition = matchCondition(`ctx.accessLog.entry.common.mode == "HTTP"`)
	_, err = p.octeliumC.EnterpriseC().UpdateCollectorExporter(t.Context(), filtered)
	require.NoError(t, err)
	cfg, err = p.getConfig(t.Context())
	require.NoError(t, err)
	updatedDigest, err := getConfigDigest(cfg)
	require.NoError(t, err)
	assert.NotEqual(t, digest, updatedDigest)
}

func TestLogConditionSurvivesConfigExpansion(t *testing.T) {
	p := newCollectorProviderTest(t)

	condition := &corev1.Condition{Type: &corev1.Condition_All_{All: &corev1.Condition_All{Of: []*corev1.Condition{
		matchCondition(`ctx.accessLog.entry.info.http.request.path.matches("^/v[0-9]+/orders$")`),
		matchCondition(`ctx.accessLog.entry.info.http.request.path != "$$" || "${env:HOME}" != "$${HOME}"`),
		{Type: &corev1.Condition_Not{Not: `"${a}${b}" == "$" || "}${" == "$$$"`}},
		{Type: &corev1.Condition_Opa{Opa: &corev1.Condition_OPA{Type: &corev1.Condition_OPA_Inline{
			Inline: "package octelium.condition\n\nmatch if {\n\tregex.match(\"^SSH$\", input.ctx.accessLog.entry.common.mode)\n}\n",
		}}}},
	}}}}
	exp := createLogConditionExporter(t, p, "exporter", `{"otlp":{"endpoint":"otel.example:4317"}}`, condition)

	cc, err := p.octeliumC.EnterpriseV1Utils().GetClusterConfig(t.Context())
	require.NoError(t, err)
	cc.Spec.Collector = &enterprisev1.ClusterConfig_Spec_Collector{
		Pipelines: []*enterprisev1.ClusterConfig_Spec_Collector_Pipeline{{
			Name: "logs", Type: enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS, Exporters: []string{"exporter"},
		}},
		AdditionalInlineConfig: fmt.Sprintf(
			"processors:\n  octelium_filter/%s:\n    log_condition:\n      matchAny: true\n  batch/extra: {}\n", exp.Metadata.Uid),
	}
	_, err = p.octeliumC.EnterpriseC().UpdateClusterConfig(t.Context(), cc)
	require.NoError(t, err)

	cfg, err := p.getConfig(t.Context())
	require.NoError(t, err)
	assert.Contains(t, collectorConfigValue(t, cfg, "processors"), "batch/extra")

	factories, err := p.getFactories()
	require.NoError(t, err)
	configProvider, err := otelcol.NewConfigProvider(otelcol.ConfigProviderSettings{
		ResolverSettings: confmap.ResolverSettings{
			URIs:              []string{"octelium-api:default"},
			ProviderFactories: []confmap.ProviderFactory{p.newFactory()},
			DefaultScheme:     "octelium-api",
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { configProvider.Shutdown(context.Background()) })

	resolved, err := configProvider.Get(t.Context(), factories)
	require.NoError(t, err)

	id := component.MustNewIDWithName("octelium_filter", exp.Metadata.Uid)
	require.IsType(t, &octeliumfilterprocessor.Config{}, resolved.Processors[id])
	got := &corev1.Condition{}
	require.NoError(t, pbutils.UnmarshalFromMap(
		resolved.Processors[id].(*octeliumfilterprocessor.Config).LogCondition, got))
	assert.True(t, pbutils.IsEqual(condition, got), "%+v", got)
}

type recordingSink struct {
	*httptest.Server

	mu       sync.Mutex
	services []string
	metrics  int
}

func newRecordingSink(t *testing.T) *recordingSink {
	t.Helper()

	ret := &recordingSink{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/logs", func(w http.ResponseWriter, r *http.Request) {
		body, err := readOTLPBody(r)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		req := plogotlp.NewExportRequest()
		if err := req.UnmarshalProto(body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		ret.mu.Lock()
		defer ret.mu.Unlock()
		for _, rl := range req.Logs().ResourceLogs().All() {
			for _, sl := range rl.ScopeLogs().All() {
				for _, lr := range sl.LogRecords().All() {
					lg := &corev1.AccessLog{}
					if err := pbutils.UnmarshalFromMap(lr.Body().Map().AsRaw(), lg); err != nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					ret.services = append(ret.services, lg.Entry.Common.ServiceRef.Name)
				}
			}
		}
	})
	mux.HandleFunc("/v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		body, err := readOTLPBody(r)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		req := pmetricotlp.NewExportRequest()
		if err := req.UnmarshalProto(body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		ret.mu.Lock()
		defer ret.mu.Unlock()
		ret.metrics += req.Metrics().DataPointCount()
	})
	ret.Server = httptest.NewServer(mux)
	t.Cleanup(ret.Close)

	return ret
}

func (s *recordingSink) count(service string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	ret := 0
	for _, itm := range s.services {
		if itm == service {
			ret++
		}
	}
	return ret
}

func (s *recordingSink) getServices() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	ret := slices.Clone(s.services)
	slices.Sort(ret)
	return slices.Compact(ret)
}

func (s *recordingSink) metricPointCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.metrics
}

func exportServiceLogs(ctx context.Context, port int, services ...string) error {
	conn, err := newOTLPGRPCConn(ctx, port)
	if err != nil {
		return err
	}
	defer conn.Close()

	logs := plog.NewLogs()
	records := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
	for _, service := range services {
		convertLogRecord(&corev1.AccessLog{
			ApiVersion: ucorev1.APIVersion,
			Kind:       ucorev1.KindAccessLog,
			Metadata: &metav1.LogMetadata{
				Id:        utilrand.GetRandomStringCanonical(18),
				CreatedAt: pbutils.Now(),
			},
			Entry: &corev1.AccessLog_Entry{
				Common: &corev1.AccessLog_Entry_Common{
					ServiceRef: &metav1.ObjectReference{Name: service},
				},
			},
		}, records.AppendEmpty())
	}

	_, err = plogotlp.NewGRPCClient(conn).Export(ctx, plogotlp.NewExportRequestFromLogs(logs))
	return err
}

func TestServerLogCondition(t *testing.T) {
	tst, err := otests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })

	ctx, cancel := context.WithCancel(context.Background())

	logs := newOTLPGRPCSink(t)
	t.Cleanup(logs.close)
	metrics := newOTLPGRPCSink(t)
	t.Cleanup(metrics.close)

	srv := &Server{
		octeliumC:                   tst.C.OcteliumC,
		receiverPort:                tests.GetPort(),
		internalLogstoreEndpoint:    logs.endpoint(),
		internalMetricstoreEndpoint: metrics.endpoint(),
	}

	allSink, filteredSink := newRecordingSink(t), newRecordingSink(t)
	all := createOTLPHTTPExporter(ctx, t, tst.C.OcteliumC, allSink.URL, nil, false)
	filtered := createOTLPHTTPExporter(ctx, t, tst.C.OcteliumC, filteredSink.URL, nil, false)
	filtered.Spec.LogCondition = matchCondition(`ctx.accessLog.entry.common.serviceRef.name.matches("^api\\..*$")`)
	filtered, err = tst.C.OcteliumC.EnterpriseC().UpdateCollectorExporter(ctx, filtered)
	require.NoError(t, err)

	setCollectorPipelines(ctx, t, tst.C.OcteliumC, []*enterprisev1.ClusterConfig_Spec_Collector_Pipeline{
		{
			Name:      "logs",
			Type:      enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS,
			Exporters: []string{all.Metadata.Name, filtered.Metadata.Name},
		},
		{
			Name:      "metrics",
			Type:      enterprisev1.ClusterConfig_Spec_Collector_Pipeline_METRICS,
			Exporters: []string{filtered.Metadata.Name},
		},
	})

	require.NoError(t, srv.Run(ctx))
	t.Cleanup(func() {
		cancel()
		srv.waitCollector(collectorStopTimeout)
	})

	require.Eventually(t, func() bool {
		return exportServiceLogs(ctx, srv.receiverPort, "db.default", "api.default", "api.production") == nil &&
			exportTestMetric(ctx, srv.receiverPort) == nil &&
			allSink.count("db.default") >= 3 && filteredSink.count("api.production") >= 3 &&
			filteredSink.metricPointCount() > 0 && logs.logRecordCount() >= 9
	}, 20*time.Second, 100*time.Millisecond)

	_, level := srv.p.getServed()
	assert.Equal(t, collectorLevelFull, level)
	assert.Equal(t, []string{"api.default", "api.production", "db.default"}, allSink.getServices())
	assert.Equal(t, []string{"api.default", "api.production"}, filteredSink.getServices())

	filtered.Spec.LogCondition = matchCondition(`ctx.accessLog.entry.common.serviceRef.name == "db.default"`)
	_, err = tst.C.OcteliumC.EnterpriseC().UpdateCollectorExporter(ctx, filtered)
	require.NoError(t, err)
	srv.p.sendUpdate()

	require.Eventually(t, func() bool {
		return exportServiceLogs(ctx, srv.receiverPort, "db.default", "api.default") == nil &&
			filteredSink.count("db.default") > 0
	}, 20*time.Second, 100*time.Millisecond)

	before := filteredSink.count("api.default")
	for range 5 {
		require.NoError(t, exportServiceLogs(ctx, srv.receiverPort, "api.default", "db.default"))
	}
	sent := filteredSink.count("db.default")
	require.Eventually(t, func() bool {
		return exportServiceLogs(ctx, srv.receiverPort, "db.default") == nil &&
			filteredSink.count("db.default") >= sent+5
	}, 10*time.Second, 100*time.Millisecond)
	assert.Equal(t, before, filteredSink.count("api.default"))
}
