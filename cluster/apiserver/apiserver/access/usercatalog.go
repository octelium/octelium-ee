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
	"time"

	"github.com/octelium/octelium-ee/cluster/common/accesscmd"
	"github.com/octelium/octelium-ee/pkg/apiutils/uaccessv1"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
)

func (s *ServerUser) ListCatalog(ctx context.Context, req *accessv1.ListUserCatalogOptions) (*accessv1.UserCatalogList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	catalogs, err := s.listSubjectCatalogs(ctx, i.User, req.GetSubjectRef())
	if err != nil {
		return nil, err
	}

	var service *corev1.Service
	if req.ServiceRef != nil {
		if err := apivalidation.CheckObjectRef(req.ServiceRef, &apivalidation.CheckGetOptionsOpts{ParentsMax: 1}); err != nil {
			return nil, err
		}
		service, err = accesscmd.GetService(ctx, s.octeliumC, req.ServiceRef)
		if err != nil {
			return nil, serr.InternalWithErr(err)
		}
	}
	query := strings.ToLower(strings.TrimSpace(req.GetQuery()))

	resolver := accesscmd.NewCatalogResolver(s.octeliumC)
	var filtered []*accessv1.Catalog
	for _, catalog := range catalogs {
		if req.ServiceRef != nil && !accesscmd.CatalogMayIncludeService(catalog, service) {
			continue
		}
		if query != "" {
			isMatch, err := catalogMatchesQuery(ctx, resolver, catalog, query)
			if err != nil {
				return nil, err
			}

			if !isMatch {
				continue
			}
		}
		filtered = append(filtered, catalog)
	}

	page, meta := paginateItems(filtered, req.Common)
	ret := &accessv1.UserCatalogList{
		ApiVersion:       uaccessv1.APIVersion,
		Kind:             "UserCatalogList",
		ListResponseMeta: meta,
	}
	if len(page) == 0 {
		return ret, nil
	}
	viewers, err := s.getCatalogViewers(ctx, i.User, page)
	if err != nil {
		return nil, err
	}
	for _, catalog := range page {
		viewer := viewers[catalog.Metadata.Uid]
		itm, err := toUserCatalog(ctx, s.octeliumC, catalog, viewer)
		if err != nil {
			return nil, err
		}

		ret.Items = append(ret.Items, itm)
	}

	return ret, nil
}

func (s *ServerUser) GetCatalog(ctx context.Context, req *metav1.GetOptions) (*accessv1.UserCatalog, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	catalog, err := s.getRequestableCatalog(ctx, i.User, &metav1.ObjectReference{
		Uid:  req.Uid,
		Name: req.Name,
	})
	if err != nil {
		return nil, err
	}

	viewers, err := s.getCatalogViewers(ctx, i.User, []*accessv1.Catalog{catalog})
	if err != nil {
		return nil, err
	}
	viewer := viewers[catalog.Metadata.Uid]
	return toUserCatalog(ctx, s.octeliumC, catalog, viewer)
}

func (s *ServerUser) ListCatalogService(ctx context.Context,
	req *accessv1.ListUserCatalogServiceOptions) (*accessv1.ServiceList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if req.CatalogRef == nil {
		return nil, grpcutils.InvalidArg("CatalogRef must be set")
	}

	if err := apivalidation.CheckObjectRef(req.CatalogRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	catalog, err := s.getRequestableCatalog(ctx, i.User, req.CatalogRef)
	if err != nil {
		return nil, err
	}

	if req.SubjectRef != nil {
		if err := apivalidation.CheckObjectRef(req.SubjectRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}
		subject, err := s.getSubjectUser(ctx, i.User, req.SubjectRef)
		if err != nil {
			return nil, err
		}
		engine, err := s.cel.get(ctx)
		if err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		problem, err := accesscmd.CheckRequestable(ctx, &accesscmd.CheckRequestableOpts{
			CELEngine: engine,
			Catalog:   catalog,
			Requester: i.User,
			Subject:   subject,
		})
		if err != nil || problem != nil {
			return nil, grpcutils.NotFound("The Catalog does not exist")
		}
	}
	services, _, err := accesscmd.ResolveCatalogResources(ctx, s.octeliumC, catalog)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}
	page, meta := paginateItems(services, req.Common)
	ret := &accessv1.ServiceList{
		ApiVersion:       uaccessv1.APIVersion,
		Kind:             "ServiceList",
		ListResponseMeta: meta,
	}
	for _, svc := range page {
		ret.Items = append(ret.Items, toUserService(svc))
	}
	return ret, nil
}

func (s *ServerUser) listRequestableCatalogs(ctx context.Context, usr *corev1.User) ([]*accessv1.Catalog, error) {
	celEngine, err := s.cel.get(ctx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	catalogList, err := s.octeliumC.AccessC().ListCatalog(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldBooleanFalse("metadata.isSystemHidden"),
		},
		OrderBy: []*rmetav1.ListOptions_OrderBy{
			{
				Type: rmetav1.ListOptions_OrderBy_TYPE_NAME,
				Mode: rmetav1.ListOptions_OrderBy_MODE_ASC,
			},
		},
	})
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	var ret []*accessv1.Catalog

	for _, catalog := range catalogList.Items {
		if catalog.GetSpec().GetIsDisabled() || len(catalog.GetSpec().GetAccessLevels()) == 0 {
			continue
		}

		if !accesscmd.CanSeeCatalog(ctx, celEngine, catalog, usr) {
			continue
		}

		ret = append(ret, catalog)
	}

	return ret, nil
}

