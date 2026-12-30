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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/pkg/errors"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/otelcol"
	"go.uber.org/zap"
)

type provider struct {
	schemeName string
	octeliumC  octeliumc.ClientInterface
	port       int

	mu                   sync.RWMutex
	watchers             map[uint64]*providerWatcher
	nextWatcherID        uint64
	updateCh             chan struct{}
	updateStopCh         chan struct{}
	updateDoneCh         chan struct{}
	updateLoopGeneration uint64
	updateLoopRunning    bool
	updateDebounce       time.Duration
	updateMaxDelay       time.Duration

	internalLogstoreEndpoint    string
	internalMetricstoreEndpoint string
	remoteEndpoint              string

	factories        *otelcol.Factories
	storageDir       string
	memoryLimitBytes int64

	targetLevel    atomic.Int32
	activeLevel    atomic.Int32
	retrieveFailed atomic.Bool
	retryPending   atomic.Bool

	stateMu       sync.Mutex
	servedDigest  string
	servedLevel   int32
	servedStatus  *configStatus
	failedDigests map[int32]string
	lastConfigs   map[int32]map[string]any
	lastStatuses  map[int32]*configStatus
}

type mt = map[string]any

func (c *provider) newFactory() confmap.ProviderFactory {
	return confmap.NewProviderFactory(func(_ confmap.ProviderSettings) confmap.Provider {
		return newProviderInstance(c)
	})
}

