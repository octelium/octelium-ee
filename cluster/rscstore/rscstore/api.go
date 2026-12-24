// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package rscstore

import (
	"context"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/octelium/octelium-ee/pkg/apiutils/uaccessv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/ucordiumv1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/cluster/caccessv1"
	"github.com/octelium/octelium/apis/main/accessv1"
	"github.com/octelium/octelium/apis/main/cordiumv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vaccessv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vcordiumv1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vcorev1"
	"github.com/octelium/octelium/apis/main/visibilityv1/venterprisev1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vmetav1"
	"github.com/octelium/octelium/apis/main/visibilityv1/vriskv1"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
)

type srvCore struct {
	s *Server
	vcorev1.UnimplementedResourceServiceServer
}

func (s *srvCore) GetServiceSummary(ctx context.Context, req *vcorev1.GetServiceSummaryRequest) (*vcorev1.GetServiceSummaryResponse, error) {
	return s.s.getSummaryCoreService(ctx, req)
}

func (s *srvCore) GetSessionSummary(ctx context.Context, req *vcorev1.GetSessionSummaryRequest) (*vcorev1.GetSessionSummaryResponse, error) {
	return s.s.getSummaryCoreSession(ctx, req)
}

func (s *srvCore) GetUserSummary(ctx context.Context, req *vcorev1.GetUserSummaryRequest) (*vcorev1.GetUserSummaryResponse, error) {
	return s.s.getSummaryCoreUser(ctx, req)
}

func (s *srvCore) GetPolicySummary(ctx context.Context, req *vcorev1.GetPolicySummaryRequest) (*vcorev1.GetPolicySummaryResponse, error) {
	return s.s.getSummaryCorePolicy(ctx, req)
}

func (s *srvCore) GetCredentialSummary(ctx context.Context, req *vcorev1.GetCredentialSummaryRequest) (*vcorev1.GetCredentialSummaryResponse, error) {
	return s.s.getSummaryCoreCredential(ctx, req)
}

func (s *srvCore) GetDeviceSummary(ctx context.Context, req *vcorev1.GetDeviceSummaryRequest) (*vcorev1.GetDeviceSummaryResponse, error) {
	return s.s.getSummaryCoreDevice(ctx, req)
}

func (s *srvCore) GetIdentityProviderSummary(ctx context.Context, req *vcorev1.GetIdentityProviderSummaryRequest) (*vcorev1.GetIdentityProviderSummaryResponse, error) {
	return s.s.getSummaryCoreIdentityProvider(ctx, req)
}

func (s *srvCore) GetAuthenticatorSummary(ctx context.Context, req *vcorev1.GetAuthenticatorSummaryRequest) (*vcorev1.GetAuthenticatorSummaryResponse, error) {
	return s.s.getSummaryCoreAuthenticator(ctx, req)
}

func (s *srvCore) GetGroupSummary(ctx context.Context, req *vcorev1.GetGroupSummaryRequest) (*vcorev1.GetGroupSummaryResponse, error) {
	return s.s.getSummaryCoreGroup(ctx, req)
}

func (s *srvCore) GetGatewaySummary(ctx context.Context, req *vcorev1.GetGatewaySummaryRequest) (*vcorev1.GetGatewaySummaryResponse, error) {
	return s.s.getSummaryCoreGateway(ctx, req)
}

func (s *srvCore) GetRegionSummary(ctx context.Context, req *vcorev1.GetRegionSummaryRequest) (*vcorev1.GetRegionSummaryResponse, error) {
	return s.s.getSummaryCoreRegion(ctx, req)
}

func (s *srvCore) GetSecretSummary(ctx context.Context, req *vcorev1.GetSecretSummaryRequest) (*vcorev1.GetSecretSummaryResponse, error) {
	return s.s.getSummaryCoreSecret(ctx, req)
}

func (s *srvCore) GetNamespaceSummary(ctx context.Context, req *vcorev1.GetNamespaceSummaryRequest) (*vcorev1.GetNamespaceSummaryResponse, error) {
	return s.s.getSummaryCoreNamespace(ctx, req)
}

/*
func (s *srvCore) GetSummary(ctx context.Context, req *vcorev1.GetSummaryRequest) (*vcorev1.GetSummaryResponse, error) {
	ret := &vcorev1.GetSummaryResponse{}
	var err error

	ret.User, err = s.s.getSummaryCoreUser(ctx, &vcorev1.GetUserSummaryRequest{})
	if err != nil {
		return nil, err
	}

	ret.Session, err = s.s.getSummaryCoreSession(ctx, &vcorev1.GetSessionSummaryRequest{})
	if err != nil {
		return nil, err
	}

	ret.Device, err = s.s.getSummaryCoreDevice(ctx, &vcorev1.GetDeviceSummaryRequest{})
	if err != nil {
		return nil, err
	}

	ret.Service, err = s.s.getSummaryCoreService(ctx, &vcorev1.GetServiceSummaryRequest{})
	if err != nil {
		return nil, err
	}

	ret.Authenticator, err = s.s.getSummaryCoreAuthenticator(ctx, &vcorev1.GetAuthenticatorSummaryRequest{})
	if err != nil {
		return nil, err
	}

	return ret, nil
}
*/

func (s *srvCore) ListService(ctx context.Context, req *vcorev1.ListServiceOptions) (*corev1.ServiceList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindService,
		common:  req.Common,
	}

	if req.NamespaceRef != nil {
		if err := apivalidation.CheckObjectRef(req.NamespaceRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		switch {
		case req.NamespaceRef.Name != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colNamespaceName).Eq(req.NamespaceRef.Name))
		case req.NamespaceRef.Uid != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colNamespaceUID).Eq(req.NamespaceRef.Uid))
		}
	}

	if req.RegionRef != nil {
		if err := apivalidation.CheckObjectRef(req.RegionRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		switch {
		case req.RegionRef.Name != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colRegionName).Eq(req.RegionRef.Name))
		case req.RegionRef.Uid != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colRegionUID).Eq(req.RegionRef.Uid))
		}
	}

	if req.Mode != corev1.Service_Spec_MODE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecMode).Eq(req.Mode.String()))
	}

	if req.IsPublic {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsPublic)))
	}

	if req.IsAnonymous {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsAnonymous)))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.ServiceList), nil
}

func (s *srvCore) ListUser(ctx context.Context, req *vcorev1.ListUserOptions) (*corev1.UserList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindUser,
		common:  req.Common,
	}

	if req.Type != corev1.User_Spec_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecType).Eq(req.Type.String()))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	if req.GroupRef != nil && req.GroupRef.Name != "" {
		if err := apivalidation.CheckObjectRef(req.GroupRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecGroups), req.GroupRef.Name))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.UserList), nil
}

func (s *srvCore) ListGroup(ctx context.Context, req *vcorev1.ListGroupOptions) (*corev1.GroupList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindGroup,
		common:  req.Common,
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.GroupList), nil
}

func (s *srvCore) ListNamespace(ctx context.Context, req *vcorev1.ListNamespaceOptions) (*corev1.NamespaceList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindNamespace,
		common:  req.Common,
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.NamespaceList), nil
}

func (s *srvCore) ListPolicy(ctx context.Context, req *vcorev1.ListPolicyOptions) (*corev1.PolicyList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindPolicy,
		common:  req.Common,
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.PolicyList), nil
}

