// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"fmt"
	"math/rand"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func matchString(arg *riskv1.DetectionRule_Spec_Condition_StringMatch, val string) bool {
	if val == "" {
		return false
	}

	switch arg.Type.(type) {
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Exact:
		return val == arg.GetExact()
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Prefix:
		return strings.HasPrefix(val, arg.GetPrefix())
	case *riskv1.DetectionRule_Spec_Condition_StringMatch_Suffix:
		return strings.HasSuffix(val, arg.GetSuffix())
	default:
		return strings.Contains(val, arg.GetContains())
	}
}

func matchFilter(f *riskv1.DetectionRule_Spec_Condition, ev *riskv1.Event, users map[string]*corev1.User, hits map[string]bool) bool {
	matchRef := func(arg, ref *metav1.ObjectReference) bool {
		return ref != nil && ref.Uid == arg.Uid
	}
	usr := users[ev.UserRef.GetUid()]

	switch f.Type.(type) {
	case *riskv1.DetectionRule_Spec_Condition_All_:
		for _, child := range f.GetAll().Of {
			if !matchFilter(child, ev, users, hits) {
				return false
			}
		}
		return true
	case *riskv1.DetectionRule_Spec_Condition_Any_:
		for _, child := range f.GetAny().Of {
			if matchFilter(child, ev, users, hits) {
				return true
			}
		}
		return false
	case *riskv1.DetectionRule_Spec_Condition_Not:
		return !matchFilter(f.GetNot(), ev, users, hits)
	case *riskv1.DetectionRule_Spec_Condition_Kind:
		return ev.Kind == f.GetKind()
	case *riskv1.DetectionRule_Spec_Condition_Outcome:
		return ev.Outcome == f.GetOutcome()
	case *riskv1.DetectionRule_Spec_Condition_Reason:
		return matchString(f.GetReason(), ev.Reason)
	case *riskv1.DetectionRule_Spec_Condition_Mode:
		return ev.Mode == f.GetMode()
	case *riskv1.DetectionRule_Spec_Condition_ServiceCriticality:
		return ev.ServiceCriticality == f.GetServiceCriticality()
	case *riskv1.DetectionRule_Spec_Condition_CreatedAt:
		ts := ev.CreatedAt.AsTime()
		from, to := f.GetCreatedAt().From, f.GetCreatedAt().To
		return (from == nil || !ts.Before(from.AsTime())) && (to == nil || ts.Before(to.AsTime()))
	case *riskv1.DetectionRule_Spec_Condition_Match:
		return hits[ev.Id+"/"+f.GetMatch()]
	case *riskv1.DetectionRule_Spec_Condition_Code:
		return ev.Code != nil && *ev.Code >= f.GetCode().Min && *ev.Code <= f.GetCode().Max
	case *riskv1.DetectionRule_Spec_Condition_Flag:
		return slices.Contains(ev.Flags, f.GetFlag())
	case *riskv1.DetectionRule_Spec_Condition_UserRef:
		return matchRef(f.GetUserRef(), ev.UserRef)
	case *riskv1.DetectionRule_Spec_Condition_UserType:
		return usr != nil && usr.Spec.Type == f.GetUserType()
	case *riskv1.DetectionRule_Spec_Condition_GroupRef:
		return usr != nil && slices.Contains(usr.Spec.Groups, f.GetGroupRef().Name)
	case *riskv1.DetectionRule_Spec_Condition_SessionRef:
		return matchRef(f.GetSessionRef(), ev.SessionRef)
	case *riskv1.DetectionRule_Spec_Condition_DeviceRef:
		return matchRef(f.GetDeviceRef(), ev.DeviceRef)
	case *riskv1.DetectionRule_Spec_Condition_ServiceRef:
		return matchRef(f.GetServiceRef(), ev.ServiceRef)
	case *riskv1.DetectionRule_Spec_Condition_NamespaceRef:
		return matchRef(f.GetNamespaceRef(), ev.NamespaceRef)
	case *riskv1.DetectionRule_Spec_Condition_SourceNetwork:
		if ev.SourceIP == "" {
			return false
		}
		return netip.MustParsePrefix(f.GetSourceNetwork()).Contains(netip.MustParseAddr(ev.SourceIP))
	case *riskv1.DetectionRule_Spec_Condition_Country:
		return ev.Country == f.GetCountry()
	default:
		return ev.Asn != 0 && ev.Asn == f.GetAsn()
	}
}

type randomFilter struct {
	*rand.Rand
}

func pick[T any](r *randomFilter, items ...T) T {
	return items[r.Intn(len(items))]
}

func (r *randomFilter) stringMatch(items ...string) *riskv1.DetectionRule_Spec_Condition_StringMatch {
	item := pick(r, items...)
	switch r.Intn(4) {
	case 0:
		return &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Exact{Exact: item}}
	case 1:
		return &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Prefix{Prefix: item[:3]}}
	case 2:
		return &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Suffix{Suffix: item[len(item)-3:]}}
	default:
		return &riskv1.DetectionRule_Spec_Condition_StringMatch{Type: &riskv1.DetectionRule_Spec_Condition_StringMatch_Contains{Contains: item[1:4]}}
	}
}

