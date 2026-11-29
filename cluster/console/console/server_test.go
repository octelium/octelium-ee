// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package publicserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/cluster/common/tests"
	"github.com/patrickmn/go-cache"
	"github.com/stretchr/testify/assert"
)

func TestSetDocumentNonce(t *testing.T) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<!DOCTYPE html>
<html><head>
<script>document.documentElement.dataset.mantineColorScheme = "dark"</script>
<script nonce="old">window.__OCTELIUM_GLOBALS__ = {}</script>
<link rel="modulepreload" href="/assets/vendor.js">
<link rel="stylesheet" href="/assets/index.css">
</head><body><script type="module" src="/assets/index.js"></script></body></html>`))
	assert.Nil(t, err)

	setDocumentNonce(doc, "test-nonce")

	assert.Equal(t, 3, doc.Find("script[nonce='test-nonce']").Length())
	assert.Equal(t, 1, doc.Find("link[rel='modulepreload'][nonce='test-nonce']").Length())
	assert.Equal(t, 0, doc.Find("link[rel='stylesheet'][nonce]").Length())
}

func TestStaticAssetCache(t *testing.T) {
	handler := newStaticHandler(fstest.MapFS{
		"assets/index-Abcd1234.js": {Data: []byte("export default 1;")},
		"assets/index.js":          {Data: []byte("export default 2;")},
	})

	for _, tt := range []struct {
		name         string
		method       string
		path         string
		rangeHeader  string
		status       int
		cacheControl string
	}{
		{"hashed asset", "GET", "/assets/index-Abcd1234.js", "", http.StatusOK, "public, max-age=31536000, immutable"},
		{"hashed asset head", "HEAD", "/assets/index-Abcd1234.js", "", http.StatusOK, "public, max-age=31536000, immutable"},
		{"hashed asset range", "GET", "/assets/index-Abcd1234.js", "bytes=0-5", http.StatusPartialContent, "public, max-age=31536000, immutable"},
		{"invalid range", "GET", "/assets/index-Abcd1234.js", "bytes=100-200", http.StatusRequestedRangeNotSatisfiable, "no-store"},
		{"missing asset", "GET", "/assets/missing-Abcd1234.js", "", http.StatusNotFound, "no-store"},
		{"unhashed asset", "GET", "/assets/index.js", "", http.StatusOK, "no-store"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.Header.Set("Range", tt.rangeHeader)
			handler.ServeHTTP(w, req)
			assert.Equal(t, tt.status, w.Code)
			assert.Equal(t, tt.cacheControl, w.Header().Get("Cache-Control"))
			if tt.method == "HEAD" {
				assert.Empty(t, w.Body.String())
			}
		})
	}
}

func TestRenderIndex(t *testing.T) {
	ctx := context.Background()

	tst, err := tests.Initialize(nil)
	assert.Nil(t, err)
	t.Cleanup(func() {
		tst.Destroy()
	})
	fakeC := tst.C
	clusterCfg, err := tst.C.OcteliumC.CoreV1Utils().GetClusterConfig(ctx)
	assert.Nil(t, err)

	srv, err := initServer(ctx, fakeC.OcteliumC, clusterCfg)
	assert.Nil(t, err)

	srv.genCache.Set("authserver-app-js-hash", "xxx", cache.NoExpiration)

	req := httptest.NewRequest("GET", "http://localhost/", nil)
	w := httptest.NewRecorder()
	srv.handleIndex(w, req)
	resp := w.Result()
	defer resp.Body.Close()
	blob, err := io.ReadAll(resp.Body)
	assert.Nil(t, err)

	assert.True(t, strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-src"))
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"),
		"connect-src 'self' https://*.")

	assert.Equal(t, resp.StatusCode, http.StatusOK)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Empty(t, resp.Cookies())

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(blob)))
	assert.Nil(t, err)
	script := doc.Find("script").FilterFunction(func(_ int, sel *goquery.Selection) bool {
		return strings.Contains(sel.Text(), "window.__OCTELIUM_GLOBALS__")
	})
	assert.Equal(t, 1, script.Length())
	nonce := script.AttrOr("nonce", "")
	assert.NotEmpty(t, nonce)
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "'nonce-"+nonce+"'")
	_, globalsJSON, found := strings.Cut(script.Text(), " = ")
	assert.True(t, found)
	var globals templateGlobals
	assert.Nil(t, json.Unmarshal([]byte(globalsJSON), &globals))
	assert.Equal(t, clusterCfg.Status.Domain, globals.Cluster.Domain)
}

func TestRenderIndexRefreshAndEscaping(t *testing.T) {
	cfg := &corev1.ClusterConfig{Status: &corev1.ClusterConfig_Status{Domain: "example.com"}}
	srv, err := initServer(context.Background(), nil, cfg)
	assert.Nil(t, err)
	index, err := fsWeb.ReadFile("web/index.html")
	assert.Nil(t, err)
	tmpl, err := goquery.NewDocumentFromReader(strings.NewReader(string(index)))
	assert.Nil(t, err)
	seen := make(map[string]bool)
	for _, domain := range []string{"example.com", "updated.example.com", `</script><script>alert("test")</script>&`} {
		cfg.Status.Domain = domain
		srv.setTemplateGlobals(cfg)
		w := httptest.NewRecorder()
		srv.renderIndex(w)
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		assert.Equal(t, "DENY", w.Header().Get("X-Frame-Options"))
		assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
		doc, err := goquery.NewDocumentFromReader(w.Body)
		assert.Nil(t, err)
		assert.Equal(t, tmpl.Find("script").Length()+1, doc.Find("script").Length())
		script := doc.Find("script").FilterFunction(func(_ int, sel *goquery.Selection) bool {
			return strings.Contains(sel.Text(), "window.__OCTELIUM_GLOBALS__")
		})
		assert.Equal(t, 1, script.Length())
		nonce := script.AttrOr("nonce", "")
		assert.NotEmpty(t, nonce)
		assert.False(t, seen[nonce])
		seen[nonce] = true
		assert.Contains(t, w.Header().Get("Content-Security-Policy"), "'nonce-"+nonce+"'")
		doc.Find("script[src], link[rel=modulepreload]").Each(func(_ int, sel *goquery.Selection) {
			assert.Equal(t, nonce, sel.AttrOr("nonce", ""))
		})
		_, raw, found := strings.Cut(script.Text(), " = ")
		assert.True(t, found)
		var globals templateGlobals
		assert.Nil(t, json.Unmarshal([]byte(raw), &globals))
		assert.Equal(t, domain, globals.Cluster.Domain)
	}
}

func TestMuxSPARoutes(t *testing.T) {
	srv, err := initServer(context.Background(), nil, &corev1.ClusterConfig{
		Status: &corev1.ClusterConfig_Status{Domain: "example.com"},
	})
	assert.Nil(t, err)
	mux := srv.getMux()
	for _, path := range []string{"/", "/requests/pending?filter=mine", "/settings/devices"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "window.__OCTELIUM_GLOBALS__")
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/requests/pending", nil))
		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
		assert.NotContains(t, w.Body.String(), "window.__OCTELIUM_GLOBALS__")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/missing-test.js", nil))
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.NotContains(t, w.Body.String(), "window.__OCTELIUM_GLOBALS__")
}

func TestStaticAssetConditionalCaching(t *testing.T) {
	handler := newStaticHandler(fstest.MapFS{
		"assets/index-Abcd1234.js": {Data: []byte("export default 1;"), ModTime: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)},
	})
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/assets/index-Abcd1234.js", nil))
	assert.Equal(t, http.StatusOK, first.Code)
	lastModified := first.Header().Get("Last-Modified")
	assert.NotEmpty(t, lastModified)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/assets/index-Abcd1234.js", nil)
		req.Header.Set("If-Modified-Since", lastModified)
		handler.ServeHTTP(w, req)
		assert.Equal(t, http.StatusNotModified, w.Code)
		assert.Equal(t, "public, max-age=31536000, immutable", w.Header().Get("Cache-Control"))
		assert.Empty(t, w.Body.String())
	}
}
