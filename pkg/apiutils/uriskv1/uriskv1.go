// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package uriskv1

import (
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/umetav1"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

const (
	KindDetection      = "Detection"
	KindSignal         = "Signal"
	KindResponsePolicy = "ResponsePolicy"
	KindCase           = "Case"
	KindAction         = "Action"
	KindClusterConfig  = "ClusterConfig"
)

type ResourceObjectRefG interface {
	*riskv1.Detection | *riskv1.ResponsePolicy | *riskv1.Case | *riskv1.Action | *riskv1.ClusterConfig
}

const API = "risk"
const Version = "v1"
const APIVersion = "risk/v1"

func NewObjectList(kind string) (umetav1.ObjectI, error) {
	switch kind {
	case KindDetection:
		return &riskv1.DetectionList{}, nil
	case KindResponsePolicy:
		return &riskv1.ResponsePolicyList{}, nil
	case KindCase:
		return &riskv1.CaseList{}, nil
	case KindAction:
		return &riskv1.ActionList{}, nil
	default:
		return nil, errors.Errorf("Invalid kind: %s", kind)
	}
}

func NewObjectListOptions(kind string) (proto.Message, error) {
	switch kind {
	case KindDetection:
		return &riskv1.ListDetectionOptions{}, nil
	case KindResponsePolicy:
		return &riskv1.ListResponsePolicyOptions{}, nil
	case KindCase:
		return &riskv1.ListCaseOptions{}, nil
	case KindAction:
		return &riskv1.ListActionOptions{}, nil
	default:
		return nil, errors.Errorf("Invalid kind: %s", kind)
	}
}

func NewObject(kind string) (umetav1.ResourceObjectI, error) {
	switch kind {
	case KindDetection:
		return &riskv1.Detection{}, nil
	case KindResponsePolicy:
		return &riskv1.ResponsePolicy{}, nil
	case KindCase:
		return &riskv1.Case{}, nil
	case KindAction:
		return &riskv1.Action{}, nil
	case KindClusterConfig:
		return &riskv1.ClusterConfig{}, nil
	default:
		return nil, errors.Errorf("Invalid kind: %s", kind)
	}
}
