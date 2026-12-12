// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"net/netip"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/stretchr/testify/assert"
)

func newTestAccessLog(info *corev1.AccessLog_Entry_Info) *corev1.AccessLog {
	return &corev1.AccessLog{
		Metadata: &metav1.LogMetadata{
			Id:        "access-1",
			CreatedAt: pbutils.Timestamp(time.Now()),
		},
		Entry: &corev1.AccessLog_Entry{
			Common: &corev1.AccessLog_Entry_Common{
				Status: corev1.AccessLog_Entry_Common_DENIED,
				Mode:   corev1.Service_Spec_HTTP,
				Reason: &corev1.AccessLog_Entry_Common_Reason{
					Type: corev1.AccessLog_Entry_Common_Reason_NO_POLICY_MATCH,
				},
				UserRef:    &metav1.ObjectReference{Uid: "usr-uid", Name: "alice"},
				SessionRef: &metav1.ObjectReference{Uid: "sess-uid", Name: "sess"},
				ServiceRef: &metav1.ObjectReference{Uid: "svc-uid", Name: "svc.default"},
				Network: &corev1.AccessLog_Entry_Common_Network{
					Downstream: &corev1.AccessLog_Entry_Common_Network_Endpoint{
						Ip: "10.0.0.1",
					},
				},
			},
			Info: info,
		},
	}
}

