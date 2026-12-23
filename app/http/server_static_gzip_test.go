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

// NET-11 补漏(2026-12-16):根路径静态文件(tailwind3.4.js 等)此前不经 gzip——
// 主包压了 3.54×,同步 <script> 的 tailwind 运行时 419KB 却原样下发。两个
// 处理器共用 serveGzipAsset 后,根路径与 /assets/ 走同一套协商语义。
func TestServeGzipAssetNegotiation(t *testing.T) {
	payload := strings.Repeat("const tailwind=1;", 400)
	fsys := fstest.MapFS{"tailwind.js": &fstest.MapFile{Data: []byte(payload)}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/tailwind.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	if !serveGzipAsset(rec, req, fsys, "tailwind.js") {
		t.Fatal("serveGzipAsset(gzip accepted) = false, want true")
	}
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("status=%d encoding=%q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	if rec.Body.Len() >= len(payload) {
		t.Fatalf("gzip body %d, want < raw %d", rec.Body.Len(), len(payload))
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(zr); string(got) != payload {
		t.Fatal("decompressed != original")
	}

	// 不接受 gzip → false,调用方回落 ServeContent
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/tailwind.js", nil)
	if serveGzipAsset(rec2, req2, fsys, "tailwind.js") {
		t.Fatal("serveGzipAsset(identity) = true, want false")
	}
	if rec2.Header().Get("Content-Encoding") != "" {
		t.Fatal("identity must not set Content-Encoding")
	}

	// Range 请求 → false(保留 ServeContent 的 206 语义)
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/tailwind.js", nil)
	req3.Header.Set("Accept-Encoding", "gzip")
	req3.Header.Set("Range", "bytes=0-9")
	if serveGzipAsset(rec3, req3, fsys, "tailwind.js") {
		t.Fatal("serveGzipAsset(Range) = true, want false")
	}

	// 字体等不可压缩 → false
	fontFS := fstest.MapFS{"font.ttf": &fstest.MapFile{Data: []byte("fakefontdata")}}
	rec4 := httptest.NewRecorder()
	req4 := httptest.NewRequest(http.MethodGet, "/font.ttf", nil)
	req4.Header.Set("Accept-Encoding", "gzip")
	if serveGzipAsset(rec4, req4, fontFS, "font.ttf") {
		t.Fatal("serveGzipAsset(.ttf) = true, want false")
	}
}
