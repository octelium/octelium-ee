// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package policyportal

import (
	"context"
	"fmt"
	"net"
	"runtime/debug"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium/apis/cluster/coctovigilv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/octelium/octelium/cluster/common/sessionc"
	"github.com/octelium/octelium/cluster/common/spiffec"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/cluster/common/watchers"
	"github.com/octelium/octelium/cluster/octovigil/octovigil"
	policycontroller "github.com/octelium/octelium/cluster/octovigil/octovigil/controllers/policies"
	ptctl "github.com/octelium/octelium/cluster/octovigil/octovigil/controllers/policytemplates"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	maxAdditionalPolicies       = 50
	maxAdditionalInlinePolicies = 50
	isAuthorizedTimeout         = 10 * time.Second
)

type Server struct {
	octeliumC octeliumc.ClientInterface
	s         *octovigil.Server

	enterprisev1.UnimplementedPolicyPortalServiceServer
}

func NewServer(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Server, error) {
	ret := &Server{
		octeliumC: octeliumC,
	}

	var err error
	ret.s, err = octovigil.New(ctx, octeliumC)
	if err != nil {
		return nil, err
	}

	return ret, nil
}

func Run(ctx context.Context) error {

	if err := commoninit.Run(ctx, nil); err != nil {
		return err
	}

	octeliumC, err := octeliumc.NewClient(ctx, nil)
	if err != nil {
		return err
	}

	srv, err := NewServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	if err := srv.startWatchers(ctx); err != nil {
		return err
	}

	if err := srv.run(ctx); err != nil {
		return err
	}

	healthcheck.Run(vutils.HealthCheckPortMain)
	zap.S().Infof("Policy Portal server is running...")

	<-ctx.Done()

	return nil
}

func (s *Server) run(ctx context.Context) error {
	cred, err := spiffec.GetGRPCServerCred(ctx, nil)
	if err != nil {
		return err
	}

	grpcSrv := s.newGRPCServer(cred)

	lis, err := net.Listen("tcp", ":8080")
	if err != nil {
		return err
	}

	go func() {
		<-ctx.Done()
		grpcSrv.GracefulStop()
	}()

	go func() {
		if err := grpcSrv.Serve(lis); err != nil {
			zap.L().Error("policyportal gRPC server exited", zap.Error(err))
		}
	}()

	return nil
}

func (s *Server) newGRPCServer(opts ...grpc.ServerOption) *grpc.Server {
	ret := grpc.NewServer(append([]grpc.ServerOption{
		grpc.ReadBufferSize(32 * 1024),
		grpc.MaxConcurrentStreams(1024),
		grpc.MaxRecvMsgSize(4 << 20),
		grpc.MaxSendMsgSize(16 << 20),
		grpc.ChainUnaryInterceptor(metrics.UnaryServerInterceptor(), unaryRecoverInterceptor),
	}, opts...)...)

	enterprisev1.RegisterPolicyPortalServiceServer(ret, s)

	return ret
}

func unaryRecoverInterceptor(ctx context.Context, req any,
	info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	defer func() {
		if r := recover(); r != nil {
			zap.L().Error("Recovered from a panic in a gRPC handler",
				zap.String("method", info.FullMethod),
				zap.Any("panic", r),
				zap.ByteString("stack", debug.Stack()))
			metrics.PanicRecoveries.Add(context.Background(), 1)
			resp = nil
			err = status.Error(codes.Internal, "Internal error")
		}
	}()

	return handler(ctx, req)
}

func (s *Server) startWatchers(ctx context.Context) error {
	watcher := watchers.NewCoreV1(s.octeliumC)

	policyCtl := policycontroller.NewController(s.s.GetCache())
	ptCtl := ptctl.NewController(s.s.GetPolicyTriggerCtl())

	if err := watcher.Policy(ctx, nil, policyCtl.OnAdd, policyCtl.OnUpdate, policyCtl.OnDelete); err != nil {
		return err
	}

	if err := watcher.PolicyTrigger(ctx, nil, ptCtl.OnAdd, ptCtl.OnUpdate, ptCtl.OnDelete); err != nil {
		return err
	}

	return nil
}

