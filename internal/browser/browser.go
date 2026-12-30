// Package browser drives a locally installed Edge or Chrome with its own
// profile, so the user can log in and pages can be rendered with JavaScript.
package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"
	"golang.org/x/net/publicsuffix"

	"github.com/Doupq/WebCollector/internal/netguard"
)

// PathEnv overrides the browser executable.
const PathEnv = "WEBCOLLECTOR_BROWSER"

const (
	renderTimeout = 60 * time.Second
	settleDelay   = 2 * time.Second
)

// Page is a rendered page plus the cookies of the login profile.
type Page struct {
	HTML     string
	FinalURL string
	Status   int
	Cookies  http.CookieJar
}

// Session owns at most one browser process.
type Session struct {
	ProfileDir string
	Headless   bool
	Options    []chromedp.ExecAllocatorOption
	// Validate is applied to every request made while rendering.
	Validate func(context.Context, string) error

	mu        sync.Mutex
	ctx       context.Context
	loginTab  context.Context
	cancels   []context.CancelFunc
}

// NewSession returns a visible browser session stored under profileDir.
func NewSession(profileDir string) *Session {
	return &Session{ProfileDir: profileDir, Validate: netguard.ValidateURL}
}

func findBrowser() (string, error) {
	if path := strings.TrimSpace(os.Getenv(PathEnv)); path != "" {
		return path, nil
	}
	for _, name := range []string{"msedge", "chrome", "google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
		if root == "" {
			continue
		}
		for _, relative := range []string{`Microsoft/Edge/Application/msedge.exe`, `Google/Chrome/Application/chrome.exe`} {
			path := filepath.Join(root, filepath.FromSlash(relative))
			if _, err := os.Stat(path); err == nil {
				return path, nil
			}
		}
	}
	return "", errors.New("没有找到 Edge 或 Chrome，可用环境变量 " + PathEnv + " 指定浏览器路径")
}

// start launches the browser unless it is already running.
func (s *Session) start() (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != nil && s.ctx.Err() == nil {
		return s.ctx, nil
	}
	s.closeLocked()

	path, err := findBrowser()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.ProfileDir, 0o700); err != nil {
		return nil, fmt.Errorf("create browser profile: %w", err)
	}
	options := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(path),
		chromedp.UserDataDir(s.ProfileDir),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
	}
	if s.Headless {
		options = append(options, chromedp.Headless)
	}
	if proxy := strings.TrimSpace(os.Getenv(netguard.ProxyEnv)); proxy != "" {
		options = append(options, chromedp.ProxyServer(proxy))
	}
	options = append(options, s.Options...)

	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), options...)
	ctx, cancel := chromedp.NewContext(allocator)
	if err := chromedp.Run(ctx); err != nil {
		cancel()
		cancelAllocator()
		return nil, fmt.Errorf("启动浏览器失败（如果登录浏览器仍开着，请先关闭）: %w", err)
	}
	s.ctx, s.cancels = ctx, []context.CancelFunc{cancel, cancelAllocator}
	return ctx, nil
}

// OpenLogin shows rawURL in a new tab and leaves it open for the user.
func (s *Session) OpenLogin(ctx context.Context, rawURL string) error {
	if err := s.Validate(ctx, rawURL); err != nil {
		return err
	}
	browser, err := s.start()
	if err != nil {
		return err
	}
	tab, cancelTab := chromedp.NewContext(browser) // closed by the user or Close
	s.mu.Lock()
	s.cancels = append(s.cancels, cancelTab)
	s.mu.Unlock()
	if err := s.guardRequests(tab); err != nil {
		cancelTab()
		return fmt.Errorf("启用登录页面网络保护失败: %w", err)
	}
	if err := chromedp.Run(tab, chromedp.Navigate(rawURL)); err != nil {
		cancelTab()
		return fmt.Errorf("打开登录页面失败: %w", err)
	}
	s.mu.Lock()
	s.loginTab = tab
	s.mu.Unlock()
	return nil
}

