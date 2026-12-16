// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
)

type eventRecord struct {
	ev          *riskv1.Event
	coordinates *corev1.GeoIP_Coordinates
}

func getEventRecord(item *criskv1.ReadLogsResponse_Item) *eventRecord {
	var ret *eventRecord

	switch item.Type.(type) {
	case *criskv1.ReadLogsResponse_Item_AccessLog:
		ret = getAccessEvent(item.GetAccessLog())
	case *criskv1.ReadLogsResponse_Item_AuthenticationLog:
		ret = getAuthenticationEvent(item.GetAuthenticationLog())
	case *criskv1.ReadLogsResponse_Item_AuditLog:
		ret = getAuditEvent(item.GetAuditLog())
	}

	if ret == nil || ret.ev.Id == "" || ret.ev.CreatedAt == nil {
		return nil
	}

	if addr, err := netip.ParseAddr(ret.ev.SourceIP); err == nil {
		ret.ev.SourceIP = addr.Unmap().WithZone("").String()
	}

	return ret
}

func getAccessEvent(log *corev1.AccessLog) *eventRecord {
	common := log.GetEntry().GetCommon()
	if common == nil {
		return nil
	}

	ev := &riskv1.Event{
		Kind:         riskv1.Event_ACCESS,
		Id:           log.GetMetadata().GetId(),
		CreatedAt:    log.GetMetadata().GetCreatedAt(),
		Mode:         common.Mode,
		UserRef:      common.UserRef,
		SessionRef:   common.SessionRef,
		DeviceRef:    common.DeviceRef,
		ServiceRef:   common.ServiceRef,
		NamespaceRef: common.NamespaceRef,
		SourceIP:     common.GetNetwork().GetForwardedClientIP(),
	}

	if ev.SourceIP == "" {
		ev.SourceIP = common.GetNetwork().GetDownstream().GetIp()
	}

	switch common.Status {
	case corev1.AccessLog_Entry_Common_ALLOWED:
		ev.Outcome = riskv1.Event_ALLOWED
	case corev1.AccessLog_Entry_Common_DENIED:
		ev.Outcome = riskv1.Event_DENIED
	}

	if reason := common.GetReason().GetType(); reason != corev1.AccessLog_Entry_Common_Reason_TYPE_UNKNOWN_REASON {
		ev.Reason = reason.String()
	}

	info := log.GetEntry().GetInfo()

	switch {
	case info.GetHttp() != nil:
		setHTTPEvent(ev, info.GetHttp())
	case info.GetKubernetes() != nil:
		k8s := info.GetKubernetes()
		ev.Action = k8s.Verb
		ev.Target = k8s.Resource
		if k8s.Subresource != "" {
			ev.Target = fmt.Sprintf("%s/%s", k8s.Resource, k8s.Subresource)
		}
		ev.Code = getHTTPCode(k8s.GetHttp())
	case info.GetGrpc() != nil:
		grpc := info.GetGrpc()
		ev.Action = grpc.Method
		ev.Target = grpc.ServiceFullName
		if ev.Outcome != riskv1.Event_DENIED {
			ev.Code = &grpc.Status
		}
	case info.GetSsh() != nil:
		ssh := info.GetSsh()
		if ssh.Type == corev1.AccessLog_Entry_Info_SSH_SESSION_RECORDING {
			return nil
		}
		ev.Action = getEnumName(ssh.Type)
		switch {
		case ssh.GetStart() != nil:
			ev.Target = ssh.GetStart().User
		case ssh.GetDirectTCPIPStart() != nil:
			ev.Target = fmt.Sprintf("%s:%d", ssh.GetDirectTCPIPStart().Host, ssh.GetDirectTCPIPStart().Port)
		}
	case info.GetPostgres() != nil:
		pg := info.GetPostgres()
		ev.Action = getEnumName(pg.Type)
		ev.Target = pg.GetStart().GetDatabase()
	case info.GetMysql() != nil:
		mysql := info.GetMysql()
		ev.Action = getEnumName(mysql.Type)
		switch {
		case mysql.GetInitDB() != nil:
			ev.Target = mysql.GetInitDB().Database
		case mysql.GetCreateDB() != nil:
			ev.Target = mysql.GetCreateDB().Database
		case mysql.GetDropDB() != nil:
			ev.Target = mysql.GetDropDB().Database
		}
	case info.GetDns() != nil:
		dns := info.GetDns()
		ev.Action = getEnumName(dns.Type)
		ev.Target = dns.Name
		rcode := int32(dns.Rcode)
		ev.Code = &rcode
	case info.GetMcp() != nil:
		mcp := info.GetMcp()
		if mcp.Type == corev1.AccessLog_Entry_Info_MCP_STREAM_START {
			return nil
		}
		ev.Action = mcp.Method
		ev.Target = mcp.Name
		if mcp.ErrorCode != 0 {
			ev.Code = &mcp.ErrorCode
		}
		if mcp.IsProtocolError {
			ev.Flags = append(ev.Flags, riskv1.Event_PROTOCOL_ERROR)
		}
		if mcp.IsToolError {
			ev.Flags = append(ev.Flags, riskv1.Event_TOOL_ERROR)
		}
	case info.GetLlm() != nil:
		llm := info.GetLlm()
		if llm.Type == corev1.AccessLog_Entry_Info_LLM_STREAM_START {
			return nil
		}
		ev.Action = getEnumName(llm.Operation)
		ev.Target = llm.GetModel().GetEffective()
		if ev.Target == "" {
			ev.Target = llm.GetModel().GetRequested()
		}
		ev.Code = getHTTPCode(llm.GetHttp())
		ev.Flags = getLLMFlags(llm)
	}

	return &eventRecord{
		ev: ev,
	}
}