func (s *srvCore) ListRegion(ctx context.Context, req *vcorev1.ListRegionOptions) (*corev1.RegionList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindRegion,
		common:  req.Common,
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.RegionList), nil
}

func (s *srvCore) ListGateway(ctx context.Context, req *vcorev1.ListGatewayOptions) (*corev1.GatewayList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindGateway,
		common:  req.Common,
	}

	var err error
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.RegionRef, nil, "status.regionRef")
	if err != nil {
		return nil, err
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.GatewayList), nil
}

func (s *srvCore) ListSecret(ctx context.Context, req *vcorev1.ListSecretOptions) (*corev1.SecretList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindSecret,
		common:  req.Common,
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.SecretList), nil
}

func (s *srvCore) ListCredential(ctx context.Context, req *vcorev1.ListCredentialOptions) (*corev1.CredentialList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindCredential,
		common:  req.Common,
	}

	if req.UserRef != nil {
		if err := apivalidation.CheckObjectRef(req.UserRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		switch {
		case req.UserRef.Name != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colUserName).Eq(req.UserRef.Name))
		case req.UserRef.Uid != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colUserUID).Eq(req.UserRef.Uid))
		}
	}

	if req.Type != corev1.Credential_Spec_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecType).Eq(req.Type.String()))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.CredentialList), nil
}

func (s *srvCore) ListIdentityProvider(ctx context.Context, req *vcorev1.ListIdentityProviderOptions) (*corev1.IdentityProviderList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindIdentityProvider,
		common:  req.Common,
	}

	if req.Type != corev1.IdentityProvider_Status_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusType).Eq(req.Type.String()))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.IdentityProviderList), nil
}

func (s *srvCore) ListSession(ctx context.Context, req *vcorev1.ListSessionOptions) (*corev1.SessionList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindSession,
		common:  req.Common,
	}

	if req.Type != corev1.Session_Status_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusType).Eq(req.Type.String()))
	}

	if req.IsBrowser {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colStatusIsBrowser)))
	}

	if req.IsConnected {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colStatusIsConnected)))
	}

	if req.State != corev1.Session_Spec_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecState).Eq(req.State.String()))
	}

	if req.UserRef != nil {
		if err := apivalidation.CheckObjectRef(req.UserRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		switch {
		case req.UserRef.Name != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colUserName).Eq(req.UserRef.Name))
		case req.UserRef.Uid != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colUserUID).Eq(req.UserRef.Uid))
		}
	}

	if req.DeviceRef != nil {
		if err := apivalidation.CheckObjectRef(req.DeviceRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		switch {
		case req.DeviceRef.Name != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colDeviceName).Eq(req.DeviceRef.Name))
		case req.DeviceRef.Uid != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colDeviceUID).Eq(req.DeviceRef.Uid))
		}
	}

	if req.CredentialRef != nil {
		if err := apivalidation.CheckObjectRef(req.CredentialRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		switch {
		case req.CredentialRef.Name != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colCredentialName).Eq(req.CredentialRef.Name))
		case req.CredentialRef.Uid != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colCredentialUID).Eq(req.CredentialRef.Uid))
		}
	}

	if req.CountryCode != "" {
		code, err := getCountryCode(req.CountryCode)
		if err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`upper(%s)`, colStatusCountryCode)).Eq(code))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.SessionList), nil
}

func (s *srvCore) ListDevice(ctx context.Context, req *vcorev1.ListDeviceOptions) (*corev1.DeviceList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindDevice,
		common:  req.Common,
	}

	if req.UserRef != nil {
		if err := apivalidation.CheckObjectRef(req.UserRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		switch {
		case req.UserRef.Name != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colUserName).Eq(req.UserRef.Name))
		case req.UserRef.Uid != "":
			doListReq.filters = append(doListReq.filters,
				goqu.L(colUserUID).Eq(req.UserRef.Uid))
		}
	}

	if req.State != corev1.Device_Spec_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecState).Eq(req.State.String()))
	}

	if req.OsType != corev1.Device_Status_OS_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusOsType).Eq(req.OsType.String()))
	}

	var err error
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.DeviceManagerRef, nil, "status.binding.ownerRef")
	if err != nil {
		return nil, err
	}

	if req.BindingState != corev1.Device_Status_Binding_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(`rsc->>'$.status.binding.state'`).Eq(req.BindingState.String()))
	}

	if req.BindingValidity != corev1.Device_Status_Binding_VALIDITY_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(`rsc->>'$.status.binding.validity'`).Eq(req.BindingValidity.String()))
	}

	if req.HasInvalidBinding {
		doListReq.filters = append(doListReq.filters,
			goqu.L(`rsc->>'$.status.binding.state'`).Eq(corev1.Device_Status_Binding_ACCEPTED.String()),
			goqu.L(`COALESCE(rsc->>'$.status.binding.validity', '')`).Neq(corev1.Device_Status_Binding_VALID.String()))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.DeviceList), nil
}

func (s *srvCore) ListAuthenticator(ctx context.Context, req *vcorev1.ListAuthenticatorOptions) (*corev1.AuthenticatorList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindAuthenticator,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.DeviceRef, nil, "status.deviceRef")
	if err != nil {
		return nil, err
	}

	if req.State != corev1.Authenticator_Spec_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecState).Eq(req.State.String()))
	}

	if req.Type != corev1.Authenticator_Status_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusType).Eq(req.Type.String()))
	}

	if req.IsRegistered {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colStatusIsRegistered)))
	}

	/*
		if req.UserRef != nil {
			if err := apivalidation.CheckObjectRef(req.UserRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
				return nil, err
			}

			switch {
			case req.UserRef.Name != "":
				doListReq.filters = append(doListReq.filters,
					goqu.L(colUserName).Eq(req.UserRef.Name))
			case req.UserRef.Uid != "":
				doListReq.filters = append(doListReq.filters,
					goqu.L(colUserUID).Eq(req.UserRef.Uid))
			}
		}
	*/

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*corev1.AuthenticatorList), nil
}

func appendRefFilter(filters []exp.Expression, ref *metav1.ObjectReference, o *apivalidation.CheckGetOptionsOpts, pth string) ([]exp.Expression, error) {
	if ref == nil {
		return filters, nil
	}
	if o == nil {
		o = &apivalidation.CheckGetOptionsOpts{}
	}

	if err := apivalidation.CheckObjectRef(ref, o); err != nil {
		return nil, err
	}

	if ref.Uid != "" {
		filters = append(filters, goqu.L(getRefFilterExpr(pth, "uid")).Eq(ref.Uid))
	}

	if ref.Name != "" {
		filters = append(filters, goqu.L(getRefFilterExpr(pth, "name")).Eq(ref.Name))
	}

	return filters, nil
}

func getRefFilterExpr(pth, field string) string {
	path := fmt.Sprintf(`$.%s.%s`, pth, field)

	if name, ok := getResourceColumnNameByPath(path); ok {
		return name
	}

	return fmt.Sprintf(`rsc->>'%s'`, path)
}

type srvEnterprise struct {
	s *Server
	venterprisev1.UnimplementedResourceServiceServer
}

func (s *srvEnterprise) GetCollectorExporterSummary(ctx context.Context, req *venterprisev1.GetCollectorExporterSummaryRequest) (*venterprisev1.GetCollectorExporterSummaryResponse, error) {
	return s.s.getSummaryEnterpriseCollectorExporter(ctx, req)
}

