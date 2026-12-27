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
	"net"
	"sync/atomic"
	"testing"

	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type tstPanicServer struct {
	grpc_health_v1.UnimplementedHealthServer
	check func()
	msgCh chan *grpc_health_v1.HealthCheckResponse
}

func (s *tstPanicServer) Check(ctx context.Context,
	req *grpc_health_v1.HealthCheckRequest) (*grpc_health_v1.HealthCheckResponse, error) {
	s.check()
	return &grpc_health_v1.HealthCheckResponse{}, nil
}

func (s *tstPanicServer) Watch(req *grpc_health_v1.HealthCheckRequest,
	stream grpc_health_v1.Health_WatchServer) error {
	if err := stream.Send(&grpc_health_v1.HealthCheckResponse{}); err != nil {
		return err
	}
	s.check()

	for {
		select {
		case <-stream.Context().Done():
			return nil
		case msg := <-s.msgCh:
			if err := stream.Send(msg); err != nil {
				return err
			}
		}
	}
}

func TestGRPCServerPanic(t *testing.T) {
	doPanic := func() {
		var gw *corev1.Gateway
		gw.Status.Id = "id"
	}

	for _, tc := range []struct {
		name        string
		handler     func()
		interceptor func()
		panicMsg    string
	}{
		{
			name:     "handler",
			handler:  doPanic,
			panicMsg: "nil pointer dereference",
		},
		{
			name: "handler-value",
			handler: func() {
				panic(status.Error(codes.NotFound, "secret-value"))
			},
			panicMsg: "secret-value",
		},
		{
			name:        "interceptor",
			interceptor: doPanic,
			panicMsg:    "nil pointer dereference",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, logs := observer.New(zap.ErrorLevel)
			defer zap.ReplaceGlobals(zap.New(core))()

			var isPanicking atomic.Bool
			check := func(fn func()) {
				if fn != nil && isPanicking.Load() {
					fn()
				}
			}

			srv := &tstPanicServer{
				check: func() {
					check(tc.handler)
				},
				msgCh: make(chan *grpc_health_v1.HealthCheckResponse),
			}

			s := newGRPCServer(
				grpc.ChainStreamInterceptor(func(srv any, stream grpc.ServerStream,
					info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
					check(tc.interceptor)
					return handler(srv, stream)
				}),
				grpc.ChainUnaryInterceptor(func(ctx context.Context, req any,
					info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
					check(tc.interceptor)
					return handler(ctx, req)
				}))
			t.Cleanup(s.Stop)
			grpc_health_v1.RegisterHealthServer(s, srv)

			lis := bufconn.Listen(1024 * 1024)
			go s.Serve(lis)

			conn, err := grpc.NewClient("passthrough:///bufconn",
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return lis.DialContext(ctx)
				}),
				grpc.WithTransportCredentials(insecure.NewCredentials()))
			assert.Nil(t, err, "%+v", err)
			t.Cleanup(func() {
				conn.Close()
			})
			client := grpc_health_v1.NewHealthClient(conn)

			connected, err := client.Watch(t.Context(), &grpc_health_v1.HealthCheckRequest{})
			assert.Nil(t, err, "%+v", err)
			_, err = connected.Recv()
			assert.Nil(t, err, "%+v", err)

			isPanicking.Store(true)
			for range 10 {
				resp, err := client.Check(t.Context(), &grpc_health_v1.HealthCheckRequest{})
				assert.Nil(t, resp)
				assert.Equal(t, codes.Internal, status.Code(err), "%+v", err)
				assert.Equal(t, "Internal error", status.Convert(err).Message())

				stream, err := client.Watch(t.Context(), &grpc_health_v1.HealthCheckRequest{})
				assert.Nil(t, err, "%+v", err)
				for err == nil {
					_, err = stream.Recv()
				}
				assert.Equal(t, codes.Internal, status.Code(err), "%+v", err)
				assert.Equal(t, "Internal error", status.Convert(err).Message())
			}
			isPanicking.Store(false)

			srv.msgCh <- &grpc_health_v1.HealthCheckResponse{
				Status: grpc_health_v1.HealthCheckResponse_SERVING,
			}
			msg, err := connected.Recv()
			assert.Nil(t, err, "%+v", err)
			assert.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, msg.GetStatus())

			_, err = client.Check(t.Context(), &grpc_health_v1.HealthCheckRequest{})
			assert.Nil(t, err, "%+v", err)

			entries := logs.All()
			assert.Equal(t, 20, len(entries))
			for i, method := range []string{"Check", "Watch"} {
				fields := entries[i].ContextMap()
				assert.Contains(t, fields["method"], method)
				assert.Contains(t, fmt.Sprint(fields["panic"]), tc.panicMsg)
				assert.Contains(t, fields["stack"], "TestGRPCServerPanic")
			}
		})
	}
}
