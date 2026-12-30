// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package dirsync

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"net/http"
	"regexp"
	"strings"

	"slices"

	"github.com/asaskevich/govalidator"
	"github.com/gosimple/slug"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/metricutils"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/middlewares"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/admin"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/structpb"
)

const directoryOwnedAnnotation = "octelium.com/directory-provider-owned"

const maxNameLen = 40
const sessionNameSuffixLen = 7
const nameTagLen = 10

const userSchemaPrefix = "urn:ietf:params:scim:schemas:core:2.0:User:"

var rgxEmailPath = regexp.MustCompile(`(?i)^emails\s*\[\s*(?:type\s+eq\s*"([^"]+)"|primary\s+eq\s*(?:true|"true"))\s*\]\s*(\.\s*value)?$`)

func (s *server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()

	reqCtx := middlewares.GetCtxRequestContext(ctx)

	scimUser, err := s.unmarshalUserSCIMFromReqBody(r, w)
	if err != nil {
		s.setErrorInvalidBody(w, err)
		return
	}
	if strings.TrimSpace(scimUser.UserName) == "" {
		s.setErrorBadRequestWithErr(w, scimTypeInvalidValue, errors.Errorf("userName is required"))
		return
	}

	for _, name := range slices.Compact([]string{
		s.genUserName(scimUser, reqCtx.DirectoryProvider),
		genFullName(scimUser.UserName, reqCtx.DirectoryProvider),
	}) {
		_, err := s.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{
			Name: name,
		})
		if err == nil {
			s.setErrorAlreadyExists(w, err)
			return
		}
		if !grpcerr.IsNotFound(err) && !grpcerr.IsInvalidArg(err) {
			s.setErrorInternal(w, err)
			return
		}
	}

	zap.L().Debug("got req", zap.Any("scimUser", scimUser), zap.Any("idp", reqCtx.DirectoryProvider))

	dpUser := &enterprisev1.DirectoryProviderUser{
		Metadata: &metav1.Metadata{
			Name: s.genUserName(scimUser, reqCtx.DirectoryProvider),
		},
		Spec: &enterprisev1.DirectoryProviderUser_Spec{},
		Status: &enterprisev1.DirectoryProviderUser_Status{
			DirectoryProviderRef: umetav1.GetObjectReference(reqCtx.DirectoryProvider),
		},
	}

	usr := &corev1.User{
		Metadata: &metav1.Metadata{
			Name: s.genUserName(scimUser, reqCtx.DirectoryProvider),
		},
		Spec: &corev1.User_Spec{
			Type: corev1.User_Spec_HUMAN,
		},
		Status: &corev1.User_Status{},
	}

	if err := s.setUser(ctx, scimUser, dpUser, usr, reqCtx.DirectoryProvider); err != nil {
		s.setErrorInternal(w, err)
		return
	}

	coreSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  s.octeliumC,
		IsEmbedded: true,
	})
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	directoryOwned := false
	if usr.Spec.Email != "" {
		usrList, err := s.octeliumC.CoreC().ListUser(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("spec.email", usr.Spec.Email),
			},
		})
		if err != nil {
			s.setErrorInternal(w, err)
			return
		}

		if len(usrList.Items) > 0 {
			defer s.lockUser(usrList.Items[0].Metadata.Uid)()

			usr, err = s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: usrList.Items[0].Metadata.Uid})
			if err != nil {
				s.setErrorInternal(w, err)
				return
			}

			directoryOwned = s.isDirectoryOwnedUser(ctx, usr.Metadata.Uid)
			if err := s.setUser(ctx, scimUser, dpUser, usr, reqCtx.DirectoryProvider); err != nil {
				s.setErrorInternal(w, err)
				return
			}
			if err := s.removeUnlinkedGroups(ctx, usr, reqCtx.DirectoryProvider); err != nil {
				s.setErrorInternal(w, err)
				return
			}

			usr, err = s.updateUser(ctx, usr)
			if err != nil {
				s.setErrorFromAPI(w, err)
				return
			}
		} else {
			usr, err = coreSrv.CreateUser(ctx, usr)
			if err != nil {
				s.setErrorFromAPI(w, err)
				return
			}
			directoryOwned = true
		}
	} else {
		usr, err = coreSrv.CreateUser(ctx, usr)
		if err != nil {
			s.setErrorFromAPI(w, err)
			return
		}
		directoryOwned = true
	}

	dpUser.Status.UserRef = umetav1.GetObjectReference(usr)
	if directoryOwned {
		dpUser.Metadata.Annotations = map[string]string{directoryOwnedAnnotation: "true"}
	}

	dpUser, err = s.octeliumC.EnterpriseC().CreateDirectoryProviderUser(ctx, dpUser)
	if err != nil {
		if grpcerr.AlreadyExists(err) {
			s.setErrorAlreadyExists(w, err)
			return
		}

		s.setErrorInternal(w, err)
		return
	}

	res, err := s.toUserSCIM(dpUser)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	w.Write(resBytes)
}