func TestGetAccessEvent(t *testing.T) {
	{
		log := newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Http{
				Http: &corev1.AccessLog_Entry_Info_HTTP{
					Request: &corev1.AccessLog_Entry_Info_HTTP_Request{
						Method: "POST",
						Path:   "/admin",
					},
					Response: &corev1.AccessLog_Entry_Info_HTTP_Response{
						Code: 403,
					},
				},
			},
		})

		record := getEventRecord(&criskv1.ReadLogsResponse_Item{
			Type: &criskv1.ReadLogsResponse_Item_AccessLog{AccessLog: log},
		})
		assert.NotNil(t, record)
		ev := record.ev
		assert.Equal(t, riskv1.Event_ACCESS, ev.Kind)
		assert.Equal(t, "access-1", ev.Id)
		assert.Equal(t, riskv1.Event_DENIED, ev.Outcome)
		assert.Equal(t, "NO_POLICY_MATCH", ev.Reason)
		assert.Equal(t, corev1.Service_Spec_HTTP, ev.Mode)
		assert.Equal(t, "POST", ev.Action)
		assert.Equal(t, "/admin", ev.Target)
		assert.Equal(t, int32(403), ev.Code)
		assert.Equal(t, "alice", ev.UserRef.Name)
		assert.Equal(t, "svc.default", ev.ServiceRef.Name)
		assert.Equal(t, "10.0.0.1", ev.SourceIP)

		log.Entry.Common.Network.ForwardedClientIP = "203.0.113.7"
		assert.Equal(t, "203.0.113.7", getAccessEvent(log).ev.SourceIP)
	}

	{
		ev := getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Kubernetes_{
				Kubernetes: &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb:        "create",
					Resource:    "pods",
					Subresource: "exec",
				},
			},
		})).ev
		assert.Equal(t, "create", ev.Action)
		assert.Equal(t, "pods/exec", ev.Target)
	}

	{
		ev := getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Ssh{
				Ssh: &corev1.AccessLog_Entry_Info_SSH{
					Type: corev1.AccessLog_Entry_Info_SSH_START,
					Details: &corev1.AccessLog_Entry_Info_SSH_Start_{
						Start: &corev1.AccessLog_Entry_Info_SSH_Start{
							User: "root",
						},
					},
				},
			},
		})).ev
		assert.Equal(t, "START", ev.Action)
		assert.Equal(t, "root", ev.Target)

		assert.Nil(t, getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Ssh{
				Ssh: &corev1.AccessLog_Entry_Info_SSH{
					Type: corev1.AccessLog_Entry_Info_SSH_SESSION_RECORDING,
				},
			},
		})))
	}

	{
		ev := getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Dns{
				Dns: &corev1.AccessLog_Entry_Info_DNS{
					Type:  corev1.AccessLog_Entry_Info_DNS_A,
					Name:  "example.com",
					Rcode: 3,
				},
			},
		})).ev
		assert.Equal(t, "A", ev.Action)
		assert.Equal(t, "example.com", ev.Target)
		assert.Equal(t, int32(3), ev.Code)
	}

	{
		ev := getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Mcp{
				Mcp: &corev1.AccessLog_Entry_Info_MCP{
					Type:        corev1.AccessLog_Entry_Info_MCP_COMPLETE,
					Method:      "tools/call",
					Name:        "delete_repo",
					IsToolError: true,
					ErrorCode:   -32000,
				},
			},
		})).ev
		assert.Equal(t, "tools/call", ev.Action)
		assert.Equal(t, "delete_repo", ev.Target)
		assert.Equal(t, int32(-32000), ev.Code)
		assert.Equal(t, []riskv1.Event_Flag{riskv1.Event_TOOL_ERROR}, ev.Flags)

		assert.Nil(t, getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Mcp{
				Mcp: &corev1.AccessLog_Entry_Info_MCP{
					Type: corev1.AccessLog_Entry_Info_MCP_STREAM_START,
				},
			},
		})))
	}

	{
		ev := getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Llm{
				Llm: &corev1.AccessLog_Entry_Info_LLM{
					Type:      corev1.AccessLog_Entry_Info_LLM_COMPLETE,
					Operation: corev1.Service_Spec_Config_LLM_GENERATE,
					Model: &corev1.AccessLog_Entry_Info_LLM_Model{
						Requested: "requested",
						Effective: "effective",
					},
					Guardrails: []*corev1.AccessLog_Entry_Info_LLM_Guardrail{
						{Result: corev1.AccessLog_Entry_Info_LLM_Guardrail_PASS},
						{Result: corev1.AccessLog_Entry_Info_LLM_Guardrail_DENIED},
						{Result: corev1.AccessLog_Entry_Info_LLM_Guardrail_DENIED},
					},
					TokenRateLimit: &corev1.AccessLog_Entry_Info_LLM_TokenRateLimit{
						Result: corev1.AccessLog_Entry_Info_LLM_TokenRateLimit_DENIED,
					},
					FinishReason: corev1.AccessLog_Entry_Info_LLM_CONTENT_FILTER,
				},
			},
		})).ev
		assert.Equal(t, "GENERATE", ev.Action)
		assert.Equal(t, "effective", ev.Target)
		assert.Equal(t, []riskv1.Event_Flag{
			riskv1.Event_GUARDRAIL_DENIED, riskv1.Event_TOKEN_RATE_LIMITED, riskv1.Event_CONTENT_FILTERED,
		}, ev.Flags)

		assert.Nil(t, getAccessEvent(newTestAccessLog(&corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Llm{
				Llm: &corev1.AccessLog_Entry_Info_LLM{
					Type: corev1.AccessLog_Entry_Info_LLM_STREAM_START,
				},
			},
		})))
	}

	assert.Nil(t, getAccessEvent(&corev1.AccessLog{}))
	assert.Nil(t, getEventRecord(&criskv1.ReadLogsResponse_Item{
		Type: &criskv1.ReadLogsResponse_Item_AccessLog{AccessLog: &corev1.AccessLog{
			Entry: &corev1.AccessLog_Entry{Common: &corev1.AccessLog_Entry_Common{}},
		}},
	}))
}

