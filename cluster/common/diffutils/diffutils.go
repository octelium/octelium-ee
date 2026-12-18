// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package diffutils

import (
	"slices"
	"strings"

	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const MaxChangedPaths = 100

var excludedChangedPaths = []string{
	"metadata.resourceVersion",
	"metadata.lastResourceVersion",
	"metadata.updatedAt",
	"metadata.actorRef",
	"metadata.actorOperation",
}

func GetChangedPaths(oldObj, newObj umetav1.ResourceObjectI) []string {
	if oldObj == nil || newObj == nil {
		return nil
	}

	oldMsg := oldObj.ProtoReflect()
	newMsg := newObj.ProtoReflect()
	if !oldMsg.IsValid() || !newMsg.IsValid() ||
		oldMsg.Descriptor().FullName() != newMsg.Descriptor().FullName() {
		return nil
	}

	var ret []string
	diffMessages("", oldMsg, newMsg, &ret)

	ret = slices.DeleteFunc(ret, func(pth string) bool {
		return slices.ContainsFunc(excludedChangedPaths, func(excluded string) bool {
			return pth == excluded || strings.HasPrefix(pth, excluded+".")
		})
	})

	if isSecret(newMsg.Descriptor()) {
		ret = getSecretChangedPaths(ret)
	}

	return ret
}

func isSecret(md protoreflect.MessageDescriptor) bool {
	return strings.HasSuffix(string(md.Name()), "Secret")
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

func CollapseChangedPaths(paths []string) []string {
	if len(paths) <= MaxChangedPaths {
		return paths
	}

	maxDepth := 0
	for _, pth := range paths {
		maxDepth = max(maxDepth, strings.Count(pth, ".")+1)
	}

	var ret []string
	for depth := maxDepth - 1; depth > 0; depth-- {
		ret = nil
		for _, pth := range paths {
			parts := strings.SplitN(pth, ".", depth+1)
			cur := strings.Join(parts[:min(depth, len(parts))], ".")
			if !slices.Contains(ret, cur) {
				ret = append(ret, cur)
			}
		}

		if len(ret) <= MaxChangedPaths {
			return ret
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

		oldVal := oldMsg.Get(fd)
		newVal := newMsg.Get(fd)

		isMessage := fd.Kind() == protoreflect.MessageKind && !fd.IsList() && !fd.IsMap() &&
			!isLeafMessage(fd.Message())

		if oldHas != newHas {
			n := len(*ret)
			if isMessage {
				diffMessages(pth, oldVal.Message(), newVal.Message(), ret)
			}
			if len(*ret) == n {
				*ret = append(*ret, pth)
			}
			continue
		}

		if isMessage {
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
