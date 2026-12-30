package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/chromedp/chromedp"
)

// DOMSnapshot contains the live DOM currently displayed in the interactive
// login tab. HTML is the serialized DOM, not the original HTTP response body.
type DOMSnapshot struct {
	URL        string    `json:"url"`
	Title      string    `json:"title"`
	HTML       string    `json:"html"`
	CapturedAt time.Time `json:"captured_at"`
}

// SnapshotLoginPage reads the current DOM from the interactive login tab.
// It does not navigate, click controls, or alter the page.
func (s *Session) SnapshotLoginPage(ctx context.Context, maxBytes int64) (*DOMSnapshot, error) {
	if s == nil {
		return nil, errors.New("browser session is nil")
	}
	if ctx == nil {
		return nil, errors.New("snapshot context is nil")
	}
	if maxBytes <= 0 {
		return nil, errors.New("snapshot size limit must be positive")
	}

	s.mu.Lock()
	tab := s.loginTab
	s.mu.Unlock()
	if tab == nil || tab.Err() != nil {
		return nil, errors.New("interactive login tab is not available")
	}

	snapshotCtx, cancel := context.WithTimeout(tab, renderTimeout)
	stop := context.AfterFunc(ctx, cancel)
	defer func() {
		stop()
		cancel()
	}()

	snapshot := &DOMSnapshot{CapturedAt: time.Now().UTC()}
	if err := chromedp.Run(snapshotCtx,
		chromedp.WaitReady("body", chromedp.ByQuery),
		chromedp.Location(&snapshot.URL),
		chromedp.Title(&snapshot.Title),
		chromedp.OuterHTML("html", &snapshot.HTML, chromedp.ByQuery),
	); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("read current browser DOM: %w", err)
	}
	if int64(len(snapshot.HTML)) > maxBytes {
		return nil, fmt.Errorf("DOM snapshot exceeds the %d-byte limit", maxBytes)
	}
	if snapshot.HTML == "" {
		return nil, errors.New("browser returned an empty DOM snapshot")
	}
	return snapshot, nil
}

// SaveDOMSnapshot writes a snapshot beneath outputDir/raw without replacing
// an existing page file. Sequence numbers start at one.
func SaveDOMSnapshot(outputDir string, sequence int, snapshot *DOMSnapshot) (string, error) {
	if outputDir == "" {
		return "", errors.New("snapshot output directory is empty")
	}
	if sequence < 1 {
		return "", errors.New("snapshot sequence must be at least one")
	}
	if snapshot == nil || snapshot.HTML == "" {
		return "", errors.New("snapshot is empty")
	}
	rawDir := filepath.Join(outputDir, "raw")
	if err := os.MkdirAll(rawDir, 0o700); err != nil {
		return "", fmt.Errorf("create raw snapshot directory: %w", err)
	}
	path := filepath.Join(rawDir, fmt.Sprintf("page_%04d.html", sequence))
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create DOM snapshot %q: %w", path, err)
	}
	if _, err := file.WriteString(snapshot.HTML); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("write DOM snapshot %q: %w", path, err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("close DOM snapshot %q: %w", path, err)
	}
	return path, nil
}
