// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package harness

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	eescenario "github.com/octelium/octelium-ee/cluster/e2e/scenario"
	"github.com/pkg/errors"
)

type Sink struct {
	h *H

	GRPCEndpoint     string
	HTTPEndpoint     string
	AuthGRPCEndpoint string
	AuthHTTPEndpoint string
	Token            string

	pod       string
	namespace string
	dir       string
}

const sinkDeployment = "otel-sink"

func (h *H) Sink(t *testing.T) *Sink {
	t.Helper()

	return &Sink{
		h:                h,
		GRPCEndpoint:     h.StateValue(t, eescenario.StateSinkGRPC),
		HTTPEndpoint:     h.StateValue(t, eescenario.StateSinkHTTP),
		AuthGRPCEndpoint: h.StateValue(t, eescenario.StateSinkAuthGRPC),
		AuthHTTPEndpoint: h.StateValue(t, eescenario.StateSinkAuthHTTP),
		Token:            h.StateValue(t, eescenario.StateSinkToken),
		pod:              h.StateValue(t, eescenario.StateSinkPod),
		namespace:        h.StateValue(t, eescenario.StateSinkNS),
		dir:              h.StateValue(t, eescenario.StateSinkDir),
	}
}

func (s *Sink) run(t *testing.T, cmd string, budget time.Duration) {
	t.Helper()

	ctx, cancel := s.h.CtxWithin(t, budget)
	defer cancel()

	if err := s.h.Run(ctx, cmd); err != nil {
		t.Fatalf("Command failed: %s: %+v", cmd, err)
	}
}

func (s *Sink) SetToken(t *testing.T, token string) {
	t.Helper()

	s.run(t, fmt.Sprintf(
		`kubectl exec -n %s %s -- sh -c 'printf %%s "$1" > %s/auth-token' sh %s`,
		s.namespace, s.pod, s.dir, token), time.Minute)
}

func (s *Sink) Stop(t *testing.T) func() {
	t.Helper()

	s.run(t, fmt.Sprintf(
		`kubectl scale -n %s deployment/%s --replicas=0`, s.namespace, sinkDeployment), time.Minute)

	var once sync.Once
	restore := func() {
		once.Do(func() {
			s.run(t, fmt.Sprintf(
				`kubectl scale -n %s deployment/%s --replicas=1`, s.namespace, sinkDeployment), time.Minute)
			s.run(t, fmt.Sprintf(
				`kubectl rollout status -n %s deployment/%s --timeout=5m`,
				s.namespace, sinkDeployment), 5*time.Minute)
		})
	}

	t.Cleanup(restore)
	return restore
}

func (s *Sink) read(ctx context.Context, file string) (string, error) {
	out, err := s.h.Output(ctx, fmt.Sprintf(
		`kubectl exec -n %s %s -- cat %s/%s 2>/dev/null || true`,
		s.namespace, s.pod, s.dir, file))
	if err != nil {
		return "", err
	}

	return string(out), nil
}

func (s *Sink) Logs(t *testing.T) string {
	t.Helper()
	return s.mustRead(t, "logs.json")
}

func (s *Sink) Metrics(t *testing.T) string {
	t.Helper()
	return s.mustRead(t, "metrics.json")
}

func (s *Sink) mustRead(t *testing.T, file string) string {
	t.Helper()

	ctx, cancel := s.h.Ctx(t)
	defer cancel()

	out, err := s.read(ctx, file)
	if err != nil {
		t.Fatalf("Could not read %s from the OTLP sink: %+v", file, err)
	}

	return out
}

func (s *Sink) Truncate(t *testing.T) {
	t.Helper()

	s.run(t, fmt.Sprintf(
		`kubectl exec -n %s %s -- sh -c ': > %s/logs.json; : > %s/metrics.json'`,
		s.namespace, s.pod, s.dir, s.dir), time.Minute)
}

func (s *Sink) WaitQuiet(t *testing.T, file string, window, budget time.Duration) {
	t.Helper()

	ctx, cancel := s.h.CtxWithin(t, budget)
	defer cancel()

	if err := s.waitQuiet(ctx, file, window, budget); err != nil {
		t.Fatalf("%+v", err)
	}
}

func (s *Sink) waitQuiet(ctx context.Context, file string, window, budget time.Duration) error {
	var lastSize uint64
	var quietSince time.Time

	return s.h.EventuallyErr(ctx,
		fmt.Sprintf("the OTLP sink %s to stop receiving data for %s", file, window), budget,
		func(ctx context.Context) error {
			out, err := s.h.Output(ctx, fmt.Sprintf(
				`kubectl exec -n %s %s -- stat -c %%s %s/%s`,
				s.namespace, s.pod, s.dir, file))
			if err != nil {
				quietSince = time.Time{}
				return errors.Wrapf(err, "Could not stat the sink %s: %s", file, strings.TrimSpace(string(out)))
			}
			size, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
			if err != nil {
				quietSince = time.Time{}
				return err
			}
			if quietSince.IsZero() || size != lastSize {
				lastSize = size
				quietSince = time.Now()
			}
			if time.Since(quietSince) < window {
				return errors.Errorf("the sink %s has not been quiet for %s", file, window)
			}
			return nil
		})
}

func (s *Sink) WaitContains(t *testing.T, file, needle string, budget time.Duration) {
	t.Helper()

	ctx, cancel := s.h.CtxWithin(t, budget)
	defer cancel()

	if err := s.waitContains(ctx, file, needle, budget, nil); err != nil {
		t.Fatalf("%+v", err)
	}
}

func (s *Sink) waitContains(ctx context.Context, file, needle string, budget time.Duration,
	drive func(context.Context) error) error {
	return s.h.EventuallyErr(ctx,
		fmt.Sprintf("the OTLP sink %s to contain %q", file, needle), budget,
		func(ctx context.Context) error {
			if drive != nil {
				if err := drive(ctx); err != nil {
					return errors.Wrap(err, "could not generate log traffic")
				}
			}
			out, err := s.read(ctx, file)
			if err != nil {
				return err
			}
			if !strings.Contains(out, needle) {
				return errors.Errorf("the sink %s has %d bytes and none match", file, len(out))
			}
			return nil
		})
}

func (s *Sink) WaitLogs(t *testing.T, needle string, budget time.Duration) {
	t.Helper()
	s.WaitContains(t, "logs.json", needle, budget)
}

func (s *Sink) WaitLogsWithTraffic(t *testing.T, needle string, budget time.Duration,
	drive func(context.Context) error) {
	t.Helper()

	ctx, cancel := s.h.CtxWithin(t, budget)
	defer cancel()

	if err := s.waitContains(ctx, "logs.json", needle, budget, drive); err != nil {
		t.Fatalf("%+v", err)
	}
}

func (s *Sink) WaitMetrics(t *testing.T, needle string, budget time.Duration) {
	t.Helper()
	s.WaitContains(t, "metrics.json", needle, budget)
}

func (s *Sink) MustStayEmpty(t *testing.T, file string, window time.Duration) {
	t.Helper()

	s.h.Consistently(t, fmt.Sprintf("the OTLP sink %s to stay empty", file), window,
		func(ctx context.Context) error {
			out, err := s.read(ctx, file)
			if err != nil {
				return nil
			}
			if strings.TrimSpace(out) != "" {
				return errors.Errorf("the sink %s received %d bytes", file, len(out))
			}
			return nil
		})
}
