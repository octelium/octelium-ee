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
	"testing"

	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/userv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/tests/tstuser"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (l *lifecycleTest) newNamespace(t *testing.T) *corev1.Namespace {
	ns, err := l.adminSrv.CreateNamespace(l.ctx, &corev1.Namespace{
		Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
		Spec:     &corev1.Namespace_Spec{},
	})
	require.NoError(t, err)
	return ns
}

func (l *lifecycleTest) newNamespacedService(t *testing.T, name string, ns *corev1.Namespace,
	mode corev1.Service_Spec_Mode, md *metav1.Metadata) *corev1.Service {
	if md == nil {
		md = &metav1.Metadata{}
	}
	md.Name = name + "." + ns.Metadata.Name

	svc, err := l.adminSrv.CreateService(l.ctx, &corev1.Service{
		Metadata: md,
		Spec: &corev1.Service_Spec{
			Mode: mode,
			Config: &corev1.Service_Spec_Config{
				Upstream: &corev1.Service_Spec_Config_Upstream{
					Type: &corev1.Service_Spec_Config_Upstream_Url{
						Url: "tcp://10.0.0.1:8080",
					},
				},
			},
		},
	})
	require.NoError(t, err, "%+v", err)
	return svc
}

func (l *lifecycleTest) newCollectionCatalog(t *testing.T, services, namespaces []string,
	fn func(spec *accessv1.Catalog_Spec)) *accessv1.Catalog {
	return l.newCatalog(t, func(spec *accessv1.Catalog_Spec) {
		spec.ResourceCollection.Service = &accessv1.Catalog_Spec_ResourceCollection_Service{
			Services:   services,
			Namespaces: namespaces,
		}
		if fn != nil {
			fn(spec)
		}
	})
}

func audienceOf(users ...*tstuser.User) func(spec *accessv1.Catalog_Spec) {
	return func(spec *accessv1.Catalog_Spec) {
		spec.Audience = &accessv1.Catalog_Spec_Audience{}
		for _, usr := range users {
			spec.Audience.Users = append(spec.Audience.Users, usr.Usr.Metadata.Name)
		}
	}
}

func serviceNames(items []*userv1.Service) []string {
	ret := []string{}
	for _, itm := range items {
		ret = append(ret, itm.Metadata.Name)
	}
	return ret
}

func namespaceNames(items []*userv1.Namespace) []string {
	ret := []string{}
	for _, itm := range items {
		ret = append(ret, itm.Metadata.Name)
	}
	return ret
}

func sortedNames(names ...string) []string {
	sort.Strings(names)
	return names
}