func (s *srvEnterprise) GetSecretSummary(ctx context.Context, req *venterprisev1.GetSecretSummaryRequest) (*venterprisev1.GetSecretSummaryResponse, error) {
	return s.s.getSummaryEnterpriseSecret(ctx, req)
}

func (s *srvEnterprise) GetSecretStoreSummary(ctx context.Context, req *venterprisev1.GetSecretStoreSummaryRequest) (*venterprisev1.GetSecretStoreSummaryResponse, error) {
	return s.s.getSummaryEnterpriseSecretStore(ctx, req)
}

func (s *srvEnterprise) GetCertificateSummary(ctx context.Context, req *venterprisev1.GetCertificateSummaryRequest) (*venterprisev1.GetCertificateSummaryResponse, error) {
	return s.s.getSummaryEnterpriseCertificate(ctx, req)
}

func (s *srvEnterprise) GetCertificateIssuerSummary(ctx context.Context, req *venterprisev1.GetCertificateIssuerSummaryRequest) (*venterprisev1.GetCertificateIssuerSummaryResponse, error) {
	return s.s.getSummaryEnterpriseCertificateIssuer(ctx, req)
}

func (s *srvEnterprise) GetDNSProviderSummary(ctx context.Context, req *venterprisev1.GetDNSProviderSummaryRequest) (*venterprisev1.GetDNSProviderSummaryResponse, error) {
	return s.s.getSummaryEnterpriseDNSProvider(ctx, req)
}

func (s *srvEnterprise) GetDirectoryProviderSummary(ctx context.Context, req *venterprisev1.GetDirectoryProviderSummaryRequest) (*venterprisev1.GetDirectoryProviderSummaryResponse, error) {
	return s.s.getSummaryEnterpriseDirectoryProvider(ctx, req)
}

func (s *srvEnterprise) GetDirectoryProviderUserSummary(ctx context.Context, req *venterprisev1.GetDirectoryProviderUserSummaryRequest) (*venterprisev1.GetDirectoryProviderUserSummaryResponse, error) {
	return s.s.getSummaryEnterpriseDirectoryProviderUser(ctx, req)
}

func (s *srvEnterprise) GetDirectoryProviderGroupSummary(ctx context.Context, req *venterprisev1.GetDirectoryProviderGroupSummaryRequest) (*venterprisev1.GetDirectoryProviderGroupSummaryResponse, error) {
	return s.s.getSummaryEnterpriseDirectoryProviderGroup(ctx, req)
}

func (s *srvEnterprise) GetDeviceManagerSummary(ctx context.Context, req *venterprisev1.GetDeviceManagerSummaryRequest) (*venterprisev1.GetDeviceManagerSummaryResponse, error) {
	return s.s.getSummaryEnterpriseDeviceManager(ctx, req)
}

func collectorExporterTypeField(t venterprisev1.ListCollectorExporterOptions_Type) string {
	switch t {
	case venterprisev1.ListCollectorExporterOptions_OTLP:
		return "otlp"
	case venterprisev1.ListCollectorExporterOptions_OTLP_HTTP:
		return "otlpHTTP"
	case venterprisev1.ListCollectorExporterOptions_CLICKHOUSE:
		return "clickhouse"
	case venterprisev1.ListCollectorExporterOptions_ELASTICSEARCH:
		return "elasticsearch"
	case venterprisev1.ListCollectorExporterOptions_LOGZIO:
		return "logzio"
	case venterprisev1.ListCollectorExporterOptions_INFLUXDB:
		return "influxDB"
	case venterprisev1.ListCollectorExporterOptions_KAFKA:
		return "kafka"
	case venterprisev1.ListCollectorExporterOptions_DATADOG:
		return "datadog"
	case venterprisev1.ListCollectorExporterOptions_SPLUNK:
		return "splunk"
	case venterprisev1.ListCollectorExporterOptions_AZURE_MONITOR:
		return "azureMonitor"
	case venterprisev1.ListCollectorExporterOptions_AZURE_DATA_EXPLORER:
		return "azureDataExplorer"
	case venterprisev1.ListCollectorExporterOptions_PROMETHEUS_REMOTE_WRITE:
		return "prometheusRemoteWrite"
	default:
		return ""
	}
}

func (s *srvEnterprise) ListCollectorExporter(ctx context.Context, req *venterprisev1.ListCollectorExporterOptions) (*enterprisev1.CollectorExporterList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindCollectorExporter,
		common:  req.Common,
	}

	if field := collectorExporterTypeField(req.Type); field != "" {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecKeys), field))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.CollectorExporterList), nil
}

func (s *srvEnterprise) ListSecret(ctx context.Context, req *venterprisev1.ListSecretOptions) (*enterprisev1.SecretList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindSecret,
		common:  req.Common,
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.SecretList), nil
}

func (s *srvEnterprise) ListSecretStore(ctx context.Context, req *venterprisev1.ListSecretStoreOptions) (*enterprisev1.SecretStoreList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindSecretStore,
		common:  req.Common,
	}

	if req.Type != enterprisev1.SecretStore_Status_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusType).Eq(req.Type.String()))
	}

	if req.State != enterprisev1.SecretStore_Status_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusState).Eq(req.State.String()))
	}

	if req.SynchronizationState != enterprisev1.SecretStore_Status_Synchronization_STATE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusSyncState).Eq(req.SynchronizationState.String()))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.SecretStoreList), nil
}

func (s *srvEnterprise) ListCertificate(ctx context.Context, req *venterprisev1.ListCertificateOptions) (*enterprisev1.CertificateList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindCertificate,
		common:  req.Common,
	}
	var err error

	if req.Mode != enterprisev1.Certificate_Spec_MODE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecMode).Eq(req.Mode.String()))
	}

	if req.IssuanceState != enterprisev1.Certificate_Status_Issuance_STATE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusIssuanceState).Eq(req.IssuanceState.String()))
	}

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.CertificateIssuerRef, nil, "status.certificateIssuerRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.NamespaceRef, nil, "status.namespaceRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.ServiceRef, serviceRefCheckOpts(), "status.serviceRef")
	if err != nil {
		return nil, err
	}

	if req.IsExpired || req.IsExpiringSoon {
		now := time.Now().UTC()

		if req.IsExpired {
			doListReq.filters = append(doListReq.filters,
				goqu.L(fmt.Sprintf(`%s < ?`, colStatusIssuanceExpiry), now))
		}

		if req.IsExpiringSoon {
			doListReq.filters = append(doListReq.filters,
				goqu.L(fmt.Sprintf(`(%s >= ?) AND (%s < ?)`, colStatusIssuanceExpiry, colStatusIssuanceExpiry),
					now, now.Add(30*24*time.Hour)))
		}
	}

	if req.ExpiresBefore != nil {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s < ?`, colStatusIssuanceExpiry), req.ExpiresBefore.AsTime().UTC()))
	}

	if req.ExpiresAfter != nil {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s >= ?`, colStatusIssuanceExpiry), req.ExpiresAfter.AsTime().UTC()))
	}

	doListReq.orderBy = getCertificateOrderByExpr(req.OrderBy)

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.CertificateList), nil
}

func (s *srvEnterprise) ListCertificateIssuer(ctx context.Context, req *venterprisev1.ListCertificateIssuerOptions) (*enterprisev1.CertificateIssuerList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindCertificateIssuer,
		common:  req.Common,
	}

	if req.Type == venterprisev1.ListCertificateIssuerOptions_ACME {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecKeys), "acme"))
	}

	if req.State != enterprisev1.CertificateIssuer_Status_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusState).Eq(req.State.String()))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.CertificateIssuerList), nil
}

