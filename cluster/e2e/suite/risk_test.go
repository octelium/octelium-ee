package suite

import (
	"slices"
	"testing"

	"github.com/octelium/octelium/cluster/e2e/suite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRiskPhases(t *testing.T) {
	risk := phaseNames(RiskPhases())
	require.Equal(t, []string{
		"RiskUserAndSessionPolicy",
		"RiskTriageAndAudit",
		"RiskConcurrentTriage",
		"RiskPublisherRecovery",
		"RiskUserReplacement",
		"RiskAccessSignals",
		"RiskGroupMembership",
		"RiskAuthenticationSequence",
		"RiskRevokedCredential",
		"RiskDecayAndConfirmation",
		"RiskAuditRule",
		"RiskRestrictionLifecycle",
		"RiskRestrictionExpiry",
		"RiskRevokeSessions",
		"RiskAutomaticRevocation",
		"RiskReauthentication",
		"RiskProtectedIdentities",
		"RiskResponsePolicies",
		"RiskResponseLimits",
		"RiskResponseCancellation",
	}, risk)

	for _, val := range []string{SuiteRisk, " Risk "} {
		t.Run(val, func(t *testing.T) {
			t.Setenv(EnvSuite, val)
			phases := All()
			require.NoError(t, suite.Validate(phases))
			assert.Equal(t, append([]string{"ClusterReady", ReadyPhase().Name}, risk...), phaseNames(phases))
		})
	}

	for _, val := range []string{"", SuiteEnterprise, SuiteAll, SuiteSecretStores, SuiteMultiRegion,
		SuiteClusterManager, SuiteReleaseUpgrade, SuiteInstallRecovery} {
		t.Run(val, func(t *testing.T) {
			t.Setenv(EnvSuite, val)
			names := phaseNames(All())
			for _, name := range risk {
				assert.False(t, slices.Contains(names, name), name)
			}
		})
	}
}