func (s *ServerUser) listSubjectCatalogs(ctx context.Context,
	usr *corev1.User, subjectRef *metav1.ObjectReference) ([]*accessv1.Catalog, error) {
	if subjectRef != nil {
		if err := apivalidation.CheckObjectRef(subjectRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}
	}

	catalogs, err := s.listRequestableCatalogs(ctx, usr)
	if err != nil || subjectRef == nil {
		return catalogs, err
	}

	subject, err := s.getSubjectUser(ctx, usr, subjectRef)
	if err != nil {
		return nil, err
	}

	celEngine, err := s.cel.get(ctx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	var ret []*accessv1.Catalog
	for _, catalog := range catalogs {
		problem, err := accesscmd.CheckRequestable(ctx, &accesscmd.CheckRequestableOpts{
			CELEngine: celEngine,
			Catalog:   catalog,
			Requester: usr,
			Subject:   subject,
		})
		if err == nil && problem == nil {
			ret = append(ret, catalog)
		}
	}

	return ret, nil
}

func (s *ServerUser) getRequestableCatalog(ctx context.Context,
	usr *corev1.User, ref *metav1.ObjectReference) (*accessv1.Catalog, error) {
	catalog, err := accesscmd.GetCatalog(ctx, s.octeliumC, ref)
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	celEngine, err := s.cel.get(ctx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	if catalog.GetSpec().GetIsDisabled() || len(catalog.GetSpec().GetAccessLevels()) == 0 ||
		!accesscmd.CanSeeCatalog(ctx, celEngine, catalog, usr) {
		return nil, grpcutils.NotFound("The Catalog does not exist")
	}

	return catalog, nil
}

func (s *ServerUser) getCatalogViewers(ctx context.Context,
	usr *corev1.User, catalogs []*accessv1.Catalog) (map[string]*accessv1.UserCatalog_Viewer, error) {
	engine, err := s.cel.get(ctx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	ret := map[string]*accessv1.UserCatalog_Viewer{}
	for _, catalog := range catalogs {
		problem, err := accesscmd.CheckRequestable(ctx, &accesscmd.CheckRequestableOpts{
			CELEngine: engine,
			Catalog:   catalog,
			Requester: usr,
			Subject:   usr,
		})
		ret[catalog.Metadata.Uid] = &accessv1.UserCatalog_Viewer{
			CanRequestOnBehalf: accesscmd.CanRequestOnBehalf(catalog, usr),
			CanRequestForSelf:  err == nil && problem == nil,
		}
	}
	now := time.Now()
	err = visitCurrentRequests(ctx, s.octeliumC, usr.Metadata.Uid, func(itm *accessv1.Request) {
		viewer := ret[itm.Spec.GetResource().GetCatalog().GetCatalogRef().GetUid()]
		if viewer == nil {
			return
		}
		switch {
		case accesscmd.IsPending(itm) && viewer.PendingRequestRef == nil:
			viewer.PendingRequestRef = umetav1.GetObjectReference(itm)
		case accesscmd.IsAccessActive(itm, now) &&
			(viewer.AccessEndsAt == nil || itm.Status.AccessEndsAt.AsTime().After(viewer.AccessEndsAt.AsTime())):
			viewer.ActiveRequestRef = umetav1.GetObjectReference(itm)
			viewer.AccessEndsAt = itm.Status.AccessEndsAt
		}
	})
	return ret, err
}

func catalogMatchesQuery(ctx context.Context, resolver *accesscmd.CatalogResolver,
	catalog *accessv1.Catalog, query string) (bool, error) {
	if catalogMatchesLiteralQuery(catalog, query) {
		return true, nil
	}

	services, _, err := resolver.Resolve(ctx, catalog)
	if err != nil {
		return false, serr.InternalWithErr(err)
	}

	for _, svc := range services {
		for _, itm := range []string{svc.Metadata.Name, svc.Metadata.DisplayName} {
			if itm != "" && strings.Contains(strings.ToLower(itm), query) {
				return true, nil
			}
		}
	}

	return false, nil
}

func catalogMatchesLiteralQuery(catalog *accessv1.Catalog, query string) bool {
	candidates := []string{
		catalog.Metadata.Name,
		catalog.Metadata.DisplayName,
		catalog.Metadata.Description,
	}

	if coll := catalog.GetSpec().GetResourceCollection().GetService(); coll != nil {
		candidates = append(candidates, coll.Services...)
		candidates = append(candidates, coll.Namespaces...)
	}

	for _, itm := range candidates {
		if itm != "" && strings.Contains(strings.ToLower(itm), query) {
			return true
		}
	}

	return false
}

func toUserService(svc *corev1.Service) *accessv1.Service {
	ret := &accessv1.Service{
		ApiVersion: uaccessv1.APIVersion,
		Kind:       "Service",
		Metadata: &metav1.Metadata{
			Uid:         svc.Metadata.Uid,
			Name:        svc.Metadata.Name,
			DisplayName: svc.Metadata.DisplayName,
			Description: svc.Metadata.Description,
		},
		Spec: &accessv1.Service_Spec{
			Port:     uint32(ucorev1.ToService(svc).RealPort()),
			Type:     ucorev1.ToService(svc).GetMode(),
			IsTLS:    svc.Spec.IsTLS,
			IsPublic: svc.Spec.IsPublic,
		},
		Status: &accessv1.Service_Status{
			Namespace:       svc.Status.GetNamespaceRef().GetName(),
			PrimaryHostname: svc.Status.GetPrimaryHostname(),
			Addresses:       []string{},
		},
	}

	for _, addr := range ucorev1.ToService(svc).Addresses() {
		if addr.DualStackIP.Ipv4 != "" {
			ret.Status.Addresses = append(ret.Status.Addresses, addr.DualStackIP.Ipv4)
		}

		if addr.DualStackIP.Ipv6 != "" {
			ret.Status.Addresses = append(ret.Status.Addresses, addr.DualStackIP.Ipv6)
		}
	}

	return ret
}
