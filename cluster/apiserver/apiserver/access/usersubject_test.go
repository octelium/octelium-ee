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
	"testing"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium/apis/cluster/caccessv1"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/raccessv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/admin"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/user"
	"github.com/octelium/octelium/cluster/common/tests/tstuser"
	"github.com/octelium/octelium/cluster/common/userctx"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestUserSubjectUser(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	assert.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	adminSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  tst.C.OcteliumC,
		IsEmbedded: true,
	})
	assert.Nil(t, err)
	usrSrv := user.NewServer(tst.C.OcteliumC)

	srv, err := NewServerUser(ctx, tst.C.OcteliumC)
	assert.Nil(t, err, "%+v", err)

	usr, err := tstuser.NewUser(tst.C.OcteliumC, adminSrv, usrSrv, nil)
	assert.Nil(t, err)

	subject, err := tstuser.NewUser(tst.C.OcteliumC, adminSrv, usrSrv, nil)
	assert.Nil(t, err)

	subject.Usr.Metadata.DisplayName = utilrand.GetRandomString(12)
	subject.Usr.Metadata.PicURL = "https://example.com/pic.png"
	subject.Usr.Spec.Type = corev1.User_Spec_HUMAN
	subject.Usr.Spec.Email = utilrand.GetRandomStringCanonical(8) + "@example.com"
	subject.Usr, err = tst.C.OcteliumC.CoreC().UpdateUser(ctx, subject.Usr)
	assert.Nil(t, err, "%+v", err)

	{
		_, err := srv.GetSubjectUser(usr.Ctx(), &accessv1.GetSubjectUserRequest{
			UserRef: umetav1.GetObjectReference(subject.Usr),
		})
		assert.True(t, grpcerr.IsUnauthorized(err), "%+v", err)

		_, err = srv.ListSubjectUser(usr.Ctx(), &accessv1.ListSubjectUserOptions{
			Query: subject.Usr.Metadata.Name,
		})
		assert.True(t, grpcerr.IsUnauthorized(err), "%+v", err)

		self, err := srv.GetSubjectUser(usr.Ctx(), &accessv1.GetSubjectUserRequest{
			UserRef: umetav1.GetObjectReference(usr.Usr),
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, usr.Usr.Metadata.Uid, self.UserRef.Uid)
	}

	_, err = NewServerMain(tst.C.OcteliumC).CreateCatalog(ctx, &accessv1.Catalog{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &accessv1.Catalog_Spec{
			ResourceCollection: &accessv1.Catalog_Spec_ResourceCollection{
				Service: &accessv1.Catalog_Spec_ResourceCollection_Service{
					Services: []string{newTestServiceName(t, tst.C.OcteliumC)},
				},
			},
			AccessLevels: []*accessv1.Catalog_Spec_AccessLevel{testFullLevel("full")},
			Audience: &accessv1.Catalog_Spec_Audience{
				OnBehalf: &accessv1.Catalog_Spec_Audience_OnBehalf{
					Users: []string{usr.Usr.Metadata.Name},
				},
			},
		},
	})
	assert.Nil(t, err, "%+v", err)

	{
		item, err := srv.GetSubjectUser(usr.Ctx(), &accessv1.GetSubjectUserRequest{
			UserRef: umetav1.GetObjectReference(subject.Usr),
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, subject.Usr.Metadata.Uid, item.UserRef.Uid)
		assert.Equal(t, subject.Usr.Metadata.Name, item.UserRef.Name)
		assert.Equal(t, subject.Usr.Metadata.DisplayName, item.DisplayName)
		assert.Equal(t, subject.Usr.Metadata.PicURL, item.PicURL)
		assert.Equal(t, subject.Usr.Spec.Email, item.Email)
		assert.Equal(t, corev1.User_Spec_HUMAN, item.Type)
	}

	{
		_, err := srv.GetSubjectUser(usr.Ctx(), &accessv1.GetSubjectUserRequest{})
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	{
		_, err := srv.GetSubjectUser(usr.Ctx(), &accessv1.GetSubjectUserRequest{
			UserRef: &metav1.ObjectReference{
				Name: utilrand.GetRandomStringCanonical(8),
			},
		})
		assert.True(t, grpcerr.IsNotFound(err), "%+v", err)
	}

	{
		hidden, err := tstuser.NewUser(tst.C.OcteliumC, adminSrv, usrSrv, nil)
		assert.Nil(t, err)

		hidden.Usr.Metadata.IsSystemHidden = true
		hidden.Usr, err = tst.C.OcteliumC.CoreC().UpdateUser(ctx, hidden.Usr)
		assert.Nil(t, err, "%+v", err)

		_, err = srv.GetSubjectUser(usr.Ctx(), &accessv1.GetSubjectUserRequest{
			UserRef: umetav1.GetObjectReference(hidden.Usr),
		})
		assert.True(t, grpcerr.IsNotFound(err), "%+v", err)
	}

	for _, query := range []string{"", " ", "a", " a "} {
		_, err := srv.ListSubjectUser(usr.Ctx(), &accessv1.ListSubjectUserOptions{
			Query: query,
		})
		assert.True(t, grpcerr.IsInvalidArg(err), "query %q: %+v", query, err)
	}
}

func TestUserCreateRequestForSubject(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	assert.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})

	adminSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  tst.C.OcteliumC,
		IsEmbedded: true,
	})
	assert.Nil(t, err)
	usrSrv := user.NewServer(tst.C.OcteliumC)

	srv, err := NewServerUser(ctx, tst.C.OcteliumC)
	assert.Nil(t, err, "%+v", err)

	usr, err := tstuser.NewUser(tst.C.OcteliumC, adminSrv, usrSrv, nil)
	assert.Nil(t, err)

	subject, err := tstuser.NewUser(tst.C.OcteliumC, adminSrv, usrSrv, nil)
	assert.Nil(t, err)

	mainSrv := NewServerMain(tst.C.OcteliumC)

	cat, err := mainSrv.CreateCatalog(ctx, &accessv1.Catalog{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &accessv1.Catalog_Spec{
			ResourceCollection: &accessv1.Catalog_Spec_ResourceCollection{
				Service: &accessv1.Catalog_Spec_ResourceCollection_Service{
					Services: []string{newTestServiceName(t, tst.C.OcteliumC)},
				},
			},
			AccessLevels: []*accessv1.Catalog_Spec_AccessLevel{testFullLevel("full")},
			Audience: &accessv1.Catalog_Spec_Audience{
				OnBehalf: &accessv1.Catalog_Spec_Audience_OnBehalf{
					Users: []string{usr.Usr.Metadata.Name},
				},
			},
		},
	})
	assert.Nil(t, err, "%+v", err)

	selfOnly, err := mainSrv.CreateCatalog(ctx, &accessv1.Catalog{
		Metadata: &metav1.Metadata{
			Name: utilrand.GetRandomStringCanonical(8),
		},
		Spec: &accessv1.Catalog_Spec{
			ResourceCollection: &accessv1.Catalog_Spec_ResourceCollection{
				Service: &accessv1.Catalog_Spec_ResourceCollection_Service{
					Services: []string{newTestServiceName(t, tst.C.OcteliumC)},
				},
			},
			AccessLevels: []*accessv1.Catalog_Spec_AccessLevel{testFullLevel("full")},
		},
	})
	assert.Nil(t, err, "%+v", err)

	newSpec := func(subjectRef *metav1.ObjectReference) *accessv1.Request_Spec {
		ret := &accessv1.Request_Spec{
			Urgency: accessv1.Request_Spec_NORMAL,
			Resource: &accessv1.Request_Spec_Resource{
				Type: &accessv1.Request_Spec_Resource_Catalog_{
					Catalog: &accessv1.Request_Spec_Resource_Catalog{
						CatalogRef: umetav1.GetObjectReference(cat),
					},
				},
			},
			Justification: utilrand.GetRandomString(20),
		}

		if subjectRef != nil {
			ret.Subject = &accessv1.Request_Spec_Subject{
				Type: &accessv1.Request_Spec_Subject_UserRef{
					UserRef: subjectRef,
				},
			}
		}

		return ret
	}

	{
		req, err := srv.CreateRequest(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: newSpec(umetav1.GetObjectReference(subject.Usr)),
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, usr.Usr.Metadata.Uid, req.Spec.Subject.GetUserRef().Uid)
		assert.Equal(t, usr.Usr.Metadata.Uid, req.Status.UserRef.Uid)
	}

	{
		req, err := srv.CreateRequest(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: newSpec(nil),
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, usr.Usr.Metadata.Uid, req.Spec.Subject.GetUserRef().Uid)
	}

	{
		req, err := srv.CreateRequestForSubject(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: newSpec(umetav1.GetObjectReference(subject.Usr)),
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, subject.Usr.Metadata.Uid, req.Spec.Subject.GetUserRef().Uid)
		assert.Equal(t, usr.Usr.Metadata.Uid, req.Status.UserRef.Uid)
	}

	{
		_, err := srv.CreateRequestForSubject(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: newSpec(nil),
		})
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	{
		_, err := srv.CreateRequestForSubject(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: newSpec(&metav1.ObjectReference{
				Name: utilrand.GetRandomStringCanonical(8),
			}),
		})
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	{
		spec := newSpec(&metav1.ObjectReference{Name: subject.Usr.Metadata.Name})
		spec.Resource.GetCatalog().CatalogRef = &metav1.ObjectReference{Name: selfOnly.Metadata.Name}

		_, err := srv.CreateRequestForSubject(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: spec,
		})
		assert.ErrorContains(t, err, "on behalf of others")
	}

	{
		spec := newSpec(&metav1.ObjectReference{Name: subject.Usr.Metadata.Name})
		spec.Resource.GetCatalog().CatalogRef = &metav1.ObjectReference{Name: cat.Metadata.Name}

		req, err := srv.CreateRequestForSubject(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{
				Name: utilrand.GetRandomStringCanonical(8),
			},
			Spec: spec,
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, subject.Usr.Metadata.Uid, req.Spec.Subject.GetUserRef().Uid)
		assert.Equal(t, cat.Metadata.Uid, req.Spec.Resource.GetCatalog().CatalogRef.Uid)
		assert.Equal(t, subject.Usr.Metadata.Uid, req.Status.SubjectInfo.UserRef.Uid)
		assert.Nil(t, req.Status.Rule)

		forSubject, err := srv.GetRequest(subject.Ctx(), &metav1.GetOptions{Uid: req.Metadata.Uid})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, req.Metadata.Uid, forSubject.Metadata.Uid)

		list, err := srv.ListRequest(subject.Ctx(), &accessv1.ListUserRequestOptions{
			Relation: accessv1.ListUserRequestOptions_FOR_ME,
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, 2, len(list.Items))

		list, err = srv.ListRequest(subject.Ctx(), &accessv1.ListUserRequestOptions{
			Relation: accessv1.ListUserRequestOptions_CREATED_BY_ME,
		})
		assert.Nil(t, err, "%+v", err)
		assert.Equal(t, 0, len(list.Items))
	}
}

