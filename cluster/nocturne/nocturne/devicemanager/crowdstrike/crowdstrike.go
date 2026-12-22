// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package crowdstrike

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/crowdstrike/gofalcon/falcon"
	"github.com/crowdstrike/gofalcon/falcon/client"
	"github.com/crowdstrike/gofalcon/falcon/client/hosts"
	"github.com/crowdstrike/gofalcon/falcon/client/zero_trust_assessment"
	"github.com/crowdstrike/gofalcon/falcon/models"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/nocturne/nocturne/devicemanager/devicemgrcommon"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/utils/ldflags"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	csHostsLimit int64 = 5000
	csZTABatch         = 100

	probeTimeoutSeconds = 15
	probeMaxOutputBytes = 8192

	tokenHTTPTimeout = 30 * time.Second
	discoveryTimeout = 10 * time.Second

	ztaKeysURL      = "https://assets-public.falcon.crowdstrike.com/zta/jwk.json"
	ztaMaxKeysBytes = 1 << 20
	ztaMaxBytes     = 32 * 1024
)

var (
	aidRe       = regexp.MustCompile(`(?:\baid\s*=\s*"?|\bagent[ _]?id\s*:\s*)([0-9a-f-]{32,40})`)
	aidAnchored = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type Manager struct {
	c          *client.CrowdStrikeAPISpecification
	hostFilter string
	ztaEnabled bool
	ztaKeysURL string
	ztaKeys    atomic.Pointer[jose.JSONWebKeySet]
}

var _ devicemgrcommon.Manager = (*Manager)(nil)
var _ devicemgrcommon.SignedIdentifier = (*Manager)(nil)

func New(ctx context.Context, octeliumC octeliumc.ClientInterface, opts *devicemgrcommon.ManagerOpts) (*Manager, error) {
	spec := opts.DeviceManager.Spec.GetCrowdStrike()
	if spec == nil {
		return nil, errors.Errorf("Not a CrowdStrike DeviceManager: %s", opts.DeviceManager.Metadata.Name)
	}
	if spec.ClientID == "" {
		return nil, errors.Errorf("Empty CrowdStrike clientID")
	}
	if spec.ClientSecret.GetFromSecret() == "" {
		return nil, errors.Errorf("Empty CrowdStrike clientSecret")
	}

	sec, err := octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{
		Name: spec.ClientSecret.GetFromSecret(),
	})
	if err != nil {
		return nil, err
	}

	clientSecret := uenterprisev1.ToSecret(sec).GetValueStr()

	cloud, err := getCloud(ctx, spec.Region, spec.ClientID, clientSecret)
	if err != nil {
		return nil, err
	}

	apiClient, err := falcon.NewClient(&falcon.ApiConfig{
		Context:      tokenContext(ctx),
		ClientId:     spec.ClientID,
		ClientSecret: clientSecret,
		MemberCID:    spec.MemberCID,
		Cloud:        cloud,
		RetryConfig: &falcon.RetryConfig{
			MaxTries:        5,
			InitialInterval: 2 * time.Second,
			MaxInterval:     30 * time.Second,
		},
		Debug: ldflags.IsDev(),
	})
	if err != nil {
		return nil, errors.Wrap(err, "Could not init CrowdStrike client")
	}

	return &Manager{
		c:          apiClient,
		hostFilter: spec.HostFilter,
		ztaEnabled: !spec.DisableZeroTrustAssessment,
		ztaKeysURL: ztaKeysURL,
	}, nil
}

func getCloud(ctx context.Context,
	region enterprisev1.DeviceManager_Spec_CrowdStrike_Region,
	clientID, clientSecret string) (falcon.CloudType, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	ret := cloudFromRegion(region)
	if err := ret.Autodiscover(ctx, clientID, clientSecret); err != nil {
		return ret, errors.Wrap(err, "Could not discover the CrowdStrike region")
	}

	return ret, nil
}

func tokenContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, &http.Client{
		Timeout:       tokenHTTPTimeout,
		CheckRedirect: devicemgrcommon.CheckRedirect,
	})
}

func (m *Manager) Type() devicemgrcommon.ProviderType {
	return enterprisev1.DeviceManager_Status_CROWDSTRIKE
}

