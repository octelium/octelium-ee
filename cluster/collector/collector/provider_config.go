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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/octelium/octelium-ee/cluster/collector/collector/octeliumfilterprocessor"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/otelcol"
	"go.uber.org/zap"
)

const (
	collectorLevelFull int32 = iota
	collectorLevelWithoutInlineConfig
	collectorLevelInternal
	collectorLevelInternalMemoryQueue
)

const (
	providerRetryUpdateDelay = 10 * time.Second
)

var (
	defaultFactoriesOnce sync.Once
	defaultFactories     otelcol.Factories
	defaultFactoriesErr  error
)

func collectorLevelName(level int32) string {
	switch level {
	case collectorLevelFull:
		return "full"
	case collectorLevelWithoutInlineConfig:
		return "withoutInlineConfig"
	case collectorLevelInternal:
		return "internal"
	case collectorLevelInternalMemoryQueue:
		return "internalMemoryQueue"
	default:
		return "unknown"
	}
}

func (c *provider) getActiveLevel() int32 {
	return c.activeLevel.Load()
}

func (c *provider) getFactories() (otelcol.Factories, error) {
	if c.factories != nil {
		return *c.factories, nil
	}

	defaultFactoriesOnce.Do(func() {
		defaultFactories, defaultFactoriesErr = getFactories(nil)
	})

	return defaultFactories, defaultFactoriesErr
}

func (c *provider) validateExporterInfo(info *exporterInfo) error {
	factories, err := c.getFactories()
	if err != nil {
		return err
	}

	typ, err := component.NewType(c.getType(info.Exporter))
	if err != nil {
		return err
	}

	factory, ok := factories.Exporters[typ]
	if !ok {
		return errors.Errorf("Unsupported exporter type: %s", typ.String())
	}

	cfg := factory.CreateDefaultConfig()
	if err := confmap.NewFromStringMap(info.exporterMap).Unmarshal(cfg); err != nil {
		return err
	}

	return confmap.Validate(cfg)
}

func (c *provider) setLogFilter(info *exporterInfo) error {
	condition := info.Exporter.Spec.LogCondition
	if condition == nil || !info.HasLogs {
		return nil
	}

	conditionMap, err := pbutils.ConvertToMap(condition)
	if err != nil {
		return err
	}

	filter := mt{
		"log_condition": conditionMap,
	}

	cfg := octeliumfilterprocessor.NewFactory().CreateDefaultConfig()
	if err := confmap.NewFromStringMap(filter).Unmarshal(cfg); err != nil {
		return err
	}

	if err := confmap.Validate(cfg); err != nil {
		return err
	}

	info.logFilter, _ = escapeConfigValue(filter).(map[string]any)

	return nil
}

func escapeConfigValue(val any) any {
	switch val := val.(type) {
	case string:
		return strings.ReplaceAll(val, "$", "$$")
	case map[string]any:
		ret := make(map[string]any, len(val))
		for k, v := range val {
			ret[k] = escapeConfigValue(v)
		}
		return ret
	case []any:
		ret := make([]any, len(val))
		for i, v := range val {
			ret[i] = escapeConfigValue(v)
		}
		return ret
	default:
		return val
	}
}

func (c *provider) mergeInlineConfig(ctx context.Context, cfg map[string]any, inline string) (map[string]any, error) {
	retrieved, err := confmap.NewRetrievedFromYAML([]byte(inline))
	if err != nil {
		return nil, err
	}

	inlineConf, err := retrieved.AsConf()
	if err != nil {
		return nil, err
	}

	if len(inlineConf.AllKeys()) == 0 {
		return cfg, nil
	}

	conf := confmap.NewFromStringMap(cfg)
	if err := conf.Merge(inlineConf); err != nil {
		return nil, err
	}

	ret := conf.ToStringMap()
	c.protectGeneratedConfig(cfg, ret)

	if err := c.validateConfig(ctx, ret); err != nil {
		return nil, err
	}

	return ret, nil
}

var generatedConfigSections = []string{"receivers", "processors", "exporters", "extensions", "connectors"}

