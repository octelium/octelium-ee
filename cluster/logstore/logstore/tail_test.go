// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package logstore

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/octelium/octelium/apis/cluster/criskv1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/proto"
)

func getTestLogSeqs(t *testing.T, srv *Server, table string) map[string]uint64 {
	t.Helper()

	rows, err := srv.db.Query(fmt.Sprintf(
		`SELECT json_extract_string(rsc, '$.metadata.id'), %s FROM %s`, colIngestSeq, table))
	assert.Nil(t, err, "%+v", err)
	defer rows.Close()

	ret := map[string]uint64{}
	for rows.Next() {
		var id string
		var seq uint64
		assert.Nil(t, rows.Scan(&id, &seq))
		ret[id] = seq
	}

	return ret
}

func TestInitLogSequences(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	_, err := ts.srv.db.Exec(fmt.Sprintf(`DROP SEQUENCE %s`, getLogSequenceName("access_logs")))
	assert.Nil(t, err, "%+v", err)

	now := time.Now().UTC().Truncate(time.Second)
	var ids []string
	for _, offset := range []int{3, 1, 2} {
		log := newAccessLog(&accessLogOptions{
			CreatedAt: now.Add(time.Duration(offset) * time.Second),
		})
		ids = append(ids, log.Metadata.Id)
		insertLegacyLogJSON(t, ts.srv, "access_logs", marshalLog(t, log))
	}

	assert.Nil(t, ts.srv.initLogColumns(ts.ctx))
	assert.Nil(t, ts.srv.initLogSequences(ts.ctx))

	seqs := getTestLogSeqs(t, ts.srv, "access_logs")
	assert.Equal(t, uint64(3), seqs[ids[0]])
	assert.Equal(t, uint64(1), seqs[ids[1]])
	assert.Equal(t, uint64(2), seqs[ids[2]])

	log := newAccessLog(&accessLogOptions{CreatedAt: now})
	insertLogJSON(t, ts.srv, "access_logs", marshalLog(t, log))
	assert.Equal(t, uint64(4), getTestLogSeqs(t, ts.srv, "access_logs")[log.Metadata.Id])

	legacy := newAccessLog(&accessLogOptions{CreatedAt: now})
	insertLegacyLogJSON(t, ts.srv, "access_logs", marshalLog(t, legacy))
	assert.Nil(t, ts.srv.initLogSequences(ts.ctx))
	assert.Equal(t, uint64(5), getTestLogSeqs(t, ts.srv, "access_logs")[legacy.Metadata.Id])

	assert.Nil(t, ts.srv.initLogSequences(ts.ctx))
	assert.Len(t, getTestLogSeqs(t, ts.srv, "access_logs"), 5)

	query := getLogTableInsertQuery("component_logs")
	assert.NotContains(t, query, colIngestSeq)
	query = getLogTableInsertQuery("audit_logs")
	assert.Contains(t, query, "nextval('audit_logs_seq')")
}

func TestTailServiceCriticality(t *testing.T) {
	item, err := getTailLogItem(criskv1.ReadLogsRequest_ACCESS, 1, map[string]any{
		"entry": map[string]any{
			"common": map[string]any{"serviceCriticality": "HIGH"},
		},
	})
	assert.Nil(t, err)
	assert.Equal(t, corev1.Service_Spec_HIGH, item.GetAccessLog().GetEntry().GetCommon().GetServiceCriticality())
}

