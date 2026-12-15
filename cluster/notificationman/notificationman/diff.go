// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"slices"
	"strings"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const maxChangedPaths = 100

var excludedChangedPaths = []string{
	"metadata.resourceVersion",
	"metadata.lastResourceVersion",
	"metadata.updatedAt",
	"metadata.actorRef",
	"metadata.actorOperation",
}

func getChangedPaths(kind *notificationutils.Kind, oldMsg, newMsg proto.Message) []string {
	if oldMsg == nil || newMsg == nil {
		return nil
	}

	var ret []string
	diffMessages("", oldMsg.ProtoReflect(), newMsg.ProtoReflect(), &ret)

	ret = slices.DeleteFunc(ret, func(pth string) bool {
		return slices.Contains(excludedChangedPaths, pth)
	})

	if notificationutils.IsSecretKind(kind.Kind) {
		ret = getSecretChangedPaths(ret)
	}

	if len(ret) > maxChangedPaths {
		ret = collapseChangedPaths(ret)
	}

	return ret
}

func getSecretChangedPaths(paths []string) []string {
	var ret []string

	for _, pth := range paths {
		top, _, _ := strings.Cut(pth, ".")
		switch top {
		case "metadata":
			ret = append(ret, pth)
		case "spec", "data":
			if !slices.Contains(ret, top) {
				ret = append(ret, top)
			}
		}
	}

	if len(ret) == 0 {
		ret = append(ret, "data")
	}

	return ret
}

func collapseChangedPaths(paths []string) []string {
	var ret []string

	for _, pth := range paths {
		top, _, _ := strings.Cut(pth, ".")
		if !slices.Contains(ret, top) {
			ret = append(ret, top)
		}
	}

	return ret
}

func diffMessages(prefix string, oldMsg, newMsg protoreflect.Message, ret *[]string) {
	fields := newMsg.Descriptor().Fields()

	for i := range fields.Len() {
		fd := fields.Get(i)
		oldHas := oldMsg.Has(fd)
		newHas := newMsg.Has(fd)

		if !oldHas && !newHas {
			continue
		}

		pth := fd.JSONName()
		if prefix != "" {
			pth = prefix + "." + pth
		}

		if oldHas != newHas {
			*ret = append(*ret, pth)
			continue
		}

		oldVal := oldMsg.Get(fd)
		newVal := newMsg.Get(fd)

		if fd.Kind() == protoreflect.MessageKind && !fd.IsList() && !fd.IsMap() &&
			!isLeafMessage(fd.Message()) {
			diffMessages(pth, oldVal.Message(), newVal.Message(), ret)
			continue
		}

		if !oldVal.Equal(newVal) {
			*ret = append(*ret, pth)
		}
	}
}

func isLeafMessage(md protoreflect.MessageDescriptor) bool {
	return strings.HasPrefix(string(md.FullName()), "google.protobuf.")
}