func (p *provider) getExporter(ctx context.Context, exp *enterprisev1.CollectorExporter) (*exporterInfo, error) {

	octeliumC := p.octeliumC
	ret := &exporterInfo{
		Exporter: exp,
	}

	switch exp.Spec.Type.(type) {
	case *enterprisev1.CollectorExporter_Spec_Otlp:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetOtlp()
		if spec == nil {
			return nil, errors.Errorf("nil OTLP exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		compression, err := otlpCompressionToCollectorString(spec.Compression)
		if err != nil {
			return nil, err
		}

		keepalive, err := otlpKeepaliveToCollector(spec.Keepalive)
		if err != nil {
			return nil, err
		}

		c := &exporterOTLP{
			Endpoint:        spec.Endpoint,
			Headers:         otlpHeadersToMap(spec.Headers),
			Compression:     compression,
			Timeout:         timeout,
			WaitForReady:    spec.WaitForReady,
			Authority:       spec.Authority,
			UserAgent:       spec.UserAgent,
			BalancerName:    spec.BalancerName,
			ReadBufferSize:  spec.ReadBufferSize,
			WriteBufferSize: spec.WriteBufferSize,
			Keepalive:       keepalive,
		}
		ret.exp = c

		if spec.Tls != nil {
			c.TLS = &otelClientTLS{
				Insecure:           spec.Tls.Insecure,
				InsecureSkipVerify: spec.Tls.InsecureSkipVerify,
				ServerNameOverride: spec.Tls.ServerNameOverride,
				CAPEM:              spec.Tls.CaPEM,
			}
		}

		if err := p.applyOTLPAuth(ctx, c.Headers, func(h map[string]string) {
			c.Headers = h
		}, spec.Auth); err != nil {
			return nil, err
		}

	case *enterprisev1.CollectorExporter_Spec_OtlpHTTP:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetOtlpHTTP()
		if spec == nil {
			return nil, errors.Errorf("nil OTLPHTTP exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		encoding, err := otlpHTTPEncodingToCollectorString(spec.Encoding)
		if err != nil {
			return nil, err
		}

		compression, err := otlpHTTPCompressionToCollectorString(spec.Compression)
		if err != nil {
			return nil, err
		}

		c := &exporterOTLPHTTP{
			Endpoint:        spec.Endpoint,
			MetricsEndpoint: spec.MetricsEndpoint,
			LogsEndpoint:    spec.LogsEndpoint,
			Headers:         otlpHTTPHeadersToMap(spec.Headers),
			Encoding:        encoding,
			Compression:     compression,
			Timeout:         timeout,
			ReadBufferSize:  spec.ReadBufferSize,
			WriteBufferSize: spec.WriteBufferSize,
		}
		ret.exp = c

		if spec.Tls != nil {
			c.TLS = &otelHTTPClientTLS{
				Insecure:           spec.Tls.Insecure,
				InsecureSkipVerify: spec.Tls.InsecureSkipVerify,
				ServerNameOverride: spec.Tls.ServerNameOverride,
				CAPEM:              spec.Tls.CaPEM,
			}
		}

		if err := p.applyOTLPHTTPAuth(ctx, c.Headers, func(h map[string]string) {
			c.Headers = h
		}, spec.Auth); err != nil {
			return nil, err
		}

	case *enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_:
		ret.HasLogs = false
		ret.HasMetrics = true

		spec := exp.Spec.GetPrometheusRemoteWrite()
		if spec == nil {
			return nil, errors.Errorf("nil PrometheusRemoteWrite exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		translationStrategy, err := prometheusTranslationStrategyToCollectorString(spec.TranslationStrategy)
		if err != nil {
			return nil, err
		}

		c := &exporterPrometheusRemoteWrite{
			Endpoint:            spec.Endpoint,
			Namespace:           spec.Namespace,
			Headers:             prometheusHeadersToMap(spec.Headers),
			ExternalLabels:      prometheusExternalLabelsToMap(spec.ExternalLabels),
			Timeout:             timeout,
			DisableScopeInfo:    spec.DisableScopeInfo,
			MaxBatchSizeBytes:   spec.MaxBatchSizeBytes,
			TranslationStrategy: translationStrategy,
			SendMetadata:        spec.SendMetadata,
		}
		ret.exp = c

		if spec.Tls != nil {
			c.TLS = &prometheusRemoteWriteTLS{
				Insecure:           spec.Tls.Insecure,
				InsecureSkipVerify: spec.Tls.InsecureSkipVerify,
				ServerNameOverride: spec.Tls.ServerNameOverride,
				CAPEM:              spec.Tls.CaPEM,
			}
		}

		if spec.RemoteWriteQueue != nil {
			c.RemoteWriteQueue = &prometheusRemoteWriteQueue{
				Enabled:      spec.RemoteWriteQueue.Enabled,
				QueueSize:    spec.RemoteWriteQueue.QueueSize,
				NumConsumers: spec.RemoteWriteQueue.NumConsumers,
			}
		}

		if spec.ResourceToTelemetryConversion != nil {
			c.ResourceToTelemetryConversion = &prometheusResourceToTelemetryConversion{
				Enabled:                  spec.ResourceToTelemetryConversion.Enabled,
				ExcludeServiceAttributes: spec.ResourceToTelemetryConversion.ExcludeServiceAttributes,
			}
		}

		if spec.TargetInfo != nil {
			c.TargetInfo = &prometheusTargetInfo{
				Enabled: spec.TargetInfo.Enabled,
			}
		}

		if spec.MaxBatchRequestParallelism > 0 {
			v := spec.MaxBatchRequestParallelism
			c.MaxBatchRequestParallelism = &v
		}

		if err := p.applyPrometheusRemoteWriteAuth(ctx, c.Headers, func(h map[string]string) {
			c.Headers = h
		}, spec.Auth); err != nil {
			return nil, err
		}

	case *enterprisev1.CollectorExporter_Spec_Clickhouse_:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetClickhouse()
		if spec == nil {
			return nil, errors.Errorf("nil ClickHouse exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		ttl, err := durationToCollectorString(spec.Ttl)
		if err != nil {
			return nil, err
		}

		compress, err := clickhouseCompressionToCollectorString(spec.Compression)
		if err != nil {
			return nil, err
		}

		c := &exporterClickhouse{
			Endpoint:         spec.Endpoint,
			Username:         spec.Username,
			Database:         spec.Database,
			ConnectionParams: clickhouseConnectionParamsToMap(spec.ConnectionParams),
			LogsTableName:    spec.LogsTableName,
			MetricsTables:    clickhouseMetricsTablesToCollector(spec.MetricsTables),
			TTL:              ttl,
			CreateSchema:     &spec.CreateSchema,
			Compress:         compress,
			AsyncInsert:      &spec.AsyncInsert,
			JSON:             spec.Json,
			ClusterName:      spec.ClusterName,
			TableEngine:      clickhouseTableEngineToCollector(spec.TableEngine),
			Timeout:          timeout,
		}
		ret.exp = c

		if spec.Tls != nil {
			c.TLS = &clickhouseTLS{
				Insecure:           spec.Tls.Insecure,
				InsecureSkipVerify: spec.Tls.InsecureSkipVerify,
				ServerNameOverride: spec.Tls.ServerNameOverride,
				CAPEM:              spec.Tls.CaPEM,
			}
		}

		if spec.GetPassword() != nil && spec.GetPassword().GetFromSecret() != "" {
			sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
				Name: spec.GetPassword().GetFromSecret(),
			})
			if err != nil {
				return nil, err
			}

			c.Password = uenterprisev1.ToSecret(sec).GetValueStr()
		}

	case *enterprisev1.CollectorExporter_Spec_Elasticsearch_:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetElasticsearch()
		if spec == nil {
			return nil, errors.Errorf("nil Elasticsearch exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		c := &exporterElasticsearch{
			Endpoint:     spec.Endpoint,
			Endpoints:    append([]string(nil), spec.Endpoints...),
			CloudID:      spec.CloudID,
			Pipeline:     spec.Pipeline,
			LogsIndex:    spec.LogsIndex,
			MetricsIndex: spec.MetricsIndex,
			Headers:      elasticHeadersToMap(spec.Headers),
			Timeout:      timeout,
		}
		ret.exp = c

		switch spec.Compression {
		case enterprisev1.CollectorExporter_Spec_Elasticsearch_GZIP,
			enterprisev1.CollectorExporter_Spec_Elasticsearch_COMPRESSION_UNSET:
		case enterprisev1.CollectorExporter_Spec_Elasticsearch_NONE:
			c.Compression = "none"
		default:
			return nil, errors.Errorf("invalid Elasticsearch compression")
		}

		if spec.Tls != nil && spec.Tls.InsecureSkipVerify {
			c.TLS = &elasticTLS{
				InsecureSkipVerify: true,
			}
		}

		if spec.Auth != nil {
			switch spec.Auth.Type.(type) {
			case *enterprisev1.CollectorExporter_Spec_Elasticsearch_Auth_ApiKey:
				if spec.Auth.GetApiKey().GetFromSecret() != "" {
					sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
						Name: spec.Auth.GetApiKey().GetFromSecret(),
					})
					if err != nil {
						return nil, err
					}

					c.APIKey = uenterprisev1.ToSecret(sec).GetValueStr()
				}

			case *enterprisev1.CollectorExporter_Spec_Elasticsearch_Auth_Basic_:
				basic := spec.Auth.GetBasic()
				if basic != nil {
					c.User = basic.User

					if basic.GetPassword() != nil && basic.GetPassword().GetFromSecret() != "" {
						sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
							Name: basic.GetPassword().GetFromSecret(),
						})
						if err != nil {
							return nil, err
						}

						c.Password = uenterprisev1.ToSecret(sec).GetValueStr()
					}
				}
			}
		}

	case *enterprisev1.CollectorExporter_Spec_Kafka_:
		spec := exp.Spec.GetKafka()
		if spec == nil {
			return nil, errors.Errorf("nil Kafka exporter spec")
		}

		ret.HasLogs, ret.HasMetrics = kafkaExporterSignalCapabilities(spec)

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		connIdleTimeout, err := durationToCollectorString(spec.ConnIdleTimeout)
		if err != nil {
			return nil, err
		}

		c := &exporterKafka{
			Brokers:                              append([]string(nil), spec.Brokers...),
			ProtocolVersion:                      spec.ProtocolVersion,
			ClientID:                             spec.ClientID,
			RecordHeaders:                        kafkaHeadersToCollector(spec.RecordHeaders),
			Timeout:                              timeout,
			ConnIdleTimeout:                      connIdleTimeout,
			PartitionLogsByResourceAttributes:    spec.PartitionLogsByResourceAttributes,
			PartitionMetricsByResourceAttributes: spec.PartitionMetricsByResourceAttributes,
		}
		ret.exp = c

		if spec.Logs != nil {
			enc, err := kafkaEncodingToCollectorString(spec.Logs.Encoding, true)
			if err != nil {
				return nil, err
			}

			c.Logs = &exporterKafkaSignal{
				Topic:    spec.Logs.Topic,
				Encoding: enc,
			}
		}

		if spec.Metrics != nil {
			enc, err := kafkaEncodingToCollectorString(spec.Metrics.Encoding, false)
			if err != nil {
				return nil, err
			}

			c.Metrics = &exporterKafkaSignal{
				Topic:    spec.Metrics.Topic,
				Encoding: enc,
			}
		}

		if spec.Tls != nil {
			c.TLS = &exporterKafkaTLS{
				Insecure:           spec.Tls.Insecure,
				InsecureSkipVerify: spec.Tls.InsecureSkipVerify,
			}
		}

		if spec.Auth != nil {
			switch spec.Auth.Type.(type) {
			case *enterprisev1.CollectorExporter_Spec_Kafka_Auth_Sasl:
				sasl := spec.Auth.GetSasl()
				if sasl != nil {
					mech, err := kafkaSASLMechanismToCollectorString(sasl.Mechanism)
					if err != nil {
						return nil, err
					}

					c.Auth = &exporterKafkaAuth{
						SASL: &exporterKafkaSASL{
							Username:  sasl.Username,
							Mechanism: mech,
						},
					}

					if sasl.GetPassword() != nil && sasl.GetPassword().GetFromSecret() != "" {
						sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
							Name: sasl.GetPassword().GetFromSecret(),
						})
						if err != nil {
							return nil, err
						}

						c.Auth.SASL.Password = uenterprisev1.ToSecret(sec).GetValueStr()
					}
				}
			}
		}

		if spec.Producer != nil {
			compression, err := kafkaProducerCompressionToCollectorString(spec.Producer.Compression)
			if err != nil {
				return nil, err
			}

			linger, err := durationToCollectorString(spec.Producer.Linger)
			if err != nil {
				return nil, err
			}

			c.Producer = &exporterKafkaProducer{
				MaxMessageBytes:        spec.Producer.MaxMessageBytes,
				RequiredAcks:           spec.Producer.RequiredAcks,
				Compression:            compression,
				FlushMaxMessages:       spec.Producer.FlushMaxMessages,
				AllowAutoTopicCreation: spec.Producer.AllowAutoTopicCreation,
				Linger:                 linger,
			}
		}

	case *enterprisev1.CollectorExporter_Spec_Datadog_:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetDatadog()
		if spec == nil {
			return nil, errors.Errorf("nil Datadog exporter spec")
		}

		c := &exporterDatadog{
			API: &exporterDatadogAPI{},
		}
		ret.exp = c

		if spec.Api != nil {
			c.API.Site = spec.Api.Site
			c.API.FailOnInvalidKey = spec.Api.FailOnInvalidKey

			if spec.Api.GetKey() != nil && spec.Api.GetKey().GetFromSecret() != "" {
				sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
					Name: spec.Api.GetKey().GetFromSecret(),
				})
				if err != nil {
					return nil, err
				}

				c.API.Key = uenterprisev1.ToSecret(sec).GetValueStr()
			}
		}

		c.Hostname = spec.Hostname

		if spec.Metrics != nil {
			c.Metrics = &exporterDatadogMetrics{
				Endpoint:                           spec.Metrics.Endpoint,
				ResourceAttributesAsTags:           spec.Metrics.ResourceAttributesAsTags,
				InstrumentationScopeMetadataAsTags: spec.Metrics.InstrumentationScopeMetadataAsTags,
			}
		}

		if spec.Logs != nil {
			batchWait, err := durationToCollectorString(spec.Logs.BatchWait)
			if err != nil {
				return nil, err
			}

			c.Logs = &exporterDatadogLogs{
				Endpoint:         spec.Logs.Endpoint,
				CompressionLevel: spec.Logs.CompressionLevel,
				BatchWait:        batchWait,
			}

			c.Logs.UseCompression = &spec.Logs.UseCompression
		}

		if spec.HostMetadata != nil {
			reporterPeriod, err := durationToCollectorString(spec.HostMetadata.ReporterPeriod)
			if err != nil {
				return nil, err
			}

			c.HostMetadata = &exporterDatadogHostMetadata{
				ReporterPeriod: reporterPeriod,
			}

			c.HostMetadata.Enabled = &spec.HostMetadata.Enabled
		}

		hostnameDetectionTimeout, err := durationToCollectorString(spec.HostnameDetectionTimeout)
		if err != nil {
			return nil, err
		}
		c.HostnameDetectionTimeout = hostnameDetectionTimeout

	case *enterprisev1.CollectorExporter_Spec_Logzio_:
		ret.HasLogs = true
		ret.HasMetrics = false

		spec := exp.Spec.GetLogzio()
		if spec == nil {
			return nil, errors.Errorf("nil Logzio exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		c := &exporterLogzio{
			Region:   spec.Region,
			Endpoint: spec.Endpoint,
			Timeout:  timeout,
		}
		ret.exp = c

		if spec.GetToken() != nil && spec.GetToken().GetFromSecret() != "" {
			sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
				Name: spec.GetToken().GetFromSecret(),
			})
			if err != nil {
				return nil, err
			}

			c.AccountToken = uenterprisev1.ToSecret(sec).GetValueStr()
		}

	case *enterprisev1.CollectorExporter_Spec_Splunk_:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetSplunk()
		if spec == nil {
			return nil, errors.Errorf("nil Splunk exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		c := &exporterSplunk{
			Endpoint:                spec.Endpoint,
			Source:                  spec.Source,
			SourceType:              spec.SourceType,
			Index:                   spec.Index,
			UseMultiMetricFormat:    spec.UseMultiMetricFormat,
			SplunkAppName:           spec.AppName,
			SplunkAppVersion:        spec.AppVersion,
			MaxContentLengthLogs:    spec.MaxContentLengthLogs,
			MaxContentLengthMetrics: spec.MaxContentLengthMetrics,
			DisableCompression:      spec.DisableCompression,
			Timeout:                 timeout,
		}
		ret.exp = c

		if spec.MaxIdleConns != 0 {
			c.Keepalive = &splunkKeepalive{
				MaxIdleConns: spec.MaxIdleConns,
			}
		}

		if spec.Tls != nil && spec.Tls.InsecureSkipVerify {
			c.TLS = &splunkTLS{
				InsecureSkipVerify: true,
			}
		}

		if spec.GetToken() != nil && spec.GetToken().GetFromSecret() != "" {
			sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
				Name: spec.GetToken().GetFromSecret(),
			})
			if err != nil {
				return nil, err
			}

			c.Token = uenterprisev1.ToSecret(sec).GetValueStr()
		}

	case *enterprisev1.CollectorExporter_Spec_AzureMonitor_:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetAzureMonitor()
		if spec == nil {
			return nil, errors.Errorf("nil AzureMonitor exporter spec")
		}

		maxBatchInterval, err := durationToCollectorString(spec.MaxBatchInterval)
		if err != nil {
			return nil, err
		}

		shutdownTimeout, err := durationToCollectorString(spec.ShutdownTimeout)
		if err != nil {
			return nil, err
		}

		c := &exporterAzureMonitor{
			Endpoint:               spec.Endpoint,
			MaxBatchSize:           spec.MaxBatchSize,
			MaxBatchInterval:       maxBatchInterval,
			ShutdownTimeout:        shutdownTimeout,
			CustomEventsEnabled:    spec.CustomEventsEnabled,
			ExceptionEventsEnabled: spec.ExceptionEventsEnabled,
		}
		ret.exp = c

		if spec.GetConnectionString() != nil && spec.GetConnectionString().GetFromSecret() != "" {
			sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
				Name: spec.GetConnectionString().GetFromSecret(),
			})
			if err != nil {
				return nil, err
			}

			c.ConnectionString = uenterprisev1.ToSecret(sec).GetValueStr()
		}

		if spec.GetInstrumentationKey() != nil && spec.GetInstrumentationKey().GetFromSecret() != "" {
			sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
				Name: spec.GetInstrumentationKey().GetFromSecret(),
			})
			if err != nil {
				return nil, err
			}

			c.InstrumentationKey = uenterprisev1.ToSecret(sec).GetValueStr()
		}

		if spec.MaxBatchInterval != nil {
			if err := validateCollectorDuration(
				"AzureMonitor maxBatchInterval",
				spec.MaxBatchInterval,
				time.Second,
				10*time.Minute,
				true,
			); err != nil {
				return nil, err
			}
		}

		if spec.ShutdownTimeout != nil {
			if err := validateCollectorDuration(
				"AzureMonitor shutdownTimeout",
				spec.ShutdownTimeout,
				time.Second,
				5*time.Minute,
				true,
			); err != nil {
				return nil, err
			}
		}

	case *enterprisev1.CollectorExporter_Spec_InfluxDB_:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetInfluxDB()
		if spec == nil {
			return nil, errors.Errorf("nil InfluxDB exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		metricsSchema, err := influxMetricsSchemaToCollectorString(spec.MetricsSchema)
		if err != nil {
			return nil, err
		}

		precision, err := influxPrecisionToCollectorString(spec.Precision)
		if err != nil {
			return nil, err
		}

		c := &exporterInfluxDB{
			Endpoint:            spec.Endpoint,
			Org:                 spec.Org,
			Bucket:              spec.Bucket,
			Headers:             influxHeadersToMap(spec.Headers),
			MetricsSchema:       metricsSchema,
			Precision:           precision,
			PayloadMaxLines:     spec.PayloadMaxLines,
			PayloadMaxBytes:     spec.PayloadMaxBytes,
			Timeout:             timeout,
			LogRecordDimensions: append([]string(nil), spec.LogRecordDimensions...),
		}
		ret.exp = c

		if spec.GetToken() != nil && spec.GetToken().GetFromSecret() != "" {
			sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
				Name: spec.GetToken().GetFromSecret(),
			})
			if err != nil {
				return nil, err
			}

			c.Token = uenterprisev1.ToSecret(sec).GetValueStr()
		}

		if spec.V1Compatibility != nil {
			c.V1Compatibility = &exporterInfluxDBV1Compatibility{
				Enabled:  spec.V1Compatibility.Enabled,
				DB:       spec.V1Compatibility.Db,
				Username: spec.V1Compatibility.Username,
			}

			if spec.V1Compatibility.GetPassword() != nil &&
				spec.V1Compatibility.GetPassword().GetFromSecret() != "" {
				sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
					Name: spec.V1Compatibility.GetPassword().GetFromSecret(),
				})
				if err != nil {
					return nil, err
				}

				c.V1Compatibility.Password = uenterprisev1.ToSecret(sec).GetValueStr()
			}
		}
	case *enterprisev1.CollectorExporter_Spec_AzureDataExplorer_:
		ret.HasLogs = true
		ret.HasMetrics = true

		spec := exp.Spec.GetAzureDataExplorer()
		if spec == nil {
			return nil, errors.Errorf("nil AzureDataExplorer exporter spec")
		}

		timeout, err := durationToCollectorString(spec.Timeout)
		if err != nil {
			return nil, err
		}

		ingestionType, err := azureDataExplorerIngestionTypeToCollectorString(spec.IngestionType)
		if err != nil {
			return nil, err
		}

		c := &exporterAzureDataExplorer{
			ClusterURI:         spec.ClusterURI,
			Database:           spec.Database,
			MetricTable:        spec.MetricsTable,
			LogTable:           spec.LogsTable,
			MetricTableMapping: spec.MetricsTableMapping,
			LogTableMapping:    spec.LogsTableMapping,
			IngestionType:      ingestionType,
			Timeout:            timeout,
		}
		ret.exp = c

		if spec.Auth != nil {
			switch spec.Auth.Type.(type) {
			case *enterprisev1.CollectorExporter_Spec_AzureDataExplorer_Auth_ServicePrincipal:
				sp := spec.Auth.GetServicePrincipal()
				if sp != nil {
					c.ApplicationID = sp.ApplicationID
					c.TenantID = sp.TenantID

					if sp.GetApplicationKey() != nil && sp.GetApplicationKey().GetFromSecret() != "" {
						sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
							Name: sp.GetApplicationKey().GetFromSecret(),
						})
						if err != nil {
							return nil, err
						}

						c.ApplicationKey = uenterprisev1.ToSecret(sec).GetValueStr()
					}
				}

			case *enterprisev1.CollectorExporter_Spec_AzureDataExplorer_Auth_ManagedIdentity:
				mi := spec.Auth.GetManagedIdentity()
				if mi != nil {
					c.ManagedIdentityID = mi.Id
				}

			case *enterprisev1.CollectorExporter_Spec_AzureDataExplorer_Auth_AzureDefault:
				c.UseAzureAuth = true
			}
		}
	default:
		return nil, errors.Errorf("Unsupported exporter type: %+v", exp)
	}

	if err := ret.toExporterMapAny(); err != nil {
		return nil, err
	}

	return ret, nil

}

