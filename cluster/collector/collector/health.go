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
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
)

func runHealthServer(ctx context.Context, port int) (*health.Server, error) {
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return nil, err
	}

	hs := health.NewServer()
	hs.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	hs.SetServingStatus(collectorReadinessService, grpc_health_v1.HealthCheckResponse_NOT_SERVING)

	grpcSrv := grpc.NewServer(
		grpc.MaxConcurrentStreams(64),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle: 2 * time.Minute,
			MaxConnectionAge:  10 * time.Minute,
			Time:              30 * time.Second,
			Timeout:           10 * time.Second,
		}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             15 * time.Second,
			PermitWithoutStream: true,
		}),
	)
	grpc_health_v1.RegisterHealthServer(grpcSrv, hs)

	go func() {
		if err := grpcSrv.Serve(lis); err != nil {
			zap.L().Warn("The health check server exited", zap.Error(err))
		}
	}()

	go func() {
		<-ctx.Done()
		hs.Shutdown()
		grpcSrv.Stop()
	}()

	return hs, nil
}

func toServingStatus(serving bool) grpc_health_v1.HealthCheckResponse_ServingStatus {
	if serving {
		return grpc_health_v1.HealthCheckResponse_SERVING
	}

	return grpc_health_v1.HealthCheckResponse_NOT_SERVING
}

func detectMemoryLimitBytes() int64 {
	for _, pth := range []string{
		"/sys/fs/cgroup/memory.max",
		"/sys/fs/cgroup/memory/memory.limit_in_bytes",
	} {
		data, err := os.ReadFile(pth)
		if err != nil {
			continue
		}

		val := strings.TrimSpace(string(data))
		if val == "" || val == "max" {
			continue
		}

		limit, err := strconv.ParseInt(val, 10, 64)
		if err != nil || limit <= 0 || limit >= 1<<60 {
			continue
		}

		return limit
	}

	return 0
}

func setGoMemoryLimit(limit int64) {
	if limit <= 0 || os.Getenv("GOMEMLIMIT") != "" {
		return
	}

	debug.SetMemoryLimit(limit * collectorMemoryLimitPercents / 100)

	zap.L().Debug("Set the Go memory limit",
		zap.Int64("memoryLimitMiB", limit>>20),
		zap.Int64("goMemoryLimitMiB", (limit*collectorMemoryLimitPercents/100)>>20))
}

func getStorageDir() string {
	dir := strings.TrimSpace(os.Getenv(collectorStorageDirEnv))
	if dir == "" {
		return ""
	}

	if err := checkStorageDir(dir); err != nil {
		zap.L().Warn("The collector storage directory is not usable. Using in-memory queues",
			zap.String("dir", dir), zap.Error(err))
		return ""
	}

	return dir
}

func checkStorageDir(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}

	backups, err := filepath.Glob(filepath.Join(dir, "*.backup"))
	if err != nil {
		return err
	}

	for _, backup := range backups {
		if err := os.Remove(backup); err != nil {
			zap.L().Warn("Could not remove a corrupted queue storage backup",
				zap.String("file", backup), zap.Error(err))
		}
	}

	f, err := os.CreateTemp(dir, ".check-*")
	if err != nil {
		return err
	}

	name := f.Name()
	if _, err := f.Write([]byte("ok")); err != nil {
		f.Close()
		os.Remove(name)
		return err
	}

	if err := f.Close(); err != nil {
		os.Remove(name)
		return err
	}

	return os.Remove(filepath.Clean(name))
}
