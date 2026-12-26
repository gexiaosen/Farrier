// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package sysproxy

import (
	"context"
	"net/http"
	"net/url"
	"os/exec"
	"sync"
	"time"
)

const scutilPath = "/usr/sbin/scutil"

const cacheTTL = 2 * time.Second

var (
	cacheMu  sync.Mutex
	cacheAt  time.Time
	cacheCfg systemProxyConfig
	cacheErr error
)

// readSystemProxy runs `scutil --proxy` and caches the answer briefly, so a
// page with several concurrent checks asks the OS once.
func readSystemProxy() (systemProxyConfig, error) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if !cacheAt.IsZero() && time.Since(cacheAt) < cacheTTL {
		return cacheCfg, cacheErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, scutilPath, "--proxy").Output()
	if err == nil {
		cacheCfg, cacheErr = parseScutilProxy(string(out)), nil
	} else {
		cacheCfg, cacheErr = systemProxyConfig{}, err
	}
	cacheAt = time.Now()
	return cacheCfg, cacheErr
}

func proxyForRequest(req *http.Request) (*url.URL, error) {
	cfg, err := readSystemProxy()
	if err != nil {
		// Never block updates because reading the OS proxy failed; fall
		// back to the standard environment variables like other Go tools.
		return http.ProxyFromEnvironment(req)
	}
	if u := cfg.urlFor(req.URL.Scheme); u != nil {
		return u, nil
	}
	return nil, nil
}
