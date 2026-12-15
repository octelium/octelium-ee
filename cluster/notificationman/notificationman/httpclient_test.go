// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckAddr(t *testing.T) {
	cfg := &clusterConfig{
		allowed: []netip.Prefix{
			netip.MustParsePrefix("10.0.0.0/8"),
		},
		blocked: []netip.Prefix{
			netip.MustParsePrefix("10.10.0.0/16"),
		},
	}

	assert.Nil(t, checkAddr(netip.MustParseAddr("1.1.1.1"), cfg, false))
	assert.NotNil(t, checkAddr(netip.MustParseAddr("1.1.1.1"), cfg, true))
	assert.Nil(t, checkAddr(netip.MustParseAddr("10.1.1.1"), cfg, false))
	assert.Nil(t, checkAddr(netip.MustParseAddr("10.1.1.1"), cfg, true))
	assert.Nil(t, checkAddr(netip.MustParseAddr("::ffff:10.1.1.1"), cfg, true))
	assert.NotNil(t, checkAddr(netip.MustParseAddr("10.10.1.1"), cfg, false))
	assert.NotNil(t, checkAddr(netip.MustParseAddr("::ffff:10.10.1.1"), cfg, false))
	assert.NotNil(t, checkAddr(netip.MustParseAddr("192.168.1.1"), cfg, false))
	assert.NotNil(t, checkAddr(netip.MustParseAddr("127.0.0.1"), cfg, false))
}

func TestHTTPClientSSRF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	newN := func(url string) *notification {
		return newNotification(&enterprisev1.Notification{
			Metadata: testMetadata("n1"),
			Spec:     newWebhookSpec(url, nil),
		})
	}

	t.Run("blocked", func(t *testing.T) {
		client, err := newHTTPClient(newN(srv.URL), &clusterConfig{})
		require.Nil(t, err)

		_, err = client.Post(srv.URL, "text/plain", nil)
		require.NotNil(t, err)
		assert.True(t, isConfigError(err))
	})

	t.Run("localhost name", func(t *testing.T) {
		u := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
		client, err := newHTTPClient(newN(u), &clusterConfig{})
		require.Nil(t, err)

		_, err = client.Post(u, "text/plain", nil)
		require.NotNil(t, err)
		assert.True(t, isConfigError(err))
	})

	t.Run("allowed", func(t *testing.T) {
		client, err := newHTTPClient(newN(srv.URL), &clusterConfig{
			allowed: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
		})
		require.Nil(t, err)

		resp, err := client.Post(srv.URL, "text/plain", nil)
		require.Nil(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("always blocked", func(t *testing.T) {
		client, err := newHTTPClient(newN(srv.URL), &clusterConfig{
			allowed: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
			blocked: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/24")},
		})
		require.Nil(t, err)

		_, err = client.Post(srv.URL, "text/plain", nil)
		require.NotNil(t, err)
		assert.True(t, isConfigError(err))
	})

	t.Run("invalid", func(t *testing.T) {
		_, err := newHTTPClient(newN("ftp://example.com"), &clusterConfig{})
		assert.True(t, isConfigError(err))

		n := newN("https://example.com")
		n.n.Spec.GetWebhook().Tls = &enterprisev1.Notification_Spec_Webhook_TLS{CaPEM: "invalid"}
		_, err = newHTTPClient(n, &clusterConfig{})
		assert.True(t, isConfigError(err))
	})
}