func (s *server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)
	dpUsr, err := s.getDPUserFromPath(r)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	scimUser, err := s.unmarshalUserSCIMFromReqBody(r, w)
	if err != nil {
		s.setErrorInvalidBody(w, err)
		return
	}

	defer s.lockUser(dpUsr.Status.GetUserRef().GetUid())()

	dpUsr, err = s.getDPUserFromPath(r)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	usr, err := s.getUserFromDPUser(ctx, dpUsr)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			s.setErrorNotFound(w, err)
			return
		}

		s.setErrorInternal(w, err)
		return
	}

	attrs := dpUsr.Status.Attrs
	oldUsr := pbutils.Clone(usr).(*corev1.User)
	if err := s.setUser(ctx, scimUser, dpUsr, usr, reqCtx.DirectoryProvider); err != nil {
		s.setErrorInternal(w, err)
		return
	}
	operation := metricutils.GetUserOperation(usr, oldUsr)

	_, err = s.updateUser(ctx, usr)
	if grpcerr.IsInvalidArg(err) && usr.Spec.IsDisabled {
		err = s.disableUser(ctx, dpUsr, attrs, err)
	}
	metricutils.AddChange(ctx, operation, err)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	dpUsr, err = s.octeliumC.EnterpriseC().UpdateDirectoryProviderUser(ctx, dpUsr)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	res, err := s.toUserSCIM(dpUsr)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)
}

func (s *server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()

	if _, err := s.getUID(r); err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	dpUsr, err := s.getDPUserFromPath(r)
	if err != nil {
		if !grpcerr.IsNotFound(err) {
			s.setErrorFromAPI(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
		return
	}

	owned := dpUsr.Metadata != nil &&
		dpUsr.Metadata.Annotations[directoryOwnedAnnotation] == "true"
	if !owned && dpUsr.Status != nil && dpUsr.Status.UserRef != nil {
		if usr, getErr := s.octeliumC.CoreC().GetUser(ctx,
			&rmetav1.GetOptions{Uid: dpUsr.Status.UserRef.Uid}); getErr == nil {
			owned = usr.Metadata.Name == dpUsr.Metadata.Name
		}
	}

	_, err = s.octeliumC.EnterpriseC().DeleteDirectoryProviderUser(ctx, &rmetav1.DeleteOptions{
		Uid: dpUsr.Metadata.Uid,
	})
	if err != nil && !grpcerr.IsNotFound(err) {
		s.setErrorInternal(w, err)
		return
	}

	if dpUsr.Status == nil || dpUsr.Status.UserRef == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	others, err := s.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx,
		&rmetav1.ListOptions{Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.userRef.uid", dpUsr.Status.UserRef.Uid),
		}})
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	if owned && len(others.Items) == 0 {
		_, err = s.octeliumC.CoreC().DeleteUser(ctx, &rmetav1.DeleteOptions{
			Uid: dpUsr.Status.UserRef.Uid,
		})
		if err != nil && !grpcerr.IsNotFound(err) {
			s.setErrorInternal(w, err)
			return
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *server) isDirectoryOwnedUser(ctx context.Context, uid string) bool {
	links, err := s.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx,
		&rmetav1.ListOptions{Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.userRef.uid", uid),
		}})
	if err != nil {
		return false
	}

	for _, link := range links.Items {
		if link.Metadata != nil &&
			link.Metadata.Annotations[directoryOwnedAnnotation] == "true" {
			return true
		}
	}

	return false
}

