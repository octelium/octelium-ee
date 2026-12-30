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
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"time"

	"slices"

	"github.com/asaskevich/govalidator"
	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/metricutils"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/middlewares"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

const groupSchemaPrefix = "urn:ietf:params:scim:schemas:core:2.0:Group:"

var rgxMemberPath = regexp.MustCompile(`(?i)^members\s*\[\s*value\s+eq\s*(?:"([^"]*)"|'([^']*)')`)

func (s *server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	scimGroup, err := s.unmarshalGroupSCIMFromReqBody(r, w)
	if err != nil {
		s.setErrorInvalidBody(w, err)
		return
	}
	if strings.TrimSpace(scimGroup.DisplayName) == "" {
		s.setErrorBadRequestWithErr(w, scimTypeInvalidValue, errors.Errorf("displayName is required"))
		return
	}

	zap.L().Debug("got create req", zap.Any("scimGroup", scimGroup), zap.Any("idp", reqCtx.DirectoryProvider))

	for _, name := range slices.Compact([]string{
		s.genGroupName(scimGroup, reqCtx.DirectoryProvider),
		genFullName(scimGroup.DisplayName, reqCtx.DirectoryProvider),
	}) {
		_, err := s.octeliumC.EnterpriseC().GetDirectoryProviderGroup(ctx, &rmetav1.GetOptions{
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

	dpGroup := &enterprisev1.DirectoryProviderGroup{
		Metadata: &metav1.Metadata{
			Name: s.genGroupName(scimGroup, reqCtx.DirectoryProvider),
		},
		Spec: &enterprisev1.DirectoryProviderGroup_Spec{},
		Status: &enterprisev1.DirectoryProviderGroup_Status{
			DirectoryProviderRef: umetav1.GetObjectReference(reqCtx.DirectoryProvider),
		},
	}

	group := &corev1.Group{
		Metadata: &metav1.Metadata{
			Name: s.genGroupName(scimGroup, reqCtx.DirectoryProvider),
		},
		Spec:   &corev1.Group_Spec{},
		Status: &corev1.Group_Status{},
	}

	{
		groupList, err := s.octeliumC.EnterpriseC().ListDirectoryProviderGroup(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.attrs.displayName", scimGroup.DisplayName),
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", reqCtx.DirectoryProvider.Metadata.Uid),
			},
		})
		if err != nil {
			s.setErrorInternal(w, err)
			return
		}

		if len(groupList.Items) > 0 {
			s.setErrorWithType(w, http.StatusConflict, scimTypeUniqueness, "Group is already created")
			return
		}
	}

	group, err = s.getGroupFromSCIM(scimGroup, reqCtx.DirectoryProvider)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	if err := s.setGroup(ctx, scimGroup, dpGroup, group, reqCtx.DirectoryProvider); err != nil {
		s.setErrorInternal(w, err)
		return
	}

	group, err = s.octeliumC.CoreC().CreateGroup(ctx, group)
	if err != nil {
		zap.L().Debug("Could not create Group", zap.Error(err))
		s.setErrorInternal(w, err)
		return
	}

	dpGroup.Status.GroupRef = umetav1.GetObjectReference(group)

	dpGroup, err = s.octeliumC.EnterpriseC().CreateDirectoryProviderGroup(ctx, dpGroup)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	members, err := s.addGroupToMembers(ctx, scimGroup.Members, group, reqCtx.DirectoryProvider)
	if err != nil {
		zap.L().Warn("Created a Group without some of its members",
			zap.String("groupUID", group.Metadata.Uid), zap.Error(err))
	}

	res, err := s.toGroupSCIM(dpGroup)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	res.Members = members
	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	w.Write(resBytes)
}

func (s *server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	dpGroup, err := s.getDPGroupFromPath(r)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			s.setErrorNotFound(w, err)
			return
		}

		s.setErrorInternal(w, err)
		return
	}

	scimGroup, err := s.unmarshalGroupSCIMFromReqBody(r, w)
	if err != nil {
		s.setErrorInvalidBody(w, err)
		return
	}
	if len(scimGroup.Members) > 0 && !slices.ContainsFunc(scimGroup.Members, func(member resourceGroupMember) bool {
		return govalidator.IsUUIDv4(member.Value)
	}) {
		s.setErrorBadRequestWithErr(w, scimTypeInvalidValue, errors.Errorf("No valid member UID found"))
		return
	}

	group, err := s.getGroupFromDPGroup(ctx, dpGroup)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			s.setErrorNotFound(w, err)
			return
		}

		s.setErrorInternal(w, err)
		return
	}

	dpGroup, group, err = s.renameInvalidGroup(ctx, dpGroup, group, reqCtx.DirectoryProvider)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	oldGroup := pbutils.Clone(group).(*corev1.Group)
	if err := s.setGroup(ctx, scimGroup, dpGroup, group, reqCtx.DirectoryProvider); err != nil {
		s.setErrorInternal(w, err)
		return
	}
	operation := metricutils.GetGroupOperation(group, oldGroup)

	group, err = s.octeliumC.CoreC().UpdateGroup(ctx, group)
	metricutils.AddChange(ctx, operation, err)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	dpGroup, err = s.octeliumC.EnterpriseC().UpdateDirectoryProviderGroup(ctx, dpGroup)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	members, memberErr := s.addGroupToMembers(ctx, scimGroup.Members, group, reqCtx.DirectoryProvider)

	if scimGroup.Members != nil {
		memberUIDs := make([]string, 0, len(scimGroup.Members))
		for _, member := range scimGroup.Members {
			memberUIDs = append(memberUIDs, member.Value)
		}

		if err := s.removeGroupFromNonMembers(ctx, memberUIDs, group, reqCtx.DirectoryProvider); err != nil {
			zap.L().Warn("Could not remove Group from former members",
				zap.String("groupUID", group.Metadata.Uid), zap.Error(err))
			memberErr = err
		}
	}

	if memberErr != nil {
		s.setErrorInternal(w, memberErr)
		return
	}

	res, err := s.toGroupSCIM(dpGroup)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}
	res.Members = members
	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)
}

