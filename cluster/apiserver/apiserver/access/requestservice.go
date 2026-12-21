// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package access

import (
	"context"
	"strings"

	"github.com/octelium/octelium-ee/cluster/common/accesscmd"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/pkg/apiutils/uaccessv1"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/userctx"
)

func (s *ServerUser) ListRequestService(ctx context.Context,
	req *accessv1.ListRequestServiceOptions) (*accessv1.ServiceList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	item, err := getListRequestServiceRequest(ctx, s.octeliumC, req)
	if err != nil {
		return nil, err
	}

	if err := checkUserCanReadRequest(i.User.Metadata.Uid, item); err != nil {
		return nil, err
	}

	return listRequestServices(ctx, s.octeliumC, item, req)
}

func (s *ServerReviewer) ListRequestService(ctx context.Context,
	req *accessv1.ListRequestServiceOptions) (*accessv1.ServiceList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	item, err := getListRequestServiceRequest(ctx, s.octeliumC, req)
	if err != nil {
		return nil, err
	}

	ok, err := accesscmd.IsParticipant(ctx, s.octeliumC, i.User, item)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, grpcutils.Unauthorized("You are not allowed to access this Request")
	}

	return listRequestServices(ctx, s.octeliumC, item, req)
}

func getListRequestServiceRequest(ctx context.Context, octeliumC octeliumc.ClientInterface,
	req *accessv1.ListRequestServiceOptions) (*accessv1.Request, error) {
	if req == nil || req.RequestRef == nil {
		return nil, grpcutils.InvalidArg("RequestRef must be set")
	}

	if err := apivalidation.CheckObjectRef(req.RequestRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := octeliumC.AccessC().GetRequest(ctx, apivalidation.ObjectReferenceToRGetOptions(req.RequestRef))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	return item, nil
}

func listRequestServices(ctx context.Context, octeliumC octeliumc.ClientInterface,
	item *accessv1.Request, req *accessv1.ListRequestServiceOptions) (*accessv1.ServiceList, error) {
	services, err := accesscmd.GetScopeServices(ctx, octeliumC, item.Status.GetResolvedScope())
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	query := strings.ToLower(strings.TrimSpace(req.Query))

	var items []*accessv1.Service
	for _, svc := range services {
		itm := toUserService(svc)

		if query != "" && !matchesQuery(query, itm.Metadata) {
			continue
		}

		items = append(items, itm)
	}

	items, meta := paginateItems(items, req.Common)

	return &accessv1.ServiceList{
		ApiVersion:       uaccessv1.APIVersion,
		Kind:             "ServiceList",
		Items:            items,
		ListResponseMeta: meta,
	}, nil
}
