// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"context"
	"testing"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/cluster/common/celengine"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func newTstCELEngine(t *testing.T) *celengine.CELEngine {
	ret, err := celengine.New(t.Context(), &celengine.Opts{})
	require.Nil(t, err)

	return ret
}

func TestMatchTemplates(t *testing.T) {
	srv := &Server{celEngine: newTstCELEngine(t)}

	count := 0
	for _, tmpl := range riskutils.GetTemplates() {
		matches := riskutils.GetMatches(tmpl.Spec)
		count += len(matches)
		assert.Nil(t, srv.validateMatches(context.Background(), matches, ruleMatchInput), tmpl.Name)
	}
	assert.NotZero(t, count)
}

func TestMatchUnavailable(t *testing.T) {
	for _, input := range []*matchInput{ruleMatchInput, policyMatchInput} {
		for _, name := range input.unavailable {
			desc, err := protoregistry.GlobalFiles.FindDescriptorByName(name)
			require.Nil(t, err, name)
			_, ok := desc.(protoreflect.FieldDescriptor)
			assert.True(t, ok, name)
		}
	}
}

func TestCheckRuleMatch(t *testing.T) {
	for _, exp := range []string{
		`true`,
		`ctx.accessLog.entry.common.status == "DENIED"`,
		`"DENIED" == ctx.accessLog.entry.common.status`,
		`ctx.accessLog.entry.common.status in ["DENIED", "ALLOWED"]`,
		`ctx.accessLog.entry.common.status.startsWith("DEN")`,
		`ctx["accessLog"]["entry"].common.status == "DENIED"`,
		`has(ctx.accessLog.entry.info.http) && ctx.accessLog.entry.info.http.response.code >= 500`,
		`ctx.accessLog.entry.info.http.response.code == 200.0`,
		`int(ctx.accessLog.entry.info.http.response.bodyBytes) > 1000`,
		`ctx.accessLog.entry.info.http.response.bodyBytes == "1000"`,
		`timestamp(ctx.accessLog.metadata.createdAt).getHours() < 6`,
		`ctx.accessLog.metadata.createdAt > "2026-12-01T00:00:00Z"`,
		`ctx.auditLog.entry.changedPaths.exists(p, p.startsWith("spec."))`,
		`"spec.data" in ctx.auditLog.entry.changedPaths`,
		`ctx.auditLog.entry.changedPaths[0] == "spec.data"`,
		`ctx.auditLog.entry.userRef.name == "alice"`,
		`cel.bind(e, ctx.accessLog.entry, e.unknown == 1)`,
		`ctx.accessLog.entry.common.userRef == ctx.accessLog.entry.common.sessionRef`,
		`ctx.accessLog.entry.common.status == null`,
	} {
		assert.Nil(t, ruleMatchInput.check(exp), exp)
	}

	for exp, msg := range map[string]string{
		`ctx.accesslog.entry.common.status == "DENIED"`:                              "Unknown field ctx.accesslog. ctx only has accessLog, auditLog, authenticationLog",
		`ctx.detection.status.score > 5`:                                             "Unknown field ctx.detection",
		`ctx.accessLog.entry.common.state == "DENIED"`:                               "Unknown field ctx.accessLog.entry.common.state",
		`ctx.accessLog.entry.common.user_ref.name == "alice"`:                        "Unknown field ctx.accessLog.entry.common.user_ref",
		`ctx["accessLog"]["entries"].common.status == "DENIED"`:                      "Unknown field ctx.accessLog.entries",
		`has(ctx.accessLog.entry.info.https)`:                                        "Unknown field ctx.accessLog.entry.info.https",
		`true || ctx.accessLog.entry.unknown.startsWith("a")`:                        "Unknown field ctx.accessLog.entry.unknown",
		`ctx.auditLog.entry.changedPaths.exists(p, p == ctx.auditLog.entry.unknown)`: "Unknown field ctx.auditLog.entry.unknown",
		`ctx.accessLog.entry.common.status.name == "DENIED"`:                         "ctx.accessLog.entry.common.status is a string",
		`ctx.auditLog.entry.changedPaths.name == "a"`:                                "ctx.auditLog.entry.changedPaths is a list",
		`ctx.accessLog.entry.common.status == "denied"`:                              `ctx.accessLog.entry.common.status is never "denied". It can be `,
		`ctx.accessLog.entry.common.status in ["DENIED", "BLOCKED"]`:                 `ctx.accessLog.entry.common.status is never "BLOCKED"`,
		`"denied" != ctx.accessLog.entry.common.status`:                              `is never "denied"`,
		`ctx.accessLog.entry.common.status > 5`:                                      "ctx.accessLog.entry.common.status is a string. It cannot be compared with a number",
		`ctx.accessLog.entry.info.http.response.code == "200"`:                       "ctx.accessLog.entry.info.http.response.code is a number. It cannot be compared with a string",
		`ctx.accessLog.entry.info.http.response.bodyBytes == 1000`:                   "Use int(ctx.accessLog.entry.info.http.response.bodyBytes) to compare it with a number",
		`1000 < ctx.accessLog.entry.info.http.response.bodyBytes`:                    "Use int(ctx.accessLog.entry.info.http.response.bodyBytes)",
		`ctx.accessLog.entry.common.userRef == "alice"`:                              "ctx.accessLog.entry.common.userRef is an object. It cannot be compared with a string",
		`ctx == 5`: "ctx is an object",
		`ctx.accessLog.entry.info.http.request.headers["user-agent"] == "curl"`:        "The field ctx.accessLog.entry.info.http.request.headers is not available to the expressions",
		`ctx.accessLog.entry.info.kubernetes.http.request.bodyMap.kind == "Pod"`:       "is not available",
		`ctx.accessLog.entry.info.ssh.sessionRequestExec.command.contains("sudo")`:     "is not available",
		`ctx.accessLog.entry.info.postgres.query.query.contains("DROP")`:               "is not available",
		`ctx.authenticationLog.entry.authentication.info.external.attrs.dept == "eng"`: "is not available",
	} {
		err := ruleMatchInput.check(exp)
		require.NotNil(t, err, exp)
		assert.Contains(t, err.Error(), msg, exp)
	}

	srv := &Server{celEngine: newTstCELEngine(t)}
	assert.Nil(t, srv.validateMatches(context.Background(), nil, ruleMatchInput))
	assert.True(t, grpcerr.IsInvalidArg(srv.validateMatches(context.Background(), []string{
		`true`, `ctx.accessLog.unknown == "a"`,
	}, ruleMatchInput)))
	assert.True(t, grpcerr.IsInvalidArg(srv.validateMatches(context.Background(), []string{`ctx.(`}, ruleMatchInput)))
}