func (m *Manager) Close() error { return nil }

func (m *Manager) IdentityProbes() []*devicemgrcommon.Probe {
	ret := []*devicemgrcommon.Probe{
		{
			ID:               "aid-windows",
			OSType:           corev1.Device_Status_WINDOWS,
			RequireElevation: true,
			ReadRegistry: &devicemgrcommon.ReadRegistry{
				Key:  `HKLM\SYSTEM\CurrentControlSet\Services\CSAgent\Sim`,
				Name: "AG",
			},
		},
		{
			ID:               "aid-linux",
			OSType:           corev1.Device_Status_LINUX,
			RequireElevation: true,
			RunCommand: &devicemgrcommon.RunCommand{
				Command:        "/opt/CrowdStrike/falconctl",
				Args:           []string{"-g", "--aid"},
				TimeoutSeconds: probeTimeoutSeconds,
				MaxOutputBytes: probeMaxOutputBytes,
			},
		},
		{
			ID:               "aid-macos",
			OSType:           corev1.Device_Status_MAC,
			RequireElevation: true,
			RunCommand: &devicemgrcommon.RunCommand{
				Command:        "/Applications/Falcon.app/Contents/Resources/falconctl",
				Args:           []string{"stats", "agent_info"},
				TimeoutSeconds: probeTimeoutSeconds,
				MaxOutputBytes: probeMaxOutputBytes,
			},
		},
	}

	if !m.ztaEnabled {
		return ret
	}

	return append(ret,
		&devicemgrcommon.Probe{
			ID:     "zta-windows",
			OSType: corev1.Device_Status_WINDOWS,
			ReadFile: &devicemgrcommon.ReadFile{
				Path:     `C:\ProgramData\CrowdStrike\ZeroTrustAssessment\data.zta`,
				MaxBytes: ztaMaxBytes,
			},
		},
		&devicemgrcommon.Probe{
			ID:     "zta-macos",
			OSType: corev1.Device_Status_MAC,
			ReadFile: &devicemgrcommon.ReadFile{
				Path:     "/Library/Application Support/CrowdStrike/ZeroTrustAssessment/data.zta",
				MaxBytes: ztaMaxBytes,
			},
		},
	)
}

func (m *Manager) ParseExternalID(osType corev1.Device_Status_OSType, results []*devicemgrcommon.ProbeResult) (string, error) {
	return devicemgrcommon.ParseAgreedID(results, func(r *devicemgrcommon.ProbeResult) string {
		if len(r.Data) > 0 {
			if aid := hex.EncodeToString(r.Data); aidAnchored.MatchString(aid) {
				return aid
			}
			return ""
		}
		return extractAID(r.Text)
	})
}

func (m *Manager) ParseSignedExternalID(results []*devicemgrcommon.ProbeResult, now time.Time) string {
	keys := m.ztaKeys.Load()
	if keys == nil {
		return ""
	}

	for _, r := range results {
		if r == nil {
			continue
		}
		if aid := verifyZTA(keys, strings.TrimSpace(r.Text), now); aid != "" {
			return aid
		}
	}

	return ""
}

func verifyZTA(keys *jose.JSONWebKeySet, token string, now time.Time) string {
	parsed, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return ""
	}

	for _, key := range keys.Keys {
		claims := &jwt.Claims{}
		if err := parsed.Claims(key, claims); err != nil {
			continue
		}

		if claims.Expiry == nil || claims.Validate(jwt.Expected{Time: now}) != nil {
			return ""
		}

		return extractAID(claims.Subject)
	}

	return ""
}

func (m *Manager) refreshZTAKeys(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.ztaKeysURL, nil)
	if err != nil {
		return errors.Wrap(err, "Could not create the CrowdStrike ZTA keys request")
	}

	httpClient := &http.Client{
		Timeout:       tokenHTTPTimeout,
		CheckRedirect: devicemgrcommon.CheckRedirect,
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return errors.Wrap(err, "Could not get the CrowdStrike ZTA keys")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return errors.Errorf("Could not get the CrowdStrike ZTA keys: status %d", resp.StatusCode)
	}

	keys := &jose.JSONWebKeySet{}
	if err := json.NewDecoder(io.LimitReader(resp.Body, ztaMaxKeysBytes)).Decode(keys); err != nil {
		return errors.Wrap(err, "Could not parse the CrowdStrike ZTA keys")
	}

	if len(keys.Keys) == 0 {
		return errors.New("The CrowdStrike ZTA keys are empty")
	}

	m.ztaKeys.Store(keys)
	return nil
}

