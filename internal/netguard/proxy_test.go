package netguard

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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


func TestHTTPClientConnectsToExplicitLocalProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "example.invalid" {
			t.Errorf("proxy received request URL %q, want absolute URL for example.invalid", r.URL.String())
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "proxied")
	}))
	defer proxy.Close()
	t.Setenv(ProxyEnv, proxy.URL)

	response, err := NewHTTPClient(time.Second).Get("http://example.invalid/resource")
	if err != nil {
		t.Fatalf("request through explicit local proxy failed: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "proxied" {
		t.Fatalf("proxy response = %d %q", response.StatusCode, body)
	}
}
