// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package sysproxy

import (
	"net/http"
	"net/url"
)

// proxyForRequest on non-macOS systems follows the standard proxy
// environment variables (HTTPS_PROXY, HTTP_PROXY, SOCKS5_PROXY and NO_PROXY).
func proxyForRequest(req *http.Request) (*url.URL, error) {
	return http.ProxyFromEnvironment(req)
}