func dnsProviderTypeField(t venterprisev1.ListDNSProviderOptions_Type) string {
	switch t {
	case venterprisev1.ListDNSProviderOptions_CLOUDFLARE:
		return "cloudflare"
	case venterprisev1.ListDNSProviderOptions_AWS:
		return "aws"
	case venterprisev1.ListDNSProviderOptions_DIGITALOCEAN:
		return "digitalocean"
	case venterprisev1.ListDNSProviderOptions_GOOGLE:
		return "google"
	case venterprisev1.ListDNSProviderOptions_AZURE:
		return "azure"
	case venterprisev1.ListDNSProviderOptions_LINODE:
		return "linode"
	case venterprisev1.ListDNSProviderOptions_OVH:
		return "ovh"
	default:
		return ""
	}
}

func (s *srvEnterprise) ListDNSProvider(ctx context.Context, req *venterprisev1.ListDNSProviderOptions) (*enterprisev1.DNSProviderList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindDNSProvider,
		common:  req.Common,
	}

	if field := dnsProviderTypeField(req.Type); field != "" {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecKeys), field))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.DNSProviderList), nil
}

func directoryProviderTypeField(t venterprisev1.ListDirectoryProviderOptions_Type) string {
	switch t {
	case venterprisev1.ListDirectoryProviderOptions_SCIM:
		return "scim"
	case venterprisev1.ListDirectoryProviderOptions_GOOGLE_WORKSPACE:
		return "googleWorkspace"
	case venterprisev1.ListDirectoryProviderOptions_KEYCLOAK:
		return "keycloak"
	default:
		return ""
	}
}

func (s *srvEnterprise) ListDirectoryProvider(ctx context.Context, req *venterprisev1.ListDirectoryProviderOptions) (*enterprisev1.DirectoryProviderList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindDirectoryProvider,
		common:  req.Common,
	}

	if field := directoryProviderTypeField(req.Type); field != "" {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecKeys), field))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	if req.SynchronizationState != enterprisev1.DirectoryProvider_Status_Synchronization_STATE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusSyncState).Eq(req.SynchronizationState.String()))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.DirectoryProviderList), nil
}

func (s *srvEnterprise) ListDirectoryProviderUser(ctx context.Context, req *venterprisev1.ListDirectoryProviderUserOptions) (*enterprisev1.DirectoryProviderUserList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindDirectoryProviderUser,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.DirectoryProviderRef, nil, "status.directoryProviderRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.DirectoryProviderUserList), nil
}

func (s *srvEnterprise) ListDirectoryProviderGroup(ctx context.Context, req *venterprisev1.ListDirectoryProviderGroupOptions) (*enterprisev1.DirectoryProviderGroupList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindDirectoryProviderGroup,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.DirectoryProviderRef, nil, "status.directoryProviderRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.GroupRef, nil, "status.groupRef")
	if err != nil {
		return nil, err
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.DirectoryProviderGroupList), nil
}

func (s *srvEnterprise) ListDeviceManager(ctx context.Context, req *venterprisev1.ListDeviceManagerOptions) (*enterprisev1.DeviceManagerList, error) {

	doListReq := &doListReq{
		api:     uenterprisev1.API,
		version: uenterprisev1.Version,
		kind:    uenterprisev1.KindDeviceManager,
		common:  req.Common,
	}

	if req.Type != enterprisev1.DeviceManager_Status_TYPE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusType).Eq(req.Type.String()))
	}

	if req.State != enterprisev1.DeviceManager_Status_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusState).Eq(req.State.String()))
	}

	if req.IsPollingDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecPollingIsDisabled)))
	}

	if req.HasLinkingIssues {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`(%s > 0 OR %s > 0 OR %s > 0 OR %s > 0 OR %s > 0)`,
				colStatusAmbiguous, colStatusConflicts, colStatusSuspended,
				colStatusOwnerMismatch, colStatusFailedUpdates)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*enterprisev1.DeviceManagerList), nil
}

type srvAccess struct {
	s *Server
	vaccessv1.UnimplementedResourceServiceServer
}

func (s *srvAccess) GetPolicySummary(ctx context.Context, req *vaccessv1.GetPolicySummaryRequest) (*vaccessv1.GetPolicySummaryResponse, error) {
	return s.s.getSummaryAccessPolicy(ctx, req)
}

func (s *srvAccess) GetCatalogSummary(ctx context.Context, req *vaccessv1.GetCatalogSummaryRequest) (*vaccessv1.GetCatalogSummaryResponse, error) {
	return s.s.getSummaryAccessCatalog(ctx, req)
}

func (s *srvAccess) GetRequestSummary(ctx context.Context, req *vaccessv1.GetRequestSummaryRequest) (*vaccessv1.GetRequestSummaryResponse, error) {
	return s.s.getSummaryAccessRequest(ctx, req)
}

func (s *srvAccess) GetReviewSummary(ctx context.Context, req *vaccessv1.GetReviewSummaryRequest) (*vaccessv1.GetReviewSummaryResponse, error) {
	return s.s.getSummaryAccessReview(ctx, req)
}

func (s *srvAccess) GetSecretSummary(ctx context.Context, req *vaccessv1.GetSecretSummaryRequest) (*vaccessv1.GetSecretSummaryResponse, error) {
	return s.s.getSummaryAccessSecret(ctx, req)
}

func (s *srvAccess) GetIntegrationSummary(ctx context.Context, req *vaccessv1.GetIntegrationSummaryRequest) (*vaccessv1.GetIntegrationSummaryResponse, error) {
	return s.s.getSummaryAccessIntegration(ctx, req)
}

func (s *srvAccess) GetIntegrationIdentitySummary(ctx context.Context, req *vaccessv1.GetIntegrationIdentitySummaryRequest) (*vaccessv1.GetIntegrationIdentitySummaryResponse, error) {
	return s.s.getSummaryAccessIntegrationIdentity(ctx, req)
}

func (s *srvAccess) GetIntegrationBindingSummary(ctx context.Context, req *vaccessv1.GetIntegrationBindingSummaryRequest) (*vaccessv1.GetIntegrationBindingSummaryResponse, error) {
	return s.s.getSummaryAccessIntegrationBinding(ctx, req)
}

func (s *srvAccess) ListPolicy(ctx context.Context, req *vaccessv1.ListPolicyOptions) (*accessv1.PolicyList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindPolicy,
		common:  req.Common,
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	if req.Effect != accessv1.Policy_Spec_Rule_EFFECT_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(`len(list_filter(CAST(json_extract(rsc, '$.spec.rules') AS JSON[]), lambda x : json_extract_string(x, '$.effect') = ?)) > 0`,
				req.Effect.String()))
	}

	for _, itm := range []struct {
		ref    *metav1.ObjectReference
		parent string
		field  string
		opts   *apivalidation.CheckGetOptionsOpts
	}{
		{ref: req.UserRef, parent: "subject", field: "userRef"},
		{ref: req.GroupRef, parent: "subject", field: "groupRef"},
		{ref: req.ServiceRef, parent: "resource", field: "serviceRef", opts: serviceRefCheckOpts()},
		{ref: req.CatalogRef, parent: "resource", field: "catalogRef"},
	} {
		if itm.ref == nil || (itm.ref.Uid == "" && itm.ref.Name == "") {
			continue
		}

		if err := apivalidation.CheckObjectRef(itm.ref, itm.opts); err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters, getPolicyRuleConditionRefFilter(itm.ref, itm.parent, itm.field))
	}

	if req.HasIssues {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`len(COALESCE(%s, [])) > 0`, colStatusIssueTypes)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.PolicyList), nil
}

