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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/cluster/e2e/harness"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSinkSetTokenRestoresDuringCleanup(t *testing.T) {
	dir := t.TempDir()
	require.Nil(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(`#!/bin/sh
while [ "$1" != "--" ]; do
	shift
done
shift
exec "$@"
`), 0755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	sink := &Sink{
		h:         Wrap(&harness.H{}),
		Token:     "original-token",
		namespace: "e2e",
		pod:       "deployment/otel-sink",
		dir:       dir,
	}
	sink.SetToken(t, sink.Token)

	t.Run("Rotate", func(t *testing.T) {
		t.Cleanup(func() {
			require.ErrorIs(t, t.Context().Err(), context.Canceled)
			sink.SetToken(t, sink.Token)
		})
		sink.SetToken(t, "rotated-token")
		out, err := os.ReadFile(filepath.Join(dir, "auth-token"))
		require.Nil(t, err)
		assert.Equal(t, "rotated-token", string(out))
	})

	out, err := os.ReadFile(filepath.Join(dir, "auth-token"))
	require.Nil(t, err)
	assert.Equal(t, sink.Token, string(out))
}

func TestSinkStopRestoresDuringCleanup(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "Cleanup"
		if explicit {
			name = "Explicit"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.Nil(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$0.calls"
`), 0755))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			sink := &Sink{h: Wrap(&harness.H{}), namespace: "e2e"}

			t.Run("Stop", func(t *testing.T) {
				restore := sink.Stop(t)
				if explicit {
					restore()
					restore()
				}
			})

			out, err := os.ReadFile(filepath.Join(dir, "kubectl.calls"))
			require.Nil(t, err)
			assert.Equal(t, []string{
				"scale -n e2e deployment/otel-sink --replicas=0",
				"scale -n e2e deployment/otel-sink --replicas=1",
				"rollout status -n e2e deployment/otel-sink --timeout=5m",
			}, strings.Split(strings.TrimSpace(string(out)), "\n"))
		})
	}
}

func TestSinkWaitQuiet(t *testing.T) {
	for _, tc := range []struct {
		name    string
		script  string
		wantErr string
		delay   time.Duration
	}{
		{name: "Empty", script: "echo 0"},
		{
			name: "DelayedBatch",
			script: `case "$count" in
1) echo 0 ;;
*) echo 435134 ;;
esac`,
			delay: harness.DefaultPollInterval,
		},
		{
			name: "TransientError",
			script: `case "$count" in
2) echo unavailable; exit 1 ;;
*) echo 0 ;;
esac`,
			delay: 2 * harness.DefaultPollInterval,
		},
		{
			name:    "ContinuousWrites",
			script:  `echo "$count"`,
			wantErr: "has not been quiet",
		},
		{
			name:    "CommandFailure",
			script:  "echo unavailable; exit 1",
			wantErr: "Could not stat the sink logs.json: unavailable",
		},
		{
			name:    "InvalidSize",
			script:  "echo invalid-size",
			wantErr: "invalid syntax",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.Nil(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$0.calls"
count=0
if [ -f "$0.count" ]; then
	count=$(cat "$0.count")
fi
count=$((count + 1))
printf '%s\n' "$count" > "$0.count"
`+tc.script+"\n"), 0755))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			sink := &Sink{
				h:         Wrap(&harness.H{}),
				namespace: "e2e",
				pod:       "deployment/otel-sink",
				dir:       "/data",
			}
			window := 2 * harness.DefaultPollInterval
			budget := 5 * time.Second
			if tc.wantErr != "" {
				budget = time.Second
			}
			started := time.Now()
			err := sink.waitQuiet(t.Context(), "logs.json", window, budget)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.Nil(t, err)
				assert.GreaterOrEqual(t, time.Since(started), window+tc.delay)
			}
			out, err := os.ReadFile(filepath.Join(dir, "kubectl.calls"))
			require.Nil(t, err)
			for _, call := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				assert.Equal(t, "exec -n e2e deployment/otel-sink -- stat -c %s /data/logs.json", call)
			}
		})
	}
}

func TestSinkWaitLogsWithTraffic(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dropped  int
		failures int
	}{
		{name: "Ready"},
		{name: "DelayedReload", dropped: 2},
		{name: "TransientTrafficFailure", dropped: 2, failures: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.Nil(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(`#!/bin/sh
while [ "$1" != "--" ]; do
	shift
done
shift
exec "$@"
`), 0755))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			sink := &Sink{
				h:         Wrap(&harness.H{}),
				namespace: "e2e",
				pod:       "deployment/otel-sink",
				dir:       dir,
			}
			var attempts int
			sink.WaitLogsWithTraffic(t, "resourceLogs", 5*time.Second, func(ctx context.Context) error {
				_, ok := ctx.Deadline()
				require.True(t, ok)
				require.Nil(t, ctx.Err())
				attempts++
				if attempts <= tc.failures {
					return errors.New("traffic unavailable")
				}
				if attempts <= tc.failures+tc.dropped {
					return nil
				}
				return os.WriteFile(filepath.Join(dir, "logs.json"), []byte(`{"resourceLogs":[]}`), 0600)
			})
			assert.Equal(t, tc.failures+tc.dropped+1, attempts)
		})
	}
}

func TestSinkWaitLogsWithTrafficFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drive   func(context.Context) error
		wantErr []string
	}{
		{
			name:    "NoDelivery",
			drive:   func(context.Context) error { return nil },
			wantErr: []string{"the sink logs.json has 0 bytes and none match"},
		},
		{
			name: "TrafficFailure",
			drive: func(context.Context) error {
				return errors.New("traffic unavailable")
			},
			wantErr: []string{"could not generate log traffic", "traffic unavailable"},
		},
		{
			name: "BlockedTraffic",
			drive: func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			},
			wantErr: []string{"could not generate log traffic", "context deadline exceeded"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.Nil(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte("#!/bin/sh\n"), 0755))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			sink := &Sink{h: Wrap(&harness.H{})}
			err := sink.waitContains(t.Context(), "logs.json", "resourceLogs", time.Second, tc.drive)
			for _, msg := range tc.wantErr {
				require.ErrorContains(t, err, msg)
			}
		})
	}
}
