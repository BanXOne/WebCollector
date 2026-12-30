package browser

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

func TestCookieScope(t *testing.T) {
	jar, err := cookieJar([]*network.Cookie{
		{Name: "host", Value: "1", Domain: "example.com", Path: "/"},
		{Name: "wide", Value: "2", Domain: ".example.com", Path: "/", Secure: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	names := func(raw string) string {
		u, _ := url.Parse(raw)
		var out []string
		for _, c := range jar.Cookies(u) {
			out = append(out, c.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names("https://cdn.example.com/"); got != "wide" {
		t.Fatalf("subdomain: %q", got)
	}
	if got := names("http://example.com/"); got != "host" {
		t.Fatalf("plain http: %q", got)
	}
	if got := names("https://other.net/"); got != "" {
		t.Fatalf("third party: %q", got)
	}
}

func testSession(t *testing.T) *Session {
	session := NewSession(t.TempDir())
	session.Headless = true
	session.Options = []chromedp.ExecAllocatorOption{chromedp.NoSandbox, chromedp.Flag("no-zygote", true), chromedp.Flag("single-process", true), chromedp.DisableGPU}
	return session
}

// Runs only when WEBCOLLECTOR_BROWSER points at a real browser.
func TestLoginAndRender(t *testing.T) {
	if os.Getenv(PathEnv) == "" {
		t.Skip("set " + PathEnv + " to run the browser test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "ok", Path: "/"})
			return
		}
		if _, err := r.Cookie("session"); err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`<title>会员页</title><body><script>document.body.innerHTML='<p>动态内容</p>'</script>`))
	}))
	defer server.Close()

	session := testSession(t)
	session.Validate = func(context.Context, string) error { return nil }
	defer session.Close()

	ctx := context.Background()
	if err := session.OpenLogin(ctx, server.URL+"/login"); err != nil {
		t.Fatal(err)
	}
	page, err := session.Render(ctx, server.URL+"/member", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(server.URL)
	if page.Status != 200 || !strings.Contains(page.HTML, "<p>动态内容</p>") || len(page.Cookies.Cookies(u)) != 1 {
		t.Fatalf("page = %+v", page)
	}
}

// Blocked requests must never reach the server, and persistent cookies must
// survive a browser restart.
func TestBlockingAndPersistence(t *testing.T) {
	if os.Getenv(PathEnv) == "" {
		t.Skip("set " + PathEnv + " to run the browser test")
	}
	var blockedHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "keep", Value: "1", Path: "/", MaxAge: 3600})
			_, _ = w.Write([]byte(`<body><img src="/blocked"><p>login</p></body>`))
		case "/blocked":
			blockedHits.Add(1)
		default:
			_, _ = w.Write([]byte(`<body><img src="/blocked"><p>page</p>`))
		}
	}))
	defer server.Close()

	session := testSession(t)
	session.Validate = func(_ context.Context, raw string) error {
		if strings.HasSuffix(raw, "/blocked") {
			return errors.New("blocked")
		}
		return nil
	}
	defer session.Close()
	ctx := context.Background()
	if err := session.OpenLogin(ctx, server.URL+"/login"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if blockedHits.Load() != 0 {
		t.Fatalf("interactive login tab sent a blocked request %d times", blockedHits.Load())
	}
	session.Close()
	page, err := session.Render(ctx, server.URL+"/", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(server.URL)
	if blockedHits.Load() != 0 || len(page.Cookies.Cookies(u)) != 1 {
		t.Fatalf("blocked=%d cookies=%v", blockedHits.Load(), page.Cookies.Cookies(u))
	}
}
