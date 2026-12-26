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
	"net/netip"
	"slices"
	"strings"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
)

type eventRecord struct {
	ev          *riskv1.Event
	coordinates *corev1.GeoIP_Coordinates
	seq         uint64
	item        *criskv1.ReadLogsResponse_Item

	connectionID string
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

	ret.seq = item.Seq
	ret.item = item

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

	if _, ok := corev1.Service_Spec_Criticality_name[int32(common.ServiceCriticality)]; ok {
		ev.ServiceCriticality = common.ServiceCriticality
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
		ev.Code = getHTTPCode(info.GetHttp())
	case info.GetKubernetes() != nil:
		ev.Code = getHTTPCode(info.GetKubernetes().GetHttp())
	case info.GetGrpc() != nil:
		if ev.Outcome != riskv1.Event_DENIED {
			ev.Code = &info.GetGrpc().Status
		}
	case info.GetSsh() != nil:
		if info.GetSsh().Type == corev1.AccessLog_Entry_Info_SSH_SESSION_RECORDING {
			return nil
		}
	case info.GetDns() != nil:
		rcode := int32(info.GetDns().Rcode)
		ev.Code = &rcode
	case info.GetMcp() != nil:
		mcp := info.GetMcp()
		if mcp.Type == corev1.AccessLog_Entry_Info_MCP_STREAM_START {
			return nil
		}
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
		ev.Code = getHTTPCode(llm.GetHttp())
		ev.Flags = getLLMFlags(llm)
	}

	if isResponseDenied(common) {
		ev.Flags = append(ev.Flags, riskv1.Event_RESPONSE_DENIED)
	}

	if isStepUpRequired(common) {
		ev.Flags = append(ev.Flags, riskv1.Event_STEP_UP_REQUIRED)
	}

	ret := &eventRecord{
		ev: ev,
	}
	setMeasures(ret, log.GetEntry())

	return ret
}

func setMeasures(record *eventRecord, entry *corev1.AccessLog_Entry) {
	ev := record.ev
	if ev.Outcome == riskv1.Event_DENIED {
		return
	}

	setHTTPSizes := func(info *corev1.AccessLog_Entry_Info_HTTP) {
		ev.SentBytes = info.GetResponse().GetBodyBytes()
		ev.ReceivedBytes = info.GetRequest().GetBodyBytes()
	}

	info := entry.GetInfo()

	switch {
	case info.GetHttp() != nil:
		setHTTPSizes(info.GetHttp())
		record.connectionID = entry.GetCommon().ConnectionID
	case info.GetGrpc() != nil:
		setHTTPSizes(info.GetGrpc().GetHttp())
		record.connectionID = entry.GetCommon().ConnectionID
	case info.GetKubernetes() != nil:
		if info.GetKubernetes().Type != corev1.AccessLog_Entry_Info_Kubernetes_STREAM_START {
			setHTTPSizes(info.GetKubernetes().GetHttp())
		}
	case info.GetMcp() != nil:
		setHTTPSizes(info.GetMcp().GetHttp())
	case info.GetLlm() != nil:
		setHTTPSizes(info.GetLlm().GetHttp())
		ev.Tokens = getLLMTokens(info.GetLlm())
	case info.GetTcp() != nil:
		ev.SentBytes = info.GetTcp().SentBytes
		ev.ReceivedBytes = info.GetTcp().ReceivedBytes
	case info.GetSocks5() != nil:
		ev.SentBytes = info.GetSocks5().SentBytes
		ev.ReceivedBytes = info.GetSocks5().ReceivedBytes
	}

	ev.SentBytes = min(ev.SentBytes, riskutils.MaxMeasure)
	ev.ReceivedBytes = min(ev.ReceivedBytes, riskutils.MaxMeasure)
	ev.Tokens = min(ev.Tokens, riskutils.MaxMeasure)
}

func getLLMTokens(llm *corev1.AccessLog_Entry_Info_LLM) uint64 {
	if llm.Usage != nil {
		return llm.Usage.TotalTokens
	}

	isFailed := llm.Source == corev1.AccessLog_Entry_Info_LLM_UPSTREAM && llm.GetHttp().GetResponse().GetCode() >= 400
	if !llm.IsUpstreamInvoked || isFailed {
		return 0
	}

	return llm.EstimatedInputTokens
}

func isResponseDenied(common *corev1.AccessLog_Entry_Common) bool {
	ref := common.GetReason().GetDetails().GetPolicyMatch().GetInlinePolicy().GetResourceRef()

	return common.Status == corev1.AccessLog_Entry_Common_DENIED &&
		common.GetReason().GetType() == corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH &&
		ref.GetApiVersion() == uriskv1.APIVersion && ref.GetKind() == uriskv1.KindResponseAction
}

func isStepUpRequired(common *corev1.AccessLog_Entry_Common) bool {
	return common.Status == corev1.AccessLog_Entry_Common_DENIED &&
		common.GetReason().GetType() == corev1.AccessLog_Entry_Common_Reason_POLICY_MATCH &&
		common.GetReason().GetDetails().GetPolicyMatch().GetStepUp() != nil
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
		UserRef:    entry.UserRef,
		SessionRef: entry.SessionRef,
		DeviceRef:  entry.DeviceRef,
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