func (s *server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()

	if _, err := s.getUID(r); err != nil {
		s.setErrorFromAPI(w, err)
		return
	}

	dpGroup, err := s.getDPGroupFromPath(r)
	if err != nil {
		if !grpcerr.IsNotFound(err) {
			s.setErrorInternal(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)
		return
	}

	group, err := s.getGroupFromDPGroup(ctx, dpGroup)
	if err != nil && !grpcerr.IsNotFound(err) {
		s.setErrorInternal(w, err)
		return
	}
	if err == nil {
		if err := s.removeGroupFromAllUsers(ctx, group); err != nil {
			s.setErrorInternal(w, err)
			return
		}
	}

	_, err = s.octeliumC.CoreC().DeleteGroup(ctx, &rmetav1.DeleteOptions{
		Uid: dpGroup.Status.GroupRef.Uid,
	})
	if err != nil {
		if !grpcerr.IsNotFound(err) {
			s.setErrorInternal(w, err)
			return
		}
	}

	_, err = s.octeliumC.EnterpriseC().DeleteDirectoryProviderGroup(ctx, &rmetav1.DeleteOptions{
		Uid: dpGroup.Metadata.Uid,
	})
	if err != nil && !grpcerr.IsNotFound(err) {
		s.setErrorInternal(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *server) unmarshalGroupSCIMFromReqBody(r *http.Request, w http.ResponseWriter) (*resourceGroup, error) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	ret := &resourceGroup{}

	if err := json.Unmarshal(b, ret); err != nil {

		return nil, err
	}

	return ret, nil
}

func (s *server) getGroupFromSCIM(i *resourceGroup, dp *enterprisev1.DirectoryProvider) (*corev1.Group, error) {
	ret := &corev1.Group{
		Metadata: &metav1.Metadata{
			Name:        s.genGroupName(i, dp),
			DisplayName: getGroupDisplayName(i.DisplayName),
		},
		Spec:   &corev1.Group_Spec{},
		Status: &corev1.Group_Status{},
	}

	return ret, nil

}

const maxDisplayNameLen = 100

func getGroupDisplayName(arg string) string {
	if len(arg) <= maxDisplayNameLen {
		return arg
	}

	return strings.ToValidUTF8(arg[:maxDisplayNameLen], "")
}

func (s *server) toGroupSCIM(i *enterprisev1.DirectoryProviderGroup) (*resourceGroup, error) {

	rscMap, err := pbutils.ConvertToMap(i.Status.Attrs)
	if err != nil {
		return nil, err
	}

	ret := &resourceGroup{}
	rscBytes, err := json.Marshal(rscMap)
	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(rscBytes, ret); err != nil {
		return nil, err
	}

	ret.ID = i.Metadata.Uid
	ret.Schemas = []string{"urn:ietf:params:scim:schemas:core:2.0:Group"}

	return ret, nil
}

func (s *server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	dpGroup, err := s.getDPGroupFromPath(r)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			s.setErrorNotFound(w, err)
			return
		}
		s.setErrorInternal(w, err)
		return
	}

	res, err := s.toGroupSCIM(dpGroup)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	if isMembersExcluded(r) {
		res.Members = nil
	} else {
		s.setCurrentGroupMembers(ctx, res, dpGroup, reqCtx.DirectoryProvider)
	}

	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)
}