type onBehalfClient struct {
	octeliumc.ClientInterface
	accessC *onBehalfAccessClient
}

func (c *onBehalfClient) AccessC() raccessv1.ResourceServiceClient {
	return c.accessC
}

type onBehalfAccessClient struct {
	raccessv1.ResourceServiceClient
	users []string
}

func (c *onBehalfAccessClient) ListCatalog(ctx context.Context, req *rmetav1.ListOptions, opts ...grpc.CallOption) (*accessv1.CatalogList, error) {
	return &accessv1.CatalogList{
		Items: []*accessv1.Catalog{
			{
				Metadata: &metav1.Metadata{Name: "catalog"},
				Spec: &accessv1.Catalog_Spec{
					Audience: &accessv1.Catalog_Spec_Audience{
						OnBehalf: &accessv1.Catalog_Spec_Audience_OnBehalf{Users: c.users},
					},
				},
			},
		},
	}, nil
}

type subjectLookupClient struct {
	caccessv1.InternalServiceClient
	list func(context.Context, *caccessv1.ListSubjectUserRequest) (*corev1.UserList, error)
}

func (c *subjectLookupClient) ListSubjectUser(ctx context.Context, req *caccessv1.ListSubjectUserRequest, opts ...grpc.CallOption) (*corev1.UserList, error) {
	return c.list(ctx, req)
}