func (e *exporterInfo) toExporterMapAny() error {
	jsn, err := json.Marshal(e.exp)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(jsn, &e.exporterMap); err != nil {
		return err
	}
	return nil
}

func (p *provider) getType(exp *enterprisev1.CollectorExporter) string {

	switch exp.Spec.Type.(type) {
	case *enterprisev1.CollectorExporter_Spec_AzureDataExplorer_:
		return "azuredataexplorer"
	case *enterprisev1.CollectorExporter_Spec_AzureMonitor_:
		return "azuremonitor"
	case *enterprisev1.CollectorExporter_Spec_Datadog_:
		return "datadog"
	case *enterprisev1.CollectorExporter_Spec_Elasticsearch_:
		return "elasticsearch"
	case *enterprisev1.CollectorExporter_Spec_InfluxDB_:
		return "influxdb"
	case *enterprisev1.CollectorExporter_Spec_Kafka_:
		return "kafka"
	case *enterprisev1.CollectorExporter_Spec_Logzio_:
		return "logzio"
	case *enterprisev1.CollectorExporter_Spec_Otlp:
		return "otlp"
	case *enterprisev1.CollectorExporter_Spec_OtlpHTTP:
		return "otlphttp"
	case *enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_:
		return "prometheusremotewrite"
	case *enterprisev1.CollectorExporter_Spec_Splunk_:
		return "splunk_hec"
	case *enterprisev1.CollectorExporter_Spec_Clickhouse_:
		return "clickhouse"
	default:
		return ""
	}
}

