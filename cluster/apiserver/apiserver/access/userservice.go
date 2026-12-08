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
	"slices"
	"sort"
	"strings"

	"github.com/octelium/octelium-ee/cluster/common/accesscmd"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/userv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/pkg/grpcerr"
)

func (s *ServerUser) ListService(ctx context.Context, req *accessv1.ListUserServiceOptions) (*userv1.ServiceList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if req.NamespaceRef != nil {
		if err := apivalidation.CheckObjectRef(req.NamespaceRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}
	}

	services, _, err := s.getDiscoverableResources(ctx, i.User)
	if err != nil {
		return nil, err
	}

	query := strings.ToLower(strings.TrimSpace(req.Query))

	var items []*userv1.Service
	for _, svc := range services {
		itm := toUserService(svc)

		if ref := req.NamespaceRef; ref != nil {
			nsRef := svc.Status.GetNamespaceRef()
			if (ref.Uid != "" && ref.Uid != nsRef.GetUid()) ||
				(ref.Uid == "" && ref.Name != nsRef.GetName()) {
				continue
			}
		}

		if req.Type != userv1.Service_Spec_UNSET && req.Type != itm.Spec.Type {
			continue
		}

		if query != "" && !matchesQuery(query, itm.Metadata) {
			continue
		}

		items = append(items, itm)
	}

	items, meta := paginateItems(items, req.Common)

	return &userv1.ServiceList{
		ApiVersion:       "user/v1",
		Kind:             "ServiceList",
		Items:            items,
		ListResponseMeta: meta,
	}, nil
}

func (s *ServerUser) GetService(ctx context.Context, req *metav1.GetOptions) (*userv1.Service, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 1,
	}); err != nil {
		return nil, err
	}

	svc, err := accesscmd.GetService(ctx, s.octeliumC, &metav1.ObjectReference{
		Uid:  req.Uid,
		Name: req.Name,
	})
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	if svc != nil {
		catalogs, err := s.listRequestableCatalogs(ctx, i.User)
		if err != nil {
			return nil, err
		}

		for _, catalog := range catalogs {
			if accesscmd.CatalogMayIncludeService(catalog, svc) {
				return toUserService(svc), nil
			}
		}
	}

	return nil, grpcutils.NotFound("The Service does not exist")
}

func (s *ServerUser) ListNamespace(ctx context.Context, req *accessv1.ListUserNamespaceOptions) (*userv1.NamespaceList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	_, namespaces, err := s.getDiscoverableResources(ctx, i.User)
	if err != nil {
		return nil, err
	}

	query := strings.ToLower(strings.TrimSpace(req.Query))

	var items []*userv1.Namespace
	for _, ns := range namespaces {
		itm := toUserNamespace(ns)

		if query != "" && !matchesQuery(query, itm.Metadata) {
			continue
		}

		items = append(items, itm)
	}

	items, meta := paginateItems(items, req.Common)

	return &userv1.NamespaceList{
		ApiVersion:       "user/v1",
		Kind:             "NamespaceList",
		Items:            items,
		ListResponseMeta: meta,
	}, nil
}

func (s *ServerUser) GetNamespace(ctx context.Context, req *metav1.GetOptions) (*userv1.Namespace, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	ns, err := s.octeliumC.CoreC().GetNamespace(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		if grpcerr.IsNotFound(err) || grpcerr.IsInvalidArg(err) {
			return nil, grpcutils.NotFound("The Namespace does not exist")
		}
		return nil, serr.InternalWithErr(err)
	}

	catalogs, err := s.listRequestableCatalogs(ctx, i.User)
	if err != nil {
		return nil, err
	}

	for _, catalog := range catalogs {
		if isNamespaceDiscoverable(catalog, ns) {
			return toUserNamespace(ns), nil
		}
	}

	svcList, err := s.octeliumC.CoreC().ListService(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.namespaceRef.uid", ns.Metadata.Uid),
		},
	})
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	for _, svc := range svcList.Items {
		for _, catalog := range catalogs {
			if accesscmd.CatalogMayIncludeService(catalog, svc) {
				return toUserNamespace(ns), nil
			}
		}
	}

	return nil, grpcutils.NotFound("The Namespace does not exist")
}

func (s *ServerUser) getDiscoverableResources(ctx context.Context,
	usr *corev1.User) ([]*corev1.Service, []*corev1.Namespace, error) {
	catalogs, err := s.listRequestableCatalogs(ctx, usr)
	if err != nil {
		return nil, nil, err
	}

	services := map[string]*corev1.Service{}
	namespaces := map[string]*corev1.Namespace{}

	for _, catalog := range catalogs {
		catalogServices, catalogNamespaces, err := accesscmd.ResolveCatalogResources(ctx, s.octeliumC, catalog)
		if err != nil {
			return nil, nil, serr.InternalWithErr(err)
		}

		for _, svc := range catalogServices {
			services[svc.Metadata.Uid] = svc
		}

		for _, ns := range catalogNamespaces {
			if isNamespaceDiscoverable(catalog, ns) {
				namespaces[ns.Metadata.Uid] = ns
			}
		}
	}

	for _, svc := range services {
		ref := svc.Status.GetNamespaceRef()
		if ref.GetUid() == "" {
			continue
		}

		if _, ok := namespaces[ref.Uid]; ok {
			continue
		}

		ns, err := s.octeliumC.CoreC().GetNamespace(ctx, &rmetav1.GetOptions{
			Uid: ref.Uid,
		})
		if err != nil {
			if grpcerr.IsNotFound(err) {
				continue
			}
			return nil, nil, serr.InternalWithErr(err)
		}

		namespaces[ns.Metadata.Uid] = ns
	}

	retServices := make([]*corev1.Service, 0, len(services))
	for _, svc := range services {
		retServices = append(retServices, svc)
	}

	sort.Slice(retServices, func(i, j int) bool {
		return retServices[i].Metadata.Name < retServices[j].Metadata.Name
	})

	retNamespaces := make([]*corev1.Namespace, 0, len(namespaces))
	for _, ns := range namespaces {
		retNamespaces = append(retNamespaces, ns)
	}

	sort.Slice(retNamespaces, func(i, j int) bool {
		return retNamespaces[i].Metadata.Name < retNamespaces[j].Metadata.Name
	})

	return retServices, retNamespaces, nil
}

func isNamespaceDiscoverable(catalog *accessv1.Catalog, ns *corev1.Namespace) bool {
	if accesscmd.GetMembership(catalog) != accessv1.Catalog_Spec_DYNAMIC {
		return false
	}

	if (ns.Metadata.IsUserHidden || ns.Metadata.IsSystemHidden) && !catalog.Spec.AllowSystemResources {
		return false
	}

	return slices.Contains(catalog.Spec.GetResourceCollection().GetService().GetNamespaces(), ns.Metadata.Name)
}

func matchesQuery(query string, md *metav1.Metadata) bool {
	for _, itm := range []string{md.Name, md.DisplayName, md.Description} {
		if itm != "" && strings.Contains(strings.ToLower(itm), query) {
			return true
		}
	}

	return false
}

func toUserNamespace(ns *corev1.Namespace) *userv1.Namespace {
	return &userv1.Namespace{
		ApiVersion: "user/v1",
		Kind:       "Namespace",
		Metadata: &metav1.Metadata{
			Uid:         ns.Metadata.Uid,
			Name:        ns.Metadata.Name,
			DisplayName: ns.Metadata.DisplayName,
			Description: ns.Metadata.Description,
		},
		Spec:   &userv1.Namespace_Spec{},
		Status: &userv1.Namespace_Status{},
	}
}
