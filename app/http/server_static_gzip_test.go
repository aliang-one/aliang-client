package http

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestGzipCompressibleExt(t *testing.T) {
	for _, ext := range []string{".js", ".css", ".json", ".svg"} {
		if !gzipCompressibleExt(ext) {
			t.Fatalf("gzipCompressibleExt(%q) = false, want true", ext)
		}
	}
	for _, ext := range []string{".png", ".woff2", ".html", ""} {
		if gzipCompressibleExt(ext) {
			t.Fatalf("gzipCompressibleExt(%q) = true, want false", ext)
		}
	}
}

func TestGzipAssetRoundTrip(t *testing.T) {
	fsys := fstest.MapFS{
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('hello')")},
		"assets/logo.png": &fstest.MapFile{Data: []byte{0x89, 0x50, 0x4e, 0x47}},
	}
	gz, ok := gzipAsset(fsys, "assets/app.js")
	if !ok {
		t.Fatal("gzipAsset(app.js) ok = false, want true")
	}
	zr, err := gzip.NewReader(strings.NewReader(string(gz)))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read gzip: %v", err)
	}
	if string(got) != "console.log('hello')" {
		t.Fatalf("decompressed = %q, want original", got)
	}
	if _, ok := gzipAsset(fsys, "assets/logo.png"); ok {
		t.Fatal("gzipAsset(logo.png) ok = true, want false(位图不再压)")
	}
}

// TestAssetsHandlerGzipNegotiation 首屏资产协商:接受 gzip → 带
// Content-Encoding 的压缩副本;不接受 → 原样(无 Content-Encoding)。
func TestAssetsHandlerGzipNegotiation(t *testing.T) {
	payload := strings.Repeat("const x=1;", 500)
	fsys := fstest.MapFS{
		"assets/app.js": &fstest.MapFile{Data: []byte(payload)},
	}
	handler := assetsFileHandler(fsys)

	req := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("gzip status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if rec.Body.Len() >= len(payload) {
		t.Fatalf("gzip body %d bytes, want < raw %d", rec.Body.Len(), len(payload))
	}

	req2 := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	rec2 := httptest.NewRecorder()
	handler(rec2, req2)
	if got := rec2.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("identity Content-Encoding = %q, want empty", got)
	}
	if rec2.Body.String() != payload {
		t.Fatal("identity body 与原文不符")
	}
}
