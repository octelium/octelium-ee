// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package access

import (
	"sort"
	"strings"
	"testing"

	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListRequestService(t *testing.T) {
	l := newLifecycleTest(t)

	requester := l.newUser(t)
	reviewer := l.newUser(t)
	outsider := l.newUser(t)

	var names []string
	for range 14 {
		names = append(names, newTestServiceName(t, l.octeliumC))
	}
	sort.Strings(names)

	catalog := l.newCollectionCatalog(t, names, nil, audienceOf(requester))

	step := userReviewerStep("lead", reviewer)
	l.newPolicy(t, &accessv1.Policy_Spec_Rule{
		Name:      "review",
		Effect:    accessv1.Policy_Spec_Rule_REVIEW,
		Condition: catalogCondition(catalog),
		Action:    reviewAction(step),
	})

	req, err := l.userSrv.CreateRequest(requester.Ctx(), &accessv1.Request{
		Metadata: &metav1.Metadata{},
		Spec:     catalogRequestSpec(umetav1.GetObjectReference(catalog)),
	})
	require.NoError(t, err)
	req = l.setPendingReview(t, req, step)

	_, err = l.userSrv.GetCatalog(reviewer.Ctx(), &metav1.GetOptions{Uid: catalog.Metadata.Uid})
	assert.True(t, grpcerr.IsNotFound(err), "%+v", err)

	reqRef := &metav1.ObjectReference{Name: req.Metadata.Name}

	userList, err := l.userSrv.ListRequestService(requester.Ctx(), &accessv1.ListRequestServiceOptions{
		RequestRef: reqRef,
	})
	require.NoError(t, err, "%+v", err)
	assert.Equal(t, "ServiceList", userList.Kind)
	assert.Equal(t, names, serviceNames(userList.Items))
	assert.Equal(t, uint32(len(names)), userList.ListResponseMeta.TotalCount)

	reviewerList, err := l.reviewerSrv.ListRequestService(reviewer.Ctx(), &accessv1.ListRequestServiceOptions{
		RequestRef: reqRef,
	})
	require.NoError(t, err, "%+v", err)
	assert.True(t, pbutils.IsEqual(userList, reviewerList))

	svc, err := l.octeliumC.CoreC().GetService(l.ctx, &rmetav1.GetOptions{Name: names[3]})
	require.NoError(t, err)
	assert.True(t, pbutils.IsEqual(toUserService(svc), reviewerList.Items[3]))

	page, err := l.reviewerSrv.ListRequestService(reviewer.Ctx(), &accessv1.ListRequestServiceOptions{
		RequestRef: &metav1.ObjectReference{Uid: req.Metadata.Uid},
		Common:     &metav1.CommonListOptions{Page: 1, ItemsPerPage: 10},
	})
	require.NoError(t, err)
	assert.Equal(t, names[10:], serviceNames(page.Items))
	assert.False(t, page.ListResponseMeta.HasMore)

	queried, err := l.reviewerSrv.ListRequestService(reviewer.Ctx(), &accessv1.ListRequestServiceOptions{
		RequestRef: reqRef,
		Query:      strings.ToUpper(names[5]),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{names[5]}, serviceNames(queried.Items))

	_, err = l.octeliumC.CoreC().DeleteService(l.ctx, &rmetav1.DeleteOptions{Name: names[0]})
	require.NoError(t, err)

	userList, err = l.userSrv.ListRequestService(requester.Ctx(), &accessv1.ListRequestServiceOptions{
		RequestRef: reqRef,
	})
	require.NoError(t, err)
	assert.Equal(t, names[1:], serviceNames(userList.Items))

	_, userGetErr := l.userSrv.GetRequest(outsider.Ctx(), &metav1.GetOptions{Name: req.Metadata.Name})
	require.True(t, grpcerr.IsPermissionDenied(userGetErr), "%+v", userGetErr)

	_, reviewerGetErr := l.reviewerSrv.GetRequest(outsider.Ctx(), &metav1.GetOptions{Name: req.Metadata.Name})
	require.True(t, grpcerr.IsPermissionDenied(reviewerGetErr), "%+v", reviewerGetErr)

	_, err = l.userSrv.ListRequestService(outsider.Ctx(), &accessv1.ListRequestServiceOptions{RequestRef: reqRef})
	assert.Equal(t, userGetErr.Error(), err.Error())

	_, err = l.userSrv.ListRequestService(reviewer.Ctx(), &accessv1.ListRequestServiceOptions{RequestRef: reqRef})
	assert.Equal(t, userGetErr.Error(), err.Error())

	_, err = l.reviewerSrv.ListRequestService(outsider.Ctx(), &accessv1.ListRequestServiceOptions{RequestRef: reqRef})
	assert.Equal(t, reviewerGetErr.Error(), err.Error())

	missing := &metav1.ObjectReference{Name: utilrand.GetRandomStringCanonical(8)}

	_, userGetErr = l.userSrv.GetRequest(requester.Ctx(), &metav1.GetOptions{Name: missing.Name})
	require.True(t, grpcerr.IsNotFound(userGetErr), "%+v", userGetErr)

	_, err = l.userSrv.ListRequestService(requester.Ctx(), &accessv1.ListRequestServiceOptions{RequestRef: missing})
	assert.Equal(t, userGetErr.Error(), err.Error())

	_, err = l.reviewerSrv.ListRequestService(reviewer.Ctx(), &accessv1.ListRequestServiceOptions{RequestRef: missing})
	assert.Equal(t, userGetErr.Error(), err.Error())

	_, err = l.userSrv.ListRequestService(requester.Ctx(), &accessv1.ListRequestServiceOptions{})
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)

	_, err = l.reviewerSrv.ListRequestService(reviewer.Ctx(), &accessv1.ListRequestServiceOptions{
		RequestRef: &metav1.ObjectReference{},
	})
	assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
}

func TestListRequestServiceFollowsTheMembership(t *testing.T) {
	l := newLifecycleTest(t)

	requester := l.newUser(t)

	ns := l.newNamespace(t)
	before := l.newNamespacedService(t, "before", ns, corev1.Service_Spec_TCP, nil)

	membershipCatalog := func(membership accessv1.Catalog_Spec_Membership) *accessv1.Request {
		catalog := l.newCollectionCatalog(t, nil, []string{ns.Metadata.Name}, func(spec *accessv1.Catalog_Spec) {
			spec.Membership = membership
		})

		req, err := l.userSrv.CreateRequest(requester.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{},
			Spec:     catalogRequestSpec(umetav1.GetObjectReference(catalog)),
		})
		require.NoError(t, err)
		return l.setApproved(t, req)
	}

	dynamic := membershipCatalog(accessv1.Catalog_Spec_DYNAMIC)
	fixed := membershipCatalog(accessv1.Catalog_Spec_FIXED)

	after := l.newNamespacedService(t, "after", ns, corev1.Service_Spec_TCP, nil)

	_, err := l.octeliumC.CoreC().CreateService(l.ctx, &corev1.Service{
		Metadata: &metav1.Metadata{
			Name:     "internal." + ns.Metadata.Name,
			IsSystem: true,
		},
		Spec:   &corev1.Service_Spec{},
		Status: &corev1.Service_Status{NamespaceRef: umetav1.GetObjectReference(ns)},
	})
	require.NoError(t, err)

	list := func(req *accessv1.Request) []string {
		ret, err := l.userSrv.ListRequestService(requester.Ctx(), &accessv1.ListRequestServiceOptions{
			RequestRef: umetav1.GetObjectReference(req),
		})
		require.NoError(t, err, "%+v", err)
		return serviceNames(ret.Items)
	}

	assert.Equal(t, []string{after.Metadata.Name, before.Metadata.Name}, list(dynamic))
	assert.Equal(t, []string{before.Metadata.Name}, list(fixed))

	for _, tc := range []struct {
		svc   *corev1.Service
		count uint32
	}{{before, 2}, {after, 1}} {
		got, err := l.userSrv.GetService(requester.Ctx(), &accessv1.GetDiscoveryOptions{Uid: tc.svc.Metadata.Uid})
		require.NoError(t, err)
		assert.Equal(t, tc.count, got.Status.Viewer.TotalActiveRequest)
	}
	for _, req := range []*accessv1.Request{dynamic, fixed} {
		preview, err := l.userSrv.PreviewRequest(requester.Ctx(), &accessv1.Request{Spec: catalogRequestSpec(req.Spec.Resource.GetCatalog().CatalogRef)})
		require.NoError(t, err)
		require.Len(t, preview.ExistingRequests, 1)
		assert.Equal(t, req == dynamic, preview.ExistingRequests[0].CoversRequestedScope)
	}
}