func (s *Server) IsAuthorized(ctx context.Context,
	req *enterprisev1.IsAuthorizedRequest) (*enterprisev1.IsAuthorizedResponse, error) {
	if req == nil {
		return nil, grpcutils.InvalidArg("Nil request")
	}

	ctx, cancel := context.WithTimeout(ctx, isAuthorizedTimeout)
	defer cancel()

	if req.Downstream == nil {
		return nil, grpcutils.InvalidArg("Downstream is required")
	}

	if req.Upstream == nil {
		return nil, grpcutils.InvalidArg("Upstream is required")
	}

	if err := validateAdditional(req); err != nil {
		return nil, err
	}

	cc, err := s.octeliumC.CoreV1Utils().GetClusterConfig(ctx)
	if err != nil {
		return nil, err
	}

	reqCtx := &corev1.RequestContext{
		Request: req.Request,
	}

	switch req.Downstream.(type) {
	case *enterprisev1.IsAuthorizedRequest_SessionRef:
		if err := apivalidation.CheckObjectRef(req.GetSessionRef(), &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		sess, err := s.octeliumC.CoreC().GetSession(ctx, apivalidation.ObjectReferenceToRGetOptions(req.GetSessionRef()))
		if err != nil {
			return nil, err
		}
		reqCtx.Session = sess

		usr, err := s.octeliumC.CoreC().GetUser(ctx, apivalidation.ObjectReferenceToRGetOptions(sess.Status.UserRef))
		if err != nil {
			return nil, err
		}
		reqCtx.User = usr

		for _, g := range usr.Spec.Groups {
			grp, err := s.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{
				Name: g,
			})
			if err != nil {
				return nil, err
			}
			reqCtx.Groups = append(reqCtx.Groups, grp)
		}

		if sess.Status.DeviceRef != nil {
			dev, err := s.octeliumC.CoreC().GetDevice(ctx,
				apivalidation.ObjectReferenceToRGetOptions(sess.Status.DeviceRef))
			if err != nil {
				return nil, err
			}
			reqCtx.Device = dev
		}

	case *enterprisev1.IsAuthorizedRequest_DeviceRef:
		if err := apivalidation.CheckObjectRef(req.GetDeviceRef(), &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		dev, err := s.octeliumC.CoreC().GetDevice(ctx,
			apivalidation.ObjectReferenceToRGetOptions(req.GetDeviceRef()))
		if err != nil {
			return nil, err
		}

		usr, err := s.octeliumC.CoreC().GetUser(ctx, apivalidation.ObjectReferenceToRGetOptions(dev.Status.UserRef))
		if err != nil {
			return nil, err
		}

		reqCtx.Device = dev
		reqCtx.User = usr

		for _, g := range usr.Spec.Groups {
			grp, err := s.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{
				Name: g,
			})
			if err != nil {
				return nil, err
			}
			reqCtx.Groups = append(reqCtx.Groups, grp)
		}

		sess, err := sessionc.NewSession(ctx, &sessionc.CreateSessionOpts{
			Usr:           usr,
			Device:        dev,
			ClusterConfig: cc,
			SessType:      corev1.Session_Status_CLIENT,
		})
		if err != nil {
			return nil, err
		}
		reqCtx.Session = sess

	case *enterprisev1.IsAuthorizedRequest_UserRef:
		if err := apivalidation.CheckObjectRef(req.GetUserRef(), &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		usr, err := s.octeliumC.CoreC().GetUser(ctx, apivalidation.ObjectReferenceToRGetOptions(req.GetUserRef()))
		if err != nil {
			return nil, err
		}
		reqCtx.User = usr

		for _, g := range usr.Spec.Groups {
			grp, err := s.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{
				Name: g,
			})
			if err != nil {
				return nil, err
			}
			reqCtx.Groups = append(reqCtx.Groups, grp)
		}

		sessOpts := &sessionc.CreateSessionOpts{
			Usr:           usr,
			ClusterConfig: cc,
		}
		if usr.Spec.Type == corev1.User_Spec_HUMAN {
			sessOpts.SessType = corev1.Session_Status_CLIENTLESS
			sessOpts.IsBrowser = true
		}

		sess, err := sessionc.NewSession(ctx, sessOpts)
		if err != nil {
			return nil, err
		}
		reqCtx.Session = sess

	default:
		return nil, grpcutils.InvalidArg("Unsupported downstream")
	}

	switch req.Upstream.(type) {
	case *enterprisev1.IsAuthorizedRequest_ServiceRef:
		if err := apivalidation.CheckObjectRef(req.GetServiceRef(), &apivalidation.CheckGetOptionsOpts{
			ParentsMax: 2,
		}); err != nil {
			return nil, err
		}

		svc, err := s.octeliumC.CoreC().GetService(ctx,
			apivalidation.ObjectReferenceToRGetOptions(req.GetServiceRef()))
		if err != nil {
			return nil, err
		}

		ns, err := s.octeliumC.CoreC().GetNamespace(ctx,
			apivalidation.ObjectReferenceToRGetOptions(svc.Status.NamespaceRef))
		if err != nil {
			return nil, err
		}

		reqCtx.Service = svc
		reqCtx.Namespace = ns

	case *enterprisev1.IsAuthorizedRequest_NamespaceRef:
		if err := apivalidation.CheckObjectRef(req.GetNamespaceRef(), &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		ns, err := s.octeliumC.CoreC().GetNamespace(ctx,
			apivalidation.ObjectReferenceToRGetOptions(req.GetNamespaceRef()))
		if err != nil {
			return nil, err
		}
		reqCtx.Namespace = ns

		rgn, err := s.octeliumC.CoreC().GetRegion(ctx, &rmetav1.GetOptions{
			Name: "default",
		})
		if err != nil {
			return nil, err
		}

		svc := &corev1.Service{
			Metadata: &metav1.Metadata{
				Uid:  vutils.UUIDv4(),
				Name: fmt.Sprintf("fake-service.%s", ns.Metadata.Name),
			},
			Spec: &corev1.Service_Spec{
				Port: 8080,
				Mode: corev1.Service_Spec_HTTP,
				Config: &corev1.Service_Spec_Config{
					Upstream: &corev1.Service_Spec_Config_Upstream{
						Type: &corev1.Service_Spec_Config_Upstream_Url{
							Url: "https://www.example.com",
						},
					},
				},
			},
			Status: &corev1.Service_Status{
				Port:            8080,
				NamespaceRef:    umetav1.GetObjectReference(ns),
				RegionRef:       umetav1.GetObjectReference(rgn),
				PrimaryHostname: "fake-service",
			},
		}

		reqCtx.Service = svc

	default:
		return nil, grpcutils.InvalidArg("Unsupported upstream")
	}

	additional := cloneAdditionalAuthorization(req.Additional)

	res, err := s.s.DoAuthorize(ctx, reqCtx, additional)
	if err != nil {
		return nil, err
	}

	return &enterprisev1.IsAuthorizedResponse{
		IsAuthorized: res.IsAuthorized,
		Reason:       res.Reason,
	}, nil
}

func validateAdditional(req *enterprisev1.IsAuthorizedRequest) error {
	if req == nil || req.Additional == nil {
		return nil
	}

	if len(req.Additional.Policies) > maxAdditionalPolicies {
		return grpcutils.InvalidArg("Too many additional policies")
	}

	for _, pol := range req.Additional.Policies {
		if err := apivalidation.ValidateName(pol, 0, 7); err != nil {
			return grpcutils.InvalidArg("Invalid Policy name")
		}
	}

	if len(req.Additional.InlinePolicies) > maxAdditionalInlinePolicies {
		return grpcutils.InvalidArg("Too many additional inline policies")
	}

	for _, pol := range req.Additional.InlinePolicies {
		if pol == nil || pol.Spec == nil {
			return grpcutils.InvalidArg("Invalid inline Policy")
		}

		for _, rule := range pol.Spec.Rules {
			if err := apivalidation.ValidatePolicyRule(rule); err != nil {
				return err
			}
		}
	}

	return nil
}

func cloneAdditionalAuthorization(
	in *enterprisev1.IsAuthorizedRequest_Additional,
) *coctovigilv1.Authorization {
	if in == nil {
		return nil
	}

	ret := &coctovigilv1.Authorization{
		Policies: make([]string, len(in.Policies)),
	}
	copy(ret.Policies, in.Policies)

	if len(in.InlinePolicies) > 0 {
		ret.InlinePolicies = make([]*corev1.InlinePolicy, 0, len(in.InlinePolicies))
		for _, pol := range in.InlinePolicies {
			if pol == nil {
				ret.InlinePolicies = append(ret.InlinePolicies, nil)
				continue
			}

			ret.InlinePolicies = append(
				ret.InlinePolicies,
				proto.Clone(pol).(*corev1.InlinePolicy),
			)
		}
	}

	return ret
}
