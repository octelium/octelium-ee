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
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type templateLog struct {
	at     time.Duration
	access *corev1.AccessLog_Entry
	auth   *enterprisev1.AuthenticationLog_Entry
	audit  *enterprisev1.AuditLog_Entry
}

func (l *templateLog) toItem(seq uint64) *criskv1.ReadLogsResponse_Item {
	md := &metav1.LogMetadata{
		Id:        fmt.Sprintf("log-%d", seq),
		CreatedAt: pbutils.Timestamp(testBase.Add(l.at)),
	}

	ret := &criskv1.ReadLogsResponse_Item{
		Seq: seq,
	}

	switch {
	case l.access != nil:
		ret.Type = &criskv1.ReadLogsResponse_Item_AccessLog{
			AccessLog: &corev1.AccessLog{
				Metadata: md,
				Entry:    l.access,
			},
		}
	case l.auth != nil:
		ret.Type = &criskv1.ReadLogsResponse_Item_AuthenticationLog{
			AuthenticationLog: &enterprisev1.AuthenticationLog{
				Metadata: md,
				Entry:    l.auth,
			},
		}
	default:
		ret.Type = &criskv1.ReadLogsResponse_Item_AuditLog{
			AuditLog: &enterprisev1.AuditLog{
				Metadata: md,
				Entry:    l.audit,
			},
		}
	}

	return ret
}

func repeatLog(n int, step time.Duration, fn func(i int) *templateLog) []*templateLog {
	ret := make([]*templateLog, 0, n)
	for i := range n {
		item := fn(i)
		item.at += time.Duration(i) * step
		ret = append(ret, item)
	}

	return ret
}

func (l *templateLog) after(at time.Duration) *templateLog {
	l.at += at
	return l
}

func (l *templateLog) denied(reason corev1.AccessLog_Entry_Common_Reason_Type) *templateLog {
	l.access.Common.Status = corev1.AccessLog_Entry_Common_DENIED
	l.access.Common.Reason = &corev1.AccessLog_Entry_Common_Reason{
		Type: reason,
	}
	return l
}

func (l *templateLog) failed(reason enterprisev1.AuthenticationLog_Entry_Failure_Reason) *templateLog {
	l.auth.Status = enterprisev1.AuthenticationLog_Entry_FAILURE
	l.auth.Failure = &enterprisev1.AuthenticationLog_Entry_Failure{
		Reason: reason,
	}
	return l
}

func (l *templateLog) located(country string, asn int64, lat, lon float64) *templateLog {
	l.auth.Authentication.Info.Geoip = &corev1.GeoIP{
		Country: &corev1.GeoIP_Country{
			Code: country,
		},
		Network: &corev1.GeoIP_Network{
			Asn: asn,
		},
		Coordinates: &corev1.GeoIP_Coordinates{
			Latitude:  lat,
			Longitude: lon,
		},
	}
	return l
}

func newAuthLog(user string, typ corev1.Session_Status_Authentication_Info_Type) *templateLog {
	return &templateLog{
		auth: &enterprisev1.AuthenticationLog_Entry{
			UserRef: testRef(user),
			Status:  enterprisev1.AuthenticationLog_Entry_SUCCESS,
			Authentication: &corev1.Session_Status_Authentication{
				Info: &corev1.Session_Status_Authentication_Info{
					Type: typ,
					Downstream: &corev1.Session_Status_Authentication_Info_Downstream{
						IpAddress: "203.0.113.7",
					},
				},
			},
		},
	}
}

func newAuditLog(user, method string) *templateLog {
	return &templateLog{
		audit: &enterprisev1.AuditLog_Entry{
			UserRef:   testRef(user),
			Operation: "octelium.api.main.core.v1.MainService/" + method,
			Package:   "octelium.api.main.core.v1",
			Service:   "MainService",
			Method:    method,
		},
	}
}

func newAccessLog(user, svc string, mode corev1.Service_Spec_Mode) *templateLog {
	return &templateLog{
		access: &corev1.AccessLog_Entry{
			Common: &corev1.AccessLog_Entry_Common{
				Status:     corev1.AccessLog_Entry_Common_ALLOWED,
				Mode:       mode,
				UserRef:    testRef(user),
				ServiceRef: testRef(svc),
			},
			Info: &corev1.AccessLog_Entry_Info{},
		},
	}
}

func (l *templateLog) critical() *templateLog {
	l.access.Common.ServiceCriticality = corev1.Service_Spec_CRITICAL
	return l
}

func newHTTPInfo(path string, code uint32, size uint64) *corev1.AccessLog_Entry_Info_HTTP {
	return &corev1.AccessLog_Entry_Info_HTTP{
		Request: &corev1.AccessLog_Entry_Info_HTTP_Request{
			Method: "GET",
			Path:   path,
		},
		Response: &corev1.AccessLog_Entry_Info_HTTP_Response{
			Code:      code,
			BodyBytes: size,
		},
	}
}

func newHTTPLog(user, path string, code uint32, size uint64) *templateLog {
	ret := newAccessLog(user, "web", corev1.Service_Spec_WEB)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Http{
		Http: newHTTPInfo(path, code, size),
	}
	return ret
}

func newTCPLog(user string, size uint64) *templateLog {
	ret := newAccessLog(user, "tcp", corev1.Service_Spec_TCP)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Tcp{
		Tcp: &corev1.AccessLog_Entry_Info_TCP{
			Type:      corev1.AccessLog_Entry_Info_TCP_END,
			SentBytes: size,
		},
	}
	return ret
}

