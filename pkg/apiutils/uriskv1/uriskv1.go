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
	KindDetectionRule  = "DetectionRule"
	KindDetection      = "Detection"
	KindResponsePolicy = "ResponsePolicy"
	KindResponseAction = "ResponseAction"
	KindClusterConfig  = "ClusterConfig"
)

type ResourceObjectRefG interface {
	*riskv1.DetectionRule | *riskv1.Detection | *riskv1.ResponsePolicy | *riskv1.ResponseAction | *riskv1.ClusterConfig
}

const API = "risk"
const Version = "v1"
const APIVersion = "risk/v1"

func NewObjectList(kind string) (umetav1.ObjectI, error) {
	switch kind {
	case KindDetectionRule:
		return &riskv1.DetectionRuleList{}, nil
	case KindDetection:
		return &riskv1.DetectionList{}, nil
	case KindResponsePolicy:
		return &riskv1.ResponsePolicyList{}, nil
	case KindResponseAction:
		return &riskv1.ResponseActionList{}, nil
	default:
		return nil, errors.Errorf("Invalid kind: %s", kind)
	}
}

func NewObjectListOptions(kind string) (proto.Message, error) {
	switch kind {
	case KindDetectionRule:
		return &riskv1.ListDetectionRuleOptions{}, nil
	case KindDetection:
		return &riskv1.ListDetectionOptions{}, nil
	case KindResponsePolicy:
		return &riskv1.ListResponsePolicyOptions{}, nil
	case KindResponseAction:
		return &riskv1.ListResponseActionOptions{}, nil
	default:
		return nil, errors.Errorf("Invalid kind: %s", kind)
	}
}

func NewObject(kind string) (umetav1.ResourceObjectI, error) {
	switch kind {
	case KindDetectionRule:
		return &riskv1.DetectionRule{}, nil
	case KindDetection:
		return &riskv1.Detection{}, nil
	case KindResponsePolicy:
		return &riskv1.ResponsePolicy{}, nil
	case KindResponseAction:
		return &riskv1.ResponseAction{}, nil
	case KindClusterConfig:
		return &riskv1.ClusterConfig{}, nil
	default:
		return nil, errors.Errorf("Invalid kind: %s", kind)
	}
}