func setHTTPEvent(ev *riskv1.Event, info *corev1.AccessLog_Entry_Info_HTTP) {
	ev.Action = info.GetRequest().GetMethod()
	ev.Target = info.GetRequest().GetPath()
	ev.Code = getHTTPCode(info)
}

func getHTTPCode(info *corev1.AccessLog_Entry_Info_HTTP) *int32 {
	code := int32(info.GetResponse().GetCode())
	if code == 0 {
		return nil
	}

	return &code
}

func getLLMFlags(llm *corev1.AccessLog_Entry_Info_LLM) []riskv1.Event_Flag {
	var ret []riskv1.Event_Flag
	add := func(flag riskv1.Event_Flag) {
		if !slices.Contains(ret, flag) {
			ret = append(ret, flag)
		}
	}

	for _, guardrail := range llm.Guardrails {
		switch guardrail.Result {
		case corev1.AccessLog_Entry_Info_LLM_Guardrail_DENIED:
			add(riskv1.Event_GUARDRAIL_DENIED)
		case corev1.AccessLog_Entry_Info_LLM_Guardrail_MODIFIED:
			add(riskv1.Event_GUARDRAIL_MODIFIED)
		case corev1.AccessLog_Entry_Info_LLM_Guardrail_ERROR:
			add(riskv1.Event_GUARDRAIL_ERROR)
		}
	}

	if llm.GetTokenRateLimit().GetResult() == corev1.AccessLog_Entry_Info_LLM_TokenRateLimit_DENIED {
		add(riskv1.Event_TOKEN_RATE_LIMITED)
	}

	if llm.FinishReason == corev1.AccessLog_Entry_Info_LLM_CONTENT_FILTER {
		add(riskv1.Event_CONTENT_FILTERED)
	}

	return ret
}

