// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package auditutils

import (
	"strings"

	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Opts struct {
	Resource     umetav1.ResourceObjectI
	ActorRef     *metav1.ObjectReference
	Session      *corev1.Session
	Operation    string
	CreatedAt    *timestamppb.Timestamp
	ChangedPaths []string
}

func NewAuditLog(o *Opts) *enterprisev1.AuditLog {
	pkg, svc, method := parseOperation(o.Operation)

	return &enterprisev1.AuditLog{
		ApiVersion: uenterprisev1.APIVersion,
		Kind:       uenterprisev1.KindAuditLog,
		Metadata: &metav1.LogMetadata{
			Id:        vutils.GenerateLogID(),
			CreatedAt: o.CreatedAt,
			ActorRef:  o.ActorRef,
			TargetRef: umetav1.GetObjectReference(o.Resource),
		},
		Entry: &enterprisev1.AuditLog_Entry{
			ResourceRef:  umetav1.GetObjectReference(o.Resource),
			SessionRef:   o.ActorRef,
			Operation:    o.Operation,
			UserRef:      o.Session.GetStatus().GetUserRef(),
			DeviceRef:    o.Session.GetStatus().GetDeviceRef(),
			Package:      pkg,
			Service:      svc,
			Method:       method,
			ChangedPaths: o.ChangedPaths,
		},
	}
}

func parseOperation(operation string) (string, string, string) {
	fullSvc, method, ok := strings.Cut(operation, "/")
	if !ok {
		return "", "", ""
	}

	idx := strings.LastIndex(fullSvc, ".")
	if idx <= 0 || idx == len(fullSvc)-1 {
		return "", "", method
	}

	return fullSvc[:idx], fullSvc[idx+1:], method
}