func (p *provider) getTypeName(exp *enterprisev1.CollectorExporter) string {
	return fmt.Sprintf("%s/%s", p.getType(exp), exp.Metadata.Uid)
}

func (c *provider) getConfig(ctx context.Context) (map[string]any, error) {
	return c.getConfigForLevel(ctx, c.getActiveLevel())
}

func (c *provider) getConfigForLevel(ctx context.Context, level int32) (map[string]any, error) {
	ret, _, err := c.getConfigWithStatus(ctx, level)
	return ret, err
}

func (c *provider) getConfigWithStatus(ctx context.Context, level int32) (map[string]any, *configStatus, error) {
	status := &configStatus{
		isInternalOnly: level >= collectorLevelInternal,
		isMemoryQueue:  level >= collectorLevelInternalMemoryQueue,
	}

	ret, err := c.getInitConfigForLevel(level)
	if err != nil {
		return nil, nil, errors.Errorf("Could not get init config: %+v", err)
	}

	if level >= collectorLevelInternal {
		return ret, status, nil
	}

	octeliumC := c.octeliumC
	cc, err := octeliumC.EnterpriseV1Utils().GetClusterConfig(ctx)
	if err != nil {
		return nil, nil, err
	}

	exporterList, err := octeliumC.EnterpriseC().ListCollectorExporter(ctx, &rmetav1.ListOptions{})
	if err != nil {
		return nil, nil, err
	}

	exportersMap := ret["exporters"].(map[string]any)
	extensionsMap := ret["extensions"].(map[string]any)
	processorsMap := ret["processors"].(map[string]any)
	serviceMap := ret["service"].(map[string]any)
	serviceExtensions := serviceMap["extensions"].([]string)
	pipelinesMap := serviceMap["pipelines"].(map[string]any)

	if cc.Spec.Collector == nil {
		zap.L().Debug("No Collector in the ClusterConfig. Nothing to be done...")
		return ret, status, nil
	}

	var exporterInfoList []*exporterInfo

	getExporterInfo := func(name string) *exporterInfo {
		for _, itm := range exporterInfoList {
			if itm.Exporter.Metadata.Name == name {
				return itm
			}
		}
		return nil
	}

	for _, exp := range exporterList.Items {
		if exp.Spec.IsDisabled {
			continue
		}

		info, err := c.getExporter(ctx, exp)
		if err != nil {
			zap.L().Warn("Could not get exporter info. Ignoring it...",
				zap.String("name", exp.Metadata.Name),
				zap.Error(err),
			)
			status.isExporterIgnored = true
			continue
		}

		if err := c.validateExporterInfo(info); err != nil {
			zap.L().Warn("Invalid exporter config. Ignoring it...",
				zap.String("name", exp.Metadata.Name),
				zap.Error(err),
			)
			status.isExporterIgnored = true
			continue
		}

		if err := c.setLogFilter(info); err != nil {
			zap.L().Warn("Invalid exporter logCondition. Ignoring the exporter...",
				zap.String("name", exp.Metadata.Name),
				zap.Error(err),
			)
			status.isExporterIgnored = true
			continue
		}

		exporterInfoList = append(exporterInfoList, info)
		zap.L().Debug("Exporter added", zap.String("name", info.Exporter.Metadata.Name))
		exportersMap[c.getTypeName(info.Exporter)] = info.exporterMap
		for k, v := range info.extensionMap {
			extensionsMap[k] = v
			serviceExtensions = append(serviceExtensions, k)
		}
	}

	serviceMap["extensions"] = serviceExtensions

	for _, pipeline := range cc.Spec.Collector.Pipelines {
		if pipeline.IsDisabled {
			continue
		}
		if len(pipeline.Exporters) < 1 {
			continue
		}

		pipelineType := func() string {
			switch pipeline.Type {
			case enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS:
				return "logs"
			case enterprisev1.ClusterConfig_Spec_Collector_Pipeline_METRICS:
				return "metrics"
			default:
				return ""
			}
		}()
		if pipelineType == "" {
			continue
		}

		addPipeline := func(name string, exporters []string, processors ...string) {
			decoupleProcessor := fmt.Sprintf("%s/%s-%s", decoupleProcessorType, pipelineType, name)
			processorsMap[decoupleProcessor] = c.getDecoupleProcessorConfig(exporters)

			pipelinesMap[fmt.Sprintf("%s/%s", pipelineType, name)] = mt{
				"receivers":  []string{"octelium_otlp"},
				"exporters":  exporters,
				"processors": slices.Concat([]string{decoupleProcessor, exportersMemoryLimiter}, processors, []string{"batch"}),
			}
		}

		var exporters []string
		for _, exp := range pipeline.Exporters {
			info := getExporterInfo(exp)
			if info == nil {
				continue
			}
			switch {
			case pipeline.Type == enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS && !info.HasLogs:
				continue
			case pipeline.Type == enterprisev1.ClusterConfig_Spec_Collector_Pipeline_METRICS && !info.HasMetrics:
				continue
			case pipeline.Type == enterprisev1.ClusterConfig_Spec_Collector_Pipeline_LOGS && info.logFilter != nil:
				uid := info.Exporter.Metadata.Uid
				filterProcessor := fmt.Sprintf("%s/%s", filterProcessorType, uid)
				processorsMap[filterProcessor] = info.logFilter
				addPipeline(fmt.Sprintf("%s/%s", pipeline.Name, uid),
					[]string{c.getTypeName(info.Exporter)}, filterProcessor)
				continue
			}
			exporters = append(exporters, c.getTypeName(info.Exporter))
		}

		if len(exporters) > 0 {
			addPipeline(pipeline.Name, exporters)
		}
	}

	isValidated := false
	status.isInlineConfigIgnored = cc.Spec.Collector.AdditionalInlineConfig != ""
	if level == collectorLevelFull && cc.Spec.Collector.AdditionalInlineConfig != "" {
		merged, err := c.mergeInlineConfig(ctx, ret, cc.Spec.Collector.AdditionalInlineConfig)
		if err != nil {
			zap.L().Warn("Could not apply the additional inline config. Ignoring it...", zap.Error(err))
		} else {
			ret = merged
			isValidated = true
			status.isInlineConfigIgnored = false
		}
	}

	if !isValidated {
		if err := c.validateConfig(ctx, ret); err != nil {
			zap.L().Warn("Invalid collector config. Using the internal pipelines only", zap.Error(err))
			status.isInternalOnly = true
			ret, err := c.getInitConfigForLevel(collectorLevelInternal)
			return ret, status, err
		}
	}

	zap.L().Debug("Successfully obtained provider config",
		zap.Int("exporters", len(exporterInfoList)),
		zap.Int("pipelines", len(pipelinesMap)),
	)

	return ret, status, nil
}

