// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package sentinelone

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/octelium/octelium-ee/cluster/common/tests"
	"github.com/octelium/octelium-ee/cluster/nocturne/nocturne/devicemanager/devicemgrcommon"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestGetAgentsQuery(t *testing.T) {
	{
		q, err := getAgentsQuery([]string{"site-1", "site-2"}, []string{"account-1"}, map[string]string{
			"isDecommissioned": "false",
		})
		assert.Nil(t, err)
		assert.Equal(t, "site-1,site-2", q.Get("siteIds"))
		assert.Equal(t, "account-1", q.Get("accountIds"))
		assert.Equal(t, "false", q.Get("isDecommissioned"))
	}

	{
		q, err := getAgentsQuery(nil, nil, nil)
		assert.Nil(t, err)
		assert.Empty(t, q)
	}

	for _, key := range []string{"siteIds", "accountIds", "cursor", "limit", "SiteIDs"} {
		_, err := getAgentsQuery([]string{"site-1"}, nil, map[string]string{key: "x"})
		assert.NotNil(t, err, key)
	}
}

func TestParseExternalID(t *testing.T) {
	m := &Manager{}

	for _, tc := range []struct {
		results []*devicemgrcommon.ProbeResult
		want    string
	}{
		{nil, ""},
		{[]*devicemgrcommon.ProbeResult{nil, {}}, ""},
		{[]*devicemgrcommon.ProbeResult{{Text: "Agent ID: 0A1B2C3D-4E5F-6A7B-8C9D-0E1F2A3B4C5D\n"}},
			"0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d"},
		{[]*devicemgrcommon.ProbeResult{{Text: "0123456789abcdef0123"}}, "0123456789abcdef0123"},
		{[]*devicemgrcommon.ProbeResult{{Text: "sentinelctl: permission denied"}}, ""},
		{[]*devicemgrcommon.ProbeResult{{Data: []byte("0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d")}}, ""},
	} {
		ret, err := m.ParseExternalID(corev1.Device_Status_LINUX, tc.results)
		assert.Nil(t, err)
		assert.Equal(t, tc.want, ret)
	}
}

func TestIdentityProbes(t *testing.T) {
	m := &Manager{}

	osTypes := map[string]corev1.Device_Status_OSType{}
	for _, probe := range m.IdentityProbes() {
		assert.True(t, probe.RequireElevation)
		_, ok := osTypes[probe.ID]
		assert.False(t, ok)
		osTypes[probe.ID] = probe.OSType
	}

	assert.Equal(t, map[string]corev1.Device_Status_OSType{
		"agent-id-linux":        corev1.Device_Status_LINUX,
		"agent-id-macos":        corev1.Device_Status_MAC,
		"agent-id-macos-bundle": corev1.Device_Status_MAC,
		"agent-id-windows":      corev1.Device_Status_WINDOWS,
	}, osTypes)
}