func newRDPLog(user string, size uint64) *templateLog {
	ret := newTCPLog(user, size)
	ret.access.Common.Mode = corev1.Service_Spec_RDP
	return ret
}

func newSSHLog(user, svc string, info *corev1.AccessLog_Entry_Info_SSH) *templateLog {
	ret := newAccessLog(user, svc, corev1.Service_Spec_SSH)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Ssh{
		Ssh: info,
	}
	return ret
}

func newForwardLog(host string) *templateLog {
	return newSSHLog("alice", "ssh", &corev1.AccessLog_Entry_Info_SSH{
		Type: corev1.AccessLog_Entry_Info_SSH_DIRECT_TCPIP_START,
		Details: &corev1.AccessLog_Entry_Info_SSH_DirectTCPIPStart_{
			DirectTCPIPStart: &corev1.AccessLog_Entry_Info_SSH_DirectTCPIPStart{
				Host: host,
				Port: 80,
			},
		},
	})
}

func newSOCKS5Log(host string) *templateLog {
	ret := newAccessLog("alice", "socks5", corev1.Service_Spec_SOCKS5)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Socks5{
		Socks5: &corev1.AccessLog_Entry_Info_SOCKS5{
			Type: corev1.AccessLog_Entry_Info_SOCKS5_CONNECT,
			Host: host,
			Port: 80,
		},
	}
	return ret
}

func newK8sLog(code uint32, info *corev1.AccessLog_Entry_Info_Kubernetes) *templateLog {
	info.Http = newHTTPInfo("/", code, 0)
	ret := newAccessLog("alice", "k8s", corev1.Service_Spec_KUBERNETES)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Kubernetes_{
		Kubernetes: info,
	}
	return ret
}

func newPostgresLog(user, applicationName string) *templateLog {
	ret := newAccessLog(user, "pg", corev1.Service_Spec_POSTGRES)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Postgres_{
		Postgres: &corev1.AccessLog_Entry_Info_Postgres{
			Type: corev1.AccessLog_Entry_Info_Postgres_SESSION_START,
			Details: &corev1.AccessLog_Entry_Info_Postgres_Start_{
				Start: &corev1.AccessLog_Entry_Info_Postgres_Start{
					User:            "postgres",
					Database:        "orders",
					ApplicationName: applicationName,
				},
			},
		},
	}
	return ret
}

func newDNSLog(name string) *templateLog {
	ret := newAccessLog("alice", "dns", corev1.Service_Spec_DNS)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Dns{
		Dns: &corev1.AccessLog_Entry_Info_DNS{
			Type: corev1.AccessLog_Entry_Info_DNS_TXT,
			Name: name,
		},
	}
	return ret
}

func newLLMLog(info *corev1.AccessLog_Entry_Info_LLM) *templateLog {
	ret := newAccessLog("alice", "llm", corev1.Service_Spec_LLM)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Llm{
		Llm: info,
	}
	return ret
}

func newTokensLog(tokens uint64) *templateLog {
	return newLLMLog(&corev1.AccessLog_Entry_Info_LLM{
		Type:              corev1.AccessLog_Entry_Info_LLM_COMPLETE,
		Source:            corev1.AccessLog_Entry_Info_LLM_UPSTREAM,
		IsUpstreamInvoked: true,
		Usage: &corev1.AccessLog_Entry_Info_LLM_Usage{
			State:       corev1.AccessLog_Entry_Info_LLM_Usage_COMPLETE,
			TotalTokens: tokens,
		},
	})
}

func newGuardrailLog(result corev1.AccessLog_Entry_Info_LLM_Guardrail_Result) *templateLog {
	return newLLMLog(&corev1.AccessLog_Entry_Info_LLM{
		Type: corev1.AccessLog_Entry_Info_LLM_COMPLETE,
		Guardrails: []*corev1.AccessLog_Entry_Info_LLM_Guardrail{
			{
				Result: result,
			},
		},
	})
}

func newTokenLimitLog(result corev1.AccessLog_Entry_Info_LLM_TokenRateLimit_Result) *templateLog {
	return newLLMLog(&corev1.AccessLog_Entry_Info_LLM{
		Type: corev1.AccessLog_Entry_Info_LLM_COMPLETE,
		TokenRateLimit: &corev1.AccessLog_Entry_Info_LLM_TokenRateLimit{
			Result: result,
		},
	})
}

func newAPILog(pkg, method string, status int32) *templateLog {
	ret := newAccessLog("alice", "default.octelium-api", corev1.Service_Spec_GRPC)
	ret.access.Info = &corev1.AccessLog_Entry_Info{
		Type: &corev1.AccessLog_Entry_Info_Grpc{
			Grpc: &corev1.AccessLog_Entry_Info_GRPC{
				Package:         pkg,
				Service:         "MainService",
				ServiceFullName: pkg + ".MainService",
				Method:          method,
				Status:          status,
			},
		},
	}
	return ret
}

