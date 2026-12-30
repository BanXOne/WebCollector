package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Doupq/WebCollector/internal/netguard"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func encode(t *testing.T, e encoding.Encoding, text string) []byte {
	t.Helper()
	out, err := e.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDecodeHTML(t *testing.T) {
	tests := []struct {
		name, contentType, prefix, text string
		encoding                        encoding.Encoding
	}{
		{"sjis header", "text/html; charset=Shift_JIS", "", "日本語の勉強", japanese.ShiftJIS},
		{"euc-jp meta", "text/html", `<meta charset="EUC-JP">`, "日本語の勉強", japanese.EUCJP},
		{"gbk meta", "text/html", `<meta charset="gbk">`, "中文网页", simplifiedchinese.GBK},
		{"iso-2022-jp meta", "text/html", `<meta charset="iso-2022-jp">`, "日本語の勉強", japanese.ISO2022JP},
		{"undeclared utf-8", "text/html", strings.Repeat(" ", 2000), "日本語の勉強", encoding.Nop},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := encode(t, test.encoding, test.prefix+"<p>"+test.text+"</p>")
			got, err := decodeHTML(body, test.contentType)
			if err != nil || !strings.Contains(got, test.text) {
				t.Fatalf("decodeHTML = %q, %v", got, err)
			}
		})
	}
}

// Uses the default (secure) client, which other tests replace.
func TestDefaultCollectorThroughProxy(t *testing.T) {
	page := encode(t, japanese.ShiftJIS, "<title>日本語</title><p>本文</p>")
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=Shift_JIS")
		_, _ = w.Write(page)
	}))
	defer proxy.Close()
	t.Setenv(netguard.ProxyEnv, proxy.URL)

	result, err := New(Config{}).Collect(context.Background(), CollectRequest{
		URL: "http://example.com/", OutputDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Page.Title != "日本語" {
		t.Fatalf("title = %q", result.Page.Title)
	}
}
