// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package enterprise

import (
	"context"
	"sync"

	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	pb "github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/cluster/common/celengine"
)

type Server struct {
	octeliumC octeliumc.ClientInterface
	pb.UnimplementedMainServiceServer

	notificationMu sync.Mutex
	notificationC  pb.MainServiceClient

	celEngine *celengine.CELEngine
}

func NewServer(ctx context.Context, octeliumC octeliumc.ClientInterface) (*Server, error) {
	celEngine, err := celengine.New(ctx, &celengine.Opts{})
	if err != nil {
		return nil, err
	}

	return &Server{
		octeliumC: octeliumC,
		celEngine: celEngine,
	}, nil
}