func TestToEntry(t *testing.T) {
	now := time.Now()

	getAgent := func(arg string) *s1Agent {
		ret := &s1Agent{}
		assert.Nil(t, json.Unmarshal([]byte(arg), ret))
		return ret
	}

	{
		entry := toEntry(getAgent(fmt.Sprintf(`{
			"id": "1000",
			"uuid": "0A1B2C3D4E5F",
			"computerName": "DESKTOP-1",
			"osType": "windows",
			"osName": "Windows 10 Pro",
			"osRevision": "19044",
			"machineType": "laptop",
			"mitigationMode": "protect",
			"operationalState": "na",
			"serialNumber": "SERIAL-1",
			"isActive": true,
			"isUpToDate": false,
			"infected": false,
			"activeThreats": 0,
			"encryptedApplications": true,
			"firewallEnabled": false,
			"networkStatus": "connected",
			"lastActiveDate": %q,
			"networkInterfaces": [
				{"name": "en0", "physical": "a4:bb:cc:dd:ee:01"},
				{"name": "en1", "physical": "A4:BB:CC:DD:EE:01"},
				{"name": "lo", "physical": "00:00:00:00:00:00"}
			]
		}`, now.Add(-time.Hour).UTC().Format(time.RFC3339))), now)

		assert.Equal(t, "0a1b2c3d4e5f", entry.ExternalID)
		assert.Equal(t, "SERIAL-1", entry.Serial)
		assert.Equal(t, []string{"a4:bb:cc:dd:ee:01"}, entry.MACs)
		assert.Equal(t, "DESKTOP-1", entry.Hostname)
		assert.Equal(t, corev1.Device_Status_WINDOWS, entry.OSType)

		p := entry.Posture
		assert.Equal(t, corev1.Device_Status_Posture_PASS, p.ThreatFree)
		assert.Equal(t, corev1.Device_Status_Posture_PASS, p.AgentHealthy)
		assert.Equal(t, corev1.Device_Status_Posture_PASS, p.DiskEncryption)
		assert.Equal(t, corev1.Device_Status_Posture_FAIL, p.Firewall)
		assert.Equal(t, corev1.Device_Status_Posture_PASS, p.NotContained)
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.Compliant)
		assert.Equal(t, corev1.Device_Status_Posture_RISK_LEVEL_UNKNOWN, p.RiskLevel)
		assert.Equal(t, corev1.Device_Status_Posture_FAIL, p.AgentUpToDate)
		assert.Equal(t, corev1.Device_Status_Posture_PASS, p.Antivirus)
		assert.Equal(t, uint32(0), *p.ActiveThreats, "a reported zero must not be dropped")
		assert.Equal(t, corev1.Device_Status_Posture_WORKSTATION, p.DeviceClass)
		assert.Equal(t, corev1.Device_Status_WINDOWS, p.Os.Type)
		assert.Equal(t, "19044", p.Os.Version)
		assert.Nil(t, p.Os.Major, "a Windows build number is not a major version")
		assert.Nil(t, p.GetAttrs().GetFields()["activeThreats"])
		assert.True(t, p.LastSeenAt.IsValid())
	}

	{
		p := toEntry(getAgent(`{"uuid": "u"}`), now).Posture
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.ThreatFree)
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.AgentHealthy)
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.DiskEncryption)
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.Firewall)
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.NotContained)
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.AgentUpToDate)
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.Antivirus)
		assert.Nil(t, p.ActiveThreats)
		assert.Nil(t, p.GetAttrs().GetFields()["infected"])
	}

	{
		p := toEntry(getAgent(`{"uuid": "u", "osType": "macos", "osRevision": "14.5 (23F79)"}`), now).Posture
		assert.Equal(t, corev1.Device_Status_MAC, p.Os.Type)
		assert.EqualValues(t, 14, p.Os.GetMajor())
		assert.EqualValues(t, 5, p.Os.GetMinor())
	}

	recent := now.Add(-time.Hour).UTC().Format(time.RFC3339)

	for _, tc := range []struct {
		name string
		arg  string
		want corev1.Device_Status_Posture_SignalState
	}{
		{
			name: "Healthy",
			arg:  fmt.Sprintf(`{"isActive": true, "operationalState": "na", "lastActiveDate": %q}`, recent),
			want: corev1.Device_Status_Posture_PASS,
		},
		{
			name: "InactiveStaysFailing",
			arg:  fmt.Sprintf(`{"isActive": false, "lastActiveDate": %q}`, recent),
			want: corev1.Device_Status_Posture_FAIL,
		},
		{
			name: "Decommissioned",
			arg:  fmt.Sprintf(`{"isActive": true, "isDecommissioned": true, "lastActiveDate": %q}`, recent),
			want: corev1.Device_Status_Posture_FAIL,
		},
		{
			name: "Uninstalled",
			arg:  fmt.Sprintf(`{"isActive": true, "isUninstalled": true, "lastActiveDate": %q}`, recent),
			want: corev1.Device_Status_Posture_FAIL,
		},
		{
			name: "Disabled",
			arg:  fmt.Sprintf(`{"isActive": true, "operationalState": "fully_disabled", "lastActiveDate": %q}`, recent),
			want: corev1.Device_Status_Posture_FAIL,
		},
		{
			name: "NoOperationalState",
			arg:  fmt.Sprintf(`{"isActive": true, "lastActiveDate": %q}`, recent),
			want: corev1.Device_Status_Posture_PASS,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, toEntry(getAgent(tc.arg), now).Posture.AgentHealthy)
		})
	}

	for _, tc := range []struct {
		arg  string
		want corev1.Device_Status_Posture_SignalState
	}{
		{`{"mitigationMode": "protect"}`, corev1.Device_Status_Posture_PASS},
		{`{"mitigationMode": "detect"}`, corev1.Device_Status_Posture_FAIL},
		{`{"mitigationMode": "other"}`, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN},
		{`{"mitigationMode": "protect", "operationalState": "disabled_error"}`, corev1.Device_Status_Posture_FAIL},
	} {
		assert.Equal(t, tc.want, toEntry(getAgent(tc.arg), now).Posture.Antivirus, tc.arg)
	}

	{
		p := toEntry(getAgent(`{"uuid": "u", "infected": false}`), now).Posture
		assert.Equal(t, corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN, p.ThreatFree)
	}

	{
		p := toEntry(getAgent(`{"uuid": "u", "activeThreats": 2}`), now).Posture
		assert.Equal(t, corev1.Device_Status_Posture_FAIL, p.ThreatFree)
	}

	{
		p := toEntry(getAgent(`{"uuid": "u", "infected": true, "activeThreats": 0, "isActive": false}`), now).Posture
		assert.Equal(t, corev1.Device_Status_Posture_FAIL, p.ThreatFree)
		assert.Equal(t, corev1.Device_Status_Posture_FAIL, p.AgentHealthy)
	}

	{
		p := toEntry(getAgent(fmt.Sprintf(`{"uuid": "u", "isActive": true, "lastActiveDate": %q}`,
			now.Add(-48*time.Hour).UTC().Format(time.RFC3339))), now).Posture
		assert.Equal(t, corev1.Device_Status_Posture_FAIL, p.AgentHealthy)
	}

	for _, tc := range []struct {
		status string
		want   corev1.Device_Status_Posture_SignalState
	}{
		{"connected", corev1.Device_Status_Posture_PASS},
		{"disconnected", corev1.Device_Status_Posture_FAIL},
		{"disconnecting", corev1.Device_Status_Posture_FAIL},
		{"connecting", corev1.Device_Status_Posture_FAIL},
		{"", corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN},
		{"other", corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN},
	} {
		assert.Equal(t, tc.want, s1NotContained(tc.status), tc.status)
	}
}