const (
	internalExporterTimeout                  = "15s"
	internalExporterShutdownTimeout          = "30s"
	internalExporterRetryInitialInterval     = "1s"
	internalExporterRetryMaxInterval         = "15s"
	internalExporterRetryMaxElapsedTime      = "10m"
	internalExporterQueueSizeBytes           = 64 << 20
	internalExporterPersistentQueueSizeBytes = 256 << 20
	internalExporterBatchMinSizeBytes        = 256 << 10
	internalLogstoreBatchMaxSizeBytes        = 4 << 20
	internalMetricstoreBatchMaxSizeBytes     = 2 << 20
	internalExporterBatchFlushTimeout        = "200ms"
	internalMetricstoreBatchFlushTimeout     = "2s"
	internalExporterConsumers                = 2
	internalExporterMaxRecvMessageMiB        = 4
	internalLogstoreMaxSendMessageMiB        = 16
	internalMetricstoreMaxSendMessageMiB     = 8
	internalExporterKeepaliveTime            = "30s"
	internalExporterKeepaliveTimeout         = "10s"
	receiverMaxRecvMessageMiB                = 16
	receiverMaxConcurrentStreams             = 1024
	queueStorageExtension                    = "file_storage/queue"
	queueStorageTimeout                      = "5s"
	queueStorageMaxSizeBytes                 = 768 << 20
	queueStorageCompactionInterval           = "30s"
	decoupleProcessorType                    = "octelium_decouple"
	decoupleProcessorQueueSize               = 128
	decoupleProcessorMaxQueuedBytes          = 32 << 20
	decoupleProcessorShutdownTimeout         = "5s"
	filterProcessorType                      = "octelium_filter"
	internalMemoryLimiter                    = "memory_limiter"
	exportersMemoryLimiter                   = "memory_limiter/exporters"
	memoryLimiterCheckInterval               = "500ms"
	defaultCollectorMemoryLimitBytes         = int64(2 << 30)
)

func (c *provider) getInternalExporterConfig(
	endpoint string,
	maxSendMessageMiB int,
	flushTimeout string,
	maxBatchSizeBytes int,
	useStorage bool,
) map[string]any {
	queue := mt{
		"enabled":           true,
		"num_consumers":     internalExporterConsumers,
		"wait_for_result":   false,
		"block_on_overflow": false,
		"sizer":             "bytes",
		"queue_size":        internalExporterQueueSizeBytes,
		"batch": mt{
			"flush_timeout": flushTimeout,
			"min_size":      internalExporterBatchMinSizeBytes,
			"max_size":      maxBatchSizeBytes,
			"sizer":         "bytes",
		},
	}

	if useStorage {
		queue["queue_size"] = internalExporterPersistentQueueSizeBytes
		queue["storage"] = queueStorageExtension
	}

	ret := mt{
		"endpoint":                   endpoint,
		"compression":                "gzip",
		"wait_for_ready":             false,
		"timeout":                    internalExporterTimeout,
		"shutdown_timeout":           internalExporterShutdownTimeout,
		"max_call_recv_msg_size_mib": internalExporterMaxRecvMessageMiB,
		"max_call_send_msg_size_mib": maxSendMessageMiB,
		"keepalive": mt{
			"time":                  internalExporterKeepaliveTime,
			"timeout":               internalExporterKeepaliveTimeout,
			"permit_without_stream": false,
		},
		"sending_queue": queue,
		"retry_on_failure": mt{
			"enabled":          true,
			"initial_interval": internalExporterRetryInitialInterval,
			"max_interval":     internalExporterRetryMaxInterval,
			"max_elapsed_time": internalExporterRetryMaxElapsedTime,
		},
	}

	if c.remoteEndpoint != "" {
		ret["remote"] = true
	}

	return ret
}

func kafkaExporterSignalCapabilities(
	_ *enterprisev1.CollectorExporter_Spec_Kafka,
) (bool, bool) {
	return true, true
}

func (c *provider) getInitConfig(ctx context.Context) (map[string]any, error) {
	return c.getInitConfigForLevel(collectorLevelFull)
}

func (c *provider) getInitConfigForLevel(level int32) (map[string]any, error) {
	useStorage := c.storageDir != "" && level < collectorLevelInternalMemoryQueue

	extensions := mt{}
	serviceExtensions := []string{}
	if useStorage {
		extensions[queueStorageExtension] = c.getQueueStorageConfig()
		serviceExtensions = append(serviceExtensions, queueStorageExtension)
	}

	return mt{
		"exporters": mt{
			"octelium_otlp/logstore": c.getInternalExporterConfig(
				c.getInternalLogstoreEndpoint(),
				internalLogstoreMaxSendMessageMiB,
				internalExporterBatchFlushTimeout,
				internalLogstoreBatchMaxSizeBytes,
				useStorage,
			),
			"octelium_otlp/metricstore": c.getInternalExporterConfig(
				c.getInternalMetricstoreEndpoint(),
				internalMetricstoreMaxSendMessageMiB,
				internalMetricstoreBatchFlushTimeout,
				internalMetricstoreBatchMaxSizeBytes,
				useStorage,
			),
		},
		"extensions": extensions,
		"receivers": mt{
			"octelium_otlp": mt{
				"endpoint":               fmt.Sprintf(":%d", c.port),
				"max_recv_msg_size_mib":  receiverMaxRecvMessageMiB,
				"max_concurrent_streams": receiverMaxConcurrentStreams,
			},
		},
		"processors": mt{
			"batch":                c.getUserBatchProcessorConfig(),
			internalMemoryLimiter:  c.getMemoryLimiterConfig(75, 15),
			exportersMemoryLimiter: c.getMemoryLimiterConfig(50, 10),
		},
		"service": mt{
			"extensions": serviceExtensions,
			"pipelines": mt{
				"logs": mt{
					"receivers":  []string{"octelium_otlp"},
					"processors": []string{internalMemoryLimiter},
					"exporters":  []string{"octelium_otlp/logstore"},
				},
				"metrics": mt{
					"receivers":  []string{"octelium_otlp"},
					"processors": []string{internalMemoryLimiter},
					"exporters":  []string{"octelium_otlp/metricstore"},
				},
			},
		},
	}, nil
}