// guardRequests intercepts HTTP(S) requests in a browser tab before they are
// sent. It is used for both the interactive login tab and rendered collection
// tabs so that navigation and subresource requests share the same URL policy.
func (s *Session) guardRequests(tab context.Context) error {
	chromedp.ListenTarget(tab, func(event any) {
		paused, ok := event.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		go func() {
			executor := cdp.WithExecutor(tab, chromedp.FromContext(tab).Target)
			requestURL := paused.Request.URL
			if strings.HasPrefix(requestURL, "http:") || strings.HasPrefix(requestURL, "https:") {
				validate := s.Validate
				if validate == nil {
					validate = netguard.ValidateURL
				}
				if validate(tab, requestURL) != nil {
					_ = fetch.FailRequest(paused.RequestID, network.ErrorReasonBlockedByClient).Do(executor)
					return
				}
			}
			_ = fetch.ContinueRequest(paused.RequestID).Do(executor)
		}()
	})
	return chromedp.Run(tab, fetch.Enable())
}

// Render loads rawURL in a temporary tab and returns the resulting DOM.
func (s *Session) Render(ctx context.Context, rawURL string, maxBytes int64) (*Page, error) {
	browser, err := s.start()
	if err != nil {
		return nil, err
	}
	tab, closeTab := chromedp.NewContext(browser)
	defer closeTab()
	stop := context.AfterFunc(ctx, closeTab)
	defer stop()
	tab, cancelTimeout := context.WithTimeout(tab, renderTimeout)
	defer cancelTimeout()

	if err := s.guardRequests(tab); err != nil {
		return nil, fmt.Errorf("启用网页请求保护失败: %w", err)
	}
	response, err := chromedp.RunResponse(tab, chromedp.Navigate(rawURL))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("浏览器打开网页失败: %w", err)
	}
	page := &Page{}
	if response != nil {
		page.Status = int(response.Status)
	}
	var cookies []*network.Cookie
	err = chromedp.Run(tab,
		chromedp.WaitReady("body", chromedp.ByQuery),
		// Scroll once to trigger lazy loading, then let scripts settle.
		chromedp.Evaluate(`window.scrollTo(0, document.body.scrollHeight)`, nil),
		chromedp.Sleep(settleDelay),
		chromedp.Location(&page.FinalURL),
		chromedp.OuterHTML("html", &page.HTML, chromedp.ByQuery),
		chromedp.ActionFunc(func(actionCtx context.Context) (err error) {
			cookies, err = storage.GetCookies().Do(actionCtx)
			return err
		}),
	)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("读取网页内容失败: %w", err)
	}
	if int64(len(page.HTML)) > maxBytes {
		return nil, fmt.Errorf("渲染后的网页超过 %d 字节限制", maxBytes)
	}
	page.Cookies, err = cookieJar(cookies)
	if err != nil {
		return nil, err
	}
	return page, nil
}

// cookieJar keeps each cookie scoped to its own domain, so a download from a
// third-party host never receives the login cookies of the page.
func cookieJar(cookies []*network.Cookie) (http.CookieJar, error) {
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return nil, err
	}
	for _, c := range cookies {
		host := strings.TrimPrefix(c.Domain, ".")
		cookie := &http.Cookie{Name: c.Name, Value: c.Value, Path: c.Path, Secure: c.Secure, HttpOnly: c.HTTPOnly}
		if host != c.Domain {
			cookie.Domain = host
		}
		scheme := "http"
		if c.Secure {
			scheme = "https"
		}
		jar.SetCookies(&url.URL{Scheme: scheme, Host: host, Path: "/"}, []*http.Cookie{cookie})
	}
	return jar, nil
}

func (s *Session) closeLocked() {
	if s.ctx != nil && s.ctx.Err() == nil {
		// A graceful close lets the browser write its cookies to disk.
		_ = chromedp.Cancel(s.ctx)
	}
	for _, cancel := range s.cancels {
		cancel()
	}
	s.ctx, s.loginTab, s.cancels = nil, nil, nil
}

// Close shuts the browser down.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}

// Clear closes the browser and deletes every saved login.
func (s *Session) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
	return os.RemoveAll(s.ProfileDir)
}