func (c *provider) protectGeneratedConfig(generated, merged map[string]any) {
	for _, section := range generatedConfigSections {
		generatedSection, ok := generated[section].(map[string]any)
		if !ok || len(generatedSection) == 0 {
			continue
		}

		maps.Copy(getConfigSection(merged, section), generatedSection)
	}

	generatedService, _ := generated["service"].(map[string]any)
	mergedService := getConfigSection(merged, "service")
	generatedPipelines, _ := generatedService["pipelines"].(map[string]any)
	mergedPipelines := getConfigSection(mergedService, "pipelines")

	for name, pipeline := range mergedPipelines {
		if _, ok := generatedPipelines[name]; ok {
			continue
		}

		if pipelineMap, ok := pipeline.(map[string]any); ok {
			c.isolateInlinePipeline(merged, name, pipelineMap)
		}
	}

	maps.Copy(mergedPipelines, generatedPipelines)

	extensions, _ := toStringList(generatedService["extensions"])
	if inlineExtensions, ok := toStringList(mergedService["extensions"]); ok {
		for _, extension := range inlineExtensions {
			if !slices.Contains(extensions, extension) {
				extensions = append(extensions, extension)
			}
		}
	}
	mergedService["extensions"] = extensions
}

func (c *provider) isolateInlinePipeline(cfg map[string]any, name string, pipeline map[string]any) {
	signal, _, _ := strings.Cut(name, "/")
	if signal != "logs" && signal != "metrics" {
		return
	}

	receivers, ok := toStringList(pipeline["receivers"])
	if !ok || !slices.Contains(receivers, "octelium_otlp") {
		return
	}

	processors, ok := toStringList(pipeline["processors"])
	if !ok {
		return
	}

	decoupleProcessor := fmt.Sprintf("%s/inline-%s", decoupleProcessorType, strings.ReplaceAll(name, "/", "-"))
	exporters, _ := toStringList(pipeline["exporters"])
	getConfigSection(cfg, "processors")[decoupleProcessor] = c.getDecoupleProcessorConfig(exporters)

	isolated := []string{decoupleProcessor}
	if !slices.Contains(processors, exportersMemoryLimiter) {
		isolated = append(isolated, exportersMemoryLimiter)
	}

	pipeline["processors"] = append(isolated, processors...)
}

func getConfigSection(cfg map[string]any, key string) map[string]any {
	if ret, ok := cfg[key].(map[string]any); ok {
		return ret
	}

	ret := map[string]any{}
	cfg[key] = ret
	return ret
}

func toStringList(val any) ([]string, bool) {
	switch val := val.(type) {
	case nil:
		return nil, true
	case []string:
		return slices.Clone(val), true
	case []any:
		ret := make([]string, 0, len(val))
		for _, item := range val {
			str, ok := item.(string)
			if !ok {
				return nil, false
			}
			ret = append(ret, str)
		}
		return ret, true
	default:
		return nil, false
	}
}

type staticConfigProvider struct {
	scheme string
	cfg    map[string]any
}

func (p *staticConfigProvider) Retrieve(_ context.Context, uri string, _ confmap.WatcherFunc) (*confmap.Retrieved, error) {
	if !strings.HasPrefix(uri, p.scheme+":") {
		return nil, errors.Errorf("%q uri is not supported by %q provider", uri, p.scheme)
	}

	return confmap.NewRetrieved(p.cfg)
}

func (p *staticConfigProvider) Scheme() string {
	return p.scheme
}

func (p *staticConfigProvider) Shutdown(context.Context) error {
	return nil
}

func (c *provider) validateConfig(ctx context.Context, cfg map[string]any) error {
	factories, err := c.getFactories()
	if err != nil {
		return err
	}

	cfgCopy := cloneConfig(cfg)

	configProvider, err := otelcol.NewConfigProvider(otelcol.ConfigProviderSettings{
		ResolverSettings: confmap.ResolverSettings{
			URIs: []string{fmt.Sprintf("%s:default", c.getSchemeName())},
			ProviderFactories: []confmap.ProviderFactory{
				confmap.NewProviderFactory(func(confmap.ProviderSettings) confmap.Provider {
					return &staticConfigProvider{
						scheme: c.getSchemeName(),
						cfg:    cfgCopy,
					}
				}),
			},
			DefaultScheme: c.getSchemeName(),
			ProviderSettings: confmap.ProviderSettings{
				Logger: zap.NewNop(),
			},
		},
	})
	if err != nil {
		return err
	}
	defer configProvider.Shutdown(context.Background())

	ret, err := configProvider.Get(ctx, factories)
	if err != nil {
		return err
	}

	return confmap.Validate(ret)
}