func TestListAgents(t *testing.T) {
	var mu sync.Mutex
	var queries []url.Values

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.Query())
		mu.Unlock()

		assert.Equal(t, agentsPath, r.URL.Path)
		assert.Equal(t, "ApiToken token", r.Header.Get("Authorization"))

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprint(w, `{"data": [{"uuid": "a"}, {"uuid": "b"}], "pagination": {"nextCursor": "page-2"}}`)
		case "page-2":
			fmt.Fprint(w, `{"data": [{"uuid": "c"}], "pagination": {"nextCursor": null}}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)

	m := &Manager{
		api: &apiClient{
			rc: resty.New().SetBaseURL(srv.URL).SetHeader("Authorization", "ApiToken token"),
		},
		siteIDs:      []string{"site-1"},
		agentFilters: map[string]string{"isDecommissioned": "false"},
	}

	fleet, err := m.Collect(context.Background())
	assert.Nil(t, err)
	assert.Equal(t, 3, fleet.Len())
	assert.Equal(t, devicemgrcommon.MatchStateUnique, fleet.MatchExternalID("c").State)

	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, queries, 2)
	for _, q := range queries {
		assert.Equal(t, "site-1", q.Get("siteIds"))
		assert.Equal(t, "false", q.Get("isDecommissioned"))
		assert.Equal(t, "1000", q.Get("limit"))
	}
}

func TestListAgentsRepeatedCursor(t *testing.T) {
	requests := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprint(w, `{"data": [{"uuid": "a"}], "pagination": {"nextCursor": "page-2"}}`)
		case "page-2":
			fmt.Fprint(w, `{"data": [{"uuid": "b"}], "pagination": {"nextCursor": "page-3"}}`)
		default:
			fmt.Fprint(w, `{"data": [{"uuid": "c"}], "pagination": {"nextCursor": "page-2"}}`)
		}
	}))
	t.Cleanup(srv.Close)

	m := &Manager{
		api: &apiClient{
			rc: resty.New().SetBaseURL(srv.URL),
		},
	}

	_, err := m.Collect(context.Background())
	assert.NotNil(t, err)
	assert.Contains(t, err.Error(), "repeated pagination cursor")
	assert.Equal(t, 3, requests)
}

func TestListAgentsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"errors": [{"title": "Forbidden"}]}`)
	}))
	t.Cleanup(srv.Close)

	m := &Manager{
		api: &apiClient{
			rc: resty.New().SetBaseURL(srv.URL),
		},
	}

	_, err := m.Collect(context.Background())
	assert.NotNil(t, err)

	m.agentFilters = map[string]string{"cursor": "x"}
	_, err = m.Collect(context.Background())
	assert.NotNil(t, err)
}

