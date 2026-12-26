// SPDX-License-Identifier: GPL-3.0-or-later

package sysproxy

import "testing"

const scutilBoth = `<dictionary> {
  ExceptionsList : <array> {
    0 : localhost
    1 : *.local
  }
  FTPPassive : 1
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7891
  HTTPSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 0
  SOCKSEnable : 0
}
`

const scutilHTTPOnly = `<dictionary> {
  HTTPEnable : 1
  HTTPPort : 8080
  HTTPProxy : proxy.lan
  HTTPSEnable : 0
  SOCKSEnable : 0
}
`

const scutilSOCKSOnly = `<dictionary> {
  HTTPEnable : 0
  HTTPSEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 1080
  SOCKSProxy : ::1
}
`

const scutilPACOnly = `<dictionary> {
  HTTPEnable : 0
  HTTPSEnable : 0
  ProxyAutoConfigEnable : 1
  ProxyAutoConfigURLString : http://wpad.lan/proxy.pac
  SOCKSEnable : 0
}
`

func TestParseScutilProxyHTTPAndHTTPS(t *testing.T) {
	c := parseScutilProxy(scutilBoth)
	if !c.HTTPEnabled || !c.HTTPSEnabled || c.HTTPPort != 7890 || c.HTTPSPort != 7891 || c.HTTPHost != "127.0.0.1" {
		t.Fatalf("parsed config = %+v", c)
	}
	if got := c.urlFor("https"); got == nil || got.String() != "http://127.0.0.1:7891" {
		t.Fatalf("https proxy = %v", got)
	}
	if got := c.urlFor("http"); got == nil || got.String() != "http://127.0.0.1:7890" {
		t.Fatalf("http proxy = %v", got)
	}
}

func TestParseScutilProxyHTTPCarriesHTTPS(t *testing.T) {
	c := parseScutilProxy(scutilHTTPOnly)
	if got := c.urlFor("https"); got == nil || got.String() != "http://proxy.lan:8080" {
		t.Fatalf("https should fall back to the HTTP proxy, got %v", got)
	}
}

func TestParseScutilProxySOCKSAndIPv6(t *testing.T) {
	c := parseScutilProxy(scutilSOCKSOnly)
	if got := c.urlFor("https"); got == nil || got.String() != "socks5://[::1]:1080" {
		t.Fatalf("socks proxy = %v", got)
	}
}

func TestParseScutilProxyPACOnlyIsNotUsed(t *testing.T) {
	c := parseScutilProxy(scutilPACOnly)
	if !c.PACEnabled || c.PACURL == "" {
		t.Fatalf("PAC fields not parsed: %+v", c)
	}
	if got := c.urlFor("https"); got != nil {
		t.Fatalf("PAC-only config should not yield a direct proxy URL, got %v", got)
	}
}

func TestNewTransportDisabledIgnoresProxy(t *testing.T) {
	tr := NewTransport(false)
	if tr.Proxy != nil {
		t.Fatal("disabled transport must connect directly")
	}
	if tr.TLSHandshakeTimeout == 0 {
		t.Fatal("transport should keep the default dial/TLS settings")
	}
}

func TestNewTransportEnabledHasProxyFunc(t *testing.T) {
	tr := NewTransport(true)
	if tr.Proxy == nil {
		t.Fatal("enabled transport must consult the system proxy")
	}
}