func TestReadLogs(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	_, err := ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{})
	assert.True(t, grpcerr.IsInvalidArg(err))

	resp, err := ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 0)
	assert.Equal(t, uint64(0), resp.HeadSeq)
	assert.Equal(t, uint64(0), resp.NextSeq)
	assert.NotEmpty(t, resp.Epoch)

	now := time.Now().UTC().Truncate(time.Second)

	first := newAccessLog(&accessLogOptions{
		CreatedAt: now,
		UserRef:   testRef("usr-1"),
	})
	first.Entry.Info = &corev1.AccessLog_Entry_Info{
		Type: &corev1.AccessLog_Entry_Info_Http{
			Http: &corev1.AccessLog_Entry_Info_HTTP{
				Request: &corev1.AccessLog_Entry_Info_HTTP_Request{
					Path:    "/admin",
					Method:  "GET",
					Body:    []byte("secret"),
					Headers: map[string]string{"authorization": "Bearer x"},
				},
				Response: &corev1.AccessLog_Entry_Info_HTTP_Response{
					Code: 403,
					Body: []byte("denied"),
				},
			},
		},
	}

	recording := newAccessLog(&accessLogOptions{
		CreatedAt:     now,
		SSHType:       corev1.AccessLog_Entry_Info_SSH_SESSION_RECORDING,
		RecordingType: corev1.AccessLog_Entry_Info_SSH_SessionRecording_STDOUT,
		RecordingData: []byte("output"),
	})

	exec := newAccessLog(&accessLogOptions{
		CreatedAt: now,
		SSHType:   corev1.AccessLog_Entry_Info_SSH_SESSION_REQUEST_EXEC,
	})
	exec.Entry.Info.GetSsh().Details = &corev1.AccessLog_Entry_Info_SSH_SessionRequestExec_{
		SessionRequestExec: &corev1.AccessLog_Entry_Info_SSH_SessionRequestExec{
			Command: "cat /etc/shadow",
		},
	}

	last := newAccessLog(&accessLogOptions{CreatedAt: now})

	for _, log := range []*corev1.AccessLog{first, recording, exec, last} {
		insertLogJSON(t, ts.srv, "access_logs", marshalLog(t, log))
	}

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
		Limit: 2,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(4), resp.HeadSeq)
	assert.Equal(t, uint64(2), resp.NextSeq)
	assert.Len(t, resp.Items, 1)
	assert.Equal(t, uint64(1), resp.Items[0].Seq)

	item := resp.Items[0].GetAccessLog()
	assert.Equal(t, first.Metadata.Id, item.Metadata.Id)
	assert.Equal(t, "/admin", item.Entry.Info.GetHttp().Request.Path)
	assert.Equal(t, uint32(403), item.Entry.Info.GetHttp().Response.Code)
	assert.Nil(t, item.Entry.Info.GetHttp().Request.Body)
	assert.Nil(t, item.Entry.Info.GetHttp().Request.Headers)
	assert.Nil(t, item.Entry.Info.GetHttp().Response.Body)

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table:    criskv1.ReadLogsRequest_ACCESS,
		AfterSeq: resp.NextSeq,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(4), resp.NextSeq)
	assert.Len(t, resp.Items, 2)
	assert.Equal(t, exec.Metadata.Id, resp.Items[0].GetAccessLog().Metadata.Id)
	assert.Equal(t, corev1.AccessLog_Entry_Info_SSH_SESSION_REQUEST_EXEC,
		resp.Items[0].GetAccessLog().Entry.Info.GetSsh().Type)
	assert.Nil(t, resp.Items[0].GetAccessLog().Entry.Info.GetSsh().GetSessionRequestExec())
	assert.Equal(t, last.Metadata.Id, resp.Items[1].GetAccessLog().Metadata.Id)

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table:    criskv1.ReadLogsRequest_ACCESS,
		AfterSeq: 4,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 0)
	assert.Equal(t, uint64(4), resp.NextSeq)

	authLog := newAuthenticationLog(&authenticationLogOptions{
		CreatedAt: now,
		UserRef:   testRef("usr-1"),
		Status:    enterprisev1.AuthenticationLog_Entry_SUCCESS,
	})
	insertLogJSON(t, ts.srv, "authentication_logs", marshalLog(t, authLog))

	auditLog := newAuditLog(&auditLogOptions{
		CreatedAt:   now,
		UserRef:     testRef("usr-1"),
		ResourceRef: &metav1.ObjectReference{ApiVersion: "core/v1", Kind: "User", Name: "alice"},
	})
	insertLogJSON(t, ts.srv, "audit_logs", marshalLog(t, auditLog))

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_AUTHENTICATION,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 1)
	assert.Equal(t, authLog.Metadata.Id, resp.Items[0].GetAuthenticationLog().Metadata.Id)

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_AUDIT,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 1)
	assert.Equal(t, "alice", resp.Items[0].GetAuditLog().Entry.ResourceRef.Name)
}