func TestGetAuthenticationEvent(t *testing.T) {
	log := &enterprisev1.AuthenticationLog{
		Metadata: &metav1.LogMetadata{
			Id:        "auth-1",
			CreatedAt: pbutils.Timestamp(time.Now()),
		},
		Entry: &enterprisev1.AuthenticationLog_Entry{
			UserRef:    &metav1.ObjectReference{Uid: "usr-uid", Name: "alice"},
			SessionRef: &metav1.ObjectReference{Uid: "sess-uid", Name: "sess"},
			Authentication: &corev1.Session_Status_Authentication{
				Info: &corev1.Session_Status_Authentication_Info{
					Type: corev1.Session_Status_Authentication_Info_IDENTITY_PROVIDER,
					Details: &corev1.Session_Status_Authentication_Info_IdentityProvider_{
						IdentityProvider: &corev1.Session_Status_Authentication_Info_IdentityProvider{
							IdentityProviderRef: &metav1.ObjectReference{Name: "github"},
						},
					},
					Downstream: &corev1.Session_Status_Authentication_Info_Downstream{
						IpAddress: "203.0.113.7",
					},
					Geoip: &corev1.GeoIP{
						Country: &corev1.GeoIP_Country{Code: "fr"},
						Network: &corev1.GeoIP_Network{Asn: 3215},
						Coordinates: &corev1.GeoIP_Coordinates{
							Latitude:       48.85,
							Longitude:      2.35,
							AccuracyRadius: 20,
						},
					},
				},
			},
		},
	}

	record := getEventRecord(&criskv1.ReadLogsResponse_Item{
		Type: &criskv1.ReadLogsResponse_Item_AuthenticationLog{AuthenticationLog: log},
	})
	assert.NotNil(t, record)
	ev := record.ev
	assert.Equal(t, riskv1.Event_AUTHENTICATION, ev.Kind)
	assert.Equal(t, riskv1.Event_SUCCESS, ev.Outcome)
	assert.Equal(t, "IDENTITY_PROVIDER", ev.Action)
	assert.Equal(t, "github", ev.Target)
	assert.Equal(t, "203.0.113.7", ev.SourceIP)
	assert.Equal(t, "FR", ev.Country)
	assert.Equal(t, int64(3215), ev.Asn)
	assert.Equal(t, 48.85, record.coordinates.Latitude)

	log.Entry.Status = enterprisev1.AuthenticationLog_Entry_FAILURE
	log.Entry.Failure = &enterprisev1.AuthenticationLog_Entry_Failure{
		Reason: enterprisev1.AuthenticationLog_Entry_Failure_INVALID_CREDENTIAL,
	}
	ev = getAuthenticationEvent(log).ev
	assert.Equal(t, riskv1.Event_FAILURE, ev.Outcome)
	assert.Equal(t, "INVALID_CREDENTIAL", ev.Reason)

	log.Entry.Status = enterprisev1.AuthenticationLog_Entry_SUCCESS
	assert.Equal(t, riskv1.Event_SUCCESS, getAuthenticationEvent(log).ev.Outcome)

	log.Entry.Status = enterprisev1.AuthenticationLog_Entry_STATUS_UNSET
	assert.Equal(t, riskv1.Event_SUCCESS, getAuthenticationEvent(log).ev.Outcome)

	log.Entry.Status = enterprisev1.AuthenticationLog_Entry_Status(100)
	ev = getAuthenticationEvent(log).ev
	assert.Equal(t, riskv1.Event_OUTCOME_UNSET, ev.Outcome)
	assert.Equal(t, "", ev.Reason)

	log.Entry.Status = enterprisev1.AuthenticationLog_Entry_SUCCESS
	log.Entry.Authentication.Info.Downstream.IpAddress = "::ffff:203.0.113.7"
	record = getEventRecord(&criskv1.ReadLogsResponse_Item{
		Type: &criskv1.ReadLogsResponse_Item_AuthenticationLog{AuthenticationLog: log},
	})
	assert.Equal(t, "203.0.113.7", record.ev.SourceIP)

	log.Entry.Authentication.Info.Downstream.IpAddress = "2001:0db8:0000::0001"
	record = getEventRecord(&criskv1.ReadLogsResponse_Item{
		Type: &criskv1.ReadLogsResponse_Item_AuthenticationLog{AuthenticationLog: log},
	})
	assert.Equal(t, "2001:db8::1", record.ev.SourceIP)
}

func TestGetAuditEvent(t *testing.T) {
	record := getEventRecord(&criskv1.ReadLogsResponse_Item{
		Type: &criskv1.ReadLogsResponse_Item_AuditLog{AuditLog: &enterprisev1.AuditLog{
			Metadata: &metav1.LogMetadata{
				Id:        "audit-1",
				CreatedAt: pbutils.Timestamp(time.Now()),
			},
			Entry: &enterprisev1.AuditLog_Entry{
				Method:  "DeleteUser",
				UserRef: &metav1.ObjectReference{Uid: "usr-uid", Name: "alice"},
				ResourceRef: &metav1.ObjectReference{
					ApiVersion: "core/v1",
					Kind:       "User",
					Name:       "bob",
				},
			},
		}},
	})
	assert.NotNil(t, record)
	assert.Equal(t, riskv1.Event_AUDIT, record.ev.Kind)
	assert.Equal(t, riskv1.Event_SUCCESS, record.ev.Outcome)
	assert.Equal(t, "DeleteUser", record.ev.Action)
	assert.Equal(t, "core/v1/User/bob", record.ev.Target)
}