func newMCPLog(method, name string, errorCode int32, isToolError bool) *templateLog {
	ret := newAccessLog("alice", "mcp", corev1.Service_Spec_MCP)
	ret.access.Info.Type = &corev1.AccessLog_Entry_Info_Mcp{
		Mcp: &corev1.AccessLog_Entry_Info_MCP{
			Type:            corev1.AccessLog_Entry_Info_MCP_COMPLETE,
			Method:          method,
			Name:            name,
			IsProtocolError: errorCode != 0,
			ErrorCode:       errorCode,
			IsToolError:     isToolError,
		},
	}
	return ret
}

func (ts *testServer) countTemplateDetections(t *testing.T, spec *riskv1.DetectionRule_Spec, logs []*templateLog) int {
	t.Helper()

	for name, typ := range map[string]corev1.User_Spec_Type{
		"alice": corev1.User_Spec_HUMAN,
		"ci":    corev1.User_Spec_WORKLOAD,
	} {
		_, err := ts.srv.db.ExecContext(ts.ctx,
			`INSERT INTO dim_user (uid, name, type, groups) VALUES (?, ?, ?, ?)`,
			testRef(name).Uid, name, int32(typ), []string{})
		require.Nil(t, err)
	}

	mc, err := ts.srv.registerExprs(ts.ctx, riskutils.GetMatches(spec), testBase, false)
	require.Nil(t, err)

	var records []*eventRecord
	for i, log := range logs {
		record := getEventRecord(log.toItem(uint64(i + 1)))
		require.NotNil(t, record)
		records = append(records, record)
	}
	ts.insert(t, records...)
	require.Nil(t, ts.srv.saveMatchHits(ts.ctx, ts.srv.evalMatches(ts.ctx, records, ts.srv.getActiveExprsLocked())))

	matches, err := ts.srv.evaluate(ts.ctx, ts.srv.db, spec, mc, nil, testBase, testBase.Add(24*time.Hour))
	require.Nil(t, err)

	sw := newSweeper(newTestRule("rule", spec), "", testBase, maxPreviewDetections, testBase.Add(24*time.Hour))
	sw.run(matches)
	require.Nil(t, ts.srv.setEvents(ts.ctx, ts.srv.db, spec, mc, sw.touched, newEvidence()))

	return len(sw.touched)
}

func TestTemplateKubernetesExecStream(t *testing.T) {
	var spec *riskv1.DetectionRule_Spec
	for _, tmpl := range riskutils.GetTemplates() {
		if tmpl.Name == "kubernetes-system-pod-exec" {
			spec = tmpl.Spec
		}
	}
	require.NotNil(t, spec)

	newLog := func(typ corev1.AccessLog_Entry_Info_Kubernetes_Type) *templateLog {
		return newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
			Type: typ, Verb: "get", ApiVersion: "v1", Namespace: "kube-system",
			Resource: "pods", Subresource: "exec", Name: "coredns",
		})
	}

	for _, tst := range []struct {
		logs  []*templateLog
		count int
	}{
		{
			logs: []*templateLog{
				newLog(corev1.AccessLog_Entry_Info_Kubernetes_STREAM_START),
				newLog(corev1.AccessLog_Entry_Info_Kubernetes_STREAM_END).after(3 * time.Hour),
			},
			count: 1,
		},
		{
			logs:  []*templateLog{newLog(corev1.AccessLog_Entry_Info_Kubernetes_COMPLETE)},
			count: 1,
		},
		{
			logs:  []*templateLog{newLog(corev1.AccessLog_Entry_Info_Kubernetes_TYPE_UNSET)},
			count: 1,
		},
	} {
		assert.Equal(t, tst.count, newTestServer(t).countTemplateDetections(t, spec, tst.logs))
	}
}

func TestTemplateStepUpRequired(t *testing.T) {
	const (
		policyMatch            = corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH
		stepUpRequired         = corev1.AccessLog_Entry_Common_Reason_STEP_UP_REQUIRED
		stepUpUnsupported      = corev1.AccessLog_Entry_Common_Reason_STEP_UP_UNSUPPORTED
		tokenExpired           = corev1.AccessLog_Entry_Common_Reason_ACCESS_TOKEN_EXPIRED
		authenticationRequired = corev1.AccessLog_Entry_Common_Reason_AUTHENTICATOR_AUTHENTICATION_REQUIRED
	)

	specs := make(map[string]*riskv1.DetectionRule_Spec)
	for _, tmpl := range riskutils.GetTemplates() {
		specs[tmpl.Name] = tmpl.Spec
	}

	for name, tc := range map[string]struct {
		count int
		step  time.Duration
		log   func(i int) *templateLog
	}{
		"denied-access-breadth": {5, time.Minute, func(i int) *templateLog {
			return newAccessLog("alice", fmt.Sprintf("svc-%d", i), corev1.Service_Spec_HTTP)
		}},
		"denied-request-burst": {50, time.Second, func(_ int) *templateLog {
			return newHTTPLog("alice", "/api", 403, 0)
		}},
		"critical-service-denied-request-burst": {10, time.Second, func(_ int) *templateLog {
			return newHTTPLog("alice", "/api", 403, 0).critical()
		}},
		"denied-admin-changes": {3, time.Minute, func(_ int) *templateLog {
			return newAPILog("octelium.api.main.core.v1", "UpdateUser", 0)
		}},
		"mcp-blocked-tool-calls": {5, time.Minute, func(_ int) *templateLog {
			return newMCPLog("tools/call", "run_query", 0, false)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			require.NotNil(t, specs[name])

			getCount := func(logs []*templateLog) int {
				return newTestServer(t).countTemplateDetections(t, specs[name], logs)
			}

			denied := func(count int, reason corev1.AccessLog_Entry_Common_Reason_Type) []*templateLog {
				return repeatLog(count, tc.step, func(i int) *templateLog {
					return tc.log(i).denied(reason)
				})
			}

			for _, reason := range []corev1.AccessLog_Entry_Common_Reason_Type{policyMatch, stepUpUnsupported} {
				assert.Equal(t, 1, getCount(denied(tc.count, reason)), "%s", reason)
				assert.Equal(t, 1, getCount(append(denied(tc.count, stepUpRequired), denied(tc.count, reason)...)),
					"%s", reason)
			}

			for _, reason := range []corev1.AccessLog_Entry_Common_Reason_Type{
				stepUpRequired, tokenExpired, authenticationRequired,
			} {
				assert.Equal(t, 0, getCount(denied(2*tc.count, reason)), "%s", reason)
			}
		})
	}
}

