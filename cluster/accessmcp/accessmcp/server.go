// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package accessmcp

import (
	"context"
	"net/http"
	"time"

	"github.com/asaskevich/govalidator"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/octelium/octelium-ee/cluster/apiserver/apiserver/access"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

const headerSessionUID = "X-Octelium-Session-Uid"

const headerSessionRef = "X-Octelium-Session-Ref"

const headerReqPath = "X-Octelium-Req-Path"

const maxRequestBodyBytes = 1 << 20

type userCtxFn func(ctx context.Context, sessionUID string) (context.Context, error)

type server struct {
	userSrv     *access.ServerUser
	reviewerSrv *access.ServerReviewer
	getUserCtx  userCtxFn
	mcpSrv      *mcp.Server
}

func newServer(ctx context.Context, octeliumC octeliumc.ClientInterface, getUserCtx userCtxFn) (*server, error) {
	userSrv, err := access.NewServerUser(ctx, octeliumC)
	if err != nil {
		return nil, err
	}

	ret := &server{
		userSrv:     userSrv,
		reviewerSrv: access.NewServerReviewer(octeliumC),
		getUserCtx:  getUserCtx,
	}

	ret.mcpSrv = mcp.NewServer(&mcp.Implementation{
		Name:    "octelium-access",
		Title:   "Octelium Access",
		Version: ldflags.GetVersion(),
	}, &mcp.ServerOptions{
		Instructions: instructions,
	})

	ret.addTools()

	return ret, nil
}

func newUserCtxFn(mdlwr *userctx.Middleware) userCtxFn {
	interceptor := mdlwr.UnaryServerInterceptor()

	return func(ctx context.Context, sessionUID string) (context.Context, error) {
		var ret context.Context

		md, _ := metadata.FromIncomingContext(ctx)
		ctx = metadata.NewIncomingContext(ctx,
			metadata.Join(md, metadata.Pairs("x-octelium-session-uid", sessionUID)))
		if _, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{},
			func(ctx context.Context, _ any) (any, error) {
				ret = ctx
				return nil, nil
			}); err != nil {
			return nil, err
		}

		return ret, nil
	}
}

func (s *server) getAuthCtx(ctx context.Context, req *mcp.CallToolRequest) (context.Context, error) {
	var hdr http.Header
	if req != nil && req.Extra != nil {
		hdr = req.Extra.Header
	}

	sessionUID := hdr.Get(headerSessionUID)
	if !govalidator.IsUUID(sessionUID) {
		return nil, errors.Errorf("Could not find the Session of the request")
	}

	md := metadata.MD{}
	if val := hdr.Get(headerSessionRef); val != "" {
		md.Set("x-octelium-session-ref", val)
	}
	if val := hdr.Get(headerReqPath); val != "" {
		md.Set("x-octelium-req-path", val)
	}

	ctx, err := s.getUserCtx(metadata.NewIncomingContext(ctx, md), sessionUID)
	if err != nil {
		return nil, toToolError(err)
	}

	return access.WithOriginType(ctx, accessv1.Origin_MCP), nil
}

func (s *server) getHTTPHandler() http.Handler {
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return s.mcpSrv
	}, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		DisableLocalhostProtection:   true,
		MaxRequestBodyBytes:          maxRequestBodyBytes,
		PropagateRequestCancellation: true,
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !govalidator.IsUUID(r.Header.Get(headerSessionUID)) {
			http.Error(w, "Unauthenticated", http.StatusUnauthorized)
			return
		}

		handler.ServeHTTP(w, r)
	})
}

func (s *server) run(ctx context.Context) error {
	srv := &http.Server{
		Handler:           s.getHTTPHandler(),
		Addr:              vutils.ManagedServiceAddr,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			zap.L().Error("Access MCP server failed", zap.Error(err))
		}
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	return nil
}

func Run(ctx context.Context) error {
	if err := commoninit.Run(ctx, nil); err != nil {
		return err
	}

	octeliumC, err := octeliumc.NewClient(ctx, nil)
	if err != nil {
		return err
	}

	mdlwr, err := userctx.New(ctx, octeliumC)
	if err != nil {
		return err
	}

	s, err := newServer(ctx, octeliumC, newUserCtxFn(mdlwr))
	if err != nil {
		return err
	}

	if err := s.run(ctx); err != nil {
		return err
	}

	healthcheck.Run(vutils.HealthCheckPortManagedService)
	zap.L().Info("Access MCP server is now running...")

	<-ctx.Done()

	return nil
}