func TestFlagsCapacity(t *testing.T) {
	for value := range riskv1.Event_Flag_name {
		assert.Less(t, value, int32(32))
	}
}

func TestFlagsMask(t *testing.T) {
	flags := []riskv1.Event_Flag{riskv1.Event_GUARDRAIL_DENIED, riskv1.Event_TOOL_ERROR}
	mask := getFlagsMask(flags)
	assert.Equal(t, uint32(1<<1|1<<7), mask)
	assert.Equal(t, flags, getFlagsFromMask(mask))
	assert.Nil(t, getFlagsFromMask(0))
}

func TestIPKey(t *testing.T) {
	assert.Equal(t, "", getIPKey("invalid"))
	assert.Equal(t, "40a000001", getIPKey("10.0.0.1"))
	assert.Equal(t, getIPKey("10.0.0.1"), getIPKey("::ffff:10.0.0.1"))
	assert.Equal(t, "620010db8000000000000000000000001", getIPKey("2001:db8::1"))
	assert.Equal(t, getIPKey("2001:db8::1"), getIPKey("2001:0db8:0000::0001"))

	lo, hi := getNetworkKeyRange(netip.MustParsePrefix("10.0.0.0/8"))
	assert.Equal(t, "40a000000", lo)
	assert.Equal(t, "40affffff", hi)
	assert.True(t, getIPKey("10.20.30.40") >= lo && getIPKey("10.20.30.40") <= hi)
	assert.False(t, getIPKey("11.0.0.0") >= lo && getIPKey("11.0.0.0") <= hi)
	assert.False(t, getIPKey("2001:db8::1") >= lo && getIPKey("2001:db8::1") <= hi)

	lo, hi = getNetworkKeyRange(netip.MustParsePrefix("2001:db8::/32"))
	assert.True(t, getIPKey("2001:db8::1") >= lo && getIPKey("2001:db8::1") <= hi)
	assert.False(t, getIPKey("2001:db9::1") >= lo && getIPKey("2001:db9::1") <= hi)

	lo, hi = getNetworkKeyRange(netip.MustParsePrefix("192.168.1.5/32"))
	assert.Equal(t, lo, hi)
	assert.Equal(t, getIPKey("192.168.1.5"), lo)

	inRange := func(prefix, ip string) bool {
		lo, hi := getNetworkKeyRange(netip.MustParsePrefix(prefix))
		return getIPKey(ip) >= lo && getIPKey(ip) <= hi
	}

	assert.True(t, inRange("::/0", "2001:db8::1"))
	assert.False(t, inRange("::/0", "192.0.2.1"))
	assert.True(t, inRange("0.0.0.0/0", "192.0.2.1"))
	assert.False(t, inRange("0.0.0.0/0", "2001:db8::1"))
	assert.True(t, inRange("::ffff:10.0.0.0/104", "10.1.2.3"))
	assert.False(t, inRange("::ffff:10.0.0.0/104", "11.1.2.3"))
	assert.True(t, inRange("2001:db8::1/128", "2001:db8::1"))
	assert.False(t, inRange("2001:db8::1/128", "2001:db8::2"))
}

func TestAlignDown(t *testing.T) {
	ts := time.Date(2026, 12, 12, 10, 7, 31, 0, time.UTC)
	assert.Equal(t, time.Date(2026, 12, 12, 10, 5, 0, 0, time.UTC), alignDown(ts, 5*time.Minute))
	assert.Equal(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC), alignDown(ts, 24*time.Hour))
	assert.Equal(t, alignDown(ts, 7*time.Minute), alignDown(alignDown(ts, 7*time.Minute), 7*time.Minute))
	assert.Equal(t, int64(0), alignDown(ts, 7*time.Minute).UnixMicro()%(7*time.Minute).Microseconds())
}
