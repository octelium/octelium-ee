// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"syscall"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/notificationutils"
	"github.com/octelium/octelium-ee/pkg/apiutils/uenterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
)

const (
	dialTimeout    = 10 * time.Second
	secretCacheTTL = 30 * time.Second
)

type configError struct {
	err error
}

func (e *configError) Error() string {
	return e.err.Error()
}

func newConfigError(format string, args ...any) error {
	return &configError{err: errors.Errorf(format, args...)}
}

func isConfigError(err error) bool {
	var cerr *configError
	return errors.As(err, &cerr)
}

func checkAddr(addr netip.Addr, cfg *clusterConfig, requireAllowed bool) error {
	addr = addr.Unmap()

	for _, prefix := range cfg.blocked {
		if prefix.Contains(addr) {
			return errors.Errorf("The address %s is inside the Cluster network", addr)
		}
	}

	for _, prefix := range cfg.allowed {
		if prefix.Contains(addr) {
			return nil
		}
	}

	if requireAllowed {
		return errors.Errorf("The address %s must be inside allowedPrivateNetworks for http URLs", addr)
	}

	if !notificationutils.IsPublicAddr(addr) {
		return errors.Errorf("The address %s is not public and is not inside allowedPrivateNetworks", addr)
	}

	return nil
}

func getDialControl(cfg *clusterConfig, requireAllowed bool) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		addrPort, err := netip.ParseAddrPort(address)
		if err != nil {
			return &configError{err: errors.Errorf("Invalid dial address: %s", address)}
		}

		if err := checkAddr(addrPort.Addr(), cfg, requireAllowed); err != nil {
			return &configError{err: err}
		}

		return nil
	}
}

func newHTTPClient(n *notification, cfg *clusterConfig) (*http.Client, error) {
	webhook := n.n.GetSpec().GetWebhook()
	if webhook == nil {
		return nil, newConfigError("The Notification has no webhook")
	}

	u, err := url.Parse(webhook.Url)
	if err != nil {
		return nil, newConfigError("Invalid webhook URL")
	}

	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, newConfigError("Invalid webhook URL scheme: %s", u.Scheme)
	}

	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}

	if caPEM := webhook.GetTls().GetCaPEM(); caPEM != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, newConfigError("Invalid caPEM")
		}
		tlsConfig.RootCAs = pool
	}

	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
		Control:   getDialControl(cfg, u.Scheme == "http"),
	}

	timeout := n.getTimeout()

	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			TLSClientConfig:       tlsConfig,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          n.getMaxConcurrency(),
			MaxIdleConnsPerHost:   n.getMaxConcurrency(),
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   dialTimeout,
			ResponseHeaderTimeout: timeout,
			DisableCompression:    true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

type cachedClient struct {
	resourceVersion string
	client          *http.Client
}

type clientCache struct {
	s       *Server
	mu      sync.Mutex
	clients map[string]*cachedClient
}

func newClientCache(s *Server) *clientCache {
	return &clientCache{
		s:       s,
		clients: make(map[string]*cachedClient),
	}
}

func (c *clientCache) get(n *notification) (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if cur, ok := c.clients[n.uid()]; ok && cur.resourceVersion == n.n.Metadata.ResourceVersion {
		return cur.client, nil
	}

	client, err := newHTTPClient(n, c.s.getClusterConfig())
	if err != nil {
		return nil, err
	}

	if cur, ok := c.clients[n.uid()]; ok {
		cur.client.CloseIdleConnections()
	}

	c.clients[n.uid()] = &cachedClient{
		resourceVersion: n.n.Metadata.ResourceVersion,
		client:          client,
	}

	return client, nil
}

func (c *clientCache) delete(uid string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if cur, ok := c.clients[uid]; ok {
		cur.client.CloseIdleConnections()
		delete(c.clients, uid)
	}
}

func (c *clientCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()

	for uid, cur := range c.clients {
		cur.client.CloseIdleConnections()
		delete(c.clients, uid)
	}
}

type cachedSecret struct {
	value     string
	expiresAt time.Time
}

type secretCache struct {
	s       *Server
	mu      sync.Mutex
	secrets map[string]*cachedSecret
}

func newSecretCache(s *Server) *secretCache {
	return &secretCache{
		s:       s,
		secrets: make(map[string]*cachedSecret),
	}
}

func (c *secretCache) get(ctx context.Context, name string) (string, error) {
	c.mu.Lock()
	cur, ok := c.secrets[name]
	c.mu.Unlock()

	if ok && c.s.now().Before(cur.expiresAt) {
		return cur.value, nil
	}

	sec, err := c.s.octeliumC.EnterpriseC().GetSecret(ctx, &rmetav1.GetOptions{Name: name})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			return "", newConfigError("The Secret %s does not exist", name)
		}
		return "", err
	}

	value := uenterprisev1.ToSecret(sec).GetValueStr()

	c.mu.Lock()
	c.secrets[name] = &cachedSecret{
		value:     value,
		expiresAt: c.s.now().Add(secretCacheTTL),
	}
	c.mu.Unlock()

	return value, nil
}

func (c *secretCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()

	clear(c.secrets)
}
