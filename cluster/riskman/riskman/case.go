// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/octelium/octelium/pkg/utils/utilrand"
	"google.golang.org/protobuf/proto"
)

func getCaseSubject(userUID, sourceIP string) string {
	switch {
	case userUID != "":
		return "user:" + userUID
	case sourceIP != "":
		return "ip:" + sourceIP
	default:
		return ""
	}
}

func newCase(userUID, userName, sourceIP string) *riskv1.Case {
	ret := &riskv1.Case{
		ApiVersion: uriskv1.APIVersion,
		Kind:       uriskv1.KindCase,
		Metadata: &metav1.Metadata{
			Name: "case-" + utilrand.GetRandomStringLowercase(8),
		},
		Spec: &riskv1.Case_Spec{},
		Status: &riskv1.Case_Status{
			State:   riskv1.Case_Status_OPEN,
			UserRef: getRef(ucorev1.KindUser, userUID, userName),
		},
	}

	if userUID == "" {
		ret.Status.SourceIP = sourceIP
	}

	return ret
}

func (s *Server) listOpenCases(ctx context.Context) ([]*riskv1.Case, error) {
	var ret []*riskv1.Case
	for _, state := range []riskv1.Case_Status_State{riskv1.Case_Status_OPEN, riskv1.Case_Status_ACKNOWLEDGED} {
		itemList, err := s.octeliumC.RiskC().ListCase(ctx, &rmetav1.ListOptions{
			Filters: []*rmetav1.ListOptions_Filter{
				urscsrv.FilterFieldEQValStr("status.state", state.String()),
			},
		})
		if err != nil {
			return nil, err
		}
		ret = append(ret, itemList.Items...)
	}

	return ret, nil
}

func (s *Server) syncCases(ctx context.Context) error {
	s.caseMu.Lock()
	defer s.caseMu.Unlock()

	cases, err := s.listOpenCases(ctx)
	if err != nil {
		return err
	}

	bySubject := make(map[string]*riskv1.Case)
	for _, c := range cases {
		key := getCaseSubject(c.Status.GetUserRef().GetUid(), c.Status.SourceIP)
		if _, ok := bySubject[key]; !ok {
			bySubject[key] = c
		}
	}

	if len(cases) > 0 {
		args := make([]any, 0, len(cases))
		for _, c := range cases {
			args = append(args, c.Metadata.Uid)
		}
		if _, err := s.db.ExecContext(ctx, `
UPDATE signal SET case_dismissed = NULL, case_resolved = NULL
WHERE (case_dismissed OR case_resolved) AND case_uid IN (`+placeholders(len(args))+`)`, args...); err != nil {
			return err
		}
	}

	type pendingSubject struct {
		refs matchRefs
		uids []any
	}
	var subjects []string
	pending := make(map[string]*pendingSubject)

	if err := queryRows(ctx, s.db, `
SELECT uid, user_uid, user_name, source_ip FROM signal
WHERE case_uid IS NULL AND severity >= ? AND state = ? AND dismissed_at IS NULL
ORDER BY first_at, uid`, []any{int32(riskv1.Severity_MEDIUM), int32(riskv1.Signal_Status_ACTIVE)},
		func(row rowScanner) error {
			var uid string
			var userUID, userName, sourceIP sql.NullString
			if err := row.Scan(&uid, &userUID, &userName, &sourceIP); err != nil {
				return err
			}
			refs := matchRefs{userUID: userUID.String, userName: userName.String, sourceIP: sourceIP.String}

			key := getCaseSubject(refs.userUID, refs.sourceIP)
			if key == "" {
				return nil
			}
			if _, ok := pending[key]; !ok {
				pending[key] = &pendingSubject{refs: refs}
				subjects = append(subjects, key)
			}
			pending[key].uids = append(pending[key].uids, uid)
			return nil
		}); err != nil {
		return err
	}

	for _, key := range subjects {
		item := pending[key]
		c, ok := bySubject[key]
		if !ok {
			c, err = s.octeliumC.RiskC().CreateCase(ctx,
				newCase(item.refs.userUID, item.refs.userName, item.refs.sourceIP))
			if err != nil {
				return err
			}
			bySubject[key] = c
			cases = append(cases, c)
		}

		args := append([]any{c.Metadata.Uid, c.Metadata.Name}, item.uids...)
		if _, err := s.db.ExecContext(ctx,
			`UPDATE signal SET case_uid = ?, case_name = ? WHERE uid IN (`+placeholders(len(item.uids))+`)`,
			args...); err != nil {
			return err
		}
	}

	return s.refreshCases(ctx, cases)
}