func TestCheckPolicyMatch(t *testing.T) {
	for _, exp := range []string{
		`ctx.detection.status.matchCount >= 5`,
		`ctx.detection.status.level == "HIGH" && ctx.user.spec.type == "HUMAN"`,
		`"admins" in ctx.user.spec.groups`,
		`ctx.user.metadata.labels["team"] == "infra" && ctx.user.metadata.labels.team == "infra"`,
		`ctx.user.spec.attrs.dept == "eng" && ctx.user.spec.attrs.level > 5`,
		`ctx.session.status.authentication.info.external.attrs.dept == "eng"`,
		`ctx.detection.status.confidence == 5`,
	} {
		assert.Nil(t, policyMatchInput.check(exp), exp)
	}

	for exp, msg := range map[string]string{
		`ctx.accessLog.entry.common.status == "DENIED"`: "ctx only has detection, session, user",
		`ctx.detection.status.triage.verdict == "a"`:    "is not available",
		`ctx.detection.status.responses.size() > 0`:     "is not available",
		`ctx.user.metadata.labels.team == 5`:            "ctx.user.metadata.labels.team is a string",
		`ctx.detection.status.level == "SEVERE"`:        `is never "SEVERE". It can be LOW, MEDIUM, HIGH, CRITICAL`,
		`ctx.session.metadata.labels["team"].x == "a"`:  "is a string",
	} {
		err := policyMatchInput.check(exp)
		require.NotNil(t, err, exp)
		assert.Contains(t, err.Error(), msg, exp)
	}
}