func TestReadLogsByteBudget(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC().Truncate(time.Second)

	var ids []string
	for range 5 {
		log := newAccessLog(&accessLogOptions{CreatedAt: now})
		log.Entry.Info = &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Http{
				Http: &corev1.AccessLog_Entry_Info_HTTP{
					Request: &corev1.AccessLog_Entry_Info_HTTP_Request{
						Path: "/" + strings.Repeat("x", 1<<20),
					},
				},
			},
		}
		ids = append(ids, log.Metadata.Id)
		insertLogJSON(t, ts.srv, "access_logs", marshalLog(t, log))
	}

	var got []string
	var pages []int
	afterSeq := uint64(0)
	for range 10 {
		resp, err := ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
			Table:    criskv1.ReadLogsRequest_ACCESS,
			AfterSeq: afterSeq,
		})
		assert.Nil(t, err, "%+v", err)
		assert.LessOrEqual(t, proto.Size(resp), maxTailBytes+1024)
		if len(resp.Items) == 0 {
			break
		}

		pages = append(pages, len(resp.Items))
		for _, item := range resp.Items {
			got = append(got, item.GetAccessLog().Metadata.Id)
		}
		assert.Equal(t, resp.Items[len(resp.Items)-1].Seq, resp.NextSeq)
		afterSeq = resp.NextSeq
	}

	assert.Equal(t, ids, got)
	assert.Equal(t, []int{2, 2, 1}, pages)
}

func TestGetLogs(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	_, err := ts.srv.getLogs(ts.ctx, &criskv1.GetLogsRequest{})
	assert.True(t, grpcerr.IsInvalidArg(err))

	_, err = ts.srv.getLogs(ts.ctx, &criskv1.GetLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
		Seqs:  make([]uint64, maxGetLogsSeqs+1),
	})
	assert.True(t, grpcerr.IsInvalidArg(err))

	resp, err := ts.srv.getLogs(ts.ctx, &criskv1.GetLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 0)
	assert.Equal(t, uint64(0), resp.NextSeq)
	assert.Equal(t, ts.srv.tailEpoch, resp.Epoch)

	now := time.Now().UTC().Truncate(time.Second)

	var logs []*corev1.AccessLog
	for idx := range 3 {
		log := newAccessLog(&accessLogOptions{CreatedAt: now.Add(time.Duration(idx) * time.Second)})
		log.Entry.Info = &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Kubernetes_{
				Kubernetes: &corev1.AccessLog_Entry_Info_Kubernetes{
					Verb:      "delete",
					Namespace: "kube-system",
					Http: &corev1.AccessLog_Entry_Info_HTTP{
						Request: &corev1.AccessLog_Entry_Info_HTTP_Request{
							Body:    []byte("secret"),
							Headers: map[string]string{"authorization": "Bearer x"},
						},
					},
				},
			},
		}
		logs = append(logs, log)
		insertLogJSON(t, ts.srv, "access_logs", marshalLog(t, log))
	}

	resp, err = ts.srv.getLogs(ts.ctx, &criskv1.GetLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
		Epoch: ts.srv.tailEpoch,
		Seqs:  []uint64{99, 3, 1, 3},
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(99), resp.NextSeq)
	assert.Len(t, resp.Items, 2)
	assert.Equal(t, uint64(1), resp.Items[0].Seq)
	assert.Equal(t, logs[0].Metadata.Id, resp.Items[0].GetAccessLog().Metadata.Id)
	assert.Equal(t, uint64(3), resp.Items[1].Seq)
	assert.Equal(t, logs[2].Metadata.Id, resp.Items[1].GetAccessLog().Metadata.Id)

	k8s := resp.Items[1].GetAccessLog().Entry.Info.GetKubernetes()
	assert.Equal(t, "kube-system", k8s.Namespace)
	assert.Nil(t, k8s.Http.Request.Body)
	assert.Nil(t, k8s.Http.Request.Headers)

	resp, err = ts.srv.getLogs(ts.ctx, &criskv1.GetLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
		Epoch: "other",
		Seqs:  []uint64{1, 2},
	})
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 0)
	assert.Equal(t, uint64(2), resp.NextSeq)
	assert.Equal(t, ts.srv.tailEpoch, resp.Epoch)

	resp, err = ts.srv.getLogs(ts.ctx, &criskv1.GetLogsRequest{
		Table: criskv1.ReadLogsRequest_AUDIT,
		Epoch: ts.srv.tailEpoch,
		Seqs:  []uint64{1},
	})
	assert.Nil(t, err, "%+v", err)
	assert.Len(t, resp.Items, 0)
}