func isMembersExcluded(r *http.Request) bool {
	for _, itm := range strings.Split(r.URL.Query().Get("excludedAttributes"), ",") {
		if strings.EqualFold(getPatchPath(itm, groupSchemaPrefix), "members") {
			return true
		}
	}

	return false
}

const groupMembersTimeout = 10 * time.Second

func (s *server) setCurrentGroupMembers(ctx context.Context, scimGroup *resourceGroup,
	dpGroup *enterprisev1.DirectoryProviderGroup, dp *enterprisev1.DirectoryProvider) {
	ctx, cancel := context.WithTimeout(ctx, groupMembersTimeout)
	defer cancel()

	members, err := s.getCurrentGroupMembers(ctx, scimGroup.Members, dpGroup, dp)
	if err != nil {
		zap.L().Warn("Could not get the current members of a Group. Returning the last members set by its directory",
			zap.String("groupUID", dpGroup.Status.GetGroupRef().GetUid()), zap.Error(err))
		return
	}

	scimGroup.Members = members
}

func (s *server) getCurrentGroupMembers(ctx context.Context, lastMembers []resourceGroupMember,
	dpGroup *enterprisev1.DirectoryProviderGroup, dp *enterprisev1.DirectoryProvider) ([]resourceGroupMember, error) {
	usrList, err := s.octeliumC.CoreC().ListUser(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldIncludesValStr("spec.groups", dpGroup.Status.GetGroupRef().GetName()),
		},
	})
	if err != nil {
		return nil, err
	}

	links, err := s.listUserLinks(ctx, usrList.Items, dp)
	if err != nil {
		return nil, err
	}

	lastMembersMap := make(map[string]resourceGroupMember)
	for _, member := range lastMembers {
		lastMembersMap[member.Value] = member
	}

	ret := make([]resourceGroupMember, 0, len(usrList.Items))
	for _, usr := range usrList.Items {
		usrLinks := links[usr.Metadata.Uid]
		for _, link := range usrLinks {
			if member, ok := lastMembersMap[link.Metadata.Uid]; ok {
				ret = append(ret, member)
			} else if len(usrLinks) == 1 {
				ret = append(ret, resourceGroupMember{Value: link.Metadata.Uid})
			}
		}
	}

	return ret, nil
}

const maxUserLinkLookups = 100
const userLinksPerPage = 500

func (s *server) listUserLinks(ctx context.Context, usrs []*corev1.User,
	dp *enterprisev1.DirectoryProvider) (map[string][]*enterprisev1.DirectoryProviderUser, error) {
	ret := make(map[string][]*enterprisev1.DirectoryProviderUser)

	if len(usrs) <= maxUserLinkLookups {
		for _, usr := range usrs {
			links, err := s.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
				Filters: []*rmetav1.ListOptions_Filter{
					urscsrv.FilterFieldEQValStr("status.userRef.uid", usr.Metadata.Uid),
					urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", dp.Metadata.Uid),
				},
			})
			if err != nil {
				return nil, err
			}
			ret[usr.Metadata.Uid] = links.Items
		}

		return ret, nil
	}

	for _, usr := range usrs {
		ret[usr.Metadata.Uid] = nil
	}

	for page := uint32(0); ; page++ {
		links, err := s.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", dp.Metadata.Uid),
			},
			Paginate:     true,
			ItemsPerPage: userLinksPerPage,
			Page:         page,
		})
		if err != nil {
			return nil, err
		}

		for _, link := range links.Items {
			uid := link.Status.GetUserRef().GetUid()
			if _, ok := ret[uid]; ok {
				ret[uid] = append(ret[uid], link)
			}
		}

		if !links.GetListResponseMeta().GetHasMore() {
			return ret, nil
		}
	}
}