func (c *provider) getSchemeName() string {
	if c.schemeName != "" {
		return c.schemeName
	}

	return "octelium-api"
}

func cloneConfig(cfg map[string]any) map[string]any {
	ret, _ := cloneConfigValue(cfg).(map[string]any)
	return ret
}

func cloneConfigValue(val any) any {
	switch val := val.(type) {
	case map[string]any:
		if val == nil {
			return val
		}
		ret := make(map[string]any, len(val))
		for k, v := range val {
			ret[k] = cloneConfigValue(v)
		}
		return ret
	case map[string]string:
		return maps.Clone(val)
	case []any:
		if val == nil {
			return val
		}
		ret := make([]any, len(val))
		for i, v := range val {
			ret[i] = cloneConfigValue(v)
		}
		return ret
	case []map[string]any:
		if val == nil {
			return val
		}
		ret := make([]map[string]any, len(val))
		for i, v := range val {
			ret[i], _ = cloneConfigValue(v).(map[string]any)
		}
		return ret
	case []string:
		return slices.Clone(val)
	default:
		return val
	}
}

func getConfigDigest(cfg map[string]any) (string, error) {
	jsn, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256(jsn)
	return hex.EncodeToString(sum[:]), nil
}

func (c *provider) retrieveConfig(ctx context.Context) (map[string]any, error) {
	level := c.getActiveLevel()

	cfg, status, err := c.getConfigWithStatus(ctx, level)
	if err != nil {
		c.stateMu.Lock()
		last := c.lastConfigs[level]
		status = c.lastStatuses[level]
		c.stateMu.Unlock()

		if last == nil {
			c.retrieveFailed.Store(true)
			return nil, err
		}

		zap.L().Warn("Could not get the collector config. Using the last known config",
			zap.String("level", collectorLevelName(level)),
			zap.Error(err))

		cfg = cloneConfig(last)
		c.retryUpdateLater()
	} else {
		last := cloneConfig(cfg)

		c.stateMu.Lock()
		if c.lastConfigs == nil {
			c.lastConfigs = make(map[int32]map[string]any)
			c.lastStatuses = make(map[int32]*configStatus)
		}
		c.lastConfigs[level] = last
		c.lastStatuses[level] = status
		c.stateMu.Unlock()
	}

	digest, err := getConfigDigest(cfg)
	if err != nil {
		c.retrieveFailed.Store(true)
		return nil, err
	}

	c.stateMu.Lock()
	c.servedDigest = digest
	c.servedLevel = level
	c.servedStatus = status
	c.stateMu.Unlock()

	c.retrieveFailed.Store(false)

	return cfg, nil
}

func (c *provider) getServed() (string, int32) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	return c.servedDigest, c.servedLevel
}

func (c *provider) getServedStatus() *configStatus {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	return c.servedStatus
}

func (c *provider) setFailedDigest(level int32, digest string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	if c.failedDigests == nil {
		c.failedDigests = make(map[int32]string)
	}
	c.failedDigests[level] = digest
}

func (c *provider) getFailedDigest(level int32) string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	return c.failedDigests[level]
}

func (c *provider) getLevelDigest(ctx context.Context, level int32) (string, error) {
	cfg, err := c.getConfigForLevel(ctx, level)
	if err != nil {
		return "", err
	}

	return getConfigDigest(cfg)
}

func (c *provider) checkChanged(ctx context.Context) (bool, error) {
	target := c.targetLevel.Load()

	if target > collectorLevelFull {
		digest, err := c.getLevelDigest(ctx, collectorLevelFull)
		if err == nil && digest != c.getFailedDigest(collectorLevelFull) {
			zap.L().Info("The collector config changed. Retrying the full config")
			target = collectorLevelFull
			c.targetLevel.Store(target)
		}
	}

	digest, err := c.getLevelDigest(ctx, target)
	if err != nil {
		return false, err
	}

	served, servedLevel := c.getServed()
	if digest == served && target == servedLevel {
		return false, nil
	}

	c.activeLevel.Store(target)

	return true, nil
}

func (c *provider) retryUpdateLater() {
	if !c.retryPending.CompareAndSwap(false, true) {
		return
	}

	time.AfterFunc(providerRetryUpdateDelay, func() {
		c.retryPending.Store(false)
		c.sendUpdate()
	})
}