func TestGetLogsByteBudget(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC().Truncate(time.Second)

	var ids []string
	var seqs []uint64
	for idx := range 5 {
		log := newAccessLog(&accessLogOptions{CreatedAt: now})
		log.Entry.Info = &corev1.AccessLog_Entry_Info{
			Type: &corev1.AccessLog_Entry_Info_Http{
				Http: &corev1.AccessLog_Entry_Info_HTTP{
					Request: &corev1.AccessLog_Entry_Info_HTTP_Request{
						Path: "/" + strings.Repeat("x", 1<<20),
					},
				},
			},
		}
		ids = append(ids, log.Metadata.Id)
		seqs = append(seqs, uint64(idx+1))
		insertLogJSON(t, ts.srv, "access_logs", marshalLog(t, log))
	}

	var got []string
	for range 10 {
		resp, err := ts.srv.getLogs(ts.ctx, &criskv1.GetLogsRequest{
			Table: criskv1.ReadLogsRequest_ACCESS,
			Epoch: ts.srv.tailEpoch,
			Seqs:  seqs,
		})
		assert.Nil(t, err, "%+v", err)
		assert.LessOrEqual(t, proto.Size(resp), maxTailBytes+1024)
		for _, item := range resp.Items {
			got = append(got, item.GetAccessLog().Metadata.Id)
		}

		seqs = slices.DeleteFunc(seqs, func(seq uint64) bool {
			return seq <= resp.NextSeq
		})
		if len(seqs) == 0 {
			break
		}
	}

	assert.Equal(t, ids, got)
}

func TestReadLogsRetention(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	now := time.Now().UTC().Truncate(time.Second)
	for idx := range 5 {
		insertLogJSON(t, ts.srv, "access_logs", marshalLog(t, newAccessLog(&accessLogOptions{
			CreatedAt: now.Add(time.Duration(idx) * time.Minute),
		})))
	}

	resp, err := ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(0), resp.MaxDeletedSeq)
	assert.Nil(t, resp.MaxDeletedAt)

	deleted, err := ts.srv.cleanupByMaxCount(ts.ctx, "access_logs", "", 3)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, int64(2), deleted)

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(2), resp.MaxDeletedSeq)
	assert.Equal(t, now.Add(time.Minute), resp.MaxDeletedAt.AsTime())
	assert.Len(t, resp.Items, 3)
	assert.Equal(t, uint64(3), resp.Items[0].Seq)

	insertLogJSON(t, ts.srv, "access_logs", marshalLog(t, newAccessLog(&accessLogOptions{
		CreatedAt: now.Add(-time.Hour),
	})))

	deleted, err = ts.srv.deleteLogs(ts.ctx, "access_logs", fmt.Sprintf("%s < $1", colCreatedAt), now)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, int64(1), deleted)

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(6), resp.MaxDeletedSeq)
	assert.Equal(t, now.Add(time.Minute), resp.MaxDeletedAt.AsTime())

	deleted, err = ts.srv.deleteLogs(ts.ctx, "access_logs", fmt.Sprintf("%s < $1", colCreatedAt), now)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, int64(0), deleted)

	resp, err = ts.srv.readLogs(ts.ctx, &criskv1.ReadLogsRequest{
		Table: criskv1.ReadLogsRequest_ACCESS,
	})
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, uint64(6), resp.MaxDeletedSeq)

	insertLogJSON(t, ts.srv, "component_logs", marshalLog(t,
		newComponentLog(now.Add(-time.Hour), corev1.ComponentLog_Entry_ERROR, "boom")))
	deleted, err = ts.srv.deleteLogs(ts.ctx, "component_logs", fmt.Sprintf("%s < $1", colCreatedAt), now)
	assert.Nil(t, err, "%+v", err)
	assert.Equal(t, int64(1), deleted)
}

func TestLogTailEpoch(t *testing.T) {
	ts := newTestServer(t)
	if ts == nil {
		return
	}

	epoch := ts.srv.tailEpoch
	assert.NotEmpty(t, epoch)

	assert.Nil(t, ts.srv.initLogTail(ts.ctx))
	assert.Equal(t, epoch, ts.srv.tailEpoch)

	_, err := ts.srv.db.Exec(fmt.Sprintf(`DELETE FROM %s`, tableLogMeta))
	assert.Nil(t, err, "%+v", err)

	assert.Nil(t, ts.srv.initLogTail(ts.ctx))
	assert.NotEqual(t, epoch, ts.srv.tailEpoch)
}
