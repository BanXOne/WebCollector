package netguard

import (
	"context"
	"net"
	"testing"
)

func TestFakeIPNeedsOptIn(t *testing.T) {
	resolve := resolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("198.18.0.5")}}, nil
	})
	check := func(url string) error { return validateURL(context.Background(), url, resolve) }
	t.Setenv(ProxyEnv, "")
	t.Setenv(FakeIPEnv, "")
	if check("http://example.com/") == nil {
		t.Fatal("fake IP accepted without opt-in")
	}
	t.Setenv(FakeIPEnv, "1")
	if err := check("http://example.com/"); err != nil {
		t.Fatal(err)
	}
	if check("http://198.18.0.5/") == nil || check("http://127.0.0.1/") == nil {
		t.Fatal("literal non-public address accepted")
	}
}

func TestProxyModeStillRejectsPrivate(t *testing.T) {
	t.Setenv(ProxyEnv, "http://127.0.0.1:7890")
	resolve := resolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.168.1.1")}}, nil
	})
	if validateURL(context.Background(), "http://example.com/", resolve) == nil {
		t.Fatal("private DNS answer accepted")
	}
}

func TestInvalidProxyIsAnError(t *testing.T) {
	t.Setenv(ProxyEnv, "127.0.0.1:7890")
	if _, err := NewHTTPClient(0).Get("http://93.184.216.34/"); err == nil {
		t.Fatal("expected configuration error")
	}
}