func TestInvalidResponse(t *testing.T) {
	for _, tc := range []struct {
		contentType string
		body        string
	}{
		{"text/html; charset=utf-8", `<html><body>Sign in</body></html>`},
		{"", `{"data": [], "pagination": {}}`},
		{"application/json", `{"pagination": {}}`},
		{"application/json", `{"data": null}`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.contentType != "" {
				w.Header().Set("Content-Type", tc.contentType)
			}
			fmt.Fprint(w, tc.body)
		}))

		m := &Manager{
			api: &apiClient{rc: resty.New().SetBaseURL(srv.URL)},
		}
		_, err := m.Collect(context.Background())
		assert.NotNil(t, err, tc.body)

		srv.Close()
	}
}

func TestExtractAgentID(t *testing.T) {
	for _, tc := range []struct {
		arg  string
		want string
	}{
		{" 0A1B2C3D-4E5F-6A7B-8C9D-0E1F2A3B4C5D\r\n", "0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d"},
		{"0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdef"},
		{"Agent ID: 0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d\nAgent ID: 0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d\n", "0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d"},
		{"Agent ID: 0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d\nSite ID: 1a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d\n", ""},
		{"Agent ID: 0123456789abcdef0123456789abcdef", ""},
		{"", ""},
	} {
		assert.Equal(t, tc.want, extractAgentID(tc.arg), tc.arg)
	}

	m := &Manager{}
	_, err := m.ParseExternalID(corev1.Device_Status_MAC, []*devicemgrcommon.ProbeResult{
		{Text: "0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d"},
		{Text: "1a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d"},
	})
	assert.NotNil(t, err)
}

func TestConstructorCredentialsAndConfiguration(t *testing.T) {
	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	_, err = tst.C.OcteliumC.EnterpriseC().CreateSecret(t.Context(), &enterprisev1.Secret{
		Metadata: &metav1.Metadata{Name: "provider-credential"},
		Spec:     &enterprisev1.Secret_Spec{},
		Data:     &enterprisev1.Secret_Data{Type: &enterprisev1.Secret_Data_Value{Value: "test-token"}},
	})
	require.NoError(t, err)
	configuration := func(t *testing.T) *enterprisev1.DeviceManager {
		t.Helper()
		ret := &enterprisev1.DeviceManager{}
		require.NoError(t, protojson.Unmarshal([]byte("{\"metadata\": {\"name\": \"constructor-test\"}, \"spec\": {\"sentinelOne\": {\"managementURL\": \"https://api.example.com\", \"apiToken\": {\"fromSecret\": \"provider-credential\"}}}}"), ret))
		return ret
	}
	dm := configuration(t)
	manager, err := New(t.Context(), tst.C.OcteliumC, &devicemgrcommon.ManagerOpts{DeviceManager: dm})
	require.NoError(t, err)
	require.NotNil(t, manager)
	assert.Equal(t, enterprisev1.DeviceManager_Status_SENTINELONE, manager.Type())
	require.NoError(t, manager.Close())
	wrong := &enterprisev1.DeviceManager{Metadata: &metav1.Metadata{Name: "wrong"}, Spec: &enterprisev1.DeviceManager_Spec{}}
	_, err = New(t.Context(), tst.C.OcteliumC, &devicemgrcommon.ManagerOpts{DeviceManager: wrong})
	require.Error(t, err)
	for _, field := range []string{"apiToken"} {
		t.Run("Missing/"+field, func(t *testing.T) {
			encoded, err := protojson.Marshal(configuration(t))
			require.NoError(t, err)
			var document map[string]any
			require.NoError(t, json.Unmarshal(encoded, &document))
			delete(document["spec"].(map[string]any)["sentinelOne"].(map[string]any), field)
			encoded, err = json.Marshal(document)
			require.NoError(t, err)
			bad := &enterprisev1.DeviceManager{}
			require.NoError(t, protojson.Unmarshal(encoded, bad))
			_, err = New(t.Context(), tst.C.OcteliumC, &devicemgrcommon.ManagerOpts{DeviceManager: bad})
			assert.Error(t, err)
		})
	}
	encoded, err := protojson.Marshal(configuration(t))
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, json.Unmarshal(encoded, &document))
	document["spec"].(map[string]any)["sentinelOne"].(map[string]any)["apiToken"] = map[string]any{"fromSecret": "missing-credential"}
	encoded, err = json.Marshal(document)
	require.NoError(t, err)
	missing := &enterprisev1.DeviceManager{}
	require.NoError(t, protojson.Unmarshal(encoded, missing))
	_, err = New(t.Context(), tst.C.OcteliumC, &devicemgrcommon.ManagerOpts{DeviceManager: missing})
	assert.Error(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = New(ctx, tst.C.OcteliumC, &devicemgrcommon.ManagerOpts{DeviceManager: configuration(t)})
	assert.Error(t, err)

	encoded, err = protojson.Marshal(configuration(t))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &document))
	document["spec"].(map[string]any)["sentinelOne"].(map[string]any)["managementURL"] = "http://insecure.example.com"
	encoded, err = json.Marshal(document)
	require.NoError(t, err)
	badURL := &enterprisev1.DeviceManager{}
	require.NoError(t, protojson.Unmarshal(encoded, badURL))
	_, err = New(t.Context(), tst.C.OcteliumC, &devicemgrcommon.ManagerOpts{DeviceManager: badURL})
	assert.Error(t, err)

}

