// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package main

import (
	"github.com/octelium/octelium-ee/cluster/accessportal/accessportal"
	eec "github.com/octelium/octelium-ee/cluster/common/components"
	"github.com/octelium/octelium/cluster/common/components"
)

func init() {
	components.SetComponentNamespace(eec.ComponentNamespaceOcteliumEE)
	components.SetComponentType(eec.AccessPortal)
}

func main() {
	components.RunComponent(accessportal.Run, &components.RunComponentOpts{
		CancelOnSIGTERM: true,
	})
}