func (r *randomFilter) leaf() *riskv1.DetectionRule_Spec_Condition {
	switch r.Intn(19) {
	case 0:
		return kindOf(pick(r, riskv1.Event_ACCESS, riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT))
	case 1:
		return outcomeOf(pick(r, riskv1.Event_ALLOWED, riskv1.Event_DENIED, riskv1.Event_SUCCESS, riskv1.Event_FAILURE))
	case 2:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Reason{Reason: r.stringMatch("POLICY_MATCH", "SESSION_EXPIRED")}}
	case 3:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Mode{Mode: pick(r, corev1.Service_Spec_HTTP, corev1.Service_Spec_LLM)}}
	case 4:
		ret := &riskv1.DetectionRule_Spec_Condition_TimeRange{}
		if r.Intn(3) != 0 {
			ret.From = pbutils.Timestamp(testBase.Add(time.Duration(r.Intn(400)) * time.Second))
		}
		if ret.From == nil || r.Intn(2) == 0 {
			ret.To = pbutils.Timestamp(testBase.Add(time.Duration(400+r.Intn(400)) * time.Second))
		}
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_CreatedAt{CreatedAt: ret}}
	case 5:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Match{Match: pick(r, "m1", "m2")}}
	case 6:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Code{
			Code: pick(r, &riskv1.DetectionRule_Spec_Condition_CodeRange{Max: 299}, &riskv1.DetectionRule_Spec_Condition_CodeRange{Min: 400, Max: 499}),
		}}
	case 7:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Flag{
			Flag: pick(r, riskv1.Event_GUARDRAIL_DENIED, riskv1.Event_CONTENT_FILTERED, riskv1.Event_TOOL_ERROR),
		}}
	case 8, 9:
		return userOf(pick(r, "alice", "bob", "carol", "deleted"))
	case 10:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_UserType{
			UserType: pick(r, corev1.User_Spec_HUMAN, corev1.User_Spec_WORKLOAD),
		}}
	case 11:
		return groupOf(pick(r, "admins", "dev", "ops"))
	case 12:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_SessionRef{SessionRef: testRef(pick(r, "sess-0", "sess-1"))}}
	case 13:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_ServiceRef{ServiceRef: testRef(pick(r, "svc-0", "svc-1"))}}
	case 14:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_NamespaceRef{NamespaceRef: testRef(pick(r, "ns-0", "ns-1"))}}
	case 15:
		return networkOf(pick(r, "203.0.113.0/24", "198.51.100.0/24", "2001:db8::/32", "::/0"))
	case 16:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Country{Country: pick(r, "FR", "US")}}
	case 17:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_ServiceCriticality{
			ServiceCriticality: pick(r, corev1.Service_Spec_HIGH, corev1.Service_Spec_CRITICAL),
		}}
	default:
		return &riskv1.DetectionRule_Spec_Condition{Type: &riskv1.DetectionRule_Spec_Condition_Asn{Asn: pick(r, int64(64500), int64(64501))}}
	}
}

func (r *randomFilter) tree(depth int) *riskv1.DetectionRule_Spec_Condition {
	if depth == 0 || r.Intn(3) == 0 {
		return r.leaf()
	}

	switch r.Intn(5) {
	case 0:
		return notOf(r.tree(depth - 1))
	case 1, 2:
		var items []*riskv1.DetectionRule_Spec_Condition
		for range 1 + r.Intn(3) {
			items = append(items, r.tree(depth-1))
		}
		return allOf(items...)
	default:
		var items []*riskv1.DetectionRule_Spec_Condition
		for range 1 + r.Intn(5) {
			items = append(items, r.tree(depth-1))
		}
		return anyOf(items...)
	}
}

