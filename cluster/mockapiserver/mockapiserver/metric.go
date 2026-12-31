// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package apiserver

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	ccomponents "github.com/octelium/octelium/cluster/common/components"
	"github.com/octelium/octelium/cluster/common/metrics"
	oc "github.com/octelium/octelium/cluster/common/octeliumc"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
)

const (
	mockMetricHistory       = 47 * time.Hour
	mockMetricMediumHistory = 24*time.Hour + 30*time.Minute
	mockMetricRecentHistory = 3*time.Hour + 30*time.Minute
	mockMetricCoarseStep    = 15 * time.Minute
	mockMetricMediumStep    = 5 * time.Minute
	mockMetricRecentStep    = time.Minute
	mockMetricStep          = 30 * time.Second
	mockMetricChunk         = 128
	mockMetricExports       = 12
)

type mockMetricFn func(at time.Time) float64

type mockMetricSeries struct {
	def    *metrics.Definition
	attrs  []attribute.KeyValue
	value  mockMetricFn
	median float64

	startedAt time.Time
	total     float64
	counts    []uint64
}

type mockMetricComponent struct {
	typ       string
	namespace string
	uid       string
	startedAt time.Time
	series    []*mockMetricSeries
}

type mockMetricGenerator struct {
	client     pmetricotlp.GRPCClient
	components []*mockMetricComponent
	lastAt     time.Time
}

func runMockMetrics(ctx context.Context, octeliumC octeliumc.ClientInterface) error {
	opts, err := oc.DefaultDialOpts(ctx)
	if err != nil {
		return err
	}

	conn, err := grpc.NewClient("localhost:40004", opts...)
	if err != nil {
		return err
	}

	svcList, err := octeliumC.CoreC().ListService(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return err
	}

	g := &mockMetricGenerator{
		client: pmetricotlp.NewGRPCClient(conn),
	}

	now := time.Now().UTC().Truncate(mockMetricStep)
	g.lastAt = now.Add(-mockMetricHistory).Truncate(mockMetricCoarseStep).Add(-mockMetricStep)
	g.addComponents(svcList.Items)

	go func() {
		defer conn.Close()
		g.run(ctx, now)
	}()

	return nil
}

func (g *mockMetricGenerator) run(ctx context.Context, now time.Time) {
	var times []time.Time
	for at := g.lastAt; !at.After(now); {
		times = append(times, at)
		switch {
		case at.Before(now.Add(-mockMetricMediumHistory)):
			at = at.Add(mockMetricCoarseStep)
		case at.Before(now.Add(-mockMetricRecentHistory)):
			at = at.Add(mockMetricMediumStep)
		default:
			at = at.Add(mockMetricRecentStep)
		}
	}

	startedAt := time.Now()
	for chunk := range slices.Chunk(times, mockMetricChunk) {
		g.export(ctx, chunk)
	}
	zap.L().Debug("Generated the mock metrics", zap.Duration("duration", time.Since(startedAt)))

	tickerCh := time.NewTicker(mockMetricStep)
	defer tickerCh.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case at := <-tickerCh.C:
			g.export(ctx, []time.Time{at.UTC()})
		}
	}
}

func (g *mockMetricGenerator) export(ctx context.Context, times []time.Time) {
	var eg errgroup.Group
	eg.SetLimit(mockMetricExports)

	for _, c := range g.components {
		eg.Go(func() error {
			req := pmetricotlp.NewExportRequestFromMetrics(c.generate(g.lastAt, times))
			if _, err := g.client.Export(ctx, req); err != nil {
				zap.L().Warn("Could not export the mock metrics",
					zap.String("component", c.typ), zap.Error(err))
			}
			return nil
		})
	}
	_ = eg.Wait()

	g.lastAt = times[len(times)-1]
}

func (c *mockMetricComponent) generate(lastAt time.Time, times []time.Time) pmetric.Metrics {
	ret := pmetric.NewMetrics()
	rm := ret.ResourceMetrics().AppendEmpty()
	for _, attr := range []attribute.KeyValue{
		semconv.ServiceNamespace(c.namespace),
		semconv.ServiceName(c.typ),
		semconv.ServiceInstanceID(c.uid),
		semconv.ServiceVersion("v0.56.0"),
		attribute.String("octelium.component.type", c.typ),
		attribute.String("octelium.component.uid", c.uid),
		attribute.String("octelium.component.namespace", c.namespace),
		attribute.String("octelium.component.version", "v0.56.0"),
		attribute.String("octelium.region.name", "default"),
	} {
		rm.Resource().Attributes().PutStr(string(attr.Key), attr.Value.AsString())
	}

	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(metrics.ScopeName)
	for _, series := range c.series {
		series.generate(sm.Metrics(), c.startedAt, lastAt, times)
	}

	return ret
}

func (s *mockMetricSeries) generate(dest pmetric.MetricSlice, componentStartedAt, lastAt time.Time, times []time.Time) {
	metric := pmetric.NewMetric()
	metric.SetName(s.def.Name)
	metric.SetUnit(s.def.Unit)
	metric.SetDescription(s.def.Description)

	switch s.def.Kind {
	case metrics.KindCounter:
		sum := metric.SetEmptySum()
		sum.SetIsMonotonic(true)
		sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		for _, at := range times {
			s.add(lastAt, at)
			if s.total > 0 {
				s.setNumber(sum.DataPoints().AppendEmpty(), s.startedAt, at, s.total)
			}
			lastAt = at
		}
		if sum.DataPoints().Len() == 0 {
			return
		}

	case metrics.KindHistogram:
		histogram := metric.SetEmptyHistogram()
		histogram.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		for _, at := range times {
			s.observe(lastAt, at)
			if count := mockSum(s.counts); count > 0 {
				point := histogram.DataPoints().AppendEmpty()
				s.setPoint(point.Attributes(), point.SetStartTimestamp, point.SetTimestamp, s.startedAt, at)
				point.ExplicitBounds().FromRaw(s.def.Buckets)
				point.BucketCounts().FromRaw(s.counts)
				point.SetCount(count)
				point.SetSum(s.total)
			}
			lastAt = at
		}
		if histogram.DataPoints().Len() == 0 {
			return
		}

	case metrics.KindUpDownCounter:
		sum := metric.SetEmptySum()
		sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
		for _, at := range times {
			s.setNumber(sum.DataPoints().AppendEmpty(), componentStartedAt, at, s.value(at))
		}

	default:
		gauge := metric.SetEmptyGauge()
		for _, at := range times {
			s.setNumber(gauge.DataPoints().AppendEmpty(), at, at, s.value(at))
		}
	}

	metric.MoveTo(dest.AppendEmpty())
}

