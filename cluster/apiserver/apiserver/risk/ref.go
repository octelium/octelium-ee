// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"context"

	"github.com/octelium/octelium-ee/pkg/apiutils/uriskv1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var refKinds = map[string]string{
	"userRef":            ucorev1.KindUser,
	"groupRef":           ucorev1.KindGroup,
	"sessionRef":         ucorev1.KindSession,
	"deviceRef":          ucorev1.KindDevice,
	"serviceRef":         ucorev1.KindService,
	"serviceRefs":        ucorev1.KindService,
	"namespaceRef":       ucorev1.KindNamespace,
	"namespaceRefs":      ucorev1.KindNamespace,
	"protectedUserRefs":  ucorev1.KindUser,
	"protectedGroupRefs": ucorev1.KindGroup,
	"detectionRuleRef":   uriskv1.KindDetectionRule,
	"detectionRef":       uriskv1.KindDetection,
	"assigneeRef":        ucorev1.KindUser,
}

func walkRefs(m protoreflect.Message, fn func(name string, ref *metav1.ObjectReference) error) error {
	var err error

	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.Kind() != protoreflect.MessageKind || fd.IsMap() {
			return true
		}

		visit := func(m protoreflect.Message) error {
			if ref, ok := m.Interface().(*metav1.ObjectReference); ok {
				return fn(string(fd.Name()), ref)
			}
			return walkRefs(m, fn)
		}

		if !fd.IsList() {
			err = visit(v.Message())
			return err == nil
		}

		for i := range v.List().Len() {
			if err = visit(v.List().Get(i).Message()); err != nil {
				return false
			}
		}

		return true
	})

	return err
}

func (s *Server) resolveRefs(ctx context.Context, spec, cur proto.Message) error {
	current := make(map[string]*metav1.ObjectReference)
	if cur != nil {
		if err := walkRefs(cur.ProtoReflect(), func(_ string, ref *metav1.ObjectReference) error {
			current[ref.Uid] = ref
			return nil
		}); err != nil {
			return err
		}
	}

	return walkRefs(spec.ProtoReflect(), func(name string, ref *metav1.ObjectReference) error {
		kind := ref.Kind
		if name != "entityRef" {
			kind = refKinds[name]
		}
		if ref.Kind != "" && ref.Kind != kind {
			return grpcutils.InvalidArg("Invalid kind of the %s: %s", name, ref.Kind)
		}

		refName := ref.Name
		if kind == ucorev1.KindService && refName != "" {
			refName = vutils.GetServiceFullNameFromName(refName)
		}

		opts := &rmetav1.GetOptions{Uid: ref.Uid}
		if ref.Uid == "" {
			opts.Name = refName
		}

		res, err := s.getRefResource(ctx, kind, opts)
		if err != nil {
			switch {
			case grpcerr.IsNotFound(err):
				if item, ok := current[ref.Uid]; ok && ref.Uid != "" && item.Kind == kind {
					proto.Reset(ref)
					proto.Merge(ref, item)
					return nil
				}
				return grpcutils.InvalidArg("The %s %s of the %s does not exist", kind, opts.Name+opts.Uid, name)
			case grpcerr.IsInvalidArg(err):
				return grpcutils.InvalidArg("Invalid %s", name)
			default:
				return grpcutils.InternalWithErr(err)
			}
		}

		if refName != "" && refName != res.GetMetadata().Name {
			return grpcutils.InvalidArg("The uid and the name of the %s do not match", name)
		}

		proto.Reset(ref)
		proto.Merge(ref, umetav1.GetObjectReference(res))
		ref.ResourceVersion = ""

		return nil
	})
}

func (s *Server) getRefResource(ctx context.Context, kind string, opts *rmetav1.GetOptions) (umetav1.ResourceObjectI, error) {
	switch kind {
	case ucorev1.KindUser:
		return s.octeliumC.CoreC().GetUser(ctx, opts)
	case ucorev1.KindGroup:
		return s.octeliumC.CoreC().GetGroup(ctx, opts)
	case ucorev1.KindSession:
		return s.octeliumC.CoreC().GetSession(ctx, opts)
	case ucorev1.KindDevice:
		return s.octeliumC.CoreC().GetDevice(ctx, opts)
	case ucorev1.KindService:
		return s.octeliumC.CoreC().GetService(ctx, opts)
	case ucorev1.KindNamespace:
		return s.octeliumC.CoreC().GetNamespace(ctx, opts)
	case uriskv1.KindDetectionRule:
		return s.octeliumC.RiskC().GetDetectionRule(ctx, opts)
	case uriskv1.KindDetection:
		return s.c.GetDetection(ctx, &metav1.GetOptions{Uid: opts.Uid, Name: opts.Name})
	default:
		return nil, grpcutils.InvalidArg("Unsupported kind: %s", kind)
	}
}