func (c *provider) getQueueStorageConfig() map[string]any {
	return mt{
		"directory": c.storageDir,
		"timeout":   queueStorageTimeout,
		"max_size":  queueStorageMaxSizeBytes,
		"recreate":  true,
		"compaction": mt{
			"directory":      c.storageDir,
			"on_start":       false,
			"on_rebound":     true,
			"check_interval": queueStorageCompactionInterval,
		},
	}
}

func (c *provider) getUserBatchProcessorConfig() map[string]any {
	return mt{}
}

func (c *provider) getDecoupleProcessorConfig(exporters []string) map[string]any {
	return mt{
		"queue_size":       decoupleProcessorQueueSize,
		"max_queued_bytes": decoupleProcessorMaxQueuedBytes,
		"shutdown_timeout": decoupleProcessorShutdownTimeout,
		"destinations":     getTelemetryDestinations(exporters),
	}
}

func (c *provider) getMemoryLimiterConfig(limitPercentage, spikePercentage int64) map[string]any {
	total := c.memoryLimitBytes
	if total <= 0 {
		total = defaultCollectorMemoryLimitBytes
	}

	return mt{
		"check_interval":  memoryLimiterCheckInterval,
		"limit_mib":       max(total*limitPercentage/100>>20, 1),
		"spike_limit_mib": total * spikePercentage / 100 >> 20,
	}
}

type exporterInfo struct {
	Exporter     *enterprisev1.CollectorExporter
	exp          any
	HasLogs      bool
	HasMetrics   bool
	exporterMap  map[string]any
	extensionMap map[string]any
	logFilter    map[string]any
}

func (p *provider) getInternalLogstoreEndpoint() string {
	if p.remoteEndpoint != "" {
		return p.remoteEndpoint
	}
	if p.internalLogstoreEndpoint != "" {
		return p.internalLogstoreEndpoint
	}
	return defaultInternalLogstoreEndpoint
}

func (p *provider) getInternalMetricstoreEndpoint() string {
	if p.remoteEndpoint != "" {
		return p.remoteEndpoint
	}
	if p.internalMetricstoreEndpoint != "" {
		return p.internalMetricstoreEndpoint
	}
	return defaultInternalMetricstoreEndpoint
}

func durationToCollectorString(d *metav1.Duration) (string, error) {
	if d == nil {
		return "", nil
	}

	switch d.Type.(type) {
	case *metav1.Duration_Milliseconds:
		if d.GetMilliseconds() == 0 {
			return "", errors.Errorf("duration milliseconds cannot be zero")
		}
		return fmt.Sprintf("%dms", d.GetMilliseconds()), nil

	case *metav1.Duration_Seconds:
		if d.GetSeconds() == 0 {
			return "", errors.Errorf("duration seconds cannot be zero")
		}
		return fmt.Sprintf("%ds", d.GetSeconds()), nil

	case *metav1.Duration_Minutes:
		if d.GetMinutes() == 0 {
			return "", errors.Errorf("duration minutes cannot be zero")
		}
		return fmt.Sprintf("%dm", d.GetMinutes()), nil

	case *metav1.Duration_Hours:
		if d.GetHours() == 0 {
			return "", errors.Errorf("duration hours cannot be zero")
		}
		return fmt.Sprintf("%dh", d.GetHours()), nil

	case *metav1.Duration_Days:
		if d.GetDays() == 0 {
			return "", errors.Errorf("duration days cannot be zero")
		}
		return fmt.Sprintf("%dh", d.GetDays()*24), nil

	case *metav1.Duration_Weeks:
		if d.GetWeeks() == 0 {
			return "", errors.Errorf("duration weeks cannot be zero")
		}
		return fmt.Sprintf("%dh", d.GetWeeks()*7*24), nil

	case *metav1.Duration_Months:
		return "", errors.Errorf("months are not supported for Collector duration fields")

	default:
		return "", errors.Errorf("invalid duration")
	}
}

func validateCollectorDuration(
	name string,
	d *metav1.Duration,
	min time.Duration,
	max time.Duration,
	allowNil bool,
) error {
	if d == nil {
		if allowNil {
			return nil
		}
		return grpcutils.InvalidArg("%s must be set", name)
	}

	td, err := metav1DurationToTimeDuration(d)
	if err != nil {
		return grpcutils.InvalidArg("Invalid %s: %+v", name, err)
	}

	if td < min || td > max {
		return grpcutils.InvalidArg("%s must be between %s and %s", name, min, max)
	}

	return nil
}

func metav1DurationToTimeDuration(d *metav1.Duration) (time.Duration, error) {
	if d == nil {
		return 0, errors.Errorf("nil duration")
	}

	switch d.Type.(type) {
	case *metav1.Duration_Milliseconds:
		if d.GetMilliseconds() == 0 {
			return 0, errors.Errorf("milliseconds cannot be zero")
		}
		return time.Duration(d.GetMilliseconds()) * time.Millisecond, nil

	case *metav1.Duration_Seconds:
		if d.GetSeconds() == 0 {
			return 0, errors.Errorf("seconds cannot be zero")
		}
		return time.Duration(d.GetSeconds()) * time.Second, nil

	case *metav1.Duration_Minutes:
		if d.GetMinutes() == 0 {
			return 0, errors.Errorf("minutes cannot be zero")
		}
		return time.Duration(d.GetMinutes()) * time.Minute, nil

	case *metav1.Duration_Hours:
		if d.GetHours() == 0 {
			return 0, errors.Errorf("hours cannot be zero")
		}
		return time.Duration(d.GetHours()) * time.Hour, nil

	case *metav1.Duration_Days:
		if d.GetDays() == 0 {
			return 0, errors.Errorf("days cannot be zero")
		}
		return time.Duration(d.GetDays()) * 24 * time.Hour, nil

	case *metav1.Duration_Weeks:
		if d.GetWeeks() == 0 {
			return 0, errors.Errorf("weeks cannot be zero")
		}
		return time.Duration(d.GetWeeks()) * 7 * 24 * time.Hour, nil

	case *metav1.Duration_Months:
		return 0, errors.Errorf("months are not supported for fixed-duration collector fields")

	default:
		return 0, errors.Errorf("invalid duration type")
	}
}

