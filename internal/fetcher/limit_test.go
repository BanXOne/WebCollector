package fetcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestBatchLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(append([]byte("\x89PNG\r\n\x1a\n"), r.URL.Path...))
	}))
	defer server.Close()
	var resources []Resource
	for _, name := range []string{"/a.png", "/b.png", "/c.png"} {
		resources = append(resources, Resource{URL: server.URL + name, Type: ResourceImage})
	}
	for name, config := range map[string]BatchConfig{
		"count": {MaxResources: 1, Concurrency: 1},
		"bytes": {MaxTotalBytes: 20, Concurrency: 1}, // each file is 14 bytes
	} {
		dir := t.TempDir()
		result := NewBatchDownloader(New(Config{HTTPClient: server.Client()}), config).
			Download(context.Background(), resources, dir, dir)
		files, err := os.ReadDir(dir)
		if err != nil || result.Succeeded != 1 || result.Failed != 2 || len(files) != 1 {
			t.Fatalf("%s: %+v files=%d err=%v", name, result, len(files), err)
		}
	}
}