func (s *server) validateUserSCIM(i *resourceUser) error {
	if i == nil {
		return errors.Errorf("Nil SCIM User")
	}
	for idx, email := range i.Emails {
		if email == nil {
			return errors.Errorf("Nil SCIM User email at index %d", idx)
		}
	}
	for idx, photo := range i.Photos {
		if photo == nil {
			return errors.Errorf("Nil SCIM User photo at index %d", idx)
		}
	}
	return nil
}

func (s *server) unmarshalUserSCIMFromReqBody(r *http.Request, w http.ResponseWriter) (*resourceUser, error) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	scimUser := &resourceUser{}

	if err := json.Unmarshal(b, scimUser); err != nil {

		return nil, err
	}
	if err := s.validateUserSCIM(scimUser); err != nil {
		return nil, err
	}

	return scimUser, nil
}

func (s *server) getUserFromSCIM(i *resourceUser, dp *enterprisev1.DirectoryProvider) (*corev1.User, error) {
	if err := s.validateUserSCIM(i); err != nil {
		return nil, err
	}

	ret := &corev1.User{
		Metadata: &metav1.Metadata{
			Name:        s.genUserName(i, dp),
			DisplayName: i.DisplayName,
			PicURL: func() string {
				if idx := slices.IndexFunc(i.Photos, func(itm *resourceUserPhoto) bool {
					return (itm.Value != "" && govalidator.IsURL(itm.Value)) && (itm.Primary || itm.Type == "photo")
				}); idx >= 0 {
					return i.Photos[idx].Value
				}

				return ""
			}(),
		},
		Spec: &corev1.User_Spec{
			Type: corev1.User_Spec_HUMAN,
			Info: &corev1.User_Spec_Info{
				Locale:    i.Locale,
				FirstName: i.Name.GivenName,
				LastName:  i.Name.FamilyName,
			},
			IsDisabled: func() bool {
				ret := false
				if i.Active != nil {
					ret = !*i.Active
				}
				return ret
			}(),
		},
		Status: &corev1.User_Status{},
	}

	for _, email := range i.Emails {
		if email.Primary && email.Value != "" {
			ret.Spec.Email = getUserEmail(email.Value)
			break
		}
	}

	return ret, nil

}

func getUserEmail(arg string) string {
	if !govalidator.IsASCII(arg) {
		return arg
	}

	return strings.ToLower(arg)
}

func (s *server) toUserSCIM(i *enterprisev1.DirectoryProviderUser) (*resourceUser, error) {

	rscMap, err := pbutils.ConvertToMap(i.Status.Attrs)
	if err != nil {
		return nil, err
	}

	ret := &resourceUser{}
	rscBytes, err := json.Marshal(rscMap)
	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(rscBytes, ret); err != nil {
		return nil, err
	}

	ret.ID = i.Metadata.Uid
	ret.Schemas = []string{"urn:ietf:params:scim:schemas:core:2.0:User"}

	return ret, nil
}

func (s *server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")

	dpUsr, err := s.getDPUserFromPath(r)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	res, err := s.toUserSCIM(dpUsr)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)

}

func (s *server) handleListUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	filterArgs := r.URL.Query().Get("filter")
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	zap.L().Debug("New listUser req", zap.String("filter", filterArgs))

	filters := []*rmetav1.ListOptions_Filter{
		urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", reqCtx.DirectoryProvider.Metadata.Uid),
	}

	if filterArgs != "" {
		var attr, arg string
		for _, itm := range []string{"userName", "externalId"} {
			if val, ok := parseSCIMEqFilter(filterArgs, itm); ok {
				attr, arg = itm, val
				break
			}
		}
		if attr == "" {
			s.setErrorBadRequestWithErr(w, scimTypeInvalidFilter, errors.Errorf("Unsupported filter"))
			return
		}

		filters = append(filters, urscsrv.FilterFieldEQValStr(fmt.Sprintf("status.attrs.%s", attr), arg))
	}

	startIndex := getSCIMStartIndex(r)

	dpUsrList, err := s.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
		Filters:      filters,
		ItemsPerPage: getItemsPerPage(r),
		Paginate:     true,
		Page:         getBackendPage(r),
	})
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	res := &responseUserList{
		Schemas:      []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"},
		ItemsPerPage: int(getItemsPerPage(r)),
		StartIndex:   int(startIndex),
		TotalResults: int(dpUsrList.GetListResponseMeta().GetTotalCount()),
		Resources:    []resourceUser{},
	}

	for _, itm := range dpUsrList.Items {
		scimUser, err := s.toUserSCIM(itm)
		if err != nil {
			s.setErrorInternal(w, err)
			return
		}
		res.Resources = append(res.Resources, *scimUser)
	}

	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)
}