func TestListSubjectUserPagination(t *testing.T) {
	oldMode := ldflags.TestMode
	ldflags.TestMode = "true"
	t.Cleanup(func() { ldflags.TestMode = oldMode })
	ctx := context.WithValue(t.Context(), "octelium-user-ctx", &userctx.UserCtx{
		User: &corev1.User{Metadata: &metav1.Metadata{Name: "requester"}, Spec: &corev1.User_Spec{}},
	})
	octeliumC := &onBehalfClient{accessC: &onBehalfAccessClient{users: []string{"requester"}}}
	for _, tt := range []struct {
		name   string
		common *metav1.CommonListOptions
		limit  uint32
		page   uint32
	}{
		{name: "Default", limit: 50},
		{name: "Zero", common: &metav1.CommonListOptions{}, limit: 50},
		{name: "One", common: &metav1.CommonListOptions{ItemsPerPage: 1}, limit: 1},
		{name: "Maximum", common: &metav1.CommonListOptions{ItemsPerPage: 50}, limit: 50},
		{name: "Clamped", common: &metav1.CommonListOptions{ItemsPerPage: 51, Page: 3}, limit: 50, page: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			arg := &accessv1.ListSubjectUserOptions{Query: "  Alice  ", Common: tt.common}
			original := proto.Clone(arg)
			meta := &metav1.ListResponseMeta{TotalCount: 123}
			srv := &ServerUser{octeliumC: octeliumC, rscStoreC: &subjectLookupClient{list: func(got context.Context, req *caccessv1.ListSubjectUserRequest) (*corev1.UserList, error) {
				assert.Same(t, ctx, got)
				assert.Equal(t, "Alice", req.Query)
				assert.Equal(t, tt.limit, req.ItemsPerPage)
				assert.Equal(t, tt.page, req.Page)
				return &corev1.UserList{
					ListResponseMeta: meta,
					Items: []*corev1.User{{
						Metadata: &metav1.Metadata{Name: "alice", Uid: "c995d925-cee9-4157-aada-b8f171374539", DisplayName: "Alice", PicURL: "https://example.com/alice.png"},
						Spec:     &corev1.User_Spec{Type: corev1.User_Spec_HUMAN, Email: "alice@example.com"},
					}},
				}, nil
			}}}
			res, err := srv.ListSubjectUser(ctx, arg)
			require.Nil(t, err)
			assert.Equal(t, "access/v1", res.ApiVersion)
			assert.Equal(t, "SubjectUserList", res.Kind)
			assert.Same(t, meta, res.ListResponseMeta)
			require.Len(t, res.Items, 1)
			assert.Equal(t, "alice", res.Items[0].UserRef.Name)
			assert.Equal(t, "Alice", res.Items[0].DisplayName)
			assert.Equal(t, "alice@example.com", res.Items[0].Email)
			assert.Equal(t, "https://example.com/alice.png", res.Items[0].PicURL)
			assert.Equal(t, corev1.User_Spec_HUMAN, res.Items[0].Type)
			assert.True(t, proto.Equal(original, arg))
		})
	}

	srv := &ServerUser{octeliumC: octeliumC, rscStoreC: &subjectLookupClient{list: func(ctx context.Context, req *caccessv1.ListSubjectUserRequest) (*corev1.UserList, error) {
		return nil, status.Error(codes.Unavailable, "store unavailable")
	}}}
	for _, arg := range []*accessv1.ListSubjectUserOptions{nil, {}, {Query: "a"}, {Query: "  a  "}, {Query: "  "}} {
		_, err := srv.ListSubjectUser(ctx, arg)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}
	_, err := srv.ListSubjectUser(ctx, &accessv1.ListSubjectUserOptions{Query: "al"})
	assert.True(t, grpcerr.IsInternal(err), "%+v", err)
	_, err = srv.ListSubjectUser(t.Context(), &accessv1.ListSubjectUserOptions{Query: "al"})
	assert.NotNil(t, err)

	srv.octeliumC = &onBehalfClient{accessC: &onBehalfAccessClient{users: []string{"someone-else"}}}
	_, err = srv.ListSubjectUser(ctx, &accessv1.ListSubjectUserOptions{Query: "al"})
	assert.True(t, grpcerr.IsUnauthorized(err), "%+v", err)
}