func (s *server) handleListGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	filterArgs := r.URL.Query().Get("filter")
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	filters := []*rmetav1.ListOptions_Filter{
		urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", reqCtx.DirectoryProvider.Metadata.Uid),
	}

	zap.L().Debug("New listGroup req", zap.String("filter", filterArgs))

	if filterArgs != "" {
		arg, ok := parseSCIMEqFilter(filterArgs, "displayName")
		if !ok {
			s.setErrorBadRequestWithErr(w, scimTypeInvalidFilter, errors.Errorf("Unsupported filter"))
			return
		}

		filters = append(filters, urscsrv.FilterFieldEQValStr("status.attrs.displayName", arg))
	}

	startIndex := getSCIMStartIndex(r)

	grpList, err := s.octeliumC.EnterpriseC().ListDirectoryProviderGroup(ctx, &rmetav1.ListOptions{
		Filters:      filters,
		ItemsPerPage: getItemsPerPage(r),
		Paginate:     true,
		Page:         getBackendPage(r),
	})
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	res := &responseGroupList{
		Schemas:      []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"},
		ItemsPerPage: int(getItemsPerPage(r)),
		StartIndex:   int(startIndex),
		TotalResults: int(grpList.GetListResponseMeta().GetTotalCount()),
		Resources:    []resourceGroup{},
	}

	excludeMembers := isMembersExcluded(r)
	for _, itm := range grpList.Items {
		scimGroup, err := s.toGroupSCIM(itm)
		if err != nil {
			s.setErrorInternal(w, err)
			return
		}
		if excludeMembers {
			scimGroup.Members = nil
		}
		res.Resources = append(res.Resources, *scimGroup)
	}

	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)
}