func (s *server) handlePatchUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	dpUsr, err := s.getDPUserFromPath(r)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		s.setErrorInvalidBody(w, err)
		return
	}

	req := &patchRequest{}
	if err := json.Unmarshal(b, req); err != nil {
		s.setErrorInvalidBody(w, err)
		return
	}

	zap.L().Debug("New user patch req", zap.Any("req", req))

	if len(req.Operations) == 0 {
		s.setErrorBadRequestWithErr(w, scimTypeInvalidSyntax, errors.Errorf("No Operations found"))
		return
	}

	if len(req.Operations) > 1000 {
		s.setErrorBadRequestWithErr(w, "", errors.Errorf("Too many Operations found"))
		return
	}

	defer s.lockUser(dpUsr.Status.GetUserRef().GetUid())()

	dpUsr, err = s.getDPUserFromPath(r)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	usr, err := s.getUserFromDPUser(ctx, dpUsr)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			s.setError(w, 404, "User not found")
			return
		}
		s.setErrorInternal(w, err)
		return
	}

	scimUsr, err := s.toUserSCIM(dpUsr)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	if err := s.validateUserSCIM(scimUsr); err != nil {
		s.setErrorInternal(w, err)
		return
	}

	emails := make([]*resourceUserEmail, 0, len(scimUsr.Emails))
	for _, itm := range scimUsr.Emails {
		email := *itm
		emails = append(emails, &email)
	}

	for _, op := range req.Operations {
		switch strings.ToLower(op.Op) {
		case "replace", "add":
			if err := s.applyUserPatchOperation(scimUsr, op); err != nil {
				s.setErrorBadRequestWithErr(w, scimTypeInvalidValue, err)
				return
			}
		case "remove":
			if err := s.removeUserPatchAttr(scimUsr, op); err != nil {
				s.setErrorBadRequestWithErr(w, scimTypeInvalidValue, err)
				return
			}
		default:
			s.setErrorBadRequestWithErr(w, scimTypeInvalidSyntax, errors.Errorf("Invalid patch operation type"))
			return
		}
	}

	attrs := dpUsr.Status.Attrs
	oldUsr := pbutils.Clone(usr).(*corev1.User)
	if err := s.setUser(ctx, scimUsr, dpUsr, usr, reqCtx.DirectoryProvider); err != nil {
		s.setErrorInternal(w, err)
		return
	}
	operation := metricutils.GetUserOperation(usr, oldUsr)

	_, err = s.updateUser(ctx, usr)
	if grpcerr.IsInvalidArg(err) && usr.Spec.IsDisabled {
		zap.L().Warn("Could not update a disabled User. Trying again with its current emails",
			zap.String("userUID", usr.Metadata.Uid), zap.Error(err))

		scimUsr.Emails = emails
		if err := s.setUser(ctx, scimUsr, dpUsr, usr, reqCtx.DirectoryProvider); err != nil {
			s.setErrorInternal(w, err)
			return
		}
		_, err = s.updateUser(ctx, usr)
		if grpcerr.IsInvalidArg(err) {
			err = s.disableUser(ctx, dpUsr, attrs, err)
		}
	}
	metricutils.AddChange(ctx, operation, err)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	dpUsr, err = s.octeliumC.EnterpriseC().UpdateDirectoryProviderUser(ctx, dpUsr)
	if err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	res, err := s.toUserSCIM(dpUsr)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)
}

func (s *server) applyUserPatchOperation(scimUsr *resourceUser, op patchRequestOperations) error {
	if op.Path != "" {
		return s.setUserPatchAttr(scimUsr, op.Op, op.Path, op.Value)
	}

	attrs, ok := op.Value.(map[string]any)
	if !ok {
		return errors.Errorf("value must be an object")
	}

	for _, key := range slices.Sorted(maps.Keys(attrs)) {
		if err := s.setUserPatchAttr(scimUsr, op.Op, key, attrs[key]); err != nil {
			return err
		}
	}

	return nil
}