func getAuthenticationEvent(log *enterprisev1.AuthenticationLog) *eventRecord {
	entry := log.GetEntry()
	if entry == nil {
		return nil
	}

	info := entry.GetAuthentication().GetInfo()
	geoip := info.GetGeoip()

	ev := &riskv1.Event{
		Kind:       riskv1.Event_AUTHENTICATION,
		Id:         log.GetMetadata().GetId(),
		CreatedAt:  log.GetMetadata().GetCreatedAt(),
		Action:     getEnumName(info.GetType()),
		UserRef:    entry.UserRef,
		SessionRef: entry.SessionRef,
		DeviceRef:  entry.DeviceRef,
		SourceIP:   info.GetDownstream().GetIpAddress(),
		Country:    strings.ToUpper(geoip.GetCountry().GetCode()),
		Asn:        geoip.GetNetwork().GetAsn(),
	}

	switch entry.Status {
	case enterprisev1.AuthenticationLog_Entry_STATUS_UNSET, enterprisev1.AuthenticationLog_Entry_SUCCESS:
		ev.Outcome = riskv1.Event_SUCCESS
	case enterprisev1.AuthenticationLog_Entry_FAILURE:
		ev.Outcome = riskv1.Event_FAILURE
		ev.Reason = getEnumName(entry.GetFailure().GetReason())
	}

	switch {
	case info.GetIdentityProvider() != nil:
		ev.Target = info.GetIdentityProvider().GetIdentityProviderRef().GetName()
	case info.GetCredential() != nil:
		ev.Target = info.GetCredential().GetCredentialRef().GetName()
	case info.GetAuthenticator() != nil:
		ev.Target = info.GetAuthenticator().GetAuthenticatorRef().GetName()
	}

	return &eventRecord{
		ev:          ev,
		coordinates: geoip.GetCoordinates(),
	}
}

func getAuditEvent(log *enterprisev1.AuditLog) *eventRecord {
	entry := log.GetEntry()
	if entry == nil {
		return nil
	}

	ev := &riskv1.Event{
		Kind:       riskv1.Event_AUDIT,
		Id:         log.GetMetadata().GetId(),
		CreatedAt:  log.GetMetadata().GetCreatedAt(),
		Outcome:    riskv1.Event_SUCCESS,
		Action:     entry.Method,
		UserRef:    entry.UserRef,
		SessionRef: entry.SessionRef,
		DeviceRef:  entry.DeviceRef,
	}

	if ref := entry.ResourceRef; ref != nil {
		ev.Target = strings.Trim(strings.Join([]string{ref.ApiVersion, ref.Kind, ref.Name}, "/"), "/")
	}

	return &eventRecord{
		ev: ev,
	}
}

func getEnumName[T interface {
	~int32
	String() string
}](arg T) string {
	if arg == 0 {
		return ""
	}

	return arg.String()
}

func getFlagsMask(flags []riskv1.Event_Flag) uint32 {
	var ret uint32
	for _, flag := range flags {
		if flag > 0 && flag < 32 {
			ret |= 1 << uint32(flag)
		}
	}

	return ret
}

func getFlagsFromMask(mask uint32) []riskv1.Event_Flag {
	var ret []riskv1.Event_Flag
	for i := range 32 {
		if i > 0 && mask&(1<<uint32(i)) != 0 {
			ret = append(ret, riskv1.Event_Flag(i))
		}
	}

	return ret
}

func getAddrKey(addr netip.Addr) string {
	if addr.Is4() {
		b := addr.As4()
		return "4" + hex.EncodeToString(b[:])
	}

	b := addr.As16()
	return "6" + hex.EncodeToString(b[:])
}

func getIPKey(arg string) string {
	addr, err := netip.ParseAddr(arg)
	if err != nil {
		return ""
	}

	return getAddrKey(addr.Unmap().WithZone(""))
}

func getNetworkKeyRange(prefix netip.Prefix) (string, string) {
	if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}

	prefix = prefix.Masked()

	lo := prefix.Addr()
	hi := lo.AsSlice()
	for i := prefix.Bits(); i < len(hi)*8; i++ {
		hi[i/8] |= 1 << (7 - uint(i%8))
	}

	hiAddr, _ := netip.AddrFromSlice(hi)

	return getAddrKey(lo), getAddrKey(hiAddr)
}
