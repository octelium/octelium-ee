// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package enterprise

import (
	"sync"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	pb "github.com/octelium/octelium/apis/main/enterprisev1"
)

type Server struct {
	octeliumC octeliumc.ClientInterface
	pb.UnimplementedMainServiceServer

	notificationMu sync.Mutex
	notificationC  pb.MainServiceClient
}

func NewServer(octeliumC octeliumc.ClientInterface) *Server {
	return &Server{
		octeliumC: octeliumC,
	}
}
