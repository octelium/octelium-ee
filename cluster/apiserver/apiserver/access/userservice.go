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
	"sort"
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
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/grpcerr"
)

func (s *ServerUser) ListService(ctx context.Context, req *accessv1.ListUserServiceOptions) (*accessv1.ServiceList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if req.NamespaceRef != nil {
		if err := apivalidation.CheckObjectRef(req.NamespaceRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}
	}

	catalogs, err := s.listSubjectCatalogs(ctx, i.User, req.SubjectRef)
	if err != nil {
		return nil, err
	}

	resources, err := s.getDiscoverableResources(ctx, catalogs, false)
	if err != nil {
		return nil, err
	}

	query := strings.ToLower(strings.TrimSpace(req.Query))

	var filtered []*corev1.Service
	for _, svc := range resources.services {
		if ref := req.NamespaceRef; ref != nil {
			nsRef := svc.Status.GetNamespaceRef()
			if (ref.Uid != "" && ref.Uid != nsRef.GetUid()) ||
				(ref.Uid == "" && ref.Name != nsRef.GetName()) {
				continue
			}
		}

		if req.Type != corev1.Service_Spec_MODE_UNSET && req.Type != ucorev1.ToService(svc).GetMode() {
			continue
		}

		if query != "" && !matchesQuery(query, svc.Metadata) {
			continue
		}

		filtered = append(filtered, svc)
	}

	page, meta := paginateItems(filtered, req.Common)
	var items []*accessv1.Service
	for _, svc := range page {
		itm := toUserService(svc)
		itm.Status.TotalCatalog = resources.catalogCounts[svc.Metadata.Uid]
		items = append(items, itm)
	}

	if err := s.setServiceViewers(ctx, i.User, req.SubjectRef, items, resources.servicesByUID); err != nil {
		return nil, err
	}
	return &accessv1.ServiceList{
		ApiVersion:       uaccessv1.APIVersion,
		Kind:             "ServiceList",
		Items:            items,
		ListResponseMeta: meta,
	}, nil
}

