// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package access

import (
	"testing"

	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/tests/tstuser"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func catalogNames(items []*accessv1.UserCatalog) []string {
	ret := []string{}
	for _, itm := range items {
		ret = append(ret, itm.Metadata.Name)
	}
	return ret
}

func TestUserCatalogQueryMatchesResolvedServices(t *testing.T) {
	l := newLifecycleTest(t)

	usr := l.newUser(t)

	ns := l.newNamespace(t)
	l.newNamespacedService(t, "payments", ns, corev1.Service_Spec_HTTP, &metav1.Metadata{
		DisplayName: "Billing Gateway",
	})

	_, err := l.octeliumC.CoreC().CreateService(l.ctx, &corev1.Service{
		Metadata: &metav1.Metadata{
			Name:     "internal." + ns.Metadata.Name,
			IsSystem: true,
		},
		Spec:   &corev1.Service_Spec{},
		Status: &corev1.Service_Status{NamespaceRef: umetav1.GetObjectReference(ns)},
	})
	require.NoError(t, err)

	fixed := l.newCollectionCatalog(t, nil, []string{ns.Metadata.Name}, audienceOf(usr))
	dynamic := l.newCollectionCatalog(t, nil, []string{ns.Metadata.Name}, func(spec *accessv1.Catalog_Spec) {
		audienceOf(usr)(spec)
		spec.Membership = accessv1.Catalog_Spec_DYNAMIC
	})
	other := l.newCatalog(t, audienceOf(usr))
	l.newCollectionCatalog(t, nil, []string{ns.Metadata.Name}, audienceOf(l.newUser(t)))

	list := func(query string) []string {
		ret, err := l.userSrv.ListCatalog(usr.Ctx(), &accessv1.ListUserCatalogOptions{
			Query: query,
		})
		require.NoError(t, err, "%+v", err)
		return catalogNames(ret.Items)
	}

	both := sortedNames(fixed.Metadata.Name, dynamic.Metadata.Name)

	assert.Equal(t, both, list("payments"))
	assert.Equal(t, both, list(" BILLING "))
	assert.Equal(t, both, list(ns.Metadata.Name))
	assert.Equal(t, []string{other.Metadata.Name},
		list(other.Spec.ResourceCollection.Service.Services[0]))
	assert.Equal(t, []string{}, list("internal"))
	assert.Equal(t, []string{}, list(utilrand.GetRandomStringCanonical(12)))
}