func extractAID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))

	if mm := aidRe.FindStringSubmatch(s); len(mm) == 2 {
		s = mm[1]
	}

	s = strings.ReplaceAll(s, "-", "")
	if !aidAnchored.MatchString(s) {
		return ""
	}

	return s
}

func (m *Manager) Collect(ctx context.Context) (*devicemgrcommon.Fleet, error) {
	devices, err := m.listHosts(ctx)
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		return devicemgrcommon.NewFleet(nil), nil
	}

	var degraded string
	var zta map[string]*models.DomainSignalProperties
	if m.ztaEnabled {
		if err := m.refreshZTAKeys(ctx); err != nil {
			zap.L().Warn("Could not refresh the CrowdStrike ZTA keys", zap.Error(err))
		}

		ids := make([]string, 0, len(devices))
		for _, d := range devices {
			ids = append(ids, *d.DeviceID)
		}

		zta, err = m.getZTA(ctx, ids)
		if err != nil {
			zap.L().Warn("Could not get CrowdStrike ZTA (Zero Trust Assessment Read scope required)",
				zap.Int("assessments", len(zta)), zap.Error(err))
			degraded = err.Error()
		}
	}

	now := time.Now()
	entries := make([]*devicemgrcommon.Entry, 0, len(devices))
	for _, d := range devices {
		entries = append(entries, toEntry(d, zta[strings.ToLower(*d.DeviceID)], now))
	}

	fleet := devicemgrcommon.NewFleet(entries)
	fleet.SetDegraded(degraded)
	return fleet, nil
}

func (m *Manager) listHosts(ctx context.Context) ([]*models.DeviceapiDeviceSwagger, error) {
	limit := csHostsLimit
	var offset *string
	var out []*models.DeviceapiDeviceSwagger
	seen := map[string]struct{}{}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := &hosts.CombinedDevicesByFilterParams{Context: ctx, Limit: &limit, Offset: offset}
		if m.hostFilter != "" {
			f := m.hostFilter
			p.Filter = &f
		}

		resp, err := m.c.Hosts.CombinedDevicesByFilter(p)
		if err != nil {
			return nil, errors.Wrap(err, "CrowdStrike list hosts")
		}
		if resp.Payload == nil {
			return nil, errors.New("CrowdStrike list hosts: empty response")
		}
		if err := getPayloadError(resp.Payload.Errors); err != nil {
			return nil, errors.Wrap(err, "CrowdStrike list hosts")
		}
		if resp.Payload.Resources == nil || resp.Payload.Meta == nil || resp.Payload.Meta.Pagination == nil {
			return nil, errors.New("CrowdStrike list hosts: missing resources or pagination")
		}

		count := len(out)
		for _, d := range resp.Payload.Resources {
			if d == nil || d.DeviceID == nil {
				continue
			}
			aid := strings.ToLower(*d.DeviceID)
			if _, ok := seen[aid]; ok {
				continue
			}
			seen[aid] = struct{}{}
			out = append(out, d)
		}

		pagination := resp.Payload.Meta.Pagination
		if len(out) == 0 && pagination.Total != nil && *pagination.Total > 0 {
			return nil, errors.Errorf("CrowdStrike list hosts: no hosts out of %d", *pagination.Total)
		}
		if pagination.Next == "" && int64(len(resp.Payload.Resources)) >= limit &&
			pagination.Total != nil && *pagination.Total > int64(len(out)) {
			return nil, errors.Errorf("CrowdStrike list hosts: only %d hosts out of %d", len(out), *pagination.Total)
		}
		if pagination.Next == "" || len(resp.Payload.Resources) == 0 {
			return out, nil
		}
		if len(out) == count {
			return nil, errors.New("CrowdStrike list hosts: repeated page")
		}
		offset = &pagination.Next
	}
}

