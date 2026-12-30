// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package dirsync

import (
	"net/http"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/metricutils"
	"github.com/octelium/octelium/cluster/common/metrics"
	"github.com/pkg/errors"
)

type statusWriter struct {
	http.ResponseWriter
	status int
}

func newStatusWriter(w http.ResponseWriter) *statusWriter {
	return &statusWriter{
		ResponseWriter: w,
		status:         http.StatusOK,
	}
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *server) serveChange(w http.ResponseWriter, r *http.Request, operation string, fn http.HandlerFunc) {
	rw := newStatusWriter(w)
	fn(rw, r)

	var err error
	if rw.status >= http.StatusBadRequest {
		err = errors.Errorf("SCIM request failed with the status %d", rw.status)
	}

	metricutils.AddChange(r.Context(), operation, err)
}

func withSCIMRejections(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := newStatusWriter(w)
		next.ServeHTTP(rw, r)

		if reason := getSCIMRejectionReason(r.Method, rw.status); reason != "" {
			metricsee.DirectorySCIMRejections.Add(r.Context(), 1, metrics.AttrReason.String(reason))
		}
	})
}

func getSCIMRejectionReason(method string, status int) string {
	switch {
	case status < http.StatusBadRequest:
		return ""
	case status == http.StatusNotFound && method == http.MethodGet:
		return ""
	case status == http.StatusUnauthorized:
		return metricsee.DirectorySCIMRejectionReasonUnauthenticated
	case status < http.StatusInternalServerError:
		return metricsee.DirectorySCIMRejectionReasonInvalid
	default:
		return metricsee.DirectorySCIMRejectionReasonInternal
	}
}