func (s *server) handlePatchGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	dpGroup, err := s.getDPGroupFromPath(r)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			s.setError(w, 404, "Group not found")
			return
		}
		s.setErrorInternal(w, err)
		return
	}

	group, err := s.getGroupFromDPGroup(ctx, dpGroup)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			s.setError(w, 404, "Group not found")
			return
		}
		s.setErrorInternal(w, err)
		return
	}

	dpGroup, group, err = s.renameInvalidGroup(ctx, dpGroup, group, reqCtx.DirectoryProvider)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	scimGroup, err := s.toGroupSCIM(dpGroup)
	if err != nil {
		s.setErrorInternal(w, err)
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

	zap.L().Debug("New group patch request", zap.Any("req", req))

	if len(req.Operations) == 0 {
		s.setErrorBadRequestWithErr(w, scimTypeInvalidSyntax, errors.Errorf("No Operations found"))
		return
	}

	if len(req.Operations) > 1000 {
		s.setErrorBadRequestWithErr(w, "", errors.Errorf("Too many Operations found"))
		return
	}

	patch := &groupPatch{
		isMember: make(map[string]bool),
	}

	for _, op := range req.Operations {
		var err error
		switch strings.ToLower(op.Op) {
		case "replace", "add":
			err = applyGroupPatchOperation(scimGroup, patch, op)
		case "remove":
			err = removeGroupPatchAttr(scimGroup, patch, op)
		default:
			s.setErrorBadRequestWithErr(w, scimTypeInvalidSyntax, errors.Errorf("Invalid patch operation type"))
			return
		}
		if err != nil {
			s.setErrorBadRequestWithErr(w, scimTypeInvalidValue, err)
			return
		}
	}

	if slices.ContainsFunc(patch.memberUIDs, func(memberUID string) bool {
		return !govalidator.IsUUIDv4(memberUID)
	}) {
		s.setErrorBadRequestWithErr(w, scimTypeInvalidValue, errors.Errorf("Invalid member UID"))
		return
	}

	memberErr := s.setGroupPatchMembers(ctx, patch, group, reqCtx.DirectoryProvider)

	if patch.isUpdated {
		oldGroup := pbutils.Clone(group).(*corev1.Group)
		if err := s.setGroup(ctx, scimGroup, dpGroup, group, reqCtx.DirectoryProvider); err != nil {
			s.setErrorInternal(w, err)
			return
		}
		operation := metricutils.GetGroupOperation(group, oldGroup)

		_, err := s.octeliumC.CoreC().UpdateGroup(ctx, group)
		metricutils.AddChange(ctx, operation, err)
		if err != nil {
			s.setErrorInternal(w, err)
			return
		}

		if _, err := s.octeliumC.EnterpriseC().UpdateDirectoryProviderGroup(ctx, dpGroup); err != nil {
			s.setErrorInternal(w, err)
			return
		}
	}

	if memberErr != nil {
		s.setErrorFromAPI(w, memberErr)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

type groupPatch struct {
	isUpdated  bool
	isReplaced bool
	memberUIDs []string
	isMember   map[string]bool
}

func (p *groupPatch) setMembers(memberUIDs []string, isMember bool) {
	for _, memberUID := range memberUIDs {
		if _, ok := p.isMember[memberUID]; !ok {
			p.memberUIDs = append(p.memberUIDs, memberUID)
		}
		p.isMember[memberUID] = isMember
	}
}

func (p *groupPatch) replaceMembers(memberUIDs []string) {
	p.isReplaced = true
	p.memberUIDs = nil
	p.isMember = make(map[string]bool)
	p.setMembers(memberUIDs, true)
}

func (s *server) setGroupPatchMembers(ctx context.Context,
	patch *groupPatch, grp *corev1.Group, dp *enterprisev1.DirectoryProvider) error {
	var retErr error

	memberUIDs := make([]string, 0, len(patch.memberUIDs))
	for _, memberUID := range patch.memberUIDs {
		if !patch.isMember[memberUID] {
			if err := s.removeGroupFromUser(ctx, memberUID, grp); err != nil && !grpcerr.IsNotFound(err) {
				zap.L().Warn("Could not remove Group from User",
					zap.String("memberUID", memberUID), zap.String("groupUID", grp.Metadata.Uid), zap.Error(err))
				retErr = err
			}
			continue
		}

		memberUIDs = append(memberUIDs, memberUID)
		if err := s.addGroupToUser(ctx, memberUID, grp, dp); err != nil {
			zap.L().Warn("Could not add Group to User",
				zap.String("memberUID", memberUID), zap.String("groupUID", grp.Metadata.Uid), zap.Error(err))
			if !grpcerr.IsNotFound(err) {
				retErr = err
			}
		}
	}

	if patch.isReplaced {
		if err := s.removeGroupFromNonMembers(ctx, memberUIDs, grp, dp); err != nil {
			zap.L().Warn("Could not remove Group from former members",
				zap.String("groupUID", grp.Metadata.Uid), zap.Error(err))
			retErr = err
		}
	}

	return retErr
}

func applyGroupPatchOperation(scimGroup *resourceGroup, patch *groupPatch, op patchRequestOperations) error {
	if op.Path != "" {
		return setGroupPatchAttr(scimGroup, patch, op.Op, op.Path, op.Value)
	}

	isAdd := strings.EqualFold(op.Op, "add")
	attrs, ok := op.Value.(map[string]any)
	if !ok {
		if isAdd {
			return nil
		}
		return errors.Errorf("value must be an object")
	}

	for _, key := range slices.Sorted(maps.Keys(attrs)) {
		if isAdd && attrs[key] == nil {
			continue
		}
		if err := setGroupPatchAttr(scimGroup, patch, op.Op, key, attrs[key]); err != nil {
			return err
		}
	}

	return nil
}

func setGroupPatchAttr(scimGroup *resourceGroup, patch *groupPatch, op, path string, value any) error {
	switch strings.ToLower(getPatchPath(path, groupSchemaPrefix)) {
	case "displayname":
		val, ok := value.(string)
		if !ok {
			return errors.Errorf("displayName must be a string")
		}
		scimGroup.DisplayName = val
		patch.isUpdated = true
	case "externalid":
		if value == nil {
			return nil
		}
		val, ok := value.(string)
		if !ok {
			return errors.Errorf("externalId must be a string")
		}
		scimGroup.ExternalID = val
		patch.isUpdated = true
	case "members":
		if strings.EqualFold(op, "add") {
			memberUIDs, err := getPatchMembers(value)
			if err != nil {
				return err
			}
			patch.setMembers(memberUIDs, true)
			return nil
		}

		memberUIDs, err := getPatchMemberValues(value)
		if err != nil {
			return err
		}
		if members, ok := value.([]any); ok && len(members) > 0 && len(memberUIDs) == 0 {
			return errors.Errorf("No member values found")
		}
		patch.replaceMembers(memberUIDs)
	}

	return nil
}

func removeGroupPatchAttr(scimGroup *resourceGroup, patch *groupPatch, op patchRequestOperations) error {
	path := getPatchPath(op.Path, groupSchemaPrefix)

	switch strings.ToLower(path) {
	case "":
		attrs, ok := op.Value.(map[string]any)
		if !ok {
			return nil
		}
		for key, value := range attrs {
			if value == nil || !strings.EqualFold(getPatchPath(key, groupSchemaPrefix), "members") {
				continue
			}
			memberUIDs, err := getPatchMembers(value)
			if err != nil {
				return err
			}
			patch.setMembers(memberUIDs, false)
		}
	case "externalid":
		scimGroup.ExternalID = ""
		patch.isUpdated = true
	case "members":
		if op.Value == nil {
			patch.replaceMembers(nil)
			return nil
		}
		memberUIDs, err := getPatchMembers(op.Value)
		if err != nil {
			return err
		}
		patch.setMembers(memberUIDs, false)
	default:
		if match := rgxMemberPath.FindStringSubmatch(path); match != nil {
			patch.setMembers([]string{match[1] + match[2]}, false)
		}
	}

	return nil
}

func getPatchMembers(value any) ([]string, error) {
	if value == nil {
		return nil, errors.Errorf("members must be a list of objects")
	}

	if _, ok := value.(map[string]any); ok {
		if _, ok := getPatchMember(value); ok {
			value = []any{value}
		}
	}

	return getPatchMemberValues(value)
}

func getPatchMember(value any) (string, bool) {
	if member, ok := value.(map[string]any); ok {
		value = member["value"]
	}

	ret, ok := value.(string)
	return ret, ok
}

func getPatchMemberValues(value any) ([]string, error) {
	if value == nil {
		return []string{}, nil
	}

	members, ok := value.([]any)
	if !ok {
		return nil, errors.Errorf("members must be a list of objects")
	}

	ret := make([]string, 0, len(members))
	for _, mem := range members {
		if val, ok := getPatchMember(mem); ok {
			ret = append(ret, val)
		}
	}

	return ret, nil
}

func (s *server) addGroupToMembers(ctx context.Context, members []resourceGroupMember,
	grp *corev1.Group, dp *enterprisev1.DirectoryProvider) ([]resourceGroupMember, error) {
	var retErr error

	ret := make([]resourceGroupMember, 0, len(members))
	for _, member := range members {
		if err := s.addGroupToUser(ctx, member.Value, grp, dp); err != nil {
			zap.L().Warn("Could not add Group to User",
				zap.String("memberUID", member.Value), zap.String("groupUID", grp.Metadata.Uid), zap.Error(err))
			if !grpcerr.IsNotFound(err) && !grpcerr.IsInvalidArg(err) {
				retErr = err
			}
			continue
		}
		ret = append(ret, member)
	}

	return ret, retErr
}

func (s *server) removeGroupFromNonMembers(ctx context.Context,
	memberUIDs []string, grp *corev1.Group, dp *enterprisev1.DirectoryProvider) error {
	usrList, err := s.octeliumC.CoreC().ListUser(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldIncludesValStr("spec.groups", grp.Metadata.Name),
		},
	})
	if err != nil {
		return err
	}

	var retErr error
	for _, usr := range usrList.Items {
		links, err := s.octeliumC.EnterpriseC().ListDirectoryProviderUser(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.userRef.uid", usr.Metadata.Uid),
				urscsrv.FilterFieldEQValStr("status.directoryProviderRef.uid", dp.Metadata.Uid),
			},
		})
		if err != nil {
			return err
		}

		if len(links.Items) == 0 || slices.ContainsFunc(links.Items, func(itm *enterprisev1.DirectoryProviderUser) bool {
			return slices.Contains(memberUIDs, itm.Metadata.Uid)
		}) {
			continue
		}

		if err := s.removeGroupFromUser(ctx, links.Items[0].Metadata.Uid, grp); err != nil && !grpcerr.IsNotFound(err) {
			zap.L().Warn("Could not remove Group from User",
				zap.String("userUID", usr.Metadata.Uid), zap.String("groupUID", grp.Metadata.Uid), zap.Error(err))
			retErr = err
		}
	}

	return retErr
}