func (s *mockMetricSeries) add(from, to time.Time) {
	val := math.Max(s.value(to), 0) * to.Sub(from).Seconds()
	if s.def.Unit != "s" {
		val = float64(mockPoisson(val))
	}
	if val > 0 && s.startedAt.IsZero() {
		s.startedAt = from
	}
	s.total += val
}

func (s *mockMetricSeries) observe(from, to time.Time) {
	count := mockPoisson(math.Max(s.value(to), 0) * to.Sub(from).Seconds())
	if s.counts == nil {
		s.counts = make([]uint64, len(s.def.Buckets)+1)
	}
	if count == 0 {
		return
	}
	if s.startedAt.IsZero() {
		s.startedAt = from
	}

	samples := min(count, 40)
	for i := range samples {
		weight := count / samples
		if i < count%samples {
			weight++
		}
		val := s.median * math.Exp(rand.NormFloat64()*0.9)
		idx, _ := slices.BinarySearch(s.def.Buckets, val)
		s.counts[idx] += uint64(weight)
		s.total += val * float64(weight)
	}
}

func (s *mockMetricSeries) setNumber(point pmetric.NumberDataPoint, startedAt, at time.Time, val float64) {
	s.setPoint(point.Attributes(), point.SetStartTimestamp, point.SetTimestamp, startedAt, at)
	if s.def.Unit == "s" {
		point.SetDoubleValue(val)
	} else {
		point.SetIntValue(int64(math.Round(math.Max(val, 0))))
	}
}

func (s *mockMetricSeries) setPoint(dest pcommon.Map, setStart, setTimestamp func(pcommon.Timestamp), startedAt, at time.Time) {
	for _, attr := range s.attrs {
		if attr.Value.Type() == attribute.BOOL {
			dest.PutBool(string(attr.Key), attr.Value.AsBool())
		} else {
			dest.PutStr(string(attr.Key), attr.Value.AsString())
		}
	}
	if s.def.Kind != metrics.KindGauge {
		setStart(pcommon.NewTimestampFromTime(startedAt))
	}
	setTimestamp(pcommon.NewTimestampFromTime(at))
}

func (g *mockMetricGenerator) newComponent(typ ccomponents.ComponentType, namespace ccomponents.ComponentNamespace) *mockMetricComponent {
	c := &mockMetricComponent{
		typ:       string(typ),
		namespace: string(namespace),
		uid:       fmt.Sprintf("%s-%s-%s", namespace, typ, utilrand.GetRandomStringCanonical(6)),
		startedAt: g.lastAt,
	}
	g.components = append(g.components, c)
	c.addRuntime()

	return c
}

func (c *mockMetricComponent) add(def *metrics.Definition, value mockMetricFn, attrs ...attribute.KeyValue) {
	c.series = append(c.series, &mockMetricSeries{
		def:   def,
		attrs: attrs,
		value: value,
	})
}

func (c *mockMetricComponent) addDuration(def *metrics.Definition, median float64, value mockMetricFn, attrs ...attribute.KeyValue) {
	c.series = append(c.series, &mockMetricSeries{
		def:    def,
		attrs:  attrs,
		value:  value,
		median: median,
	})
}

