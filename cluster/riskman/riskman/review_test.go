// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"fmt"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReviewDetection(t *testing.T) {
	ts, failures, _ := newTestDetections(t)
	now := testBase.Add(time.Hour)

	getRefs := func() []*metav1.ObjectReference {
		var ret []*metav1.ObjectReference
		for _, det := range ts.getDetections(t, failures.Metadata.Uid) {
			ret = append(ret, &metav1.ObjectReference{
				Uid:             det.item.Metadata.Uid,
				ResourceVersion: det.item.Metadata.ResourceVersion,
			})
		}
		return ret
	}
	countFeed := func() int {
		var ret int
		require.Nil(t, ts.srv.db.QueryRow(`SELECT COUNT(*) FROM detection_feed`).Scan(&ret))
		return ret
	}

	refs := getRefs()
	require.Len(t, refs, 2)
	assert.Equal(t, 3, countFeed())

	for _, req := range []*riskv1.ReviewDetectionRequest{
		{},
		{DetectionRefs: refs},
		{State: riskv1.Detection_Status_Review_OPEN},
		{DetectionRefs: []*metav1.ObjectReference{{Name: "name"}}, State: riskv1.Detection_Status_Review_OPEN},
		{DetectionRefs: []*metav1.ObjectReference{refs[0], refs[0]}, State: riskv1.Detection_Status_Review_OPEN},
		{DetectionRefs: []*metav1.ObjectReference{{Uid: refs[0].Uid}}, State: riskv1.Detection_Status_Review_OPEN},
		{
			DetectionRefs: []*metav1.ObjectReference{
				{Uid: refs[0].Uid, ResourceVersion: refs[0].ResourceVersion, Name: "other"},
			},
			State: riskv1.Detection_Status_Review_OPEN,
		},
	} {
		_, err := ts.srv.reviewDetection(ts.ctx, req, now)
		assert.True(t, grpcerr.IsInvalidArg(err), "%+v", err)
	}

	list, err := ts.srv.reviewDetection(ts.ctx, &riskv1.ReviewDetectionRequest{
		DetectionRefs: refs,
		State:         riskv1.Detection_Status_Review_ACKNOWLEDGED,
		Reason:        "looking",
	}, now)
	require.Nil(t, err)
	require.Len(t, list.Items, 2)
	for i, det := range list.Items {
		assert.Equal(t, refs[i].Uid, det.Metadata.Uid)
		assert.Equal(t, refs[i].ResourceVersion, det.Metadata.LastResourceVersion)
		assert.Equal(t, riskv1.Detection_Status_Review_ACKNOWLEDGED, det.Status.Review.State)
		assert.Equal(t, "looking", det.Status.Review.Reason)
		assert.Equal(t, now, det.Status.Review.UpdatedAt.AsTime())
	}
	assert.Equal(t, 5, countFeed())

	current := getRefs()
	list, err = ts.srv.reviewDetection(ts.ctx, &riskv1.ReviewDetectionRequest{
		DetectionRefs: current,
		State:         riskv1.Detection_Status_Review_ACKNOWLEDGED,
		Reason:        "looking",
	}, now.Add(time.Minute))
	require.Nil(t, err)
	assert.Equal(t, current[0].ResourceVersion, list.Items[0].Metadata.ResourceVersion)
	assert.Equal(t, 5, countFeed())

	_, err = ts.srv.reviewDetection(ts.ctx, &riskv1.ReviewDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{current[0], refs[1]},
		State:         riskv1.Detection_Status_Review_FALSE_POSITIVE,
	}, now)
	assert.True(t, grpcerr.IsFailedPrecondition(err), "%+v", err)

	_, err = ts.srv.reviewDetection(ts.ctx, &riskv1.ReviewDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{current[0], {Uid: "missing", ResourceVersion: "1"}},
		State:         riskv1.Detection_Status_Review_FALSE_POSITIVE,
	}, now)
	assert.True(t, grpcerr.IsNotFound(err), "%+v", err)

	for _, det := range ts.getDetections(t, failures.Metadata.Uid) {
		assert.Equal(t, riskv1.Detection_Status_Review_ACKNOWLEDGED, det.item.Status.Review.State)
	}

	list, err = ts.srv.reviewDetection(ts.ctx, &riskv1.ReviewDetectionRequest{
		DetectionRefs: []*metav1.ObjectReference{current[0]},
		State:         riskv1.Detection_Status_Review_OPEN,
	}, now)
	require.Nil(t, err)
	assert.Equal(t, riskv1.Detection_Status_Review_OPEN, list.Items[0].Status.Review.State)
	assert.Equal(t, "", list.Items[0].Status.Review.Reason)
}

func TestReviewDetectionMany(t *testing.T) {
	ts := newTestServer(t)
	rule := newTestRule("failures", newFailureThresholdSpec(1))
	ts.activate(t, rule, testBase)

	var records []*eventRecord
	for i := range 100 {
		records = append(records, newTestAuth(testBase.Add(time.Minute), fmt.Sprintf("user-%d", i), riskv1.Event_FAILURE, ""))
	}
	ts.insert(t, records...)
	now := testBase.Add(5 * time.Minute)
	ts.setWatermarks(t, now)
	ts.run(t, rule, now)

	req := &riskv1.ReviewDetectionRequest{
		State: riskv1.Detection_Status_Review_BENIGN_POSITIVE,
	}
	for _, det := range ts.getDetections(t, rule.Metadata.Uid) {
		req.DetectionRefs = append(req.DetectionRefs, getDetectionRef(det))
	}

	list, err := ts.srv.reviewDetection(ts.ctx, req, now)
	require.Nil(t, err)
	require.Len(t, list.Items, 100)
	for i, det := range ts.getDetections(t, rule.Metadata.Uid) {
		assert.True(t, pbutils.IsEqual(det.item, list.Items[i]))
		assert.Equal(t, riskv1.Detection_Status_Review_BENIGN_POSITIVE, det.item.Status.Review.State)
	}
}