func (s *server) addGroupToUser(ctx context.Context, userUID string, grp *corev1.Group, dp *enterprisev1.DirectoryProvider) error {
	if !govalidator.IsUUIDv4(userUID) {
		return grpcutils.InvalidArg("Invalid UID")
	}

	dpUsr, err := s.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{Uid: userUID})
	if err != nil {
		return err
	}

	if dpUsr.Status.GetDirectoryProviderRef().GetUid() != dp.Metadata.Uid {
		return grpcutils.NotFound("")
	}

	defer s.lockUser(dpUsr.Status.GetUserRef().GetUid())()

	usr, err := s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
		Uid: dpUsr.Status.GetUserRef().GetUid(),
	})
	if err != nil {
		return err
	}

	if ucorev1.ToUser(usr).HasGroupName(grp.Metadata.Name) {
		return nil
	}

	zap.L().Debug("Adding Group to User", zap.Any("group", grp), zap.Any("user", usr))

	usr.Spec.Groups = append(usr.Spec.Groups, grp.Metadata.Name)
	_, err = s.updateUser(ctx, usr)
	metricutils.AddChange(ctx, metricsee.DirectoryChangeMembership, err)

	return err
}

func (s *server) removeGroupFromUser(ctx context.Context, userUID string, grp *corev1.Group) error {
	if !govalidator.IsUUIDv4(userUID) {
		return grpcutils.InvalidArg("Invalid UID: %s", userUID)
	}

	dpUsr, err := s.octeliumC.EnterpriseC().GetDirectoryProviderUser(ctx, &rmetav1.GetOptions{Uid: userUID})
	if err != nil {
		return err
	}

	defer s.lockUser(dpUsr.Status.UserRef.Uid)()

	usr, err := s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{
		Uid: dpUsr.Status.UserRef.Uid,
	})
	if err != nil {
		return err
	}

	if !ucorev1.ToUser(usr).HasGroupName(grp.Metadata.Name) {
		return nil
	}

	usr.Spec.Groups = slices.DeleteFunc(usr.Spec.Groups, func(itm string) bool {
		return itm == grp.Metadata.Name
	})

	_, err = s.updateUser(ctx, usr)
	metricutils.AddChange(ctx, metricsee.DirectoryChangeMembership, err)

	return err
}