func (c *mockMetricComponent) addRuntime() {
	memory := float64(utilrand.GetRandomRangeMath(40, 260)) * (1 << 20)
	cpu := rand.Float64() * 0.12

	c.add(metrics.ProcessCPUTime.Definition, mockWave(cpu, 0.5), metrics.AttrCPUMode.String("user"))
	c.add(metrics.ProcessCPUTime.Definition, mockWave(cpu/4, 0.5), metrics.AttrCPUMode.String("system"))
	c.add(metrics.ProcessMemoryUsage.Definition, mockWave(memory, 0.1))
	c.add(metrics.ProcessUptime.Definition, mockAge(c.startedAt.Add(-72*time.Hour)))
	c.add(metrics.GoMemoryUsed.Definition, mockWave(memory*0.7, 0.2), metrics.AttrGoMemoryType.String("other"))
	c.add(metrics.GoMemoryUsed.Definition, mockWave(memory*0.05, 0.1), metrics.AttrGoMemoryType.String("stack"))
	c.add(metrics.GoMemoryGCGoal.Definition, mockWave(memory*1.2, 0.1))
	c.add(metrics.GoMemoryGCCycles.Definition, mockWave(0.03, 0.4))
	c.add(metrics.GoGoroutineCount.Definition, mockWave(float64(utilrand.GetRandomRangeMath(60, 700)), 0.1))
	c.add(metrics.GoProcessorLimit.Definition, mockConst(4))
	c.add(metrics.LogRecords.Definition, mockWave(0.02, 0.5),
		metrics.AttrLogType.String(metrics.LogTypeComponent), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
}

func (c *mockMetricComponent) addWatches(kinds ...string) {
	c.add(metrics.WatchLag.Definition, mockWave(2.5, 0.9))
	for _, kind := range kinds {
		c.add(metrics.WatchReconnects.Definition, mockConst(1.0/40000),
			metrics.AttrResourceAPIVersion.String("core/v1"), metrics.AttrResourceKind.String(kind),
			metrics.AttrReason.String(metrics.WatchReconnectReasonUnavailable))
	}
}

func (c *mockMetricComponent) addRPC(service string, rate, median float64, methods ...string) {
	for i, method := range methods {
		attrs := []attribute.KeyValue{
			metrics.AttrRPCSystemName.String("grpc"),
			metrics.AttrRPCMethod.String(service + "/" + method),
		}
		c.addDuration(metrics.RPCServerCallDuration.Definition, median, mockWave(rate/float64(i+1), 0.6),
			append(slices.Clone(attrs), metrics.AttrRPCStatusCode.String("OK"))...)
		c.addDuration(metrics.RPCServerCallDuration.Definition, median, mockWave(rate/float64(i+1)/400, 0.6),
			append(slices.Clone(attrs), metrics.AttrRPCStatusCode.String("UNAVAILABLE"),
				metrics.AttrErrorType.String("UNAVAILABLE"))...)
	}
}

func (g *mockMetricGenerator) addComponents(svcs []*corev1.Service) {
	for i, svc := range svcs {
		g.addVigil(i, svc)
	}

	g.addOctovigil()
	g.addAuthServer()
	g.addAPIServer()
	g.addRscServer()
	g.addIngress()
	g.addNocturne()
	g.addGatewayAgent()
	g.addDNSServer()
	g.addEnterpriseComponents()
}

func (g *mockMetricGenerator) addVigil(i int, svc *corev1.Service) {
	c := g.newComponent(ccomponents.Vigil, ccomponents.ComponentNamespaceOctelium)
	c.addWatches("Service")

	mode := svc.Spec.Mode
	rate := math.Exp(rand.NormFloat64()*1.4) * 0.4
	svcAttrs := []attribute.KeyValue{
		metrics.AttrServiceName.String(svc.Metadata.Name),
		metrics.AttrNamespaceName.String(svc.Status.NamespaceRef.Name),
		metrics.AttrServiceMode.String(mode.String()),
	}
	with := func(attrs ...attribute.KeyValue) []attribute.KeyValue {
		return append(slices.Clone(svcAttrs), attrs...)
	}

	isHTTP := slices.Contains([]corev1.Service_Spec_Mode{
		corev1.Service_Spec_HTTP, corev1.Service_Spec_WEB, corev1.Service_Spec_GRPC,
		corev1.Service_Spec_KUBERNETES, corev1.Service_Spec_LLM, corev1.Service_Spec_MCP,
	}, mode)
	stage := metrics.AccessStageRequest
	if !isHTTP && mode != corev1.Service_Spec_DNS {
		stage = metrics.AccessStageConnection
		rate /= 20
	}

	decide := func(value mockMetricFn, decision, reason string) {
		c.add(metrics.AccessDecisions.Definition, value, with(
			metrics.AttrServiceAnonymous.Bool(svc.Spec.IsAnonymous),
			metrics.AttrDecision.String(decision),
			metrics.AttrReason.String(reason),
			metrics.AttrAccessStage.String(stage))...)
	}
	allowed := mockWave(rate, 0.7)
	c.add(metrics.LogRecords.Definition, allowed,
		metrics.AttrLogType.String(metrics.LogTypeAccess), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	denied := rate / 40
	if i%23 == 3 {
		denied = rate / 3
	}
	decide(allowed, metrics.DecisionAllowed, corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH.String())
	decide(mockWave(denied, 0.9), metrics.DecisionDenied, corev1.AccessLog_Entry_Common_Reason_NO_POLICY_MATCH.String())
	decide(mockWave(denied/3, 0.9), metrics.DecisionDenied, corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH.String())
	decide(mockConst(denied/8), metrics.DecisionDenied, corev1.AccessLog_Entry_Common_Reason_DEVICE_NOT_ACTIVE.String())
	decide(mockConst(denied/20), metrics.DecisionDenied, corev1.AccessLog_Entry_Common_Reason_STEP_UP_REQUIRED.String())
	decide(mockConst(1.0/90000), metrics.DecisionDenied, metrics.DecisionReasonAuthorizationUnavailable)
	if mode == corev1.Service_Spec_WEB {
		decide(mockWave(rate/15, 0.8), metrics.DecisionDenied, metrics.DecisionReasonUnauthenticated)
	}

	c.add(metrics.AccessIO.Definition, mockWave(rate*4e3, 0.8),
		with(metrics.AttrNetworkIODirection.String(metrics.NetworkIODirectionReceive))...)
	c.add(metrics.AccessIO.Definition, mockWave(rate*4e4, 0.8),
		with(metrics.AttrNetworkIODirection.String(metrics.NetworkIODirectionTransmit))...)
	c.add(metrics.AccessRejections.Definition, mockConst(1.0/60000),
		with(metrics.AttrReason.String(metrics.AccessRejectionReasonHandshake))...)

	failing := rate / 500
	if i%17 == 5 {
		failing = rate / 12
	}
	upstream := func(value mockMetricFn, outcome, reason string) {
		attrs := with(metrics.AttrOutcome.String(outcome))
		if reason != "" {
			attrs = append(attrs, metrics.AttrReason.String(reason))
		}
		c.add(metrics.UpstreamOperations.Definition, value, attrs...)
	}
	upstream(allowed, metrics.OutcomeSuccess, "")
	upstream(mockWave(failing, 0.9), metrics.OutcomeFailure, metrics.UpstreamReasonDial)
	upstream(mockWave(failing/2, 0.9), metrics.OutcomeFailure, metrics.UpstreamReasonTimeout)
	upstream(mockConst(failing/8), metrics.OutcomeFailure, metrics.UpstreamReasonTLS)
	c.addDuration(metrics.UpstreamOperationDuration.Definition, 0.03, allowed,
		with(metrics.AttrOutcome.String(metrics.OutcomeSuccess))...)
	c.add(metrics.UpstreamEndpointUnhealthyCount.Definition, func(at time.Time) float64 {
		if i%17 == 5 {
			return 1
		}
		return 0
	}, svcAttrs...)
	if i%17 == 5 {
		c.add(metrics.UpstreamFailovers.Definition, mockConst(1.0/7000), with(
			metrics.AttrServiceConfig.String("default"),
			metrics.AttrReason.String(corev1.AccessLog_Entry_Common_Upstream_Attempt_CONNECTION_ERROR.String()))...)
	}

	switch {
	case isHTTP:
		c.add(metrics.AccessRequestActive.Definition, mockWave(rate*3, 0.8), svcAttrs...)
		c.addHTTP(mode, rate, with)
	case mode == corev1.Service_Spec_DNS:
		for _, typ := range []string{"A", "AAAA", "OTHER"} {
			for _, code := range []string{"NOERROR", "NXDOMAIN", "SERVFAIL"} {
				share := map[string]float64{"NOERROR": 0.9, "NXDOMAIN": 0.09, "SERVFAIL": 0.01}[code]
				outcome := metrics.OutcomeSuccess
				if code == "SERVFAIL" {
					outcome = metrics.OutcomeFailure
				}
				c.add(metrics.DNSQueries.Definition, mockWave(rate*share/3, 0.7), with(
					metrics.AttrDNSQuestionType.String(typ), metrics.AttrDNSResponseCode.String(code),
					metrics.AttrOutcome.String(outcome))...)
			}
		}
	case mode == corev1.Service_Spec_UDP:
		c.add(metrics.AccessPackets.Definition, mockWave(rate*400, 0.8),
			with(metrics.AttrNetworkIODirection.String(metrics.NetworkIODirectionReceive))...)
		c.add(metrics.AccessPackets.Definition, mockWave(rate*600, 0.8),
			with(metrics.AttrNetworkIODirection.String(metrics.NetworkIODirectionTransmit))...)
		fallthrough
	default:
		c.add(metrics.AccessSessionActive.Definition, mockWave(rate*400, 0.6), svcAttrs...)
		c.addDuration(metrics.AccessSessionDuration.Definition, 700, allowed, svcAttrs...)
	}

	switch mode {
	case corev1.Service_Spec_SSH:
		for typ, share := range map[string]float64{"session": 1, "direct-tcpip": 0.2} {
			c.add(metrics.SSHChannels.Definition, mockWave(rate*share, 0.8), with(
				metrics.AttrSSHChannelType.String(typ), metrics.AttrOutcome.String(metrics.OutcomeSuccess))...)
			c.add(metrics.SSHChannels.Definition, mockConst(rate*share/60), with(
				metrics.AttrSSHChannelType.String(typ), metrics.AttrOutcome.String(metrics.OutcomeRejected))...)
		}
		for typ, share := range map[string]float64{"shell": 0.6, "exec": 0.9, "subsystem": 0.1, "pty-req": 0.6} {
			c.add(metrics.SSHChannelRequests.Definition, mockWave(rate*share, 0.8), with(
				metrics.AttrSSHRequestType.String(typ), metrics.AttrOutcome.String(metrics.OutcomeSuccess))...)
		}
	case corev1.Service_Spec_POSTGRES, corev1.Service_Spec_MYSQL:
		for command, share := range map[string]float64{"QUERY": 40, "PARSE": 12, "EXECUTE": 20} {
			c.add(metrics.DBCommands.Definition, mockWave(rate*share, 0.8), with(
				metrics.AttrDBCommand.String(command), metrics.AttrDecision.String(metrics.DecisionAllowed))...)
			c.add(metrics.DBCommands.Definition, mockConst(rate*share/300), with(
				metrics.AttrDBCommand.String(command), metrics.AttrDecision.String(metrics.DecisionDenied))...)
		}
	}
}

func (c *mockMetricComponent) addHTTP(mode corev1.Service_Spec_Mode, rate float64,
	with func(attrs ...attribute.KeyValue) []attribute.KeyValue) {
	median := 0.045
	if mode == corev1.Service_Spec_LLM {
		median = 4
	}

	for _, method := range []string{"GET", "POST", "DELETE"} {
		for code, share := range map[string]float64{"200": 0.9, "304": 0.03, "403": 0.04, "404": 0.02, "502": 0.004} {
			weight := map[string]float64{"GET": 0.7, "POST": 0.27, "DELETE": 0.03}[method]
			if share*weight < 0.001 {
				continue
			}
			c.addDuration(metrics.HTTPServerRequestDuration.Definition, median, mockWave(rate*share*weight, 0.7), with(
				metrics.AttrHTTPRequestMethod.String(method), metrics.AttrHTTPResponseStatusCode.String(code),
				metrics.AttrURLScheme.String("https"))...)
		}
	}

	switch mode {
	case corev1.Service_Spec_GRPC:
		for method, share := range map[string]float64{"shop.v1.Orders/Create": 0.3, "shop.v1.Orders/List": 0.7} {
			c.add(metrics.GRPCCalls.Definition, mockWave(rate*share, 0.7), with(
				metrics.AttrRPCMethod.String(method), metrics.AttrRPCStatusCode.String("OK"))...)
			c.add(metrics.GRPCCalls.Definition, mockWave(rate*share/50, 0.7), with(
				metrics.AttrRPCMethod.String(method), metrics.AttrRPCStatusCode.String("UNAVAILABLE"))...)
		}
	case corev1.Service_Spec_KUBERNETES:
		for resource, share := range map[string]float64{"pods": 0.5, "deployments": 0.2, "secrets": 0.1, "configmaps": 0.2} {
			for verb, verbShare := range map[string]float64{"get": 0.4, "list": 0.35, "watch": 0.2, "delete": 0.05} {
				c.add(metrics.KubernetesRequests.Definition, mockWave(rate*share*verbShare, 0.7), with(
					metrics.AttrKubernetesVerb.String(verb), metrics.AttrKubernetesResource.String(resource))...)
			}
		}
		c.add(metrics.KubernetesRequests.Definition, mockWave(rate/40, 0.9), with(
			metrics.AttrKubernetesVerb.String("create"), metrics.AttrKubernetesResource.String("pods"),
			metrics.AttrKubernetesSubresource.String("exec"))...)
	case corev1.Service_Spec_MCP:
		for tool, share := range map[string]float64{"search_web": 0.4, "read_file": 0.3, "run_query": 0.2, "send_email": 0.1} {
			for result, resultShare := range map[string]float64{
				metrics.MCPErrorNone: 0.93, metrics.MCPErrorTool: 0.05, metrics.MCPErrorProtocol: 0.02,
			} {
				c.add(metrics.MCPOperations.Definition, mockWave(rate*share*resultShare, 0.8), with(
					metrics.AttrMCPMethod.String("tools/call"), metrics.AttrMCPTool.String(tool),
					metrics.AttrMCPError.String(result))...)
			}
		}
		c.add(metrics.MCPOperations.Definition, mockWave(rate/8, 0.8), with(
			metrics.AttrMCPMethod.String("tools/list"), metrics.AttrMCPError.String(metrics.MCPErrorNone))...)
		c.addPlugins(rate, "GUARDRAIL", with)
	case corev1.Service_Spec_LLM:
		for idx, model := range tstLLMModels[:4] {
			share := rate / float64(idx+2)
			modelAttr := metrics.AttrLLMModel.String(model)
			operation := metrics.AttrLLMOperation.String(corev1.Service_Spec_Config_LLM_GENERATE.String())
			for reason, reasonShare := range map[string]float64{"stop": 0.8, "tool_calls": 0.17, "length": 0.03} {
				c.add(metrics.LLMRequests.Definition, mockWave(share*reasonShare, 0.7), with(modelAttr, operation,
					metrics.AttrLLMProtocol.String("OPENAI"), metrics.AttrLLMFinishReason.String(reason))...)
			}
			c.addDuration(metrics.LLMTimeToFirstToken.Definition, 0.6, mockWave(share, 0.7), with(modelAttr)...)
			c.add(metrics.LLMUsageInputTokens.Definition, mockWave(share*2400, 0.7), with(modelAttr, operation)...)
			c.add(metrics.LLMUsageOutputTokens.Definition, mockWave(share*500, 0.7), with(modelAttr, operation)...)
			c.add(metrics.LLMUsageCacheReadInputTokens.Definition, mockWave(share*1100, 0.7), with(modelAttr, operation)...)
		}
		c.addPlugins(rate, "GUARDRAIL", with)
	}
}

func (c *mockMetricComponent) addPlugins(rate float64, typ string,
	with func(attrs ...attribute.KeyValue) []attribute.KeyValue) {
	for result, share := range map[string]float64{
		metrics.PluginResultPassed: 0.95, metrics.PluginResultDenied: 0.03,
		metrics.PluginResultModified: 0.019, metrics.PluginResultErrorDenied: 0.001,
	} {
		c.add(metrics.PluginResults.Definition, mockWave(rate*share, 0.8), with(
			metrics.AttrPluginType.String(typ), metrics.AttrPluginLeg.String(metrics.PluginLegRequest),
			metrics.AttrPluginResult.String(result))...)
	}
}

func (g *mockMetricGenerator) addOctovigil() {
	c := g.newComponent(ccomponents.Octovigil, ccomponents.ComponentNamespaceOctelium)
	c.addWatches("Service", "Session", "Policy", "User")
	c.addDuration(metrics.AuthorizationDecisionDuration.Definition, 0.0008, mockWave(60, 0.6),
		metrics.AttrDecision.String(metrics.DecisionAllowed), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.addDuration(metrics.AuthorizationDecisionDuration.Definition, 0.0011, mockWave(4, 0.8),
		metrics.AttrDecision.String(metrics.DecisionDenied), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.addDuration(metrics.AuthorizationDecisionDuration.Definition, 0.4, mockConst(1.0/9000),
		metrics.AttrOutcome.String(metrics.OutcomeFailure))

	for reason, rate := range map[string]float64{
		metrics.SessionValidationFailureReasonAccessTokenExpired: 0.03,
		metrics.SessionValidationFailureReasonAccessTokenInvalid: 0.004,
		metrics.SessionValidationFailureReasonSessionNotFound:    0.002,
		metrics.SessionValidationFailureReasonAccessTokenMissing: 0.05,
	} {
		c.add(metrics.AuthorizationSessionValidationFailures.Definition, mockWave(rate, 0.8), metrics.AttrReason.String(reason))
	}
	c.add(metrics.AuthorizationEvaluationFailures.Definition, mockConst(1.0/6000),
		metrics.AttrEvaluationStage.String(metrics.EvaluationStageRule),
		metrics.AttrReason.String(metrics.EvaluationFailureReasonError))
	c.add(metrics.AuthorizationEvaluationFailures.Definition, mockConst(1.0/20000),
		metrics.AttrEvaluationStage.String(metrics.EvaluationStageDynamicConfig),
		metrics.AttrReason.String(metrics.EvaluationFailureReasonTimeout))
	c.addRPC("octelium.api.cluster.coctovigil.v1.InternalService", 64, 0.001, "AuthenticateAndAuthorize", "Authorize")
}

func (g *mockMetricGenerator) addAuthServer() {
	c := g.newComponent(ccomponents.AuthServer, ccomponents.ComponentNamespaceOctelium)
	c.addWatches("Session", "IdentityProvider")

	add := func(rate float64, typ, method, outcome, reason string) {
		attrs := []attribute.KeyValue{
			metrics.AttrAuthenticationType.String(typ), metrics.AttrOutcome.String(outcome),
		}
		if method != "" {
			attrs = append(attrs, metrics.AttrAuthenticationMethod.String(method))
		}
		if reason != "" {
			attrs = append(attrs, metrics.AttrReason.String(reason))
		}
		c.add(metrics.AuthenticationAttempts.Definition, mockWave(rate, 0.8), attrs...)
	}
	add(0.03, "IDENTITY_PROVIDER", "OIDC", metrics.OutcomeSuccess, "")
	add(0.012, "IDENTITY_PROVIDER", "GITHUB", metrics.OutcomeSuccess, "")
	add(0.004, "IDENTITY_PROVIDER", "OIDC", metrics.OutcomeRejected, "NOT_ALLOWED")
	add(0.016, "CREDENTIAL", "AUTH_TOKEN", metrics.OutcomeSuccess, "")
	add(0.005, "CREDENTIAL", "OAUTH2", metrics.OutcomeSuccess, "")
	add(0.006, "CREDENTIAL", "AUTH_TOKEN", metrics.OutcomeRejected, "INVALID_CREDENTIAL")
	add(0.002, "CREDENTIAL", "AUTH_TOKEN", metrics.OutcomeRejected, "EXPIRED_CREDENTIAL")
	add(0.0004, "IDENTITY_PROVIDER", "OIDC", metrics.OutcomeFailure, "IDENTITY_PROVIDER_ERROR")
	add(0.3, "REFRESH_TOKEN", "", metrics.OutcomeSuccess, "")
	add(0.003, "REFRESH_TOKEN", "", metrics.OutcomeRejected, "REVOKED_CREDENTIAL")
	add(0.015, "AUTHENTICATOR", "FIDO", metrics.OutcomeSuccess, "")
	add(0.006, "AUTHENTICATOR", "TOTP", metrics.OutcomeSuccess, "")
	add(0.0015, "AUTHENTICATOR", "TOTP", metrics.OutcomeRejected, "INVALID_CREDENTIAL")

	for typ, median := range map[string]float64{"OIDC": 0.3, "GITHUB": 0.45} {
		for _, operation := range []string{
			metrics.AuthenticationProviderOperationCodeExchange, metrics.AuthenticationProviderOperationUserInfo,
		} {
			c.addDuration(metrics.AuthenticationProviderOperationDuration.Definition, median, mockWave(0.03, 0.8),
				metrics.AttrAuthenticationProviderType.String(typ), metrics.AttrOperation.String(operation),
				metrics.AttrOutcome.String(metrics.OutcomeSuccess))
		}
	}
	c.addDuration(metrics.AuthenticationProviderOperationDuration.Definition, 6, mockConst(1.0/2500),
		metrics.AttrAuthenticationProviderType.String("OIDC"),
		metrics.AttrOperation.String(metrics.AuthenticationProviderOperationCodeExchange),
		metrics.AttrOutcome.String(metrics.OutcomeFailure))
	c.add(metrics.AuthenticationProviderFailingCount.Definition, mockConst(1))
	c.add(metrics.AuthenticationRegistrations.Definition, mockWave(0.002, 0.8),
		metrics.AttrAuthenticationRegistrationType.String(metrics.AuthenticationRegistrationTypeDevice),
		metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.addRPC("octelium.api.main.auth.v1.MainService", 0.4, 0.02, "AuthenticateWithRefreshToken", "AuthenticateWithAuthenticationToken")
}

func (g *mockMetricGenerator) addAPIServer() {
	c := g.newComponent(ccomponents.APIServer, ccomponents.ComponentNamespaceOctelium)
	c.addWatches("Session", "Service")

	tunnelTypes := map[string]float64{
		corev1.Session_Status_Connection_WIREGUARD.String(): 1,
		corev1.Session_Status_Connection_QUICV0.String():    0.3,
	}
	for typ, share := range tunnelTypes {
		tunnelAttr := metrics.AttrTunnelType.String(typ)
		c.add(metrics.ClientConnectionActive.Definition, mockWave(140*share, 0.4),
			tunnelAttr, metrics.AttrUserType.String("HUMAN"))
		c.add(metrics.ClientConnectionActive.Definition, mockWave(60*share, 0.05),
			tunnelAttr, metrics.AttrUserType.String("WORKLOAD"))
		c.add(metrics.ClientConnectionSetups.Definition, mockWave(0.02*share, 0.8),
			tunnelAttr, metrics.AttrOutcome.String(metrics.OutcomeSuccess))
		c.add(metrics.ClientConnectionSetups.Definition, mockConst(0.0003*share), tunnelAttr,
			metrics.AttrOutcome.String(metrics.OutcomeFailure),
			metrics.AttrReason.String(metrics.ClientConnectionSetupReasonQueueTimeout))
	}
	c.addDuration(metrics.ClientConnectionSetupDuration.Definition, 0.2, mockWave(0.026, 0.8),
		metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	for reason, rate := range map[string]float64{
		metrics.ClientConnectionClosureReasonClient:       0.02,
		metrics.ClientConnectionClosureReasonDisplaced:    0.001,
		metrics.ClientConnectionClosureReasonUnresponsive: 0.0015,
		metrics.ClientConnectionClosureReasonDisconnected: 0.0005,
	} {
		c.add(metrics.ClientConnectionClosures.Definition, mockWave(rate, 0.8), metrics.AttrReason.String(reason))
	}
	c.addRPC("octelium.api.main.core.v1.MainService", 2, 0.012, "ListService", "GetClusterConfig", "ListSession")
	c.addRPC("octelium.api.main.user.v1.MainService", 1, 0.008, "GetStatus", "ListService")
}

func (g *mockMetricGenerator) addRscServer() {
	c := g.newComponent(ccomponents.RscServer, ccomponents.ComponentNamespaceOctelium)
	for kind, share := range map[string]float64{"Session": 6, "Service": 2, "User": 1.5, "Device": 1, "Policy": 0.4} {
		for operation, opShare := range map[string]float64{"GET": 1, "LIST": 0.3, "UPDATE": 0.1, "CREATE": 0.02} {
			attrs := []attribute.KeyValue{
				metrics.AttrResourceAPIVersion.String("core/v1"), metrics.AttrResourceKind.String(kind),
				metrics.AttrOperation.String(operation),
			}
			c.add(metrics.ResourceOperations.Definition, mockWave(share*opShare, 0.6),
				append(slices.Clone(attrs), metrics.AttrOutcome.String(metrics.OutcomeSuccess))...)
			if operation == "GET" {
				c.add(metrics.ResourceOperations.Definition, mockConst(share/200),
					append(slices.Clone(attrs), metrics.AttrOutcome.String(metrics.OutcomeRejected))...)
			}
		}
	}
	c.add(metrics.ResourceOperations.Definition, mockConst(1.0/9000),
		metrics.AttrResourceAPIVersion.String("core/v1"), metrics.AttrResourceKind.String("Session"),
		metrics.AttrOperation.String("UPDATE"), metrics.AttrOutcome.String(metrics.OutcomeFailure))
	for operation, median := range map[string]float64{"GET": 0.0012, "LIST": 0.006, "UPDATE": 0.009, "CREATE": 0.01} {
		c.addDuration(metrics.ResourceOperationDuration.Definition, median, mockWave(3, 0.6),
			metrics.AttrOperation.String(operation))
	}
	c.add(metrics.StorageConnectionActive.Definition, mockWave(7, 0.7))
	c.add(metrics.StorageConnectionLimit.Definition, mockConst(32))
	c.addDuration(metrics.StorageConnectionWaitDuration.Definition, 0.0004, mockWave(1, 0.6),
		metrics.AttrOperation.String("GET"))
	for operation, median := range map[string]float64{"SELECT": 0.001, "UPDATE": 0.004, "INSERT": 0.004} {
		c.addDuration(metrics.DBClientOperationDuration.Definition, median, mockWave(4, 0.6),
			metrics.AttrDBSystemName.String("postgresql"), metrics.AttrDBOperationName.String(operation))
	}
	c.add(metrics.ResourceEventSubscriberActive.Definition, mockWave(120, 0.05))
	c.add(metrics.ResourceEventSubscriberClosures.Definition, mockConst(1.0/15000),
		metrics.AttrResourceAPIVersion.String("core/v1"), metrics.AttrResourceKind.String("Session"),
		metrics.AttrReason.String(metrics.ResourceEventSubscriberClosureReasonQueueFull))
	c.add(metrics.SecretManagerEnabled.Definition, mockConst(1))
}

func (g *mockMetricGenerator) addIngress() {
	c := g.newComponent(ccomponents.Ingress, ccomponents.ComponentNamespaceOctelium)
	c.addWatches("Service", "Secret")
	c.add(metrics.IngressSnapshotUpdates.Definition, mockWave(0.01, 0.8), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.addDuration(metrics.IngressSnapshotDuration.Definition, 0.04, mockWave(0.01, 0.8))
	c.add(metrics.IngressSnapshotAge.Definition, mockWave(150, 0.9))
	for _, typ := range []string{"Cluster", "Listener", "RouteConfiguration", "Secret"} {
		c.add(metrics.IngressXDSStreamActive.Definition, mockConst(2), metrics.AttrIngressXDSType.String(typ))
		c.add(metrics.IngressXDSResponses.Definition, mockWave(0.02, 0.8),
			metrics.AttrIngressXDSType.String(typ), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	}
	c.add(metrics.IngressXDSResponses.Definition, mockConst(1.0/30000),
		metrics.AttrIngressXDSType.String("Listener"), metrics.AttrOutcome.String(metrics.OutcomeRejected))
	for name, days := range map[string]float64{"cluster": 61, "ns-default": 9, "ns-production": 44} {
		c.add(metrics.CertificateValidityRemaining.Definition, mockConst(days*86400), metrics.AttrCertificateName.String(name))
	}
	c.add(metrics.CertificateUnusableCount.Definition, mockConst(0))
}

func (g *mockMetricGenerator) addNocturne() {
	c := g.newComponent(ccomponents.Nocturne, ccomponents.ComponentNamespaceOctelium)
	c.addWatches("Service", "Session", "Gateway")
	for kind, rate := range map[string]float64{"Service": 0.05, "Session": 0.2, "Gateway": 0.004} {
		kindAttrs := []attribute.KeyValue{
			metrics.AttrResourceAPIVersion.String("core/v1"), metrics.AttrResourceKind.String(kind),
		}
		c.add(metrics.ReconcileOperations.Definition, mockWave(rate, 0.7),
			append(slices.Clone(kindAttrs), metrics.AttrOutcome.String(metrics.OutcomeSuccess))...)
		c.add(metrics.ReconcileOperations.Definition, mockConst(rate/200),
			append(slices.Clone(kindAttrs), metrics.AttrOutcome.String(metrics.OutcomeFailure))...)
		c.addDuration(metrics.ReconcileDuration.Definition, 0.08, mockWave(rate, 0.7), kindAttrs...)
		c.add(metrics.ReconcileQueueSize.Definition, mockWave(rate*4, 1), kindAttrs...)
		failing := 0.0
		if kind == "Service" {
			failing = 2
		}
		c.add(metrics.ReconcileFailingCount.Definition, mockConst(failing), kindAttrs...)
	}

	for _, typ := range []string{
		metrics.SweepTypeExpiredSession, metrics.SweepTypeExpiredCredential, metrics.SweepTypeStaleConnection,
	} {
		c.add(metrics.SweepItems.Definition, mockWave(0.003, 0.8),
			metrics.AttrSweepType.String(typ), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
		c.add(metrics.SweepAge.Definition, mockWave(130, 0.8), metrics.AttrSweepType.String(typ))
	}

	c.add(metrics.UserCount.Definition, mockConst(312), metrics.AttrUserType.String("HUMAN"))
	c.add(metrics.UserCount.Definition, mockConst(58), metrics.AttrUserType.String("WORKLOAD"))
	for state, share := range map[string]float64{"ACTIVE": 1, "PENDING": 0.02, "REJECTED": 0.01} {
		c.add(metrics.SessionCount.Definition, mockWave(420*share, 0.1),
			metrics.AttrSessionType.String("CLIENT"), metrics.AttrSessionState.String(state))
		c.add(metrics.SessionCount.Definition, mockWave(260*share, 0.3),
			metrics.AttrSessionType.String("CLIENTLESS"), metrics.AttrSessionState.String(state))
		c.add(metrics.DeviceCount.Definition, mockWave(380*share, 0.02), metrics.AttrDeviceState.String(state))
	}
	c.add(metrics.SigningKeyAge.Definition, mockAge(g.lastAt.Add(-5*24*time.Hour)),
		metrics.AttrSigningKeyType.String(metrics.SigningKeyTypeAccessToken))
	c.add(metrics.SigningKeyAge.Definition, mockAge(g.lastAt.Add(-12*24*time.Hour)),
		metrics.AttrSigningKeyType.String(metrics.SigningKeyTypeIdentityAssertion))
}

func (g *mockMetricGenerator) addGatewayAgent() {
	for range 2 {
		c := g.newComponent(ccomponents.GWAgent, ccomponents.ComponentNamespaceOctelium)
		c.addWatches("Session", "Gateway")
		for typ, share := range map[string]float64{
			corev1.Session_Status_Connection_WIREGUARD.String(): 1,
			corev1.Session_Status_Connection_QUICV0.String():    0.3,
		} {
			tunnelAttr := metrics.AttrTunnelType.String(typ)
			c.add(metrics.TunnelRunning.Definition, mockConst(1), tunnelAttr)
			c.add(metrics.TunnelPeerCount.Definition, mockWave(90*share, 0.4), tunnelAttr,
				metrics.AttrTunnelPeerState.String(metrics.TunnelPeerStateActive))
			c.add(metrics.TunnelPeerCount.Definition, mockWave(12*share, 0.4), tunnelAttr,
				metrics.AttrTunnelPeerState.String(metrics.TunnelPeerStateInactive))
			for direction, rate := range map[string]float64{
				metrics.NetworkIODirectionReceive: 4e5, metrics.NetworkIODirectionTransmit: 3e6,
			} {
				directionAttr := metrics.AttrNetworkIODirection.String(direction)
				c.add(metrics.TunnelIO.Definition, mockWave(rate*share, 0.7), tunnelAttr, directionAttr)
				c.add(metrics.TunnelPackets.Definition, mockWave(rate*share/900, 0.7), tunnelAttr, directionAttr)
			}
			c.add(metrics.TunnelPacketDrops.Definition, mockWave(0.01, 0.9), tunnelAttr,
				metrics.AttrNetworkIODirection.String(metrics.NetworkIODirectionReceive),
				metrics.AttrReason.String(metrics.TunnelPacketDropReasonInvalidDestination))
			c.add(metrics.TunnelSetups.Definition, mockWave(0.01*share, 0.8), tunnelAttr,
				metrics.AttrOutcome.String(metrics.OutcomeSuccess))
			c.add(metrics.TunnelOperations.Definition, mockWave(0.02*share, 0.8), tunnelAttr,
				metrics.AttrOperation.String(metrics.TunnelOperationAdd), metrics.AttrOutcome.String(metrics.OutcomeSuccess))
			c.add(metrics.TunnelOperations.Definition, mockConst(1.0/20000), tunnelAttr,
				metrics.AttrOperation.String(metrics.TunnelOperationUpdate), metrics.AttrOutcome.String(metrics.OutcomeFailure))
		}
		c.add(metrics.TunnelSetups.Definition, mockConst(0.0004),
			metrics.AttrTunnelType.String(corev1.Session_Status_Connection_QUICV0.String()),
			metrics.AttrOutcome.String(metrics.OutcomeRejected),
			metrics.AttrReason.String(metrics.TunnelSetupReasonAccessTokenExpired))
		c.add(metrics.TunnelKeyAge.Definition, mockAge(g.lastAt.Add(-30*time.Hour)))
	}
}

func (g *mockMetricGenerator) addDNSServer() {
	c := g.newComponent(ccomponents.DNSServer, ccomponents.ComponentNamespaceOctelium)
	c.addWatches("Service", "ClusterConfig")

	for _, itm := range []struct {
		source string
		rate   float64
		codes  map[string]float64
	}{
		{metrics.ResolverSourceCluster, 14, map[string]float64{"NOERROR": 0.97, "NXDOMAIN": 0.03}},
		{metrics.ResolverSourceCache, 9, map[string]float64{"NOERROR": 0.94, "NXDOMAIN": 0.06}},
		{metrics.ResolverSourceUpstream, 3, map[string]float64{"NOERROR": 0.92, "NXDOMAIN": 0.07, "SERVFAIL": 0.01}},
	} {
		for code, share := range itm.codes {
			c.add(metrics.ResolverQueries.Definition, mockWave(itm.rate*share, 0.7),
				metrics.AttrResolverSource.String(itm.source), metrics.AttrDNSResponseCode.String(code))
		}
	}

	c.addDuration(metrics.ResolverUpstreamDuration.Definition, 0.018, mockWave(3, 0.7),
		metrics.AttrOutcome.String(metrics.OutcomeSuccess))
	c.addDuration(metrics.ResolverUpstreamDuration.Definition, 1.6, mockWave(0.03, 0.7),
		metrics.AttrOutcome.String(metrics.OutcomeFailure))
	for reason, rate := range map[string]float64{
		metrics.ResolverUpstreamFailureReasonTimeout:  0.02,
		metrics.ResolverUpstreamFailureReasonServFail: 0.01,
	} {
		c.add(metrics.ResolverUpstreamFailures.Definition, mockWave(rate, 0.9), metrics.AttrReason.String(reason))
	}
}

func mockConst(val float64) mockMetricFn {
	return func(time.Time) float64 {
		return val
	}
}

func mockAge(startedAt time.Time) mockMetricFn {
	return func(at time.Time) float64 {
		return at.Sub(startedAt).Seconds()
	}
}

func mockWave(base, amplitude float64) mockMetricFn {
	phase := rand.Float64()

	return func(at time.Time) float64 {
		day := float64(at.Unix()%86400)/86400 - 0.6
		slow := math.Cos(2 * math.Pi * day)
		fast := math.Sin(2 * math.Pi * (float64(at.Unix())/2700 + phase))
		return base * math.Max(0, 1+amplitude*(0.6*slow+0.25*fast+0.15*(rand.Float64()*2-1)))
	}
}

func mockPoisson(mean float64) int {
	if mean > 30 {
		return max(0, int(math.Round(mean+rand.NormFloat64()*math.Sqrt(mean))))
	}

	limit := math.Exp(-mean)
	product := rand.Float64()
	ret := 0
	for product > limit {
		ret++
		product *= rand.Float64()
	}

	return ret
}

func mockSum(counts []uint64) uint64 {
	var ret uint64
	for _, count := range counts {
		ret += count
	}

	return ret
}