func (s *server) setUserPatchAttr(scimUsr *resourceUser, op, path string, value any) error {
	path = getPatchPath(path, userSchemaPrefix)
	getStr := func() (string, error) {
		val, ok := value.(string)
		if !ok {
			return "", errors.Errorf("%s must be a string", path)
		}
		return val, nil
	}

	switch strings.ToLower(path) {
	case "emails":
		return setPatchEmails(scimUsr, op, value)
	case "externalid":
		if value == nil {
			return nil
		}
		val, err := getStr()
		if err != nil {
			return err
		}
		scimUsr.ExternalID = val
	case "username":
		val, err := getStr()
		if err != nil {
			return err
		}
		if strings.TrimSpace(val) == "" {
			return errors.Errorf("userName is required")
		}
		scimUsr.UserName = val
	case "active":
		val, ok := getPatchBool(value)
		if !ok {
			return errors.Errorf("active must be a boolean")
		}
		scimUsr.Active = &val
	case "displayname":
		val, err := getStr()
		if err != nil {
			return err
		}
		scimUsr.DisplayName = val
	case "locale":
		val, err := getStr()
		if err != nil {
			return err
		}
		scimUsr.Locale = val
	case "name.givenname":
		val, err := getStr()
		if err != nil {
			return err
		}
		scimUsr.Name.GivenName = val
	case "name.familyname":
		val, err := getStr()
		if err != nil {
			return err
		}
		scimUsr.Name.FamilyName = val
	case "name.formatted":
		val, err := getStr()
		if err != nil {
			return err
		}
		scimUsr.Name.Formatted = val
	case "name":
		attrs, ok := value.(map[string]any)
		if !ok {
			return errors.Errorf("name must be an object")
		}
		for key, val := range attrs {
			switch strings.ToLower(key) {
			case "givenname", "familyname", "formatted":
				if err := s.setUserPatchAttr(scimUsr, op, "name."+key, val); err != nil {
					return err
				}
			}
		}
	default:
		if match := rgxEmailPath.FindStringSubmatch(path); match != nil && match[2] != "" {
			val, err := getStr()
			if err != nil {
				return err
			}
			setPatchEmail(scimUsr, match[1], val)
		}
	}

	return nil
}

func (s *server) removeUserPatchAttr(scimUsr *resourceUser, op patchRequestOperations) error {
	path := getPatchPath(op.Path, userSchemaPrefix)

	switch strings.ToLower(path) {
	case "externalid", "displayname", "locale", "name.givenname", "name.familyname", "name.formatted":
		return s.setUserPatchAttr(scimUsr, op.Op, path, "")
	case "name":
		if op.Value == nil {
			scimUsr.Name = resourceUserName{}
		}
	case "emails":
		if op.Value == nil {
			scimUsr.Emails = nil
		}
	default:
		if match := rgxEmailPath.FindStringSubmatch(path); match != nil {
			scimUsr.Emails = slices.DeleteFunc(scimUsr.Emails, func(itm *resourceUserEmail) bool {
				return isPatchEmail(itm, match[1])
			})
		}
	}

	return nil
}

func getPatchPath(path, schemaPrefix string) string {
	path = strings.TrimSpace(path)
	if len(path) > len(schemaPrefix) && strings.EqualFold(path[:len(schemaPrefix)], schemaPrefix) {
		return path[len(schemaPrefix):]
	}

	return path
}

func isPatchEmail(email *resourceUserEmail, emailType string) bool {
	if emailType == "" {
		return email.Primary
	}

	return strings.EqualFold(email.Type, emailType)
}

func hasPrimaryEmail(emails []*resourceUserEmail) bool {
	return slices.ContainsFunc(emails, func(itm *resourceUserEmail) bool {
		return itm.Primary
	})
}

func setPatchEmail(scimUsr *resourceUser, emailType, value string) {
	found := false
	for _, email := range scimUsr.Emails {
		if isPatchEmail(email, emailType) {
			email.Value = value
			found = true
		}
	}

	if !found && value != "" {
		addPatchEmail(scimUsr, &resourceUserEmail{
			Type:    emailType,
			Value:   value,
			Primary: emailType == "",
		})
	}
}

