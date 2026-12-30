package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Doupq/WebCollector/internal/fetcher"
)

func TestPreviewAndSelection(t *testing.T) {
	var mediaRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			mediaRequests.Add(1)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`<title>t</title><article><img src="/a.png"><img src="/b.png"></article>`))
	}))
	defer server.Close()
	collector := New(Config{HTTPClient: server.Client(), Download: fetcher.Config{HTTPClient: server.Client()}})

	page, err := collector.Preview(context.Background(), server.URL, false)
	if err != nil || len(page.Images) != 2 || mediaRequests.Load() != 0 {
		t.Fatalf("preview: images=%v requests=%d err=%v", page, mediaRequests.Load(), err)
	}
	for _, test := range []struct {
		selected []string
		want     int
	}{{nil, 2}, {[]string{}, 0}, {page.Images[1:], 1}} {
		result, err := collector.Collect(context.Background(), CollectRequest{
			URL: server.URL, OutputDir: t.TempDir(), Selected: test.selected,
		})
		if err != nil || result.Downloads.Total != test.want {
			t.Fatalf("selected %v: %+v, %v", test.selected, result, err)
		}
	}
}