func TestEventResponseDenied(t *testing.T) {
	getFlags := func(status corev1.AccessLog_Entry_Common_Status,
		reason corev1.AccessLog_Entry_Common_Reason_Type, kind string) []riskv1.Event_Flag {
		log := newAccessLog("alice", "svc", corev1.Service_Spec_HTTP).denied(reason)
		log.access.Common.Status = status
		log.access.Common.Reason.Details = &corev1.AccessLog_Entry_Common_Reason_Details{
			Type: &corev1.AccessLog_Entry_Common_Reason_Details_PolicyMatch_{
				PolicyMatch: &corev1.AccessLog_Entry_Common_Reason_Details_PolicyMatch{
					Type: &corev1.AccessLog_Entry_Common_Reason_Details_PolicyMatch_InlinePolicy_{
						InlinePolicy: &corev1.AccessLog_Entry_Common_Reason_Details_PolicyMatch_InlinePolicy{
							ResourceRef: &metav1.ObjectReference{ApiVersion: uriskv1.APIVersion, Kind: kind},
						},
					},
				},
			},
		}
		record := getEventRecord(log.toItem(1))
		require.NotNil(t, record)
		return record.ev.Flags
	}

	const (
		allowed = corev1.AccessLog_Entry_Common_ALLOWED
		denied  = corev1.AccessLog_Entry_Common_DENIED
	)

	for _, reason := range []corev1.AccessLog_Entry_Common_Reason_Type{
		corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH,
		corev1.AccessLog_Entry_Common_Reason_STEP_UP_REQUIRED,
		corev1.AccessLog_Entry_Common_Reason_STEP_UP_UNSUPPORTED,
	} {
		flags := getFlags(denied, reason, uriskv1.KindResponseAction)
		assert.Equal(t, []riskv1.Event_Flag{riskv1.Event_RESPONSE_DENIED}, flags, "%s", reason)
		assert.Equal(t, flags, getFlagsFromMask(getFlagsMask(flags)))
		assert.Empty(t, getFlags(denied, reason, "User"), "%s", reason)
		assert.Empty(t, getFlags(allowed, reason, uriskv1.KindResponseAction), "%s", reason)
	}
	assert.Empty(t, getFlags(denied, corev1.AccessLog_Entry_Common_Reason_SESSION_EXPIRED, uriskv1.KindResponseAction))
}

