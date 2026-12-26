// SPDX-License-Identifier: GPL-3.0-or-later

// Package sysproxy routes Farrier's source checks and downloads through the
// operating system's proxy configuration. macOS HTTP, HTTPS and SOCKS proxies
// are read from `scutil --proxy`; PAC auto-configuration is not evaluated.
package sysproxy

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// NewTransport returns the transport Farrier's HTTP clients use. With
// useSystem false it connects directly (Proxy is nil, so proxy environment
// variables are ignored too); otherwise each connection consults the system
// proxy settings.
func NewTransport(useSystem bool) *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	} else {
		base = base.Clone()
	}
	if !useSystem {
		base.Proxy = nil
		return base
	}
	base.Proxy = proxyForRequest
	return base
}

// systemProxyConfig is the subset of `scutil --proxy` Farrier understands.
type systemProxyConfig struct {
	HTTPEnabled  bool
	HTTPHost     string
	HTTPPort     int
	HTTPSEnabled bool
	HTTPSHost    string
	HTTPSPort    int
	SOCKSEnabled bool
	SOCKSHost    string
	SOCKSPort    int
	PACEnabled   bool
	PACURL       string
}

// parseScutilProxy parses the dictionary printed by `scutil --proxy`.
func parseScutilProxy(out string) systemProxyConfig {
	var c systemProxyConfig
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "HTTPEnable":
			c.HTTPEnabled = val == "1" || val == "true"
		case "HTTPProxy":
			c.HTTPHost = val
		case "HTTPPort":
			c.HTTPPort, _ = strconv.Atoi(val)
		case "HTTPSEnable":
			c.HTTPSEnabled = val == "1" || val == "true"
		case "HTTPSProxy":
			c.HTTPSHost = val
		case "HTTPSPort":
			c.HTTPSPort, _ = strconv.Atoi(val)
		case "SOCKSEnable":
			c.SOCKSEnabled = val == "1" || val == "true"
		case "SOCKSProxy":
			c.SOCKSHost = val
		case "SOCKSPort":
			c.SOCKSPort, _ = strconv.Atoi(val)
		case "ProxyAutoConfigEnable":
			c.PACEnabled = val == "1" || val == "true"
		case "ProxyAutoConfigURLString":
			c.PACURL = val
		}
	}
	return c
}

func proxyHTTPURL(host string, port int) *url.URL {
	if host == "" || port <= 0 || port > 65535 {
		return nil
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return &url.URL{Scheme: "http", Host: host + ":" + strconv.Itoa(port)}
}

func proxySOCKSURL(host string, port int) *url.URL {
	u := proxyHTTPURL(host, port)
	if u == nil {
		return nil
	}
	u.Scheme = "socks5"
	return u
}

// url returns the proxy to use for a request with the given URL scheme.
// macOS HTTPS proxies are ordinary HTTP CONNECT proxies, so their URL scheme
// stays http; an HTTP proxy also carries HTTPS traffic when only it is set.
func (c systemProxyConfig) urlFor(scheme string) *url.URL {
	httpProxy := proxyHTTPURL(c.HTTPHost, c.HTTPPort)
	if !c.HTTPEnabled {
		httpProxy = nil
	}
	httpsProxy := proxyHTTPURL(c.HTTPSHost, c.HTTPSPort)
	if !c.HTTPSEnabled {
		httpsProxy = nil
	}
	socksProxy := proxySOCKSURL(c.SOCKSHost, c.SOCKSPort)
	if !c.SOCKSEnabled {
		socksProxy = nil
	}
	switch scheme {
	case "https":
		if httpsProxy != nil {
			return httpsProxy
		}
		if httpProxy != nil {
			return httpProxy
		}
		return socksProxy
	case "http":
		if httpProxy != nil {
			return httpProxy
		}
		if httpsProxy != nil {
			return httpsProxy
		}
		return socksProxy
	default:
		return nil
	}
}