func setPatchEmails(scimUsr *resourceUser, op string, value any) error {
	if value == nil {
		return nil
	}

	emails, err := getPatchEmails(value)
	if err != nil {
		return err
	}
	if len(emails) == 0 {
		return nil
	}

	if strings.EqualFold(op, "add") {
		for _, email := range emails {
			addPatchEmail(scimUsr, email)
		}
		return nil
	}

	keepPrimaryEmail(emails, scimUsr.Emails)
	scimUsr.Emails = emails

	return nil
}

func addPatchEmail(scimUsr *resourceUser, email *resourceUserEmail) {
	idx := slices.IndexFunc(scimUsr.Emails, func(itm *resourceUserEmail) bool {
		return strings.EqualFold(itm.Value, email.Value) && strings.EqualFold(itm.Type, email.Type)
	})
	if idx >= 0 {
		email.Primary = email.Primary || scimUsr.Emails[idx].Primary
	} else if strings.EqualFold(email.Type, "work") && !hasPrimaryEmail(scimUsr.Emails) {
		email.Primary = true
	}

	if email.Primary {
		for _, itm := range scimUsr.Emails {
			itm.Primary = false
		}
	}

	if idx >= 0 {
		scimUsr.Emails[idx] = email
		return
	}
	scimUsr.Emails = append(scimUsr.Emails, email)
}

func keepPrimaryEmail(emails, curEmails []*resourceUserEmail) {
	idx := slices.IndexFunc(curEmails, func(itm *resourceUserEmail) bool {
		return itm.Primary && itm.Value != ""
	})
	if idx < 0 || hasPrimaryEmail(emails) {
		return
	}

	cur := curEmails[idx]
	var matches []*resourceUserEmail
	for _, itm := range emails {
		if strings.EqualFold(itm.Value, cur.Value) {
			itm.Primary = true
			return
		}
		if itm.Type == "" || cur.Type == "" || strings.EqualFold(itm.Type, cur.Type) {
			matches = append(matches, itm)
		}
	}
	if len(matches) == 1 {
		matches[0].Primary = true
	}
}

func getPatchEmails(value any) ([]*resourceUserEmail, error) {
	items, ok := value.([]any)
	if !ok {
		items = []any{value}
	}

	ret := make([]*resourceUserEmail, 0, len(items))
	for _, itm := range items {
		attrs, ok := itm.(map[string]any)
		if !ok {
			return nil, errors.Errorf("email must be an object")
		}

		email := &resourceUserEmail{}
		for key, val := range attrs {
			str, isStr := val.(string)
			switch strings.ToLower(key) {
			case "value":
				if !isStr && val != nil {
					return nil, errors.Errorf("email value must be a string")
				}
				email.Value = str
			case "type":
				email.Type = str
			case "display":
				email.Display = str
			case "primary":
				email.Primary, _ = getPatchBool(val)
			}
		}
		if email.Value != "" {
			ret = append(ret, email)
		}
	}

	return ret, nil
}

func getPatchBool(value any) (bool, bool) {
	switch val := value.(type) {
	case bool:
		return val, true
	case string:
		switch strings.ToLower(val) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}

	return false, false
}

func parseSCIMEqFilter(filter, attr string) (string, bool) {
	attrName, rest, ok := strings.Cut(strings.TrimSpace(filter), " ")
	if !ok || !strings.EqualFold(attrName, attr) {
		return "", false
	}

	op, arg, ok := strings.Cut(strings.TrimSpace(rest), " ")
	if !ok || !strings.EqualFold(op, "eq") {
		return "", false
	}

	arg = strings.TrimSpace(arg)
	arg = strings.TrimPrefix(arg, `"`)
	arg = strings.TrimSuffix(arg, `"`)

	return arg, true
}

func (s *server) lockUser(uid string) func() {
	mu := &s.userLocks[crc32.ChecksumIEEE([]byte(uid))%uint32(len(s.userLocks))]
	mu.Lock()

	return mu.Unlock
}

func (s *server) getUserFromDPUser(ctx context.Context, dpu *enterprisev1.DirectoryProviderUser) (*corev1.User, error) {

	return s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
		Uid: dpu.Status.UserRef.Uid,
	})
}