func (s *Server) refreshCases(ctx context.Context, cases []*riskv1.Case) error {
	if len(cases) == 0 {
		return nil
	}

	args := make([]any, 0, len(cases)+1)
	args = append(args, int32(riskv1.Signal_Status_ACTIVE))
	aggregates := make(map[string]*riskv1.Case_Status)
	for _, c := range cases {
		args = append(args, c.Metadata.Uid)
		aggregates[c.Metadata.Uid] = &riskv1.Case_Status{}
	}

	if err := queryRows(ctx, s.db, `
SELECT case_uid, severity, category, first_at, last_at FROM signal
WHERE state = ? AND case_uid IN (`+placeholders(len(cases))+`)`, args, func(row rowScanner) error {
		var caseUID string
		var severity, category int32
		var firstAt, lastAt time.Time
		if err := row.Scan(&caseUID, &severity, &category, &firstAt, &lastAt); err != nil {
			return err
		}

		agg := aggregates[caseUID]
		agg.SignalCount++
		agg.Severity = max(agg.Severity, riskv1.Severity(severity))
		if !slices.Contains(agg.Categories, riskv1.Detection_Spec_Category(category)) {
			agg.Categories = append(agg.Categories, riskv1.Detection_Spec_Category(category))
		}
		if agg.FirstEventAt == nil || firstAt.Before(agg.FirstEventAt.AsTime()) {
			agg.FirstEventAt = pbutils.Timestamp(firstAt)
		}
		if agg.LastEventAt == nil || lastAt.After(agg.LastEventAt.AsTime()) {
			agg.LastEventAt = pbutils.Timestamp(lastAt)
		}
		return nil
	}); err != nil {
		return err
	}

	for _, c := range cases {
		agg := aggregates[c.Metadata.Uid]
		slices.Sort(agg.Categories)

		status := pbutils.Clone(c.Status).(*riskv1.Case_Status)
		status.SignalCount = agg.SignalCount
		status.Severity = agg.Severity
		status.Categories = agg.Categories
		status.FirstEventAt = agg.FirstEventAt
		status.LastEventAt = agg.LastEventAt

		if proto.Equal(status, c.Status) {
			continue
		}

		c.Status = status
		if _, err := s.octeliumC.RiskC().UpdateCase(ctx, c); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) getCase(ctx context.Context, ref *metav1.ObjectReference, reason string) (*riskv1.Case, error) {
	if ref == nil || (ref.Uid == "" && ref.Name == "") {
		return nil, grpcutils.InvalidArg("Either the uid or the name of the Case must be set")
	}
	if err := riskutils.ValidateReason(reason, false); err != nil {
		return nil, grpcutils.InvalidArgWithErr(err)
	}

	opts := &rmetav1.GetOptions{Uid: ref.Uid}
	if ref.Uid == "" {
		opts.Name = ref.Name
	}

	ret, err := s.octeliumC.RiskC().GetCase(ctx, opts)
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return nil, grpcutils.NotFound("Case not found")
		}
		return nil, grpcutils.InternalWithErr(err)
	}

	if ref.Name != "" && ref.Name != ret.Metadata.Name {
		return nil, grpcutils.InvalidArg("The uid and the name of the Case do not match")
	}

	return ret, nil
}

func setCaseProjection(ctx context.Context, e execer, c *riskv1.Case) error {
	isResolved := c.Status.State == riskv1.Case_Status_RESOLVED
	isDismissed := isResolved && (c.Status.Disposition == riskv1.Case_Status_FALSE_POSITIVE ||
		c.Status.Disposition == riskv1.Case_Status_BENIGN_POSITIVE)

	_, err := e.ExecContext(ctx, `UPDATE signal SET case_dismissed = ?, case_resolved = ? WHERE case_uid = ?`,
		isDismissed, isResolved, c.Metadata.Uid)

	return err
}