func TestTransientErrorsAndRedirects(t *testing.T) {
	tst, err := tests.Initialize(nil)
	require.NoError(t, err)
	t.Cleanup(func() { tst.Destroy() })
	_, err = tst.C.OcteliumC.EnterpriseC().CreateSecret(t.Context(), &enterprisev1.Secret{
		Metadata: &metav1.Metadata{Name: "provider-credential"},
		Spec:     &enterprisev1.Secret_Spec{},
		Data:     &enterprisev1.Secret_Data{Type: &enterprisev1.Secret_Data_Value{Value: "test-token"}},
	})
	require.NoError(t, err)
	dm := &enterprisev1.DeviceManager{}
	require.NoError(t, protojson.Unmarshal([]byte("{\"metadata\": {\"name\": \"constructor-test\"}, \"spec\": {\"sentinelOne\": {\"managementURL\": \"https://api.example.com\", \"apiToken\": {\"fromSecret\": \"provider-credential\"}}}}"), dm))
	manager, err := New(t.Context(), tst.C.OcteliumC, &devicemgrcommon.ManagerOpts{DeviceManager: dm})
	require.NoError(t, err)
	t.Cleanup(func() { manager.Close() })

	var foreignRequests atomic.Int32
	foreign := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreignRequests.Add(1)
	}))
	t.Cleanup(foreign.Close)

	var requests atomic.Int32
	var redirect atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n := requests.Add(1); {
		case redirect.Load():
			http.Redirect(w, r, foreign.URL+r.URL.RequestURI(), http.StatusFound)
		case n == 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case n == 2:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data": [{"uuid": "agent-1"}], "pagination": {}}`)
		}
	}))
	t.Cleanup(srv.Close)

	manager.api.rc.SetBaseURL(srv.URL).SetTransport(srv.Client().Transport).
		SetRetryWaitTime(time.Millisecond).SetRetryMaxWaitTime(time.Millisecond)

	fleet, err := manager.Collect(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, fleet.Len())
	assert.Equal(t, int32(3), requests.Load())

	redirect.Store(true)
	requests.Store(0)
	_, err = manager.Collect(t.Context())
	require.Error(t, err)
	assert.ErrorIs(t, err, devicemgrcommon.ErrRedirectNotAllowed)
	assert.Equal(t, int32(1), requests.Load())
	assert.Zero(t, foreignRequests.Load())
}

func TestEmptyCollectionAndCanceledRequest(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "{\"data\": []}")
	}))
	t.Cleanup(srv.Close)
	rc := resty.New().SetBaseURL(srv.URL).SetRetryCount(0)
	manager := &Manager{api: &apiClient{rc: rc}}
	fleet, err := manager.Collect(t.Context())
	require.NoError(t, err)
	assert.Zero(t, fleet.Len())
	before := requests.Load()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = manager.Collect(ctx)
	require.Error(t, err)
	assert.Equal(t, before, requests.Load())
}

func TestListAgentsEmptyPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprint(w, `{"data": [{"uuid": "a"}], "pagination": {"nextCursor": "page-2"}}`)
		case "page-2":
			fmt.Fprint(w, `{"data": [], "pagination": {"nextCursor": "page-3"}}`)
		case "page-3":
			fmt.Fprint(w, `{"data": [{"uuid": "b"}], "pagination": {"nextCursor": "page-4"}}`)
		default:
			fmt.Fprint(w, `{"data": [], "pagination": {"nextCursor": "page-4"}}`)
		}
	}))
	t.Cleanup(srv.Close)

	m := &Manager{api: &apiClient{rc: resty.New().SetBaseURL(srv.URL)}}

	fleet, err := m.Collect(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, fleet.Len(), "an empty page that has a cursor must not end the listing")
}