func (s *ServerUser) GetService(ctx context.Context, req *accessv1.GetDiscoveryOptions) (*accessv1.Service, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if err := apivalidation.CheckGetOptions(&metav1.GetOptions{Uid: req.Uid, Name: req.Name}, &apivalidation.CheckGetOptionsOpts{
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

	catalogs, err := s.listSubjectCatalogs(ctx, i.User, req.SubjectRef)
	if err != nil {
		return nil, err
	}
	if svc != nil {
		itm := toUserService(svc)
		for _, catalog := range catalogs {
			if accesscmd.CatalogMayIncludeService(catalog, svc) {
				itm.Status.TotalCatalog++
			}
		}
		if itm.Status.TotalCatalog > 0 {
			if err := s.setServiceViewers(ctx, i.User, req.SubjectRef, []*accessv1.Service{itm}, map[string]*corev1.Service{svc.Metadata.Uid: svc}); err != nil {
				return nil, err
			}
			return itm, nil
		}
	}
	return nil, grpcutils.NotFound("The Service does not exist")
}

func (s *ServerUser) ListNamespace(ctx context.Context, req *accessv1.ListUserNamespaceOptions) (*accessv1.NamespaceList, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	catalogs, err := s.listSubjectCatalogs(ctx, i.User, req.SubjectRef)
	if err != nil {
		return nil, err
	}

	resources, err := s.getDiscoverableResources(ctx, catalogs, true)
	if err != nil {
		return nil, err
	}

	query := strings.ToLower(strings.TrimSpace(req.Query))

	var items []*accessv1.Namespace
	for _, ns := range resources.namespaces {
		itm := toUserNamespace(ns, resources.serviceCounts[ns.Metadata.Uid])

		if query != "" && !matchesQuery(query, itm.Metadata) {
			continue
		}

		items = append(items, itm)
	}

	items, meta := paginateItems(items, req.Common)

	return &accessv1.NamespaceList{
		ApiVersion:       uaccessv1.APIVersion,
		Kind:             "NamespaceList",
		Items:            items,
		ListResponseMeta: meta,
	}, nil
}

func (s *ServerUser) GetNamespace(ctx context.Context, req *accessv1.GetDiscoveryOptions) (*accessv1.Namespace, error) {
	i, err := userctx.GetUserCtx(ctx)
	if err != nil {
		return nil, err
	}

	if err := apivalidation.CheckGetOptions(&metav1.GetOptions{Uid: req.Uid, Name: req.Name}, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	catalogs, err := s.listSubjectCatalogs(ctx, i.User, req.SubjectRef)
	if err != nil {
		return nil, err
	}
	resources, err := s.getDiscoverableResources(ctx, catalogs, true)
	if err != nil {
		return nil, err
	}
	for _, ns := range resources.namespaces {
		if (req.Uid != "" && ns.Metadata.Uid == req.Uid) || (req.Uid == "" && ns.Metadata.Name == req.Name) {
			return toUserNamespace(ns, resources.serviceCounts[ns.Metadata.Uid]), nil
		}
	}
	return nil, grpcutils.NotFound("The Namespace does not exist")
}

type discoverableResources struct {
	services      []*corev1.Service
	servicesByUID map[string]*corev1.Service
	namespaces    []*corev1.Namespace
	catalogCounts map[string]uint32
	serviceCounts map[string]uint32
}

func (s *ServerUser) getDiscoverableResources(ctx context.Context,
	catalogs []*accessv1.Catalog, includeNamespaces bool) (*discoverableResources, error) {
	ret := &discoverableResources{catalogCounts: map[string]uint32{}, serviceCounts: map[string]uint32{}}
	services := map[string]*corev1.Service{}
	namespaces := map[string]*corev1.Namespace{}

	resolver := accesscmd.NewCatalogResolver(s.octeliumC)
	for _, catalog := range catalogs {
		catalogServices, catalogNamespaces, err := resolver.Resolve(ctx, catalog)
		if err != nil {
			return nil, serr.InternalWithErr(err)
		}

		for _, svc := range catalogServices {
			ret.catalogCounts[svc.Metadata.Uid]++
			services[svc.Metadata.Uid] = svc
		}

		for _, ns := range catalogNamespaces {
			namespaces[ns.Metadata.Uid] = ns
		}
	}

	ret.servicesByUID = services
	for _, svc := range services {
		if !includeNamespaces {
			ret.services = append(ret.services, svc)
			continue
		}
		ref := svc.Status.GetNamespaceRef()
		if ref.GetUid() == "" {
			continue
		}

		ret.serviceCounts[ref.Uid]++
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
			return nil, serr.InternalWithErr(err)
		}

		namespaces[ns.Metadata.Uid] = ns
	}

	sort.Slice(ret.services, func(i, j int) bool { return ret.services[i].Metadata.Name < ret.services[j].Metadata.Name })
	for _, ns := range namespaces {
		ret.namespaces = append(ret.namespaces, ns)
	}
	sort.Slice(ret.namespaces, func(i, j int) bool { return ret.namespaces[i].Metadata.Name < ret.namespaces[j].Metadata.Name })
	return ret, nil
}

func (s *ServerUser) setServiceViewers(ctx context.Context, usr *corev1.User, subject *metav1.ObjectReference,
	items []*accessv1.Service, services map[string]*corev1.Service) error {
	if len(items) == 0 || (subject != nil && !accesscmd.IsUserRef(usr, subject)) {
		return nil
	}
	byUID := map[string]*accessv1.Service_Status_Viewer{}
	byNamespace := map[string][]string{}
	for _, itm := range items {
		uid := itm.Metadata.Uid
		itm.Status.Viewer = &accessv1.Service_Status_Viewer{}
		byUID[uid] = itm.Status.Viewer
		svc := services[uid]
		if ns := svc.GetStatus().GetNamespaceRef().GetUid(); ns != "" && !accesscmd.IsSystemService(svc) {
			byNamespace[ns] = append(byNamespace[ns], uid)
		}
	}
	now := time.Now()
	return visitCurrentRequests(ctx, s.octeliumC, usr.Metadata.Uid, func(req *accessv1.Request) {
		scope := req.GetStatus().GetResolvedScope()
		seen := map[string]bool{}
		count := func(uid string) {
			viewer := byUID[uid]
			if viewer == nil || seen[uid] {
				return
			}
			seen[uid] = true
			countServiceRequest(viewer, req, now)
		}
		for _, ref := range scope.GetServiceRefs() {
			count(ref.Uid)
		}
		for _, ref := range scope.GetNamespaceRefs() {
			for _, uid := range byNamespace[ref.Uid] {
				count(uid)
			}
		}
	})
}

func countServiceRequest(viewer *accessv1.Service_Status_Viewer, req *accessv1.Request, now time.Time) {
	switch {
	case accesscmd.IsPending(req):
		viewer.TotalPendingRequest++
	case accesscmd.IsAccessActive(req, now):
		viewer.TotalActiveRequest++
	case accesscmd.IsApproved(req) && (req.Status.AccessEndsAt == nil || req.Status.AccessEndsAt.AsTime().After(now)):
		switch req.Status.GetGrant().GetState() {
		case accessv1.Request_Status_Grant_PROVISIONING:
			viewer.TotalProvisioningRequest++
		case accessv1.Request_Status_Grant_SCHEDULED, accessv1.Request_Status_Grant_ACTIVE:
			if req.Status.GetAccessStartsAt().AsTime().After(now) {
				viewer.TotalScheduledRequest++
			}
		}
	}
}

func matchesQuery(query string, md *metav1.Metadata) bool {
	for _, itm := range []string{md.Name, md.DisplayName, md.Description} {
		if itm != "" && strings.Contains(strings.ToLower(itm), query) {
			return true
		}
	}

	return false
}

func toUserNamespace(ns *corev1.Namespace, total uint32) *accessv1.Namespace {
	return &accessv1.Namespace{
		ApiVersion: uaccessv1.APIVersion,
		Kind:       "Namespace",
		Metadata: &metav1.Metadata{
			Uid:         ns.Metadata.Uid,
			Name:        ns.Metadata.Name,
			DisplayName: ns.Metadata.DisplayName,
			Description: ns.Metadata.Description,
		},
		Spec:   &accessv1.Namespace_Spec{},
		Status: &accessv1.Namespace_Status{TotalService: total},
	}
}