func TestUserServiceDiscovery(t *testing.T) {
	l := newLifecycleTest(t)

	alice := l.newUser(t)
	bob := l.newUser(t)
	dave := l.newUser(t)
	carol := l.newUser(t)

	nsA := l.newNamespace(t)
	nsB := l.newNamespace(t)
	nsShared := l.newNamespace(t)
	nsEmpty := l.newNamespace(t)

	app1 := l.newNamespacedService(t, "app1", nsA, corev1.Service_Spec_HTTP, nil)
	app2 := l.newNamespacedService(t, "app2", nsA, corev1.Service_Spec_TCP, &metav1.Metadata{
		DisplayName: "Second App",
	})
	app3 := l.newNamespacedService(t, "app3", nsB, corev1.Service_Spec_TCP, nil)
	db := l.newNamespacedService(t, "db", nsShared, corev1.Service_Spec_TCP, nil)
	cache := l.newNamespacedService(t, "cache", nsShared, corev1.Service_Spec_TCP, nil)

	nsSys, err := l.octeliumC.CoreC().CreateNamespace(l.ctx, &corev1.Namespace{
		Metadata: &metav1.Metadata{
			Name:         utilrand.GetRandomStringCanonical(8),
			IsSystem:     true,
			IsUserHidden: true,
		},
		Spec:   &corev1.Namespace_Spec{},
		Status: &corev1.Namespace_Status{},
	})
	require.NoError(t, err)

	sysSvc, err := l.octeliumC.CoreC().CreateService(l.ctx, &corev1.Service{
		Metadata: &metav1.Metadata{
			Name:         "api." + nsSys.Metadata.Name,
			IsSystem:     true,
			IsUserHidden: true,
		},
		Spec:   &corev1.Service_Spec{Mode: corev1.Service_Spec_GRPC},
		Status: &corev1.Service_Status{NamespaceRef: umetav1.GetObjectReference(nsSys)},
	})
	require.NoError(t, err)

	dynamic := func(spec *accessv1.Catalog_Spec) {
		spec.Membership = accessv1.Catalog_Spec_DYNAMIC
	}

	l.newCollectionCatalog(t, nil, []string{nsA.Metadata.Name}, func(spec *accessv1.Catalog_Spec) {
		audienceOf(alice)(spec)
		dynamic(spec)
	})
	l.newCollectionCatalog(t, nil, []string{nsEmpty.Metadata.Name}, func(spec *accessv1.Catalog_Spec) {
		audienceOf(alice)(spec)
		dynamic(spec)
	})
	l.newCollectionCatalog(t, nil, []string{nsSys.Metadata.Name}, func(spec *accessv1.Catalog_Spec) {
		audienceOf(alice)(spec)
		dynamic(spec)
	})
	l.newCollectionCatalog(t, []string{sysSvc.Metadata.Name}, nil, audienceOf(alice))
	l.newCollectionCatalog(t, nil, []string{nsB.Metadata.Name}, audienceOf(bob))
	l.newCollectionCatalog(t, []string{db.Metadata.Name}, nil, audienceOf(alice, bob))
	l.newCollectionCatalog(t, []string{db.Metadata.Name}, nil, audienceOf(alice))
	l.newCollectionCatalog(t, []string{sysSvc.Metadata.Name}, nil, func(spec *accessv1.Catalog_Spec) {
		audienceOf(bob)(spec)
		spec.AllowSystemResources = true
	})
	l.newCollectionCatalog(t, []string{app3.Metadata.Name}, nil, func(spec *accessv1.Catalog_Spec) {
		spec.Audience = &accessv1.Catalog_Spec_Audience{
			Users:    []string{"someone-else"},
			OnBehalf: &accessv1.Catalog_Spec_Audience_OnBehalf{Users: []string{dave.Usr.Metadata.Name}},
		}
	})
	l.newCollectionCatalog(t, []string{cache.Metadata.Name}, nil, func(spec *accessv1.Catalog_Spec) {
		spec.IsDisabled = true
	})

	listService := func(usr *tstuser.User, req *accessv1.ListUserServiceOptions) *userv1.ServiceList {
		ret, err := l.userSrv.ListService(usr.Ctx(), req)
		require.NoError(t, err, "%+v", err)
		assert.Equal(t, "user/v1", ret.ApiVersion)
		assert.Equal(t, "ServiceList", ret.Kind)
		return ret
	}

	listNamespace := func(usr *tstuser.User, req *accessv1.ListUserNamespaceOptions) *userv1.NamespaceList {
		ret, err := l.userSrv.ListNamespace(usr.Ctx(), req)
		require.NoError(t, err, "%+v", err)
		assert.Equal(t, "user/v1", ret.ApiVersion)
		assert.Equal(t, "NamespaceList", ret.Kind)
		return ret
	}

	for _, tc := range []struct {
		usr        *tstuser.User
		services   []string
		namespaces []string
	}{
		{
			usr:        alice,
			services:   sortedNames(app1.Metadata.Name, app2.Metadata.Name, db.Metadata.Name),
			namespaces: sortedNames(nsA.Metadata.Name, nsEmpty.Metadata.Name, nsShared.Metadata.Name),
		},
		{
			usr:        bob,
			services:   sortedNames(app3.Metadata.Name, db.Metadata.Name, sysSvc.Metadata.Name),
			namespaces: sortedNames(nsB.Metadata.Name, nsShared.Metadata.Name, nsSys.Metadata.Name),
		},
		{
			usr:        dave,
			services:   []string{app3.Metadata.Name},
			namespaces: []string{nsB.Metadata.Name},
		},
		{
			usr:        carol,
			services:   []string{},
			namespaces: []string{},
		},
	} {
		svcList := listService(tc.usr, &accessv1.ListUserServiceOptions{})
		assert.Equal(t, tc.services, serviceNames(svcList.Items))
		assert.Equal(t, uint32(len(tc.services)), svcList.ListResponseMeta.TotalCount)

		nsList := listNamespace(tc.usr, &accessv1.ListUserNamespaceOptions{})
		assert.Equal(t, tc.namespaces, namespaceNames(nsList.Items))
		assert.Equal(t, uint32(len(tc.namespaces)), nsList.ListResponseMeta.TotalCount)

		for _, name := range tc.services {
			itm, err := l.userSrv.GetService(tc.usr.Ctx(), &metav1.GetOptions{Name: name})
			require.NoError(t, err, "%+v", err)
			assert.Equal(t, name, itm.Metadata.Name)
		}

		for _, name := range tc.namespaces {
			itm, err := l.userSrv.GetNamespace(tc.usr.Ctx(), &metav1.GetOptions{Name: name})
			require.NoError(t, err, "%+v", err)
			assert.Equal(t, name, itm.Metadata.Name)
		}
	}

	_, missingSvcErr := l.userSrv.GetService(alice.Ctx(), &metav1.GetOptions{
		Name: "missing." + nsA.Metadata.Name,
	})
	require.True(t, grpcerr.IsNotFound(missingSvcErr), "%+v", missingSvcErr)

	for _, req := range []*metav1.GetOptions{
		{Uid: vutils.UUIDv4()},
		{Name: cache.Metadata.Name},
		{Uid: cache.Metadata.Uid},
		{Name: app3.Metadata.Name},
		{Uid: sysSvc.Metadata.Uid},
	} {
		_, err := l.userSrv.GetService(alice.Ctx(), req)
		assert.Equal(t, missingSvcErr.Error(), err.Error())
	}

	itm, err := l.userSrv.GetService(alice.Ctx(), &metav1.GetOptions{Uid: app2.Metadata.Uid})
	require.NoError(t, err)
	assert.Equal(t, app2.Metadata.Name, itm.Metadata.Name)
	assert.Equal(t, "Second App", itm.Metadata.DisplayName)

	_, missingNsErr := l.userSrv.GetNamespace(alice.Ctx(), &metav1.GetOptions{
		Name: utilrand.GetRandomStringCanonical(8),
	})
	require.True(t, grpcerr.IsNotFound(missingNsErr), "%+v", missingNsErr)

	for _, req := range []*metav1.GetOptions{
		{Uid: vutils.UUIDv4()},
		{Name: nsB.Metadata.Name},
		{Uid: nsB.Metadata.Uid},
		{Name: nsSys.Metadata.Name},
	} {
		_, err := l.userSrv.GetNamespace(alice.Ctx(), req)
		assert.Equal(t, missingNsErr.Error(), err.Error())
	}

	nsItm, err := l.userSrv.GetNamespace(alice.Ctx(), &metav1.GetOptions{Uid: nsShared.Metadata.Uid})
	require.NoError(t, err)
	assert.Equal(t, nsShared.Metadata.Name, nsItm.Metadata.Name)

	_, err = l.userSrv.GetNamespace(carol.Ctx(), &metav1.GetOptions{Name: nsA.Metadata.Name})
	assert.Equal(t, missingNsErr.Error(), err.Error())

	assert.Equal(t, []string{app1.Metadata.Name, app2.Metadata.Name},
		serviceNames(listService(alice, &accessv1.ListUserServiceOptions{
			NamespaceRef: &metav1.ObjectReference{Name: nsA.Metadata.Name},
		}).Items))
	assert.Equal(t, []string{db.Metadata.Name},
		serviceNames(listService(alice, &accessv1.ListUserServiceOptions{
			NamespaceRef: &metav1.ObjectReference{Uid: nsShared.Metadata.Uid},
		}).Items))
	assert.Equal(t, []string{},
		serviceNames(listService(alice, &accessv1.ListUserServiceOptions{
			NamespaceRef: &metav1.ObjectReference{Name: nsB.Metadata.Name},
		}).Items))
	assert.Equal(t, []string{app1.Metadata.Name},
		serviceNames(listService(alice, &accessv1.ListUserServiceOptions{
			Type: userv1.Service_Spec_HTTP,
		}).Items))
	assert.Equal(t, []string{app2.Metadata.Name},
		serviceNames(listService(alice, &accessv1.ListUserServiceOptions{
			Query: " second ",
		}).Items))
	assert.Equal(t, []string{app1.Metadata.Name},
		serviceNames(listService(alice, &accessv1.ListUserServiceOptions{
			Query: strings.ToUpper(app1.Metadata.Name),
		}).Items))
	assert.Equal(t, []string{nsEmpty.Metadata.Name},
		namespaceNames(listNamespace(alice, &accessv1.ListUserNamespaceOptions{
			Query: strings.ToUpper(nsEmpty.Metadata.Name),
		}).Items))

	_, err = l.userSrv.ListService(alice.Ctx(), &accessv1.ListUserServiceOptions{
		NamespaceRef: &metav1.ObjectReference{},
	})
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)

	all := serviceNames(listService(alice, &accessv1.ListUserServiceOptions{}).Items)
	for page, want := range [][]string{all[:2], all[2:], {}} {
		res := listService(alice, &accessv1.ListUserServiceOptions{
			Common: &metav1.CommonListOptions{Page: uint32(page), ItemsPerPage: 2},
		})
		assert.Equal(t, want, serviceNames(res.Items))
		assert.Equal(t, uint32(3), res.ListResponseMeta.TotalCount)
		assert.Equal(t, page == 0, res.ListResponseMeta.HasMore)
	}
}