func getPayloadError(errs []*models.MsaAPIError) error {
	for _, e := range errs {
		if e == nil {
			continue
		}

		var code int32
		if e.Code != nil {
			code = *e.Code
		}

		message := ""
		if e.Message != nil {
			message = *e.Message
		}

		if len(errs) > 1 {
			return errors.Errorf("%d errors, first: code %d: %s", len(errs), code, message)
		}
		return errors.Errorf("code %d: %s", code, message)
	}

	return nil
}

func (m *Manager) getZTA(ctx context.Context, ids []string) (map[string]*models.DomainSignalProperties, error) {
	out := make(map[string]*models.DomainSignalProperties, len(ids))
	for _, batch := range chunk(ids, csZTABatch) {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		resp, err := m.c.ZeroTrustAssessment.GetAssessmentV1(&zero_trust_assessment.GetAssessmentV1Params{Context: ctx, Ids: batch})
		if err != nil {
			return out, errors.Wrap(err, "CrowdStrike get zero trust assessment")
		}
		if resp.Payload == nil {
			continue
		}
		for _, z := range resp.Payload.Resources {
			if z == nil || z.Aid == nil {
				continue
			}
			out[strings.ToLower(*z.Aid)] = z
		}
		if err := getPayloadError(getZTAErrors(resp.Payload.Errors)); err != nil {
			return out, errors.Wrap(err, "CrowdStrike get zero trust assessment")
		}
	}
	return out, nil
}

func getZTAErrors(errs []*models.MsaAPIError) []*models.MsaAPIError {
	return slices.DeleteFunc(slices.Clone(errs), func(e *models.MsaAPIError) bool {
		return e == nil || (e.Code != nil && *e.Code == http.StatusNotFound)
	})
}

func toEntry(d *models.DeviceapiDeviceSwagger, z *models.DomainSignalProperties, now time.Time) *devicemgrcommon.Entry {
	aid := ""
	if d.DeviceID != nil {
		aid = strings.ToLower(*d.DeviceID)
	}

	lastSeen, haveSeen := devicemgrcommon.ParseTime(d.LastSeen)

	osType := devicemgrcommon.ParseOSType(d.PlatformName)

	p := &corev1.Device_Status_Posture{
		AgentHealthy: csAgentHealthy(d, lastSeen, haveSeen, now),
		NotContained: csNotContained(d),
		Os:           devicemgrcommon.ParseOS(osType, d.OsVersion),
		DeviceClass:  devicemgrcommon.ParseDeviceClass(d.ChassisTypeDesc, d.ProductTypeDesc),
		Attrs:        csAttrs(d, z),
	}
	if haveSeen {
		p.LastSeenAt = timestamppb.New(lastSeen)
	}
	if z != nil {
		setZTA(p, z)
	}

	return &devicemgrcommon.Entry{
		ExternalID: aid,
		Serial:     d.SerialNumber,
		MACs:       csMACs(d),
		Hostname:   d.Hostname,
		OSType:     osType,
		Posture:    p,
	}
}

func setZTA(p *corev1.Device_Status_Posture, z *models.DomainSignalProperties) {
	p.FailingChecks = ztaFailingChecks(z.AssessmentItems)

	if z.ModifiedTime != nil && !time.Time(*z.ModifiedTime).IsZero() {
		p.AssessedAt = timestamppb.New(time.Time(*z.ModifiedTime))
	}

	if z.Assessment == nil {
		return
	}
	if z.Assessment.Overall != nil {
		p.Score = devicemgrcommon.Score(*z.Assessment.Overall)
	}
	if z.Assessment.Os != nil {
		p.Attrs = withField(p.Attrs, "ztaScoreOs", float64(*z.Assessment.Os))
	}
	if z.Assessment.SensorConfig != nil {
		p.Attrs = withField(p.Attrs, "ztaScoreSensor", float64(*z.Assessment.SensorConfig))
	}
}

func ztaFailingChecks(items *models.DomainAssessmentItems) *uint32 {
	if items == nil {
		return nil
	}

	signals := slices.Concat(items.OsSignals, items.SensorSignals)
	if len(signals) == 0 {
		return nil
	}

	var ret uint32
	for _, signal := range signals {
		if signal == nil {
			continue
		}
		if signal.MeetsCriteria == nil || !strings.EqualFold(strings.TrimSpace(*signal.MeetsCriteria), "yes") {
			ret++
		}
	}

	return &ret
}