func (s *srvAccess) ListCatalog(ctx context.Context, req *vaccessv1.ListCatalogOptions) (*accessv1.CatalogList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindCatalog,
		common:  req.Common,
	}

	if req.ServiceRef != nil && req.ServiceRef.Name != "" {
		if err := apivalidation.CheckObjectRef(req.ServiceRef, serviceRefCheckOpts()); err != nil {
			return nil, err
		}
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecServices), req.ServiceRef.Name))
	}

	if req.NamespaceRef != nil && req.NamespaceRef.Name != "" {
		if err := apivalidation.CheckObjectRef(req.NamespaceRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecNamespaces), req.NamespaceRef.Name))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	if req.HasIssues {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`len(COALESCE(%s, [])) > 0`, colStatusIssueTypes)))
	}

	if req.OverridesGuardrails {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(COALESCE(%s, []), 'OVERRIDES_GUARDRAILS')`, colStatusIssueTypes)))
	}

	if ref := req.OwnerUserRef; ref != nil && (ref.Uid != "" || ref.Name != "") {
		filter, err := getCatalogOwnerFilter(ref)
		if err != nil {
			return nil, err
		}
		doListReq.filters = append(doListReq.filters, filter)
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.CatalogList), nil
}

func (s *srvAccess) ListRequest(ctx context.Context, req *vaccessv1.ListRequestOptions) (*accessv1.RequestList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindRequest,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.SubjectUserRef, nil, "spec.subject.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRequestScopeServiceFilter(doListReq.filters, req.ServiceRef)
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRequestScopeNamespaceFilter(doListReq.filters, req.NamespaceRef)
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.CatalogRef, nil, "spec.resource.catalog.catalogRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.PolicyRef, nil, "status.policyRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.PolicyTriggerRef, nil, "status.policyTriggerRef")
	if err != nil {
		return nil, err
	}

	if req.ReviewerRef != nil && (req.ReviewerRef.Uid != "" || req.ReviewerRef.Name != "") {
		if err := apivalidation.CheckObjectRef(req.ReviewerRef, &apivalidation.CheckGetOptionsOpts{}); err != nil {
			return nil, err
		}

		val := req.ReviewerRef.Uid
		pth := "$.user.userRef.uid"
		if val == "" {
			val = req.ReviewerRef.Name
			pth = "$.user.userRef.name"
		}

		eligiblePth := "$.uid"
		if req.ReviewerRef.Uid == "" {
			eligiblePth = "$.name"
		}

		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`(len(list_filter(
				flatten(list_transform(
					COALESCE(CAST(json_extract(rsc, '$.status.rule.action.review.steps') AS JSON[]), []),
					lambda s : COALESCE(CAST(json_extract(s, '$.reviewers') AS JSON[]), [])
				)),
				lambda r : json_extract_string(r, '%s') = ?
			)) > 0 OR len(list_filter(
				flatten(list_transform(
					COALESCE(CAST(json_extract(rsc, '$.status.review.steps') AS JSON[]), []),
					lambda s : COALESCE(CAST(json_extract(s, '$.eligibleReviewers') AS JSON[]), [])
				)),
				lambda r : json_extract_string(r, '%s') = ?
			)) > 0)`, pth, eligiblePth), val, val))
	}

	if req.State != accessv1.Request_Status_State_STATUS_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusStateStatus).Eq(req.State.String()))
	}

	if req.Urgency != accessv1.Request_Spec_URGENCY_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecUrgency).Eq(req.Urgency.String()))
	}

	if req.IsActive {
		now := time.Now().UTC()
		doListReq.filters = append(doListReq.filters, goqu.L(getRequestActiveExpr(), now, now))
	}

	if req.HasDeadline {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, 'deadline')`, colSpecKeys)))
	}

	if req.IsDeadlinePassed {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s < ?`, colSpecDeadline), time.Now().UTC()))
	}

	if req.Effect != accessv1.Policy_Spec_Rule_EFFECT_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusRuleEffect).Eq(req.Effect.String()))
	}

	if req.IsUnmatched {
		doListReq.filters = append(doListReq.filters, goqu.L(getRequestUnmatchedExpr()))
	}

	if req.IsExpiringSoon {
		now := time.Now().UTC()
		doListReq.filters = append(doListReq.filters,
			goqu.L(getRequestExpiringSoonExpr(), now,
				now.Add(getDurationOr(req.ExpiringWithin, requestExpiringSoonDuration))))
	}

	if req.IsPendingStale {
		doListReq.filters = append(doListReq.filters,
			goqu.L(getRequestPendingStaleExpr(),
				time.Now().UTC().Add(-getDurationOr(req.StaleAfter, requestPendingStaleDuration))))
	}

	if req.Reason != accessv1.Request_Status_State_REASON_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusStateReason).Eq(req.Reason.String()))
	}

	if req.GrantState != accessv1.Request_Status_Grant_STATE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusGrantState).Eq(req.GrantState.String()))
	}

	if req.AccessLevel != "" {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecAccessLevel).Eq(req.AccessLevel))
	}

	if req.WasGranted {
		doListReq.filters = append(doListReq.filters, goqu.L(getRequestGrantedExpr()))
	}

	if req.IsUnroutable {
		doListReq.filters = append(doListReq.filters, goqu.L(getRequestUnroutableExpr()))
	}

	if req.IsAwaitingRequester {
		doListReq.filters = append(doListReq.filters, goqu.L(getRequestAwaitingRequesterExpr()))
	}

	if req.OverridesGuardrails {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colStatusOverridesGuardrails)))
	}

	if req.IsOnBehalf {
		doListReq.filters = append(doListReq.filters, goqu.L(getRequestOnBehalfExpr()))
	}

	if req.OriginType != accessv1.Origin_TYPE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusOriginType).Eq(req.OriginType.String()))
	}

	doListReq.orderBy = getRequestOrderByExpr(req.OrderBy)

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.RequestList), nil
}

func (s *srvAccess) ListReview(ctx context.Context, req *vaccessv1.ListReviewOptions) (*accessv1.ReviewList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindReview,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.RequestRef, nil, "status.requestRef")
	if err != nil {
		return nil, err
	}

	if req.OriginType != accessv1.Origin_TYPE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusOriginType).Eq(req.OriginType.String()))
	}

	if req.Decision != accessv1.Review_Spec_DECISION_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecDecision).Eq(req.Decision.String()))
	}

	if req.IsDecided {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`(%s = 'DECISION_APPROVE') OR (%s = 'DECISION_REJECT')`, colSpecDecision, colSpecDecision)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.ReviewList), nil
}

func (s *srvAccess) ListSecret(ctx context.Context, req *vaccessv1.ListSecretOptions) (*accessv1.SecretList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindSecret,
		common:  req.Common,
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.SecretList), nil
}

func (s *srvAccess) ListIntegration(ctx context.Context, req *vaccessv1.ListIntegrationOptions) (*accessv1.IntegrationList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindIntegration,
		common:  req.Common,
	}

	if req.Type != accessv1.Integration_Status_TYPE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusType).Eq(req.Type.String()))
	}

	if req.State != accessv1.Integration_Status_STATE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusState).Eq(req.State.String()))
	}

	if req.SynchronizationState != accessv1.Integration_Status_Synchronization_STATE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusSyncState).Eq(req.SynchronizationState.String()))
	}

	if req.Capability != accessv1.Integration_Status_CAPABILITY_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colStatusCapabilities), req.Capability.String()))
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsDisabled)))
	}

	if req.ExternalTenantID != "" {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusExternalTenantID).Eq(req.ExternalTenantID))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.IntegrationList), nil
}

func (s *srvAccess) ListIntegrationIdentity(ctx context.Context, req *vaccessv1.ListIntegrationIdentityOptions) (*accessv1.IntegrationIdentityList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindIntegrationIdentity,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.IntegrationRef, nil, "status.integrationRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}

	if req.Source != accessv1.IntegrationIdentity_Status_SOURCE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusSource).Eq(req.Source.String()))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.IntegrationIdentityList), nil
}

func (s *srvAccess) ListIntegrationBinding(ctx context.Context, req *vaccessv1.ListIntegrationBindingOptions) (*accessv1.IntegrationBindingList, error) {

	doListReq := &doListReq{
		api:     uaccessv1.API,
		version: uaccessv1.Version,
		kind:    uaccessv1.KindIntegrationBinding,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.IntegrationRef, nil, "status.integrationRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.RequestRef, nil, "status.requestRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}

	if req.State != accessv1.IntegrationBinding_Status_STATE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusState).Eq(req.State.String()))
	}

	if req.Purpose != accessv1.IntegrationBinding_Status_PURPOSE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusPurpose).Eq(req.Purpose.String()))
	}

	if req.Audience != accessv1.Policy_Spec_Rule_Surface_Destination_AUDIENCE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusAudience).Eq(req.Audience.String()))
	}

	if req.InteractionMode != accessv1.Policy_Spec_Rule_Surface_INTERACTION_MODE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusInteractionMode).Eq(req.InteractionMode.String()))
	}

	if req.IsOutOfDate {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`COALESCE(%s, '') != COALESCE(%s, '')`, colStatusDesiredRevision, colStatusAppliedRevision)))
	}

	if req.IsFailing {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s > 0`, colStatusAttempts)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*accessv1.IntegrationBindingList), nil
}