func TestUserServiceMatchesUserAPI(t *testing.T) {
	l := newLifecycleTest(t)

	usr := l.newUser(t)
	ns := l.newNamespace(t)

	svc := l.newNamespacedService(t, "app", ns, corev1.Service_Spec_HTTP, &metav1.Metadata{
		DisplayName: "App",
		Description: "The app",
		Labels:      map[string]string{"team": "payments"},
		Annotations: map[string]string{"internal/owner": "payments-oncall"},
	})

	catalog := l.newCollectionCatalog(t, nil, []string{ns.Metadata.Name}, audienceOf(usr))

	stored, err := l.octeliumC.CoreC().GetService(l.ctx, &rmetav1.GetOptions{Uid: svc.Metadata.Uid})
	require.NoError(t, err)
	require.NotEmpty(t, stored.Metadata.Annotations)
	require.NotEmpty(t, stored.Metadata.Labels)

	expected, err := l.usrSrv.GetService(usr.Ctx(), &metav1.GetOptions{Name: svc.Metadata.Name})
	require.NoError(t, err)
	require.NotEmpty(t, expected.Status.PrimaryHostname)

	assertSame := func(itm *userv1.Service) {
		assert.Equal(t, "user/v1", itm.ApiVersion)
		assert.Equal(t, "Service", itm.Kind)
		assert.True(t, pbutils.IsEqual(expected.Metadata, itm.Metadata), "%v", itm.Metadata)
		assert.True(t, pbutils.IsEqual(expected.Spec, itm.Spec), "%v", itm.Spec)
		assert.True(t, pbutils.IsEqual(expected.Status, itm.Status), "%v", itm.Status)
		assert.Empty(t, itm.Metadata.Annotations)
		assert.Empty(t, itm.Metadata.Labels)
		assert.Empty(t, itm.Metadata.SystemLabels)
		assert.Nil(t, itm.Metadata.ActorRef)
	}

	catalogServices, err := l.userSrv.ListCatalogService(usr.Ctx(), &accessv1.ListUserCatalogServiceOptions{
		CatalogRef: umetav1.GetObjectReference(catalog),
	})
	require.NoError(t, err)
	require.Len(t, catalogServices.Items, 1)
	assertSame(catalogServices.Items[0])

	services, err := l.userSrv.ListService(usr.Ctx(), &accessv1.ListUserServiceOptions{})
	require.NoError(t, err)
	require.Len(t, services.Items, 1)
	assertSame(services.Items[0])

	itm, err := l.userSrv.GetService(usr.Ctx(), &metav1.GetOptions{Name: svc.Metadata.Name})
	require.NoError(t, err)
	assertSame(itm)

	namespaces, err := l.userSrv.ListNamespace(usr.Ctx(), &accessv1.ListUserNamespaceOptions{})
	require.NoError(t, err)
	require.Len(t, namespaces.Items, 1)

	expectedNs, err := l.usrSrv.ListNamespace(usr.Ctx(), &userv1.ListNamespaceOptions{})
	require.NoError(t, err)

	found := false
	for _, nsItm := range expectedNs.Items {
		if nsItm.Metadata.Uid == ns.Metadata.Uid {
			found = true
			assert.True(t, pbutils.IsEqual(nsItm.Metadata, namespaces.Items[0].Metadata))
		}
	}
	assert.True(t, found)
}

func TestUserServiceLookupFailure(t *testing.T) {
	srv := &ServerUser{octeliumC: &policyValidationClient{
		coreC: &policyValidationCoreClient{err: status.Error(codes.Unavailable, "store unavailable")},
	}}
	ctx := context.WithValue(t.Context(), "octelium-user-ctx", &userctx.UserCtx{
		User: &corev1.User{
			Metadata: &metav1.Metadata{Name: "requester", Uid: vutils.UUIDv4()},
			Spec:     &corev1.User_Spec{},
		},
	})

	_, err := srv.GetService(ctx, &metav1.GetOptions{Name: "svc.default"})
	assert.True(t, grpcerr.IsInternal(err), "%+v", err)
}