func (s *server) updateUser(ctx context.Context, usr *corev1.User) (*corev1.User, error) {
	coreSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  s.octeliumC,
		IsEmbedded: true,
	})
	if err != nil {
		return nil, err
	}

	ret, err := coreSrv.UpdateUser(ctx, usr)
	if err == nil || !grpcerr.IsInvalidArg(err) {
		return ret, err
	}

	isRemoved, refErr := s.removeDeletedUserRefs(ctx, usr)
	if refErr != nil {
		return nil, refErr
	}
	if !isRemoved {
		return nil, err
	}

	return coreSrv.UpdateUser(ctx, usr)
}

func (s *server) disableUser(ctx context.Context, dpUsr *enterprisev1.DirectoryProviderUser,
	attrs *structpb.Struct, updateErr error) error {
	usr, err := s.getUserFromDPUser(ctx, dpUsr)
	if err != nil {
		return err
	}

	zap.L().Warn("Could not update a disabled User. Disabling it with its current profile",
		zap.String("userUID", usr.Metadata.Uid), zap.Error(updateErr))

	attrsMap := attrs.AsMap()
	attrsMap["active"] = false
	dpUsr.Status.Attrs, err = pbutils.MapToStruct(attrsMap)
	if err != nil {
		return err
	}

	usr.Spec.IsDisabled = true
	_, err = s.updateUser(ctx, usr)

	return err
}

func (s *server) removeUnlinkedGroups(ctx context.Context, usr *corev1.User, dp *enterprisev1.DirectoryProvider) error {
	links, err := s.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldEQValStr("status.userRef.uid", usr.Metadata.Uid),
			urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", dp.Metadata.Uid),
		},
	})
	if err != nil {
		return err
	}
	if len(links.Items) > 0 {
		return nil
	}

	groups := make([]string, 0, len(usr.Spec.Groups))
	for _, name := range usr.Spec.Groups {
		grpList, err := s.octeliumC.EnterpriseC().ListDirectoryProviderGroup(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.groupRef.name", name),
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", dp.Metadata.Uid),
			},
		})
		if err != nil {
			return err
		}
		if len(grpList.Items) == 0 {
			groups = append(groups, name)
		}
	}
	usr.Spec.Groups = groups

	return nil
}

func (s *server) removeDeletedUserRefs(ctx context.Context, usr *corev1.User) (bool, error) {
	groups, err := getExisting(usr.Spec.Groups, func(name string) error {
		_, err := s.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{Name: name})
		return err
	})
	if err != nil {
		return false, err
	}

	policies := make([]string, 0, len(usr.Spec.GetAuthorization().GetPolicies()))
	for _, name := range usr.Spec.GetAuthorization().GetPolicies() {
		names, err := apivalidation.GetNameAndParents(name)
		if err != nil {
			return false, grpcutils.InvalidArgWithErr(err)
		}

		names, err = getExisting(names, func(name string) error {
			_, err := s.octeliumC.CoreC().GetPolicy(ctx, &rmetav1.GetOptions{Name: name})
			return err
		})
		if err != nil {
			return false, err
		}
		if len(names) > 0 {
			policies = append(policies, names[0])
		}
	}

	identities, err := getExisting(usr.Spec.GetAuthentication().GetIdentities(),
		func(itm *corev1.User_Spec_Authentication_Identity) error {
			_, err := s.octeliumC.CoreC().GetIdentityProvider(ctx, &rmetav1.GetOptions{Name: itm.IdentityProvider})
			return err
		})
	if err != nil {
		return false, err
	}

	if slices.Equal(groups, usr.Spec.Groups) &&
		slices.Equal(policies, usr.Spec.GetAuthorization().GetPolicies()) &&
		len(identities) == len(usr.Spec.GetAuthentication().GetIdentities()) {
		return false, nil
	}

	zap.L().Warn("Removing references to deleted resources from User",
		zap.String("userUID", usr.Metadata.Uid),
		zap.Strings("groups", usr.Spec.Groups), zap.Strings("existingGroups", groups),
		zap.Strings("policies", usr.Spec.GetAuthorization().GetPolicies()), zap.Strings("existingPolicies", policies),
		zap.Any("identities", usr.Spec.GetAuthentication().GetIdentities()), zap.Any("existingIdentities", identities))

	usr.Spec.Groups = groups
	if usr.Spec.Authorization != nil {
		usr.Spec.Authorization.Policies = policies
	}
	if usr.Spec.Authentication != nil {
		usr.Spec.Authentication.Identities = identities
	}

	return true, nil
}