func TestTemplates(t *testing.T) {
	const (
		credential    = corev1.Session_Status_Authentication_Info_CREDENTIAL
		refreshToken  = corev1.Session_Status_Authentication_Info_REFRESH_TOKEN
		authenticator = corev1.Session_Status_Authentication_Info_AUTHENTICATOR
		invalid       = enterprisev1.AuthenticationLog_Entry_Failure_INVALID_CREDENTIAL
		expired       = enterprisev1.AuthenticationLog_Entry_Failure_EXPIRED_CREDENTIAL
		revoked       = enterprisev1.AuthenticationLog_Entry_Failure_REVOKED_CREDENTIAL
		deactivated   = enterprisev1.AuthenticationLog_Entry_Failure_USER_DEACTIVATED
		noPolicyMatch = corev1.AccessLog_Entry_Common_Reason_NO_POLICY_MATCH
		policyMatch   = corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH
		tokenExpired  = corev1.AccessLog_Entry_Common_Reason_ACCESS_TOKEN_EXPIRED

		day = 24 * time.Hour
	)

	specs := make(map[string]*riskv1.DetectionRule_Spec)
	for _, tmpl := range riskutils.GetTemplates() {
		specs[tmpl.Name] = tmpl.Spec
	}

	history := func(fn func(i int) *templateLog, logs ...*templateLog) []*templateLog {
		return append(repeatLog(5, day, func(i int) *templateLog {
			return fn(i).after(-5 * day)
		}), logs...)
	}

	shell := &corev1.AccessLog_Entry_Info_SSH{
		Type: corev1.AccessLog_Entry_Info_SSH_SESSION_REQUEST_SHELL,
	}

	for name, tc := range map[string]struct {
		matched   [][]*templateLog
		unmatched [][]*templateLog
	}{
		"mfa-failures-then-success": {
			matched: [][]*templateLog{
				append(repeatLog(5, time.Minute, func(_ int) *templateLog {
					return newAuthLog("alice", authenticator).failed(invalid)
				}), newAuthLog("alice", authenticator).after(6*time.Minute)),
			},
			unmatched: [][]*templateLog{
				append(repeatLog(5, time.Minute, func(_ int) *templateLog {
					return newAuthLog("alice", authenticator).failed(invalid)
				}), newAuthLog("alice", refreshToken).after(6*time.Minute)),
				append(repeatLog(5, time.Minute, func(_ int) *templateLog {
					return newAuthLog("alice", credential).failed(revoked)
				}), newAuthLog("alice", authenticator).after(6*time.Minute)),
			},
		},
		"many-users-one-ip-failures": {
			matched: [][]*templateLog{
				repeatLog(10, time.Second, func(i int) *templateLog {
					return newAuthLog(fmt.Sprintf("user-%d", i), credential).failed(revoked)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(20, time.Second, func(i int) *templateLog {
					return newAuthLog(fmt.Sprintf("user-%d", i), refreshToken).failed(expired)
				}),
				repeatLog(20, time.Second, func(_ int) *templateLog {
					return newAuthLog("alice", authenticator).failed(invalid)
				}),
			},
		},
		"authentication-failure-burst": {
			matched: [][]*templateLog{
				repeatLog(10, time.Second, func(_ int) *templateLog {
					return newAuthLog("alice", authenticator).failed(invalid)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(40, time.Second, func(i int) *templateLog {
					if i%2 == 0 {
						return newAuthLog("ci", credential).failed(expired)
					}
					return newAuthLog("ci", credential).failed(revoked)
				}),
			},
		},
		"revoked-credential-use": {
			matched: [][]*templateLog{
				{newAuthLog("ci", credential).failed(revoked)},
				{newAuthLog("alice", refreshToken).failed(revoked)},
			},
			unmatched: [][]*templateLog{
				{newAuthLog("ci", credential).failed(expired), newAuthLog("ci", credential)},
			},
		},
		"disabled-user-authentication": {
			matched: [][]*templateLog{
				{newAuthLog("alice", corev1.Session_Status_Authentication_Info_IDENTITY_PROVIDER).failed(deactivated)},
			},
			unmatched: [][]*templateLog{
				{newAuthLog("alice", refreshToken).failed(deactivated)},
			},
		},
		"impossible-travel": {
			matched: [][]*templateLog{
				{
					newAuthLog("alice", credential).located("FR", 3215, 48.85, 2.35),
					newAuthLog("alice", credential).located("JP", 2516, 35.68, 139.69).after(time.Hour),
				},
			},
			unmatched: [][]*templateLog{
				{
					newAuthLog("ci", credential).located("FR", 3215, 48.85, 2.35),
					newAuthLog("ci", credential).located("JP", 2516, 35.68, 139.69).after(time.Hour),
				},
				{
					newAuthLog("alice", credential).located("FR", 3215, 48.85, 2.35),
					newAuthLog("alice", credential).located("BE", 5432, 50.85, 4.35).after(time.Hour),
				},
			},
		},
		"new-country": {
			matched: [][]*templateLog{
				history(func(_ int) *templateLog {
					return newAuthLog("alice", credential).located("FR", 3215, 48.85, 2.35)
				}, newAuthLog("alice", credential).located("DE", 3320, 52.52, 13.4)),
			},
			unmatched: [][]*templateLog{
				history(func(_ int) *templateLog {
					return newAuthLog("alice", credential).located("FR", 3215, 48.85, 2.35)
				}, newAuthLog("alice", credential).located("FR", 12322, 43.3, 5.37)),
				{newAuthLog("alice", credential).located("DE", 3320, 52.52, 13.4)},
			},
		},
		"workload-new-network": {
			matched: [][]*templateLog{
				history(func(_ int) *templateLog {
					return newAuthLog("ci", credential).located("US", 16509, 39.04, -77.49)
				}, newAuthLog("ci", credential).located("US", 7922, 39.95, -75.16)),
			},
			unmatched: [][]*templateLog{
				history(func(_ int) *templateLog {
					return newAuthLog("alice", credential).located("US", 16509, 39.04, -77.49)
				}, newAuthLog("alice", credential).located("US", 7922, 39.95, -75.16)),
			},
		},
		"denied-access-breadth": {
			matched: [][]*templateLog{
				repeatLog(5, time.Minute, func(i int) *templateLog {
					return newAccessLog("alice", fmt.Sprintf("svc-%d", i), corev1.Service_Spec_HTTP).denied(noPolicyMatch)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(10, time.Minute, func(i int) *templateLog {
					return newAccessLog("alice", fmt.Sprintf("svc-%d", i), corev1.Service_Spec_HTTP).denied(tokenExpired)
				}),
				repeatLog(10, time.Minute, func(_ int) *templateLog {
					return newAccessLog("alice", "svc", corev1.Service_Spec_HTTP).denied(noPolicyMatch)
				}),
			},
		},
		"denied-request-burst": {
			matched: [][]*templateLog{
				repeatLog(50, time.Second, func(_ int) *templateLog {
					return newPostgresLog("alice", "psql").denied(policyMatch)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(60, time.Second, func(_ int) *templateLog {
					return newPostgresLog("alice", "psql").denied(tokenExpired)
				}),
			},
		},
		"critical-service-fan-out": {
			matched: [][]*templateLog{
				repeatLog(3, time.Minute, func(i int) *templateLog {
					return newAccessLog("alice", fmt.Sprintf("svc-%d", i), corev1.Service_Spec_HTTP).critical()
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(3, time.Minute, func(_ int) *templateLog {
					return newAccessLog("alice", "svc", corev1.Service_Spec_HTTP).critical()
				}),
				{
					newAccessLog("alice", "one", corev1.Service_Spec_HTTP).critical(),
					newAccessLog("alice", "two", corev1.Service_Spec_HTTP).critical(),
					newAccessLog("alice", "three", corev1.Service_Spec_HTTP),
					newAccessLog("alice", "four", corev1.Service_Spec_HTTP).critical().denied(noPolicyMatch),
				},
			},
		},
		"critical-service-denied-request-burst": {
			matched: [][]*templateLog{
				repeatLog(10, time.Second, func(_ int) *templateLog {
					return newPostgresLog("alice", "psql").critical().denied(policyMatch)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(10, time.Second, func(_ int) *templateLog {
					return newPostgresLog("alice", "psql").denied(policyMatch)
				}),
				repeatLog(10, time.Second, func(_ int) *templateLog {
					return newPostgresLog("alice", "psql").critical().denied(tokenExpired)
				}),
			},
		},
		"workload-new-service": {
			matched: [][]*templateLog{
				history(func(_ int) *templateLog {
					return newAccessLog("ci", "registry", corev1.Service_Spec_HTTP)
				}, newAccessLog("ci", "vault", corev1.Service_Spec_HTTP)),
			},
			unmatched: [][]*templateLog{
				history(func(_ int) *templateLog {
					return newAccessLog("alice", "registry", corev1.Service_Spec_HTTP)
				}, newAccessLog("alice", "vault", corev1.Service_Spec_HTTP)),
				history(func(_ int) *templateLog {
					return newAccessLog("ci", "registry", corev1.Service_Spec_HTTP)
				}, newAccessLog("ci", "vault", corev1.Service_Spec_HTTP).denied(noPolicyMatch)),
			},
		},
		"remote-access-fan-out": {
			matched: [][]*templateLog{
				repeatLog(10, 10*time.Second, func(i int) *templateLog {
					if i%2 == 0 {
						return newAccessLog("alice", fmt.Sprintf("rdp-%d", i), corev1.Service_Spec_RDP)
					}
					return newSSHLog("alice", fmt.Sprintf("ssh-%d", i), &corev1.AccessLog_Entry_Info_SSH{
						Type: corev1.AccessLog_Entry_Info_SSH_START,
					})
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(10, 10*time.Second, func(i int) *templateLog {
					return newSSHLog("ci", fmt.Sprintf("ssh-%d", i), shell)
				}),
				repeatLog(10, 10*time.Second, func(i int) *templateLog {
					return newAccessLog("alice", fmt.Sprintf("web-%d", i), corev1.Service_Spec_WEB)
				}),
			},
		},
		"workload-ssh-shell": {
			matched: [][]*templateLog{
				{newSSHLog("ci", "ssh", shell)},
			},
			unmatched: [][]*templateLog{
				{newSSHLog("alice", "ssh", shell)},
				{newSSHLog("ci", "ssh", &corev1.AccessLog_Entry_Info_SSH{
					Type: corev1.AccessLog_Entry_Info_SSH_SESSION_REQUEST_EXEC,
				})},
			},
		},
		"kubernetes-system-pod-exec": {
			matched: [][]*templateLog{
				{newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "get", ApiVersion: "v1", Namespace: "kube-system",
					Resource: "pods", Subresource: "exec", Name: "coredns",
				})},
			},
			unmatched: [][]*templateLog{
				{newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "get", ApiVersion: "v1", Namespace: "default",
					Resource: "pods", Subresource: "exec", Name: "web",
				})},
				{newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "get", ApiVersion: "v1", Namespace: "kube-system",
					Resource: "pods", Name: "coredns",
				})},
			},
		},
		"kubernetes-secrets-listing": {
			matched: [][]*templateLog{
				{newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "list", ApiVersion: "v1", Resource: "secrets",
				})},
			},
			unmatched: [][]*templateLog{
				{newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "list", ApiVersion: "v1", Namespace: "default", Resource: "secrets",
				})},
				{newK8sLog(403, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "list", ApiVersion: "v1", Resource: "secrets",
				})},
			},
		},
		"kubernetes-privilege-change": {
			matched: [][]*templateLog{
				{newK8sLog(201, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "create", ApiGroup: "rbac.authorization.k8s.io", ApiVersion: "v1", Resource: "clusterrolebindings",
				})},
				{newK8sLog(201, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "create", ApiVersion: "v1", Namespace: "default",
					Resource: "serviceaccounts", Subresource: "token", Name: "admin",
				})},
				{newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "update", ApiGroup: "certificates.k8s.io", ApiVersion: "v1",
					Resource: "certificatesigningrequests", Subresource: "approval", Name: "csr",
				})},
			},
			unmatched: [][]*templateLog{
				{newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "list", ApiGroup: "rbac.authorization.k8s.io", ApiVersion: "v1", Resource: "clusterrolebindings",
				})},
				{newK8sLog(201, &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb: "create", ApiVersion: "v1", Namespace: "default", Resource: "serviceaccounts",
				})},
			},
		},
		"kubernetes-mass-deletion": {
			matched: [][]*templateLog{
				repeatLog(30, time.Second, func(i int) *templateLog {
					return newK8sLog(200, &corev1.AccessLog_Entry_Info_Kubernetes{
						Verb: "delete", ApiGroup: "apps", ApiVersion: "v1", Namespace: "default",
						Resource: "deployments", Name: fmt.Sprintf("app-%d", i),
					})
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(30, time.Second, func(_ int) *templateLog {
					return newK8sLog(403, &corev1.AccessLog_Entry_Info_Kubernetes{
						Verb: "delete", ApiVersion: "v1", Namespace: "default", Resource: "pods",
					})
				}),
			},
		},
		"postgres-dump": {
			matched: [][]*templateLog{
				{newPostgresLog("alice", "pg_dump")},
			},
			unmatched: [][]*templateLog{
				{newPostgresLog("ci", "pg_dump")},
				{newPostgresLog("alice", "psql"), newPostgresLog("alice", "")},
			},
		},
		"http-scanning": {
			matched: [][]*templateLog{
				repeatLog(100, time.Second, func(i int) *templateLog {
					return newHTTPLog("alice", fmt.Sprintf("/%d", i), []uint32{401, 403, 404}[i%3], 0)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(100, time.Second, func(i int) *templateLog {
					return newHTTPLog("alice", fmt.Sprintf("/%d", i), []uint32{200, 402, 500}[i%3], 0)
				}),
			},
		},
		"http-sensitive-paths": {
			matched: [][]*templateLog{
				{
					newHTTPLog("alice", "/.env", 404, 0),
					newHTTPLog("alice", "/.git/config", 404, 0).after(time.Second),
					newHTTPLog("alice", "/static/../../etc/passwd", 400, 0).after(2 * time.Second),
				},
			},
			unmatched: [][]*templateLog{
				{
					newHTTPLog("alice", "/team/app/blob/main/.env", 200, 0),
					newHTTPLog("alice", "/environment", 200, 0).after(time.Second),
					newHTTPLog("alice", "/.github/workflows", 200, 0).after(2 * time.Second),
					newHTTPLog("alice", "/.well-known/openid-configuration", 200, 0).after(3 * time.Second),
				},
			},
		},
		"large-downloads": {
			matched: [][]*templateLog{
				repeatLog(512, time.Second, func(i int) *templateLog {
					return newHTTPLog("alice", fmt.Sprintf("/files/%d", i), 200, 10<<20)
				}),
				{newTCPLog("alice", 5<<30)},
				{
					newTCPLog("alice", 3<<30),
					newHTTPLog("alice", "/export", 200, 2<<30).after(59 * time.Minute),
				},
			},
			unmatched: [][]*templateLog{
				repeatLog(511, time.Second, func(i int) *templateLog {
					return newHTTPLog("alice", fmt.Sprintf("/files/%d", i), 200, 10<<20)
				}),
				{newHTTPLog("ci", "/export", 200, 10<<30)},
				{newHTTPLog("alice", "/export", 403, 10<<30).denied(noPolicyMatch)},
				{
					newTCPLog("alice", 3<<30),
					newHTTPLog("alice", "/export", 200, 2<<30).after(60 * time.Minute),
				},
				{newRDPLog("alice", 10<<30)},
			},
		},
		"cloud-metadata-access": {
			matched: [][]*templateLog{
				{newForwardLog("169.254.169.254")},
				{newSOCKS5Log("metadata.google.internal").denied(noPolicyMatch)},
			},
			unmatched: [][]*templateLog{
				{newForwardLog("10.0.0.1"), newSOCKS5Log("example.com"), newSSHLog("alice", "ssh", shell)},
			},
		},
		"dns-tunneling": {
			matched: [][]*templateLog{
				repeatLog(50, time.Second, func(i int) *templateLog {
					return newDNSLog(fmt.Sprintf("%s.%s.%d.example.com.",
						strings.Repeat("a", 60), strings.Repeat("b", 60), i))
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(50, time.Second, func(i int) *templateLog {
					return newDNSLog(fmt.Sprintf("host-%d.example.com.", i))
				}),
			},
		},
		"llm-guardrail-violations": {
			matched: [][]*templateLog{
				repeatLog(5, time.Minute, func(i int) *templateLog {
					if i == 0 {
						return newLLMLog(&corev1.AccessLog_Entry_Info_LLM{
							Type:         corev1.AccessLog_Entry_Info_LLM_COMPLETE,
							FinishReason: corev1.AccessLog_Entry_Info_LLM_CONTENT_FILTER,
						})
					}
					return newGuardrailLog(corev1.AccessLog_Entry_Info_LLM_Guardrail_DENIED)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(10, time.Minute, func(_ int) *templateLog {
					return newGuardrailLog(corev1.AccessLog_Entry_Info_LLM_Guardrail_PASS)
				}),
			},
		},
		"llm-token-limit-exceeded": {
			matched: [][]*templateLog{
				repeatLog(20, time.Minute, func(_ int) *templateLog {
					return newTokenLimitLog(corev1.AccessLog_Entry_Info_LLM_TokenRateLimit_DENIED)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(40, time.Minute, func(_ int) *templateLog {
					return newTokenLimitLog(corev1.AccessLog_Entry_Info_LLM_TokenRateLimit_ALLOWED)
				}),
			},
		},
		"llm-high-token-usage": {
			matched: [][]*templateLog{
				repeatLog(250, 10*time.Second, func(_ int) *templateLog {
					return newTokensLog(200_000)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(249, 10*time.Second, func(_ int) *templateLog {
					return newTokensLog(200_000)
				}),
			},
		},
		"mcp-blocked-tool-calls": {
			matched: [][]*templateLog{
				repeatLog(5, time.Minute, func(i int) *templateLog {
					if i%2 == 0 {
						return newMCPLog("tools/call", "run_query", -40005, false)
					}
					return newMCPLog("tools/call", "run_query", 0, false).denied(policyMatch)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(10, time.Minute, func(_ int) *templateLog {
					return newMCPLog("tools/list", "", 0, false).denied(policyMatch)
				}),
				repeatLog(10, time.Minute, func(_ int) *templateLog {
					return newMCPLog("tools/call", "run_query", -32602, false)
				}),
			},
		},
		"mcp-destructive-tool-calls": {
			matched: [][]*templateLog{
				repeatLog(10, time.Second, func(i int) *templateLog {
					return newMCPLog("tools/call", []string{"delete_issue", "dropTable", "repo.bulkDelete"}[i%3], 0, false)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(20, time.Second, func(i int) *templateLog {
					return newMCPLog("tools/call", []string{"get_issue", "select_dropdown", "create_droplet"}[i%3], 0, false)
				}),
				repeatLog(10, time.Second, func(_ int) *templateLog {
					return newMCPLog("prompts/get", "delete_issue", 0, false)
				}),
			},
		},
		"mcp-tool-errors": {
			matched: [][]*templateLog{
				repeatLog(20, time.Minute, func(i int) *templateLog {
					if i%2 == 0 {
						return newMCPLog("tools/call", "run_query", 0, true)
					}
					return newMCPLog("tools/call", "missing", -32602, false)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(40, time.Minute, func(_ int) *templateLog {
					return newMCPLog("tools/call", "run_query", -40005, false)
				}),
			},
		},
		"bulk-deletions": {
			matched: [][]*templateLog{
				repeatLog(20, time.Second, func(i int) *templateLog {
					return newAuditLog("alice", []string{"DeleteUser", "DeleteService"}[i%2])
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(20, time.Second, func(_ int) *templateLog {
					return newAuditLog("alice", "UpdateService")
				}),
			},
		},
		"identity-provider-change": {
			matched: [][]*templateLog{
				{newAuditLog("alice", "CreateIdentityProvider")},
				{newAuditLog("alice", "UpdateDirectoryProvider")},
			},
			unmatched: [][]*templateLog{
				{newAuditLog("alice", "UpdateUser")},
			},
		},
		"authenticator-removal": {
			matched: [][]*templateLog{
				{newAuditLog("alice", "DeleteAuthenticator")},
			},
			unmatched: [][]*templateLog{
				{newAuditLog("alice", "UpdateAuthenticator")},
			},
		},
		"denied-admin-changes": {
			matched: [][]*templateLog{
				repeatLog(3, time.Minute, func(i int) *templateLog {
					return newAPILog("octelium.api.main.core.v1",
						[]string{"CreateCredential", "GenerateCredentialToken", "UpdateUser"}[i], 0).denied(noPolicyMatch)
				}),
			},
			unmatched: [][]*templateLog{
				repeatLog(5, time.Minute, func(_ int) *templateLog {
					return newAPILog("octelium.api.main.core.v1", "ListUser", 0).denied(noPolicyMatch)
				}),
				repeatLog(5, time.Minute, func(_ int) *templateLog {
					return newAPILog("octelium.api.main.core.v1", "UpdateUser", 0)
				}),
				repeatLog(5, time.Minute, func(_ int) *templateLog {
					return newAPILog("payments.v1", "CreatePayment", 0).denied(noPolicyMatch)
				}),
			},
		},
		"detection-settings-change": {
			matched: [][]*templateLog{
				{newAPILog("octelium.api.main.risk.v1", "UpdateDetectionRule", 0)},
				{newAPILog("octelium.api.main.risk.v1", "DeleteResponsePolicy", 0)},
				{newAPILog("octelium.api.main.core.v1", "UpdateClusterConfig", 0)},
			},
			unmatched: [][]*templateLog{
				{newAPILog("octelium.api.main.risk.v1", "UpdateDetectionRule", 3)},
				{newAPILog("octelium.api.main.risk.v1", "CreateDetectionRule", 0)},
				{newAPILog("octelium.api.main.risk.v1", "PreviewDetectionRule", 0)},
				{newAPILog("octelium.api.main.risk.v1", "UpdateDetectionRule", 0).denied(noPolicyMatch)},
				{newAPILog("payments.v1", "UpdateClusterConfig", 0)},
			},
		},
		"log-export-change": {
			matched: [][]*templateLog{
				{newAuditLog("alice", "DeleteCollectorExporter")},
			},
			unmatched: [][]*templateLog{
				{newAuditLog("alice", "CreateCollectorExporter")},
			},
		},
	} {
		spec := specs[name]
		t.Run(name, func(t *testing.T) {
			require.NotNil(t, spec)
			for i, logs := range tc.matched {
				assert.Equal(t, 1, newTestServer(t).countTemplateDetections(t, spec, logs), "matched %d", i)
			}
			for i, logs := range tc.unmatched {
				assert.Equal(t, 0, newTestServer(t).countTemplateDetections(t, spec, logs), "unmatched %d", i)
			}
		})
		delete(specs, name)
	}

	assert.Empty(t, specs)
}