func TestUserDiscoveryForSubject(t *testing.T) {
	l := newLifecycleTest(t)

	dave := l.newUser(t)
	bob := l.newUser(t)
	carol := l.newUser(t)
	alice := l.newUser(t)

	ns := l.newNamespace(t)
	own := l.newNamespacedService(t, "own", ns, corev1.Service_Spec_TCP, nil)
	forBob := l.newNamespacedService(t, "bob", ns, corev1.Service_Spec_TCP, nil)
	forCarol := l.newNamespacedService(t, "carol", ns, corev1.Service_Spec_TCP, nil)
	notDelegated := l.newNamespacedService(t, "self", ns, corev1.Service_Spec_TCP, nil)

	delegatedTo := func(usr *tstuser.User) func(spec *accessv1.Catalog_Spec) {
		return func(spec *accessv1.Catalog_Spec) {
			audienceOf(usr)(spec)
			spec.Audience.OnBehalf = &accessv1.Catalog_Spec_Audience_OnBehalf{
				Users: []string{dave.Usr.Metadata.Name},
			}
		}
	}

	catOwn := l.newCollectionCatalog(t, []string{own.Metadata.Name}, nil, audienceOf(dave))
	catBob := l.newCollectionCatalog(t, []string{forBob.Metadata.Name}, nil, delegatedTo(bob))
	catCarol := l.newCollectionCatalog(t, []string{forCarol.Metadata.Name}, nil, delegatedTo(carol))
	catNotDelegated := l.newCollectionCatalog(t, []string{notDelegated.Metadata.Name}, nil, audienceOf(bob, alice))

	type result struct {
		catalogs   []string
		services   []string
		namespaces []string
		err        error
	}

	discover := func(usr *tstuser.User, ref *metav1.ObjectReference) *result {
		catalogs, err := l.userSrv.ListCatalog(usr.Ctx(), &accessv1.ListUserCatalogOptions{SubjectRef: ref})
		if err != nil {
			_, svcErr := l.userSrv.ListService(usr.Ctx(), &accessv1.ListUserServiceOptions{SubjectRef: ref})
			require.Error(t, svcErr)
			assert.Equal(t, err.Error(), svcErr.Error())

			_, nsErr := l.userSrv.ListNamespace(usr.Ctx(), &accessv1.ListUserNamespaceOptions{SubjectRef: ref})
			require.Error(t, nsErr)
			assert.Equal(t, err.Error(), nsErr.Error())

			return &result{err: err}
		}

		services, err := l.userSrv.ListService(usr.Ctx(), &accessv1.ListUserServiceOptions{SubjectRef: ref})
		require.NoError(t, err, "%+v", err)

		namespaces, err := l.userSrv.ListNamespace(usr.Ctx(), &accessv1.ListUserNamespaceOptions{SubjectRef: ref})
		require.NoError(t, err, "%+v", err)

		return &result{
			catalogs:   catalogNames(catalogs.Items),
			services:   serviceNames(services.Items),
			namespaces: namespaceNames(namespaces.Items),
		}
	}

	for _, tc := range []struct {
		usr      *tstuser.User
		ref      *metav1.ObjectReference
		catalogs []string
		services []string
	}{
		{
			usr:      dave,
			catalogs: sortedNames(catOwn.Metadata.Name, catBob.Metadata.Name, catCarol.Metadata.Name),
			services: sortedNames(own.Metadata.Name, forBob.Metadata.Name, forCarol.Metadata.Name),
		},
		{
			usr:      dave,
			ref:      &metav1.ObjectReference{Name: dave.Usr.Metadata.Name},
			catalogs: []string{catOwn.Metadata.Name},
			services: []string{own.Metadata.Name},
		},
		{
			usr:      dave,
			ref:      &metav1.ObjectReference{Uid: dave.Usr.Metadata.Uid},
			catalogs: []string{catOwn.Metadata.Name},
			services: []string{own.Metadata.Name},
		},
		{
			usr:      dave,
			ref:      &metav1.ObjectReference{Name: bob.Usr.Metadata.Name},
			catalogs: []string{catBob.Metadata.Name},
			services: []string{forBob.Metadata.Name},
		},
		{
			usr:      dave,
			ref:      &metav1.ObjectReference{Uid: carol.Usr.Metadata.Uid},
			catalogs: []string{catCarol.Metadata.Name},
			services: []string{forCarol.Metadata.Name},
		},
		{
			usr:      dave,
			ref:      &metav1.ObjectReference{Name: alice.Usr.Metadata.Name},
			catalogs: []string{},
			services: []string{},
		},
		{
			usr:      alice,
			ref:      &metav1.ObjectReference{Name: alice.Usr.Metadata.Name},
			catalogs: []string{catNotDelegated.Metadata.Name},
			services: []string{notDelegated.Metadata.Name},
		},
	} {
		res := discover(tc.usr, tc.ref)
		require.NoError(t, res.err, "%+v", res.err)
		assert.Equal(t, tc.catalogs, res.catalogs, "%+v", tc.ref)
		assert.Equal(t, tc.services, res.services, "%+v", tc.ref)

		if len(tc.services) > 0 {
			assert.Equal(t, []string{ns.Metadata.Name}, res.namespaces)
		} else {
			assert.Equal(t, []string{}, res.namespaces)
		}
	}

	catalog, err := l.userSrv.ListCatalog(dave.Ctx(), &accessv1.ListUserCatalogOptions{
		SubjectRef: &metav1.ObjectReference{Name: bob.Usr.Metadata.Name},
	})
	require.NoError(t, err)
	require.Len(t, catalog.Items, 1)
	assert.True(t, catalog.Items[0].Viewer.CanRequestOnBehalf)

	missing := discover(dave, &metav1.ObjectReference{Name: utilrand.GetRandomStringCanonical(8)})
	assert.True(t, grpcerr.IsNotFound(missing.err), "%+v", missing.err)

	denied := discover(alice, &metav1.ObjectReference{Name: bob.Usr.Metadata.Name})
	require.True(t, grpcerr.IsPermissionDenied(denied.err), "%+v", denied.err)

	for _, ref := range []*metav1.ObjectReference{
		{Name: utilrand.GetRandomStringCanonical(8)},
		{Uid: vutils.UUIDv4()},
		{Uid: bob.Usr.Metadata.Uid},
	} {
		res := discover(alice, ref)
		require.Error(t, res.err)
		assert.Equal(t, denied.err.Error(), res.err.Error())
	}

	invalid := discover(dave, &metav1.ObjectReference{})
	assert.True(t, grpcerr.IsInvalidArg(invalid.err), "%+v", invalid.err)
}