func (r *randomFilter) event(idx int) *eventRecord {
	ret := newTestEvent(pick(r, riskv1.Event_ACCESS, riskv1.Event_AUTHENTICATION, riskv1.Event_AUDIT),
		testBase.Add(time.Duration(idx)*time.Second), pick(r, "", "alice", "bob", "carol", "deleted"), 0)
	ev := ret.ev

	if r.Intn(2) == 0 {
		ev.SessionRef = testRef(pick(r, "sess-0", "sess-1"))
	}

	if ev.Kind == riskv1.Event_AUDIT {
		ev.Outcome = riskv1.Event_SUCCESS
		return ret
	}

	ev.SourceIP = pick(r, "", "203.0.113.7", "198.51.100.1", "2001:db8::1")
	if ev.SourceIP != "" && r.Intn(3) != 0 {
		ev.Country = pick(r, "FR", "US")
		ev.Asn = pick(r, int64(64500), int64(64501))
	}

	if ev.Kind == riskv1.Event_AUTHENTICATION {
		ev.Outcome = pick(r, riskv1.Event_SUCCESS, riskv1.Event_FAILURE)
		return ret
	}

	ev.Outcome = pick(r, riskv1.Event_ALLOWED, riskv1.Event_DENIED)
	ev.Reason = pick(r, "", "POLICY_MATCH", "SESSION_EXPIRED")
	ev.Mode = pick(r, corev1.Service_Spec_HTTP, corev1.Service_Spec_LLM)
	ev.ServiceCriticality = pick(r, corev1.Service_Spec_CRITICALITY_UNSET, corev1.Service_Spec_HIGH, corev1.Service_Spec_CRITICAL)
	ev.ServiceRef = testRef(pick(r, "svc-0", "svc-1"))
	ev.NamespaceRef = testRef(pick(r, "ns-0", "ns-1"))
	if r.Intn(2) == 0 {
		ev.Code = new(pick(r, int32(0), int32(200), int32(404)))
	}
	for _, flag := range []riskv1.Event_Flag{
		riskv1.Event_GUARDRAIL_DENIED, riskv1.Event_CONTENT_FILTERED, riskv1.Event_TOOL_ERROR,
	} {
		if r.Intn(4) == 0 {
			ev.Flags = append(ev.Flags, flag)
		}
	}

	return ret
}

func TestRandomFilters(t *testing.T) {
	ts := newTestServer(t)
	r := &randomFilter{Rand: rand.New(rand.NewSource(7))}

	newUser := func(name string, typ corev1.User_Spec_Type, groups ...string) *corev1.User {
		return &corev1.User{
			Metadata: &metav1.Metadata{Uid: "uid-" + name, Name: name},
			Spec:     &corev1.User_Spec{Type: typ, Groups: groups},
		}
	}

	ts.coreC.users = []*corev1.User{
		newUser("alice", corev1.User_Spec_HUMAN, "admins", "dev"),
		newUser("bob", corev1.User_Spec_WORKLOAD),
		newUser("carol", corev1.User_Spec_HUMAN, "dev"),
	}
	require.Nil(t, ts.srv.syncUsers(ts.ctx))

	users := make(map[string]*corev1.User)
	for _, usr := range ts.coreC.users {
		users[usr.Metadata.Uid] = usr
	}

	var records []*eventRecord
	for i := range 400 {
		records = append(records, r.event(i))
	}
	ts.insert(t, records...)

	exprIDs := map[string]uint32{"m1": 1, "m2": 2}
	hits := make(map[string]bool)
	uncovered := make(map[string]bool)
	_, err := ts.srv.db.Exec(`UPDATE event SET expr_through = 2`)
	require.Nil(t, err)
	for _, record := range records {
		for exp, id := range exprIDs {
			if r.Intn(3) == 0 {
				hits[record.ev.Id+"/"+exp] = true
				_, err := ts.srv.db.Exec(`INSERT INTO event_match (id, ts, expr) VALUES (?, ?, ?)`,
					record.ev.Id, record.ev.CreatedAt.AsTime(), id)
				require.Nil(t, err)
			}
		}
		if r.Intn(10) == 0 {
			uncovered[record.ev.Id] = true
			_, err := ts.srv.db.Exec(`UPDATE event SET expr_through = NULL WHERE id = ?`, record.ev.Id)
			require.Nil(t, err)
		}
	}

	valid := 0
	for range 400 {
		spec := newFailureThresholdSpec(1)
		spec.Condition = r.tree(4)

		var mc *matchCtx
		if exprs := riskutils.GetMatches(spec); len(exprs) > 0 {
			mc = &matchCtx{ids: make(map[string]uint32)}
			for _, exp := range exprs {
				mc.ids[exp] = exprIDs[exp]
				mc.maxID = max(mc.maxID, exprIDs[exp])
			}
		}

		expected := make(map[string]bool)
		kinds := make(map[riskv1.Event_Kind]bool)
		for _, record := range records {
			if matchFilter(spec.Condition, record.ev, users, hits) {
				kinds[record.ev.Kind] = true
				if mc == nil || !uncovered[record.ev.Id] {
					expected[record.ev.Id] = true
				}
			}
		}

		if err := riskutils.ValidateDetectionRuleSpec(spec); err != nil {
			assert.Empty(t, kinds, "%+v: %v", err, spec)
			continue
		}
		valid++

		for kind := range kinds {
			assert.Contains(t, riskutils.GetKinds(spec), kind)
		}

		rq, err := newRuleQuery(spec, mc, testBase, testBase.Add(time.Hour), 0, nil)
		require.Nil(t, err)

		actual := make(map[string]bool)
		require.Nil(t, queryRows(ts.ctx, ts.srv.db,
			fmt.Sprintf("SELECT e.id FROM %s WHERE %s AND e.ts >= %s", rq.from(), rq.where, rq.lo), rq.args,
			func(row rowScanner) error {
				var id string
				if err := row.Scan(&id); err != nil {
					return err
				}
				actual[id] = true
				return nil
			}), "%s", rq.where)
		require.Equal(t, expected, actual, "%s", rq.where)
	}
	assert.Greater(t, valid, 200)
}