func csNotContained(d *models.DeviceapiDeviceSwagger) corev1.Device_Status_Posture_SignalState {
	switch strings.ToLower(strings.TrimSpace(d.Status)) {
	case "normal":
		return corev1.Device_Status_Posture_PASS
	case "contained", "containment_pending", "lift_containment_pending":
		return corev1.Device_Status_Posture_FAIL
	default:
		return corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN
	}
}

func csAgentHealthy(d *models.DeviceapiDeviceSwagger,
	lastSeen time.Time, haveSeen bool, now time.Time) corev1.Device_Status_Posture_SignalState {
	recency := devicemgrcommon.RecencySignal(lastSeen, haveSeen, now)
	if recency == corev1.Device_Status_Posture_FAIL {
		return corev1.Device_Status_Posture_FAIL
	}

	switch strings.ToLower(strings.TrimSpace(d.ReducedFunctionalityMode)) {
	case "yes":
		return corev1.Device_Status_Posture_FAIL
	case "no":
		return recency
	default:
		return corev1.Device_Status_Posture_SIGNAL_STATE_UNKNOWN
	}
}

func csAttrs(d *models.DeviceapiDeviceSwagger, z *models.DomainSignalProperties) *structpb.Struct {
	fields := map[string]interface{}{}
	put := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			fields[k] = v
		}
	}
	put("agentVersion", d.AgentVersion)
	put("status", d.Status)
	put("reducedFunctionalityMode", d.ReducedFunctionalityMode)
	put("productTypeDesc", d.ProductTypeDesc)
	put("provisionStatus", d.ProvisionStatus)
	put("filesystemContainmentStatus", d.FilesystemContainmentStatus)
	put("kernelVersion", d.KernelVersion)
	put("osBuild", d.OsBuild)
	put("platformName", d.PlatformName)
	if z != nil {
		if z.Cid != nil {
			put("cid", *z.Cid)
		}
		if z.SensorFileStatus != nil {
			put("sensorFileStatus", *z.SensorFileStatus)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	s, err := structpb.NewStruct(fields)
	if err != nil {
		return nil
	}
	return s
}

func csMACs(d *models.DeviceapiDeviceSwagger) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(raw string) {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == ';' || r == ' '
		}) {
			nm := devicemgrcommon.NormalizeMAC(part)
			if nm == "" {
				continue
			}
			if _, ok := seen[nm]; ok {
				continue
			}
			seen[nm] = struct{}{}
			out = append(out, part)
		}
	}
	add(d.MacAddress)
	add(d.ConnectionMacAddress)
	return out
}

func cloudFromRegion(r enterprisev1.DeviceManager_Spec_CrowdStrike_Region) falcon.CloudType {
	switch r {
	case enterprisev1.DeviceManager_Spec_CrowdStrike_US_1:
		return falcon.CloudUs1
	case enterprisev1.DeviceManager_Spec_CrowdStrike_US_2:
		return falcon.CloudUs2
	case enterprisev1.DeviceManager_Spec_CrowdStrike_EU_1:
		return falcon.CloudEu1
	case enterprisev1.DeviceManager_Spec_CrowdStrike_US_GOV_1:
		return falcon.CloudUsGov1
	case enterprisev1.DeviceManager_Spec_CrowdStrike_US_GOV_2:
		return falcon.CloudUsGov2
	default:
		return falcon.CloudAutoDiscover
	}
}

func withField(s *structpb.Struct, key string, val interface{}) *structpb.Struct {
	if s == nil {
		s = &structpb.Struct{Fields: map[string]*structpb.Value{}}
	}
	if s.Fields == nil {
		s.Fields = map[string]*structpb.Value{}
	}
	if v, err := structpb.NewValue(val); err == nil {
		s.Fields[key] = v
	}
	return s
}

func chunk(ids []string, size int) [][]string {
	if size <= 0 {
		size = 100
	}
	var out [][]string
	for i := 0; i < len(ids); i += size {
		end := i + size
		if end > len(ids) {
			end = len(ids)
		}
		out = append(out, ids[i:end])
	}
	return out
}