func getRequestOrderByExpr(orderBy *vaccessv1.ListRequestOptions_OrderBy) exp.OrderedExpression {
	var column string
	switch orderBy.GetType() {
	case vaccessv1.ListRequestOptions_OrderBy_ACCESS_ENDS_AT:
		column = colStatusAccessEndsAt
	case vaccessv1.ListRequestOptions_OrderBy_APPROVAL_START_AT:
		column = colStatusApprovalStartAt
	case vaccessv1.ListRequestOptions_OrderBy_DEADLINE:
		column = colSpecDeadline
	case vaccessv1.ListRequestOptions_OrderBy_ACCESS_STARTS_AT:
		column = colStatusAccessStartsAt
	default:
		return nil
	}

	if orderBy.GetMode() == vmetav1.CommonListOptions_OrderBy_DESC {
		return goqu.L(column).Desc().NullsLast()
	}

	return goqu.L(column).Asc().NullsLast()
}

func getCertificateOrderByExpr(orderBy *venterprisev1.ListCertificateOptions_OrderBy) exp.OrderedExpression {
	if orderBy.GetType() != venterprisev1.ListCertificateOptions_OrderBy_EXPIRES_AT {
		return nil
	}

	if orderBy.GetMode() == vmetav1.CommonListOptions_OrderBy_DESC {
		return goqu.L(colStatusIssuanceExpiry).Desc().NullsLast()
	}

	return goqu.L(colStatusIssuanceExpiry).Asc().NullsLast()
}

func (s *srvAccess) GetRequestDataPoint(ctx context.Context, req *vaccessv1.GetRequestDataPointRequest) (*vaccessv1.GetRequestDataPointResponse, error) {
	return s.s.getRequestDataPoint(ctx, req)
}

func (s *srvAccess) ListRequestTop(ctx context.Context, req *vaccessv1.ListRequestTopRequest) (*vaccessv1.ListTopResponse, error) {
	return s.s.listRequestTop(ctx, req)
}

func (s *srvAccess) ListReviewTop(ctx context.Context, req *vaccessv1.ListReviewTopRequest) (*vaccessv1.ListTopResponse, error) {
	return s.s.listReviewTop(ctx, req)
}

type srvClusterAccess struct {
	s *Server
	caccessv1.UnimplementedInternalServiceServer
}

func (s *srvClusterAccess) ListSubjectUser(ctx context.Context, req *caccessv1.ListSubjectUserRequest) (*corev1.UserList, error) {
	return s.s.listSubjectUser(ctx, req)
}

type srvCordium struct {
	s *Server
	vcordiumv1.UnimplementedResourceServiceServer
}

func (s *srvCordium) GetWorkspaceSummary(ctx context.Context, req *vcordiumv1.GetWorkspaceSummaryRequest) (*vcordiumv1.GetWorkspaceSummaryResponse, error) {
	return s.s.getSummaryCordiumWorkspace(ctx, req)
}

func (s *srvCordium) GetTemplateSummary(ctx context.Context, req *vcordiumv1.GetTemplateSummaryRequest) (*vcordiumv1.GetTemplateSummaryResponse, error) {
	return s.s.getSummaryCordiumTemplate(ctx, req)
}

func (s *srvCordium) GetSpaceSummary(ctx context.Context, req *vcordiumv1.GetSpaceSummaryRequest) (*vcordiumv1.GetSpaceSummaryResponse, error) {
	return s.s.getSummaryCordiumSpace(ctx, req)
}

func (s *srvCordium) GetMembershipSummary(ctx context.Context, req *vcordiumv1.GetMembershipSummaryRequest) (*vcordiumv1.GetMembershipSummaryResponse, error) {
	return s.s.getSummaryCordiumMembership(ctx, req)
}

func (s *srvCordium) GetGitProviderSummary(ctx context.Context, req *vcordiumv1.GetGitProviderSummaryRequest) (*vcordiumv1.GetGitProviderSummaryResponse, error) {
	return s.s.getSummaryCordiumGitProvider(ctx, req)
}

func (s *srvCordium) GetSecretSummary(ctx context.Context, req *vcordiumv1.GetSecretSummaryRequest) (*vcordiumv1.GetSecretSummaryResponse, error) {
	return s.s.getSummaryCordiumSecret(ctx, req)
}

func (s *srvCordium) GetUserSecretSummary(ctx context.Context, req *vcordiumv1.GetUserSecretSummaryRequest) (*vcordiumv1.GetUserSecretSummaryResponse, error) {
	return s.s.getSummaryCordiumUserSecret(ctx, req)
}

func (s *srvCordium) GetRegionSummary(ctx context.Context, req *vcordiumv1.GetRegionSummaryRequest) (*vcordiumv1.GetRegionSummaryResponse, error) {
	return s.s.getSummaryCordiumRegion(ctx, req)
}