func (s *server) removeGroupFromAllUsers(ctx context.Context, grp *corev1.Group) error {
	usrList, err := s.octeliumC.CoreC().ListUser(ctx, &rmetav1.ListOptions{
		Filters: []*rmetav1.ListOptions_Filter{
			urscsrv.FilterFieldIncludesValStr("spec.groups", grp.Metadata.Name),
		},
	})
	if err != nil {
		return err
	}

	var retErr error
	for _, usr := range usrList.Items {
		if err := s.removeGroupNameFromUser(ctx, usr, grp.Metadata.Name); err != nil && !grpcerr.IsNotFound(err) {
			zap.L().Warn("Could not remove Group from User",
				zap.String("userUID", usr.Metadata.Uid), zap.String("groupUID", grp.Metadata.Uid), zap.Error(err))
			retErr = err
		}
	}

	return retErr
}

const maxRemoveGroupAttempts = 5

func (s *server) removeGroupNameFromUser(ctx context.Context, usr *corev1.User, name string) error {
	uid := usr.Metadata.Uid
	defer s.lockUser(uid)()

	for attempt := 1; ; attempt++ {
		if !ucorev1.ToUser(usr).HasGroupName(name) {
			return nil
		}

		usr.Spec.Groups = slices.DeleteFunc(usr.Spec.Groups, func(itm string) bool {
			return itm == name
		})

		_, err := s.octeliumC.CoreC().UpdateUser(ctx, usr)
		if err == nil {
			return nil
		}
		if !grpcerr.IsResourceChanged(err) || attempt >= maxRemoveGroupAttempts {
			return err
		}

		usr, err = s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: uid})
		if err != nil {
			return err
		}
	}
}