func getExisting[T any](items []T, get func(itm T) error) ([]T, error) {
	ret := make([]T, 0, len(items))
	for _, itm := range items {
		if err := get(itm); err != nil {
			if grpcerr.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		ret = append(ret, itm)
	}

	return ret, nil
}

func getName(arg string) string {
	name := slug.Make(arg)

	return fmt.Sprintf("%s-%s", name, utilrand.GetRandomStringLowercase(4))
}

func (s *server) setUser(ctx context.Context,
	scimUser *resourceUser,
	dpUsr *enterprisev1.DirectoryProviderUser, usr *corev1.User,
	dp *enterprisev1.DirectoryProvider) error {
	var err error

	scimUsrMap := make(map[string]any)
	scimUsrJSON, err := json.Marshal(scimUser)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(scimUsrJSON, &scimUsrMap); err != nil {
		return err
	}

	scimUsrAttrs, err := pbutils.MapToStruct(scimUsrMap)
	if err != nil {
		return err
	}
	dpUsr.Status.Attrs = scimUsrAttrs

	nUsr, err := s.getUserFromSCIM(scimUser, dp)
	if err != nil {
		return err
	}

	usr.Metadata.DisplayName = nUsr.Metadata.DisplayName
	usr.Metadata.PicURL = nUsr.Metadata.PicURL
	if usr.Spec.Info == nil {
		usr.Spec.Info = &corev1.User_Spec_Info{}
	}
	usr.Spec.Info.Locale = nUsr.Spec.Info.Locale
	usr.Spec.Info.FirstName = nUsr.Spec.Info.FirstName
	usr.Spec.Info.LastName = nUsr.Spec.Info.LastName
	usr.Spec.Email = nUsr.Spec.Email
	usr.Spec.IsDisabled = nUsr.Spec.IsDisabled

	return nil
}

func (s *server) getUID(r *http.Request) (string, error) {
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 1 {
		return "", grpcutils.NotFound("Invalid URL path")
	}

	slices.Reverse(parts)
	uid := parts[0]
	if !govalidator.IsUUIDv4(uid) {
		return "", grpcutils.NotFound("Invalid UID")
	}

	return uid, nil
}

func (s *server) getDPUserFromPath(r *http.Request) (*enterprisev1.DirectoryProviderUser, error) {

	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	uid, err := s.getUID(r)
	if err != nil {
		return nil, err
	}

	ret, err := s.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{
		Uid: uid,
	})
	if err != nil {
		return nil, err
	}

	if ret.Status.DirectoryProviderRef.Uid != reqCtx.DirectoryProvider.Metadata.Uid {
		return nil, grpcutils.NotFound("")
	}

	return ret, nil
}

func (s *server) genUserName(u *resourceUser, dp *enterprisev1.DirectoryProvider) string {
	return genName(u.UserName, dp, maxNameLen-sessionNameSuffixLen)
}

func (s *server) genGroupName(u *resourceGroup, dp *enterprisev1.DirectoryProvider) string {
	return genName(u.DisplayName, dp, maxNameLen)
}

func genFullName(arg string, dp *enterprisev1.DirectoryProvider) string {
	return fmt.Sprintf("%s-%s", dp.Status.Id, slug.Make(arg))
}

func genName(arg string, dp *enterprisev1.DirectoryProvider, maxLen int) string {
	name := genFullName(arg, dp)
	if isValidName(name) {
		return name
	}

	sum := sha256.Sum256([]byte(strings.ToLower(arg)))
	tag := strings.ToLower(base32.HexEncoding.EncodeToString(sum[:]))[:nameTagLen]

	label := slug.Make(strings.ReplaceAll(arg, "_", "-"))
	label = strings.Trim(label[:min(len(label), max(maxLen-len(dp.Status.Id)-len(tag)-2, 0))], "-")
	if label == "" {
		return fmt.Sprintf("%s-%s", dp.Status.Id, tag)
	}

	return fmt.Sprintf("%s-%s-%s", dp.Status.Id, label, tag)
}

func isValidName(name string) bool {
	return apivalidation.ValidateName(name, 0, 0) == nil
}