func (s *srvCordium) ListWorkspace(ctx context.Context, req *vcordiumv1.ListWorkspaceOptions) (*cordiumv1.WorkspaceList, error) {

	doListReq := &doListReq{
		api:     ucordiumv1.API,
		version: ucordiumv1.Version,
		kind:    ucordiumv1.KindWorkspace,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.SessionRef, nil, "status.sessionRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.SpaceRef, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 1,
	}, "status.spaceRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.TemplateRef, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 2,
	}, "status.templateRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.RegionRef, nil, "status.regionRef")
	if err != nil {
		return nil, err
	}

	if req.State != cordiumv1.Workspace_Status_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusState).Eq(req.State.String()))
	}

	if req.SpaceType != cordiumv1.Space_Status_SPACE_TYPE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusSpaceType).Eq(req.SpaceType.String()))
	}

	if req.StoppingReason != cordiumv1.Workspace_Status_STOPPING_REASON_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusStoppingReason).Eq(req.StoppingReason.String()))
	}

	if req.IsBuild {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colStatusIsBuild)))
	}

	if req.IsEphemeral {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecIsEphemeral)))
	}

	if req.IsShared {
		doListReq.filters = append(doListReq.filters,
			goqu.L(`json_array_length(rsc, '$.status.sharedPorts') > 0`))
	}

	if req.IsFailed {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, 'failure')`, colStatusRunKeys)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*cordiumv1.WorkspaceList), nil
}

func (s *srvCordium) ListTemplate(ctx context.Context, req *vcordiumv1.ListTemplateOptions) (*cordiumv1.TemplateList, error) {

	doListReq := &doListReq{
		api:     ucordiumv1.API,
		version: ucordiumv1.Version,
		kind:    ucordiumv1.KindTemplate,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.SpaceRef, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 1,
	}, "status.spaceRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.GitProviderRef, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 2,
	}, "status.gitProviderRef")
	if err != nil {
		return nil, err
	}

	if req.BuildState != cordiumv1.Template_Status_BuildInfo_Build_STATE_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusLatestBuildState).Eq(req.BuildState.String()))
	}

	if req.HasReadyBuild {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`COALESCE(%s, '') != ''`, colStatusReadyBuildID)))
	}

	if req.IsBuilding {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`COALESCE(%s, '') != ''`, colStatusRunningBuildID)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*cordiumv1.TemplateList), nil
}

func (s *srvCordium) ListSpace(ctx context.Context, req *vcordiumv1.ListSpaceOptions) (*cordiumv1.SpaceList, error) {

	doListReq := &doListReq{
		api:     ucordiumv1.API,
		version: ucordiumv1.Version,
		kind:    ucordiumv1.KindSpace,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}

	if req.Type != cordiumv1.Space_Status_SPACE_TYPE_UNSET {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colStatusType).Eq(req.Type.String()))
	}

	if req.IsSSHDisabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colSpecDisableSSH)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*cordiumv1.SpaceList), nil
}

func (s *srvCordium) ListMembership(ctx context.Context, req *vcordiumv1.ListMembershipOptions) (*cordiumv1.MembershipList, error) {

	doListReq := &doListReq{
		api:     ucordiumv1.API,
		version: ucordiumv1.Version,
		kind:    ucordiumv1.KindMembership,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.SpaceRef, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 1,
	}, "status.spaceRef")
	if err != nil {
		return nil, err
	}

	if req.Role != cordiumv1.Membership_Spec_UNKNOWN {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecRole).Eq(req.Role.String()))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*cordiumv1.MembershipList), nil
}

func gitProviderTypeField(t vcordiumv1.ListGitProviderOptions_Type) string {
	switch t {
	case vcordiumv1.ListGitProviderOptions_GITHUB:
		return "github"
	case vcordiumv1.ListGitProviderOptions_GITLAB:
		return "gitlab"
	case vcordiumv1.ListGitProviderOptions_OAUTH2:
		return "oauth2"
	default:
		return ""
	}
}

func (s *srvCordium) ListGitProvider(ctx context.Context, req *vcordiumv1.ListGitProviderOptions) (*cordiumv1.GitProviderList, error) {

	doListReq := &doListReq{
		api:     ucordiumv1.API,
		version: ucordiumv1.Version,
		kind:    ucordiumv1.KindGitProvider,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.SpaceRef, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 1,
	}, "status.spaceRef")
	if err != nil {
		return nil, err
	}

	if field := gitProviderTypeField(req.Type); field != "" {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecKeys), field))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*cordiumv1.GitProviderList), nil
}

func (s *srvCordium) ListSecret(ctx context.Context, req *vcordiumv1.ListSecretOptions) (*cordiumv1.SecretList, error) {

	doListReq := &doListReq{
		api:     ucordiumv1.API,
		version: ucordiumv1.Version,
		kind:    ucordiumv1.KindSecret,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}
	doListReq.filters, err = appendRefFilter(doListReq.filters, req.SpaceRef, &apivalidation.CheckGetOptionsOpts{
		ParentsMax: 1,
	}, "status.spaceRef")
	if err != nil {
		return nil, err
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*cordiumv1.SecretList), nil
}

func (s *srvCordium) ListUserSecret(ctx context.Context, req *vcordiumv1.ListUserSecretOptions) (*cordiumv1.UserSecretList, error) {

	doListReq := &doListReq{
		api:     ucordiumv1.API,
		version: ucordiumv1.Version,
		kind:    ucordiumv1.KindUserSecret,
		common:  req.Common,
	}
	var err error

	doListReq.filters, err = appendRefFilter(doListReq.filters, req.UserRef, nil, "status.userRef")
	if err != nil {
		return nil, err
	}

	if req.Type != cordiumv1.UserSecret_Spec_DEFAULT {
		doListReq.filters = append(doListReq.filters,
			goqu.L(colSpecType).Eq(req.Type.String()))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return ret.(*cordiumv1.UserSecretList), nil
}

func (s *srvCordium) ListRegion(ctx context.Context, req *vcordiumv1.ListRegionOptions) (*cordiumv1.RegionList, error) {

	doListReq := &doListReq{
		api:     ucorev1.API,
		version: ucorev1.Version,
		kind:    ucorev1.KindRegion,
		common:  req.Common,
	}

	if req.IsEnabled {
		doListReq.filters = append(doListReq.filters,
			goqu.L(fmt.Sprintf(`%s = true`, colStatusExtCordiumIsEnabled)))
	}

	ret, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return toCordiumRegionList(ret.(*corev1.RegionList)), nil
}

func toCordiumRegionList(lst *corev1.RegionList) *cordiumv1.RegionList {
	ret := &cordiumv1.RegionList{
		ApiVersion:       ucordiumv1.APIVersion,
		Kind:             "RegionList",
		ListResponseMeta: lst.ListResponseMeta,
	}

	for _, itm := range lst.Items {
		ret.Items = append(ret.Items, &cordiumv1.Region{
			ApiVersion: ucordiumv1.APIVersion,
			Kind:       ucorev1.KindRegion,
			Metadata:   itm.Metadata,
			Spec:       &cordiumv1.Region_Spec{},
			Status:     &cordiumv1.Region_Status{},
		})
	}

	return ret
}

type srvRisk struct {
	s *Server
	vriskv1.UnimplementedResourceServiceServer
}

func (s *srvRisk) GetDetectionRuleSummary(ctx context.Context, req *vriskv1.GetDetectionRuleSummaryRequest) (*vriskv1.GetDetectionRuleSummaryResponse, error) {
	return s.s.getSummaryRiskDetectionRule(ctx, req)
}

func (s *srvRisk) GetResponsePolicySummary(ctx context.Context, req *vriskv1.GetResponsePolicySummaryRequest) (*vriskv1.GetResponsePolicySummaryResponse, error) {
	return s.s.getSummaryRiskResponsePolicy(ctx, req)
}

func (s *srvRisk) GetResponseActionSummary(ctx context.Context, req *vriskv1.GetResponseActionSummaryRequest) (*vriskv1.GetResponseActionSummaryResponse, error) {
	return s.s.getSummaryRiskResponseAction(ctx, req)
}

func (s *srvRisk) GetResponseActionDataPoint(ctx context.Context, req *vriskv1.GetResponseActionDataPointRequest) (*vriskv1.GetDataPointResponse, error) {
	return s.s.getResponseActionDataPoint(ctx, req)
}

func (s *srvRisk) ListResponseActionTop(ctx context.Context, req *vriskv1.ListResponseActionTopRequest) (*vriskv1.ListResponseActionTopResponse, error) {
	return s.s.listResponseActionTop(ctx, req)
}

func (s *srvRisk) ListDetectionRule(ctx context.Context, req *vriskv1.ListDetectionRuleOptions) (*riskv1.DetectionRuleList, error) {

	doListReq := &doListReq{
		api:     uriskv1.API,
		version: uriskv1.Version,
		kind:    uriskv1.KindDetectionRule,
		common:  req.Common,
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecIsDisabled).IsTrue())
	}

	if req.IsEnabled {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecIsDisabled).IsNotTrue())
	}

	if req.Type != vriskv1.ListDetectionRuleOptions_TYPE_UNSET {
		key, err := getDetectionRuleTypeKey(req.Type)
		if err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters, goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecKeys), key))
	}

	if req.Mode != riskv1.DetectionRule_Spec_MODE_UNSET {
		doListReq.filters = append(doListReq.filters, goqu.L(getDetectionRuleModeExpr()).Eq(req.Mode.String()))
	}

	if req.Severity != riskv1.Severity_SEVERITY_UNSET {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecSeverity).Eq(req.Severity.String()))
	}

	if req.Target != riskv1.EntityRisk_KIND_UNSET {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecRiskTarget).Eq(req.Target.String()))
	}

	if req.HasNoTarget {
		doListReq.filters = append(doListReq.filters, goqu.L(getDetectionRuleNoTargetExpr()))
	}

	if req.MitreTechniqueID != "" {
		filter, err := getMitreTechniqueFilter(req.MitreTechniqueID)
		if err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters, filter)
	}

	if req.HasNoMitreTechnique {
		doListReq.filters = append(doListReq.filters, goqu.L(getDetectionRuleNoMitreTechniqueExpr()))
	}

	itemList, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return itemList.(*riskv1.DetectionRuleList), nil
}

func (s *srvRisk) ListResponsePolicy(ctx context.Context, req *vriskv1.ListResponsePolicyOptions) (*riskv1.ResponsePolicyList, error) {

	doListReq := &doListReq{
		api:     uriskv1.API,
		version: uriskv1.Version,
		kind:    uriskv1.KindResponsePolicy,
		common:  req.Common,
	}

	if req.IsDisabled {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecIsDisabled).IsTrue())
	}

	if req.IsEnabled {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecIsDisabled).IsNotTrue())
	}

	if req.Mode != riskv1.ResponsePolicy_Spec_MODE_UNSET {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecMode).Eq(req.Mode.String()))
	}

	if req.Target != riskv1.EntityRisk_KIND_UNSET {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecTarget).Eq(req.Target.String()))
	}

	if req.EffectType != vriskv1.EffectType_EFFECT_TYPE_UNSET {
		key, err := getEffectTypeKey(req.EffectType)
		if err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters, goqu.L(getResponsePolicyEffectExpr(key)))
	}

	if req.DetectionRuleRef != nil {
		filter, err := getResponsePolicyDetectionRuleFilter(req.DetectionRuleRef)
		if err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters, filter)
	}

	itemList, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return itemList.(*riskv1.ResponsePolicyList), nil
}

func (s *srvRisk) ListResponseAction(ctx context.Context, req *vriskv1.ListResponseActionOptions) (*riskv1.ResponseActionList, error) {

	doListReq := &doListReq{
		api:     uriskv1.API,
		version: uriskv1.Version,
		kind:    uriskv1.KindResponseAction,
		common:  req.Common,
		orderBy: getResponseActionOrderByExpr(req.OrderBy),
	}
	var err error

	doListReq.filters, err = getAccessRefFilters([]*accessRefFilter{
		{ref: req.UserRef, pth: "status.userRef"},
		{ref: req.SessionRef, pth: "spec.entityRef"},
		{ref: req.ResponsePolicyRef, pth: "status.responsePolicyRef"},
		{ref: req.DetectionRef, pth: "spec.detectionRef"},
		{ref: req.DetectionRuleRef, pth: "status.detectionRuleRef"},
		{ref: req.CreatorRef, pth: "status.creatorRef"},
		{ref: req.ApproverRef, pth: "status.approval.userRef"},
	})
	if err != nil {
		return nil, err
	}

	if req.SessionRef != nil {
		doListReq.filters = append(doListReq.filters, goqu.L(colSpecEntityKind).Eq(ucorev1.KindSession))
	}

	if req.State != riskv1.ResponseAction_Status_STATE_UNSET {
		doListReq.filters = append(doListReq.filters, goqu.L(colStatusState).Eq(req.State.String()))
	}

	if req.EffectType != vriskv1.EffectType_EFFECT_TYPE_UNSET {
		key, err := getEffectTypeKey(req.EffectType)
		if err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters, goqu.L(fmt.Sprintf(`list_contains(%s, ?)`, colSpecEffectKeys), key))
	}

	if req.Target != riskv1.EntityRisk_KIND_UNSET {
		kind, err := getEntityKind(req.Target)
		if err != nil {
			return nil, err
		}

		doListReq.filters = append(doListReq.filters, goqu.L(colSpecEntityKind).Eq(kind))
	}

	switch req.Origin {
	case vriskv1.ListResponseActionOptions_ORIGIN_UNSET:
	case vriskv1.ListResponseActionOptions_RESPONSE_POLICY:
		doListReq.filters = append(doListReq.filters, goqu.L(colResponsePolicyUID).IsNotNull())
	case vriskv1.ListResponseActionOptions_USER:
		doListReq.filters = append(doListReq.filters, goqu.L(colResponsePolicyUID).IsNull())
	default:
		return nil, grpcutils.InvalidArg("Invalid origin")
	}

	if req.Severity != riskv1.Severity_SEVERITY_UNSET {
		doListReq.filters = append(doListReq.filters, goqu.L(colStatusSeverity).Eq(req.Severity.String()))
	}

	if req.WasApplied {
		doListReq.filters = append(doListReq.filters, goqu.L(colStatusAppliedAt).IsNotNull())
	}

	if req.IsApprovalExpiringSoon {
		now := time.Now().UTC()
		doListReq.filters = append(doListReq.filters, goqu.L(getResponseActionApprovalExpiringSoonExpr(),
			now, now.Add(getDurationOr(req.ExpiringWithin, responseActionApprovalExpiringSoonDuration))))
	}

	itemList, err := s.s.doList(ctx, doListReq)
	if err != nil {
		return nil, err
	}

	return itemList.(*riskv1.ResponseActionList), nil
}
