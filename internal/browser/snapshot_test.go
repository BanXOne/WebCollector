package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSaveDOMSnapshot(t *testing.T) {
	outputDir := t.TempDir()
	snapshot := &DOMSnapshot{URL: "https://example.test/", HTML: "<html><body>snapshot</body></html>"}

	path, err := SaveDOMSnapshot(outputDir, 1, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != snapshot.HTML {
		t.Fatalf("saved HTML = %q, want %q", got, snapshot.HTML)
	}
	if _, err := SaveDOMSnapshot(outputDir, 1, snapshot); err == nil {
		t.Fatal("saving the same sequence must not overwrite an existing snapshot")
	}
	if _, err := SaveDOMSnapshot(outputDir, 0, snapshot); err == nil {
		t.Fatal("sequence zero must be rejected")
	}
}

func TestSnapshotLoginPageRequiresInteractiveTab(t *testing.T) {
	session := NewSession(t.TempDir())
	if _, err := session.SnapshotLoginPage(context.Background(), 1<<20); err == nil {
		t.Fatal("expected an error when no interactive login tab exists")
	}
}

func TestSnapshotLoginPageReadsLiveDOM(t *testing.T) {
	if os.Getenv(PathEnv) == "" {
		t.Skip("set " + PathEnv + " to run the browser test")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Live DOM</title></head><body><div id="question">first</div><script>document.querySelector("#question").textContent = "rendered question"</script></body></html>`))
	}))
	defer server.Close()

	session := testSession(t)
	session.Validate = func(context.Context, string) error { return nil }
	defer session.Close()

	if err := session.OpenLogin(context.Background(), server.URL); err != nil {
		t.Fatal(err)
	}
	snapshot, err := session.SnapshotLoginPage(context.Background(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.URL != server.URL+"/" || snapshot.Title != "Live DOM" {
		t.Fatalf("snapshot metadata = URL %q, title %q", snapshot.URL, snapshot.Title)
	}
	if !strings.Contains(snapshot.HTML, "rendered question") {
		t.Fatalf("snapshot did not contain JavaScript-rendered DOM: %s", snapshot.HTML)
	}
}