func elasticHeadersToMap(headers []*enterprisev1.CollectorExporter_Spec_Elasticsearch_Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}

	ret := make(map[string]string, len(headers))
	for _, h := range headers {
		if h == nil || h.Key == "" {
			continue
		}

		ret[h.Key] = h.Value
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func kafkaEncodingToCollectorString(enc enterprisev1.CollectorExporter_Spec_Kafka_Encoding, allowRaw bool) (string, error) {
	switch enc {
	case enterprisev1.CollectorExporter_Spec_Kafka_ENCODING_UNSET:
		return "", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_OTLP_PROTO:
		return "otlp_proto", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_OTLP_JSON:
		return "otlp_json", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_RAW:
		if !allowRaw {
			return "", errors.Errorf("raw Kafka encoding is only valid for logs")
		}
		return "raw", nil
	default:
		return "", errors.Errorf("invalid Kafka encoding")
	}
}

func kafkaSASLMechanismToCollectorString(mech enterprisev1.CollectorExporter_Spec_Kafka_Auth_SASL_Mechanism) (string, error) {
	switch mech {
	case enterprisev1.CollectorExporter_Spec_Kafka_Auth_SASL_MECHANISM_UNSET,
		enterprisev1.CollectorExporter_Spec_Kafka_Auth_SASL_PLAIN:
		return "PLAIN", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_Auth_SASL_SCRAM_SHA_256:
		return "SCRAM-SHA-256", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_Auth_SASL_SCRAM_SHA_512:
		return "SCRAM-SHA-512", nil
	default:
		return "", errors.Errorf("invalid Kafka SASL mechanism")
	}
}

func kafkaProducerCompressionToCollectorString(
	compression enterprisev1.CollectorExporter_Spec_Kafka_ProducerCompression,
) (string, error) {
	switch compression {
	case enterprisev1.CollectorExporter_Spec_Kafka_PRODUCER_COMPRESSION_UNSET:
		return "", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_NONE:
		return "none", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_GZIP:
		return "gzip", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_SNAPPY:
		return "snappy", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_LZ4:
		return "lz4", nil
	case enterprisev1.CollectorExporter_Spec_Kafka_ZSTD:
		return "zstd", nil
	default:
		return "", errors.Errorf("invalid Kafka producer compression")
	}
}

func kafkaHeadersToCollector(headers []*enterprisev1.CollectorExporter_Spec_Kafka_Header) []exporterKafkaHeader {
	if len(headers) == 0 {
		return nil
	}

	ret := make([]exporterKafkaHeader, 0, len(headers))
	for _, h := range headers {
		if h == nil || h.Key == "" {
			continue
		}
		ret = append(ret, exporterKafkaHeader{
			Key:   h.Key,
			Value: h.Value,
		})
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func influxHeadersToMap(headers []*enterprisev1.CollectorExporter_Spec_InfluxDB_Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}

	ret := make(map[string]string, len(headers))
	for _, h := range headers {
		if h == nil || h.Key == "" {
			continue
		}

		ret[h.Key] = h.Value
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func influxMetricsSchemaToCollectorString(
	schema enterprisev1.CollectorExporter_Spec_InfluxDB_MetricsSchema,
) (string, error) {
	switch schema {
	case enterprisev1.CollectorExporter_Spec_InfluxDB_METRICS_SCHEMA_UNSET:
		return "", nil
	case enterprisev1.CollectorExporter_Spec_InfluxDB_TELEGRAF_PROMETHEUS_V1:
		return "telegraf-prometheus-v1", nil
	case enterprisev1.CollectorExporter_Spec_InfluxDB_TELEGRAF_PROMETHEUS_V2:
		return "telegraf-prometheus-v2", nil
	default:
		return "", errors.Errorf("invalid InfluxDB metrics schema")
	}
}

func influxPrecisionToCollectorString(
	precision enterprisev1.CollectorExporter_Spec_InfluxDB_Precision,
) (string, error) {
	switch precision {
	case enterprisev1.CollectorExporter_Spec_InfluxDB_PRECISION_UNSET:
		return "", nil
	case enterprisev1.CollectorExporter_Spec_InfluxDB_NS:
		return "ns", nil
	case enterprisev1.CollectorExporter_Spec_InfluxDB_US:
		return "us", nil
	case enterprisev1.CollectorExporter_Spec_InfluxDB_MS:
		return "ms", nil
	case enterprisev1.CollectorExporter_Spec_InfluxDB_S:
		return "s", nil
	default:
		return "", errors.Errorf("invalid InfluxDB precision")
	}
}

func otlpHeadersToMap(headers []*enterprisev1.CollectorExporter_Spec_OTLP_Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}

	ret := make(map[string]string, len(headers))
	for _, h := range headers {
		if h == nil || h.Key == "" {
			continue
		}
		ret[h.Key] = h.Value
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func otlpCompressionToCollectorString(
	compression enterprisev1.CollectorExporter_Spec_OTLP_Compression,
) (string, error) {
	switch compression {
	case enterprisev1.CollectorExporter_Spec_OTLP_COMPRESSION_UNSET,
		enterprisev1.CollectorExporter_Spec_OTLP_GZIP:
		return "", nil
	case enterprisev1.CollectorExporter_Spec_OTLP_NONE:
		return "none", nil
	case enterprisev1.CollectorExporter_Spec_OTLP_SNAPPY:
		return "snappy", nil
	case enterprisev1.CollectorExporter_Spec_OTLP_ZSTD:
		return "zstd", nil
	default:
		return "", errors.Errorf("invalid OTLP compression")
	}
}

func otlpKeepaliveToCollector(
	ka *enterprisev1.CollectorExporter_Spec_OTLP_Keepalive,
) (*otelGRPCKeepalive, error) {
	if ka == nil {
		return nil, nil
	}

	timeStr, err := durationToCollectorString(ka.Time)
	if err != nil {
		return nil, err
	}

	timeoutStr, err := durationToCollectorString(ka.Timeout)
	if err != nil {
		return nil, err
	}

	if timeStr == "" && timeoutStr == "" && !ka.PermitWithoutStream {
		return nil, nil
	}

	return &otelGRPCKeepalive{
		Time:                timeStr,
		Timeout:             timeoutStr,
		PermitWithoutStream: ka.PermitWithoutStream,
	}, nil
}

func (p *provider) applyOTLPAuth(
	ctx context.Context,
	headers map[string]string,
	setHeaders func(map[string]string),
	auth *enterprisev1.CollectorExporter_Spec_OTLP_Auth,
) error {
	if auth == nil {
		return nil
	}

	if headers == nil {
		headers = make(map[string]string)
		setHeaders(headers)
	}

	switch auth.Type.(type) {
	case *enterprisev1.CollectorExporter_Spec_OTLP_Auth_Bearer_:
		if auth.GetBearer().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: auth.GetBearer().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		headers["Authorization"] = fmt.Sprintf("Bearer %s", uenterprisev1.ToSecret(sec).GetValueStr())

	case *enterprisev1.CollectorExporter_Spec_OTLP_Auth_Basic_:
		basic := auth.GetBasic()
		if basic == nil || basic.GetPassword() == nil || basic.GetPassword().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: basic.GetPassword().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		raw := fmt.Sprintf("%s:%s", basic.Username, uenterprisev1.ToSecret(sec).GetValueStr())
		headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(raw))

	case *enterprisev1.CollectorExporter_Spec_OTLP_Auth_Custom_:
		custom := auth.GetCustom()
		if custom == nil || custom.Header == "" || custom.GetValue() == nil || custom.GetValue().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: custom.GetValue().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		headers[custom.Header] = uenterprisev1.ToSecret(sec).GetValueStr()
	}

	return nil
}

func otlpHTTPHeadersToMap(headers []*enterprisev1.CollectorExporter_Spec_OTLPHTTP_Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}

	ret := make(map[string]string, len(headers))
	for _, h := range headers {
		if h == nil || h.Key == "" {
			continue
		}

		ret[h.Key] = h.Value
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func (p *provider) applyOTLPHTTPAuth(
	ctx context.Context,
	headers map[string]string,
	setHeaders func(map[string]string),
	auth *enterprisev1.CollectorExporter_Spec_OTLPHTTP_Auth,
) error {
	if auth == nil {
		return nil
	}

	if headers == nil {
		headers = make(map[string]string)
		setHeaders(headers)
	}

	switch auth.Type.(type) {
	case *enterprisev1.CollectorExporter_Spec_OTLPHTTP_Auth_Bearer_:
		if auth.GetBearer().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: auth.GetBearer().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		headers["Authorization"] = fmt.Sprintf("Bearer %s", uenterprisev1.ToSecret(sec).GetValueStr())

	case *enterprisev1.CollectorExporter_Spec_OTLPHTTP_Auth_Basic_:
		basic := auth.GetBasic()
		if basic == nil || basic.GetPassword() == nil || basic.GetPassword().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: basic.GetPassword().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		raw := fmt.Sprintf("%s:%s", basic.Username, uenterprisev1.ToSecret(sec).GetValueStr())
		headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(raw))

	case *enterprisev1.CollectorExporter_Spec_OTLPHTTP_Auth_Custom_:
		custom := auth.GetCustom()
		if custom == nil || custom.Header == "" || custom.GetValue() == nil || custom.GetValue().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: custom.GetValue().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		headers[custom.Header] = uenterprisev1.ToSecret(sec).GetValueStr()
	}

	return nil
}

func otlpHTTPEncodingToCollectorString(
	encoding enterprisev1.CollectorExporter_Spec_OTLPHTTP_Encoding,
) (string, error) {
	switch encoding {
	case enterprisev1.CollectorExporter_Spec_OTLPHTTP_ENCODING_UNSET,
		enterprisev1.CollectorExporter_Spec_OTLPHTTP_PROTO:
		return "", nil

	case enterprisev1.CollectorExporter_Spec_OTLPHTTP_JSON:
		return "json", nil

	default:
		return "", errors.Errorf("invalid OTLPHTTP encoding")
	}
}

func otlpHTTPCompressionToCollectorString(
	compression enterprisev1.CollectorExporter_Spec_OTLPHTTP_Compression,
) (string, error) {
	switch compression {
	case enterprisev1.CollectorExporter_Spec_OTLPHTTP_COMPRESSION_UNSET,
		enterprisev1.CollectorExporter_Spec_OTLPHTTP_GZIP:
		return "", nil

	case enterprisev1.CollectorExporter_Spec_OTLPHTTP_NONE:
		return "none", nil

	default:
		return "", errors.Errorf("invalid OTLPHTTP compression")
	}
}

func clickhouseCompressionToCollectorString(
	compression enterprisev1.CollectorExporter_Spec_Clickhouse_Compression,
) (string, error) {
	switch compression {
	case enterprisev1.CollectorExporter_Spec_Clickhouse_COMPRESSION_UNSET:
		return "", nil
	case enterprisev1.CollectorExporter_Spec_Clickhouse_LZ4:
		return "lz4", nil
	case enterprisev1.CollectorExporter_Spec_Clickhouse_NONE:
		return "none", nil
	case enterprisev1.CollectorExporter_Spec_Clickhouse_ZSTD:
		return "zstd", nil
	case enterprisev1.CollectorExporter_Spec_Clickhouse_GZIP:
		return "gzip", nil
	case enterprisev1.CollectorExporter_Spec_Clickhouse_DEFLATE:
		return "deflate", nil
	case enterprisev1.CollectorExporter_Spec_Clickhouse_BR:
		return "br", nil
	default:
		return "", errors.Errorf("invalid ClickHouse compression")
	}
}

func clickhouseConnectionParamsToMap(
	params []*enterprisev1.CollectorExporter_Spec_Clickhouse_ConnectionParam,
) map[string]string {
	if len(params) == 0 {
		return nil
	}

	ret := make(map[string]string, len(params))
	for _, p := range params {
		if p == nil || p.Key == "" {
			continue
		}
		ret[p.Key] = p.Value
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func clickhouseTableEngineToCollector(
	in *enterprisev1.CollectorExporter_Spec_Clickhouse_TableEngine,
) *clickhouseTableEngine {
	if in == nil {
		return nil
	}

	if in.Name == "" && in.Params == "" {
		return nil
	}

	return &clickhouseTableEngine{
		Name:   in.Name,
		Params: in.Params,
	}
}

func clickhouseMetricsTablesToCollector(
	in *enterprisev1.CollectorExporter_Spec_Clickhouse_MetricsTables,
) *clickhouseMetricsTables {
	if in == nil {
		return nil
	}

	ret := &clickhouseMetricsTables{}

	if in.Gauge != "" {
		ret.Gauge = &clickhouseMetricTable{Name: in.Gauge}
	}
	if in.Sum != "" {
		ret.Sum = &clickhouseMetricTable{Name: in.Sum}
	}
	if in.Summary != "" {
		ret.Summary = &clickhouseMetricTable{Name: in.Summary}
	}
	if in.Histogram != "" {
		ret.Histogram = &clickhouseMetricTable{Name: in.Histogram}
	}
	if in.ExponentialHistogram != "" {
		ret.ExponentialHistogram = &clickhouseMetricTable{Name: in.ExponentialHistogram}
	}

	if ret.Gauge == nil &&
		ret.Sum == nil &&
		ret.Summary == nil &&
		ret.Histogram == nil &&
		ret.ExponentialHistogram == nil {
		return nil
	}

	return ret
}

func prometheusHeadersToMap(
	headers []*enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_Header,
) map[string]string {
	if len(headers) == 0 {
		return nil
	}

	ret := make(map[string]string, len(headers))
	for _, h := range headers {
		if h == nil || h.Key == "" {
			continue
		}
		ret[h.Key] = h.Value
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func prometheusExternalLabelsToMap(
	labels []*enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_ExternalLabel,
) map[string]string {
	if len(labels) == 0 {
		return nil
	}

	ret := make(map[string]string, len(labels))
	for _, l := range labels {
		if l == nil || l.Key == "" {
			continue
		}
		ret[l.Key] = l.Value
	}

	if len(ret) == 0 {
		return nil
	}

	return ret
}

func prometheusTranslationStrategyToCollectorString(
	strategy enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_TranslationStrategy,
) (string, error) {
	switch strategy {
	case enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_TRANSLATION_STRATEGY_UNSET:
		return "", nil
	case enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_UNDERSCORE_ESCAPING_WITH_SUFFIXES:
		return "UnderscoreEscapingWithSuffixes", nil
	case enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_UNDERSCORE_ESCAPING_WITHOUT_SUFFIXES:
		return "UnderscoreEscapingWithoutSuffixes", nil
	case enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_NO_UTF8_ESCAPING_WITH_SUFFIXES:
		return "NoUTF8EscapingWithSuffixes", nil
	case enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_NO_TRANSLATION:
		return "NoTranslation", nil
	default:
		return "", errors.Errorf("invalid PrometheusRemoteWrite translation strategy")
	}
}

func (p *provider) applyPrometheusRemoteWriteAuth(
	ctx context.Context,
	headers map[string]string,
	setHeaders func(map[string]string),
	auth *enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_Auth,
) error {
	if auth == nil {
		return nil
	}

	if headers == nil {
		headers = make(map[string]string)
		setHeaders(headers)
	}

	switch auth.Type.(type) {
	case *enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_Auth_Bearer_:
		if auth.GetBearer().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: auth.GetBearer().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		headers["Authorization"] = fmt.Sprintf("Bearer %s", uenterprisev1.ToSecret(sec).GetValueStr())

	case *enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_Auth_Basic_:
		basic := auth.GetBasic()
		if basic == nil || basic.GetPassword() == nil || basic.GetPassword().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: basic.GetPassword().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		raw := fmt.Sprintf("%s:%s", basic.Username, uenterprisev1.ToSecret(sec).GetValueStr())
		headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(raw))

	case *enterprisev1.CollectorExporter_Spec_PrometheusRemoteWrite_Auth_Custom_:
		custom := auth.GetCustom()
		if custom == nil ||
			custom.Header == "" ||
			custom.GetValue() == nil ||
			custom.GetValue().GetFromSecret() == "" {
			return nil
		}

		sec, err := p.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
			Name: custom.GetValue().GetFromSecret(),
		})
		if err != nil {
			return err
		}

		headers[custom.Header] = uenterprisev1.ToSecret(sec).GetValueStr()
	}

	return nil
}

func azureDataExplorerIngestionTypeToCollectorString(
	t enterprisev1.CollectorExporter_Spec_AzureDataExplorer_IngestionType,
) (string, error) {
	switch t {
	case enterprisev1.CollectorExporter_Spec_AzureDataExplorer_INGESTION_TYPE_UNSET,
		enterprisev1.CollectorExporter_Spec_AzureDataExplorer_QUEUED:
		return "", nil

	case enterprisev1.CollectorExporter_Spec_AzureDataExplorer_MANAGED:
		return "managed", nil

	default:
		return "", errors.Errorf("invalid AzureDataExplorer ingestion type")
	}
}