func (s *server) getGroupFromDPGroup(ctx context.Context, dpu *enterprisev1.DirectoryProviderGroup) (*corev1.Group, error) {

	return s.octeliumC.CoreC().GetGroup(ctx, &rmetav1.GetOptions{
		Uid: dpu.Status.GroupRef.Uid,
	})
}

func (s *server) renameInvalidGroup(ctx context.Context,
	dpGroup *enterprisev1.DirectoryProviderGroup, group *corev1.Group,
	dp *enterprisev1.DirectoryProvider) (*enterprisev1.DirectoryProviderGroup, *corev1.Group, error) {
	if isValidName(group.Metadata.Name) {
		return dpGroup, group, nil
	}

	s.renameGroupLock.Lock()
	defer s.renameGroupLock.Unlock()

	dpGroup, err := s.octeliumC.EnterpriseC().GetDirectoryProviderGroup(ctx, &rmetav1.GetOptions{
		Uid: dpGroup.Metadata.Uid,
	})
	if err != nil {
		return nil, nil, err
	}

	group, err = s.getGroupFromDPGroup(ctx, dpGroup)
	if err != nil {
		return nil, nil, err
	}
	if isValidName(group.Metadata.Name) {
		return dpGroup, group, nil
	}

	oldName := group.Metadata.Name
	group.Metadata.Name = genName(strings.TrimPrefix(oldName, dp.Status.Id+"-"), dp, maxNameLen)
	dpGroup.Status.GroupRef = umetav1.GetObjectReference(group)

	dpGroup, err = s.octeliumC.EnterpriseC().UpdateDirectoryProviderGroup(ctx, dpGroup)
	if err != nil {
		return nil, nil, err
	}

	group, err = s.octeliumC.CoreC().UpdateGroup(ctx, group)
	if err != nil {
		return nil, nil, err
	}

	zap.L().Info("Renamed Group with an invalid name",
		zap.String("groupUID", group.Metadata.Uid), zap.String("oldName", oldName), zap.String("name", group.Metadata.Name))

	return dpGroup, group, nil
}

func (s *server) setGroup(ctx context.Context,
	scimGroup *resourceGroup, dpGroup *enterprisev1.DirectoryProviderGroup,
	group *corev1.Group, dp *enterprisev1.DirectoryProvider) error {
	var err error

	scimGroupMap := make(map[string]any)
	scimGroupJSON, err := json.Marshal(scimGroup)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(scimGroupJSON, &scimGroupMap); err != nil {
		return err
	}

	scimUsrAttrs, err := pbutils.MapToStruct(scimGroupMap)
	if err != nil {
		return err
	}
	dpGroup.Status.Attrs = scimUsrAttrs

	nGroup, err := s.getGroupFromSCIM(scimGroup, dp)
	if err != nil {
		return err
	}

	group.Metadata.DisplayName = nGroup.Metadata.DisplayName

	return nil
}

func (s *server) getDPGroupFromPath(r *http.Request) (*enterprisev1.DirectoryProviderGroup, error) {

	ctx := r.Context()
	reqCtx := middlewares.GetCtxRequestContext(ctx)

	uid, err := s.getUID(r)
	if err != nil {
		return nil, err
	}

	ret, err := s.octeliumC.EnterpriseC().GetDirectoryProviderGroup(ctx, &rmetav1.GetOptions{
		Uid: uid,
	})
	if err != nil {
		return nil, err
	}

	if ret.Status.GetDirectoryProviderRef().GetUid() != reqCtx.DirectoryProvider.Metadata.Uid {
		return nil, grpcutils.NotFound("")
	}

	return ret, nil
}