func TestUserSubjectLookupRequiresDelegation(t *testing.T) {
	l := newLifecycleTest(t)

	nonDelegate := l.newUser(t)
	delegate := l.newUser(t)
	subject := l.newUser(t)

	disabled := l.newUser(t)
	disabled.Usr.Spec.IsDisabled = true
	_, err := l.octeliumC.CoreC().UpdateUser(l.ctx, disabled.Usr)
	require.NoError(t, err)

	catalog := l.newCatalog(t, func(spec *accessv1.Catalog_Spec) {
		spec.Audience = &accessv1.Catalog_Spec_Audience{
			OnBehalf: &accessv1.Catalog_Spec_Audience_OnBehalf{Users: []string{delegate.Usr.Metadata.Name}},
		}
	})

	missingRef := &metav1.ObjectReference{Name: utilrand.GetRandomStringCanonical(8)}

	_, deniedErr := l.userSrv.GetSubjectUser(nonDelegate.Ctx(), &accessv1.GetSubjectUserRequest{UserRef: missingRef})
	require.True(t, grpcerr.IsUnauthorized(deniedErr), "%+v", deniedErr)

	for _, ref := range []*metav1.ObjectReference{
		umetav1.GetObjectReference(subject.Usr),
		umetav1.GetObjectReference(disabled.Usr),
		{Uid: subject.Usr.Metadata.Uid},
	} {
		_, err := l.userSrv.GetSubjectUser(nonDelegate.Ctx(), &accessv1.GetSubjectUserRequest{UserRef: ref})
		assert.Equal(t, deniedErr.Error(), err.Error())
	}

	for _, ref := range []*metav1.ObjectReference{
		{Name: nonDelegate.Usr.Metadata.Name},
		{Uid: nonDelegate.Usr.Metadata.Uid},
	} {
		itm, err := l.userSrv.GetSubjectUser(nonDelegate.Ctx(), &accessv1.GetSubjectUserRequest{UserRef: ref})
		require.NoError(t, err)
		assert.Equal(t, nonDelegate.Usr.Metadata.Uid, itm.UserRef.Uid)
	}

	_, err = l.userSrv.GetSubjectUser(delegate.Ctx(), &accessv1.GetSubjectUserRequest{UserRef: missingRef})
	assert.True(t, grpcerr.IsNotFound(err), "%+v", err)

	itm, err := l.userSrv.GetSubjectUser(delegate.Ctx(), &accessv1.GetSubjectUserRequest{
		UserRef: &metav1.ObjectReference{Name: subject.Usr.Metadata.Name},
	})
	require.NoError(t, err)
	assert.Equal(t, subject.Usr.Metadata.Uid, itm.UserRef.Uid)

	preview := func(usr *tstuser.User, ref *metav1.ObjectReference) *accessv1.RequestPreview {
		spec := catalogRequestSpec(umetav1.GetObjectReference(catalog))
		spec.Subject = &accessv1.Request_Spec_Subject{
			Type: &accessv1.Request_Spec_Subject_UserRef{UserRef: ref},
		}

		ret, err := l.userSrv.PreviewRequest(usr.Ctx(), &accessv1.Request{Spec: spec})
		require.NoError(t, err)
		return ret
	}

	denied := preview(nonDelegate, missingRef)
	assert.Equal(t, accessv1.RequestPreview_NOT_REQUESTABLE, denied.Outcome)
	assert.Equal(t, "You are not allowed to request access on behalf of others", denied.Message)

	for _, ref := range []*metav1.ObjectReference{
		umetav1.GetObjectReference(subject.Usr),
		umetav1.GetObjectReference(disabled.Usr),
	} {
		assert.True(t, proto.Equal(denied, preview(nonDelegate, ref)))
	}

	assert.Equal(t, "The subject User does not exist", preview(delegate, missingRef).Message)
	assert.Equal(t, "The subject User cannot be granted any access",
		preview(delegate, umetav1.GetObjectReference(disabled.Usr)).Message)
	assert.Equal(t, accessv1.RequestPreview_NO_MATCH,
		preview(delegate, umetav1.GetObjectReference(subject.Usr)).Outcome)
}
