package netguard

import (
	"errors"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

const (
	// ProxyEnv names the proxy to use, e.g. http://127.0.0.1:7890 or
	// socks5://127.0.0.1:1080.
	ProxyEnv = "WEBCOLLECTOR_PROXY"
	// FakeIPEnv set to "1" accepts host names that resolve to 198.18.0.0/15,
	// the range used by the fake-IP mode of TUN proxies.
	FakeIPEnv = "WEBCOLLECTOR_ALLOW_FAKE_IP"
)

var fakeIPRange = netip.MustParsePrefix("198.18.0.0/15")

// proxyURL returns the configured proxy, or nil when none is set.
func proxyURL() (*url.URL, error) {
	value := strings.TrimSpace(os.Getenv(ProxyEnv))
	if value == "" {
		return nil, nil
	}
	proxy, err := url.Parse(value)
	if err == nil && proxy.Host != "" {
		switch proxy.Scheme {
		case "http", "https", "socks5", "socks5h":
			return proxy, nil
		}
	}
	// The value may contain a password, so it is not echoed.
	return nil, errors.New(ProxyEnv + " is not a valid http, https or socks5 proxy URL")
}

// isAllowedResolved reports whether a DNS answer for a host name is acceptable.
// Literal IP addresses in URLs are always checked with isPublic instead.
func isAllowedResolved(ip netip.Addr) bool {
	if isPublic(ip) {
		return true
	}
	if !fakeIPRange.Contains(ip.Unmap()) {
		return false
	}
	proxy, err := proxyURL()
	return os.Getenv(FakeIPEnv) == "1" || (err == nil && proxy != nil)
}