func (s *Server) updateCase(ctx context.Context, c *riskv1.Case) (*riskv1.Case, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}
	defer tx.Rollback()

	if err := setCaseProjection(ctx, tx, c); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	ret, err := s.octeliumC.RiskC().UpdateCase(ctx, c)
	if err != nil {
		cur, gErr := s.octeliumC.RiskC().GetCase(ctx, &rmetav1.GetOptions{Uid: c.Metadata.Uid})
		if gErr != nil || cur.Status.State != c.Status.State || cur.Status.Disposition != c.Status.Disposition ||
			cur.Status.Reason != c.Status.Reason {
			return nil, grpcutils.InternalWithErr(err)
		}
		ret = cur
	}

	if err := tx.Commit(); err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) acknowledgeCase(ctx context.Context, req *riskv1.AcknowledgeCaseRequest) (*riskv1.Case, error) {
	s.caseMu.Lock()
	defer s.caseMu.Unlock()

	c, err := s.getCase(ctx, req.CaseRef, req.Reason)
	if err != nil {
		return nil, err
	}

	if c.Status.State != riskv1.Case_Status_OPEN {
		return nil, grpcutils.InvalidArg("Only OPEN Cases can be acknowledged")
	}

	c.Status.State = riskv1.Case_Status_ACKNOWLEDGED
	c.Status.Reason = req.Reason

	return s.updateCase(ctx, c)
}

func (s *Server) resolveCase(ctx context.Context, req *riskv1.ResolveCaseRequest, now time.Time) (*riskv1.Case, error) {
	s.caseMu.Lock()
	defer s.caseMu.Unlock()

	c, err := s.getCase(ctx, req.CaseRef, req.Reason)
	if err != nil {
		return nil, err
	}

	if _, ok := riskv1.Case_Status_Disposition_name[int32(req.Disposition)]; !ok ||
		req.Disposition == riskv1.Case_Status_DISPOSITION_UNSET {
		return nil, grpcutils.InvalidArg("A valid disposition must be set")
	}

	if c.Status.State == riskv1.Case_Status_RESOLVED {
		if c.Status.Disposition != req.Disposition {
			return nil, grpcutils.InvalidArg("The Case is already resolved")
		}
		if err := setCaseProjection(ctx, s.db, c); err != nil {
			return nil, grpcutils.InternalWithErr(err)
		}
		return c, nil
	}

	c.Status.State = riskv1.Case_Status_RESOLVED
	c.Status.Disposition = req.Disposition
	c.Status.Reason = req.Reason
	c.Status.ResolvedAt = pbutils.Timestamp(now)

	return s.updateCase(ctx, c)
}

func (s *Server) reopenCase(ctx context.Context, req *riskv1.ReopenCaseRequest) (*riskv1.Case, error) {
	s.caseMu.Lock()
	defer s.caseMu.Unlock()

	c, err := s.getCase(ctx, req.CaseRef, req.Reason)
	if err != nil {
		return nil, err
	}

	if c.Status.State != riskv1.Case_Status_RESOLVED {
		return nil, grpcutils.InvalidArg("Only RESOLVED Cases can be reopened")
	}

	openCases, err := s.listOpenCases(ctx)
	if err != nil {
		return nil, grpcutils.InternalWithErr(err)
	}

	subject := getCaseSubject(c.Status.GetUserRef().GetUid(), c.Status.SourceIP)
	for _, item := range openCases {
		if getCaseSubject(item.Status.GetUserRef().GetUid(), item.Status.SourceIP) == subject {
			return nil, grpcutils.InvalidArg("The Case %s is already open for the same subject", item.Metadata.Name)
		}
	}

	c.Status.State = riskv1.Case_Status_OPEN
	c.Status.Disposition = riskv1.Case_Status_DISPOSITION_UNSET
	c.Status.Reason = req.Reason
	c.Status.ResolvedAt = nil

	return s.updateCase(ctx, c)
}
