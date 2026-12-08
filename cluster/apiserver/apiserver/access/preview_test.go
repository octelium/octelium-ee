// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package access

import (
	"fmt"
	"testing"

	"github.com/octelium/octelium-ee/cluster/common/accesscmd"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/tests/tstuser"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserPreviewHidesCatalogsOutsideTheAudience(t *testing.T) {
	l := newLifecycleTest(t)

	member := l.newUser(t)
	outsider := l.newUser(t)

	restrict := func(spec *accessv1.Catalog_Spec) {
		spec.Audience = &accessv1.Catalog_Spec_Audience{
			Users: []string{member.Usr.Metadata.Name},
		}
		spec.Requirements = &accessv1.Catalog_Spec_Requirements{
			Ticket: &accessv1.Catalog_Spec_Requirements_Ticket{
				IsRequired: true,
				Pattern:    "^PAY-[0-9]+$",
				Label:      "Payments incident",
			},
		}
	}

	restricted := l.newCatalog(t, restrict)
	disabled := l.newCatalog(t, func(spec *accessv1.Catalog_Spec) {
		restrict(spec)
		spec.IsDisabled = true
	})

	preview := func(usr *tstuser.User, ref *metav1.ObjectReference) *accessv1.RequestPreview {
		ret, err := l.userSrv.PreviewRequest(usr.Ctx(), &accessv1.Request{Spec: catalogRequestSpec(ref)})
		require.NoError(t, err)
		return ret
	}

	create := func(usr *tstuser.User, ref *metav1.ObjectReference) error {
		_, err := l.userSrv.CreateRequest(usr.Ctx(), &accessv1.Request{
			Metadata: &metav1.Metadata{Name: utilrand.GetRandomStringCanonical(8)},
			Spec:     catalogRequestSpec(ref),
		})
		return err
	}

	missingRef := &metav1.ObjectReference{Name: utilrand.GetRandomStringCanonical(8)}

	missing := preview(outsider, missingRef)
	assert.Equal(t, accessv1.RequestPreview_NOT_REQUESTABLE, missing.Outcome)
	assert.Equal(t, "The Catalog does not exist", missing.Message)
	assert.Nil(t, missing.Requirements)

	missingErr := create(outsider, missingRef)
	require.Error(t, missingErr)

	for _, catalog := range []*accessv1.Catalog{restricted, disabled} {
		for _, ref := range []*metav1.ObjectReference{
			{Name: catalog.Metadata.Name},
			{Uid: catalog.Metadata.Uid},
		} {
			assert.True(t, pbutils.IsEqual(missing, preview(outsider, ref)))
			assert.Equal(t, missingErr.Error(), create(outsider, ref).Error())
		}
	}

	memberPreview := preview(member, umetav1.GetObjectReference(restricted))
	assert.Equal(t, accessv1.RequestPreview_NO_MATCH, memberPreview.Outcome)
	assert.Equal(t, "Payments incident", memberPreview.Requirements.GetTicket().GetLabel())

	assert.Contains(t, preview(member, umetav1.GetObjectReference(disabled)).Message, "is disabled")

	simulate := func(ref *metav1.ObjectReference) *accessv1.SimulateRequestResponse {
		spec := catalogRequestSpec(ref)
		spec.Subject = &accessv1.Request_Spec_Subject{
			Type: &accessv1.Request_Spec_Subject_UserRef{UserRef: umetav1.GetObjectReference(outsider.Usr)},
		}

		ret, err := l.mainSrv.SimulateRequest(l.ctx, &accessv1.SimulateRequestRequest{Spec: spec})
		require.NoError(t, err)
		return ret
	}

	assert.Equal(t,
		fmt.Sprintf("You are not allowed to request the Catalog %s", restricted.Metadata.Name),
		simulate(umetav1.GetObjectReference(restricted)).Preview.Message)
	assert.Contains(t, simulate(umetav1.GetObjectReference(disabled)).Preview.Message, "is disabled")
}

func TestUserPreviewServiceShorthandDoesNotDiscloseServices(t *testing.T) {
	l := newLifecycleTest(t)

	requester := l.newUser(t)

	unpublished := newTestService(t, l.octeliumC, nil)
	catalog := l.newCatalog(t, nil)
	published := catalog.Spec.ResourceCollection.Service.Services[0]

	serviceSpec := func(ref *metav1.ObjectReference) *accessv1.Request_Spec {
		return &accessv1.Request_Spec{
			Resource: &accessv1.Request_Spec_Resource{
				Type: &accessv1.Request_Spec_Resource_ServiceRef{
					ServiceRef: ref,
				},
			},
		}
	}

	preview := func(ref *metav1.ObjectReference) *accessv1.RequestPreview {
		ret, err := l.userSrv.PreviewRequest(requester.Ctx(), &accessv1.Request{Spec: serviceSpec(ref)})
		require.NoError(t, err)
		return ret
	}

	missing := preview(&metav1.ObjectReference{Uid: vutils.UUIDv4()})
	assert.Equal(t, accessv1.RequestPreview_NOT_REQUESTABLE, missing.Outcome)
	assert.Equal(t, accesscmd.ServiceNotRequestableMessage, missing.Message)

	for _, ref := range []*metav1.ObjectReference{
		{Name: fmt.Sprintf("%s.default", utilrand.GetRandomStringCanonical(8))},
		{Name: unpublished.Metadata.Name},
		{Uid: unpublished.Metadata.Uid},
	} {
		res := preview(ref)
		assert.True(t, pbutils.IsEqual(missing, res))
		assert.NotContains(t, res.Message, unpublished.Metadata.Name)
	}

	assert.Equal(t, accessv1.RequestPreview_NO_MATCH, preview(&metav1.ObjectReference{Name: published}).Outcome)

	sim, err := l.mainSrv.SimulateRequest(l.ctx, &accessv1.SimulateRequestRequest{
		Spec: &accessv1.Request_Spec{
			Subject: &accessv1.Request_Spec_Subject{
				Type: &accessv1.Request_Spec_Subject_UserRef{UserRef: umetav1.GetObjectReference(requester.Usr)},
			},
			Resource: serviceSpec(&metav1.ObjectReference{Uid: unpublished.Metadata.Uid}).Resource,
		},
	})
	require.NoError(t, err)
	assert.Contains(t, sim.Preview.Message, unpublished.Metadata.Name)
}
