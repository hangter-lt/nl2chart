package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// apiHandler 是用于隔离测试的假 API：所有 /api/ 路径都返回 200 "api-ok"。
func apiHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("api-ok"))
	})
	return mux
}

// TestWrapStaticServesFiles 验证静态目录存在时：已存在文件直接服务，未命中路径 fallback 到 index.html
func TestWrapStaticServesFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("index.html", "<html>spa</html>")
	write("app.js", "console.log(1)")

	h := wrapStatic(apiHandler(), dir)
	srv := httptest.NewServer(h)
	defer srv.Close()

	// 已存在文件：返回其内容
	resp, err := http.Get(srv.URL + "/app.js")
	if err != nil {
		t.Fatalf("GET /app.js: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /app.js status = %d, want 200", resp.StatusCode)
	}

	// 未命中路径（SPA 路由）：fallback 到 index.html
	resp2, err := http.Get(srv.URL + "/conversations/abc")
	if err != nil {
		t.Fatalf("GET /conversations/abc: %v", err)
	}
	defer resp2.Body.Close()
	buf := make([]byte, 32)
	n, _ := resp2.Body.Read(buf)
	if resp2.StatusCode != http.StatusOK || string(buf[:n]) != "<html>spa</html>" {
		t.Fatalf("fallback response = (%d, %q), want (200, index.html)", resp2.StatusCode, string(buf[:n]))
	}

	// API 路径穿透到 API handler
	resp3, err := http.Get(srv.URL + "/api/ping")
	if err != nil {
		t.Fatalf("GET /api/ping: %v", err)
	}
	defer resp3.Body.Close()
	buf3 := make([]byte, 16)
	n3, _ := resp3.Body.Read(buf3)
	if string(buf3[:n3]) != "api-ok" {
		t.Fatalf("api response = %q, want api-ok", string(buf3[:n3]))
	}
}

// TestWrapStaticFallsBackToAPI 验证静态目录不存在或为空时仅提供 API
func TestWrapStaticFallsBackToAPI(t *testing.T) {
	// 目录不存在
	h := wrapStatic(apiHandler(), filepath.Join(t.TempDir(), "missing"))
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/ping")
	if err != nil {
		t.Fatalf("GET /api/ping: %v", err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 16)
	n, _ := resp.Body.Read(buf)
	if string(buf[:n]) != "api-ok" {
		t.Fatalf("api response = %q, want api-ok", string(buf[:n]))
	}

	// 目录存在但为空
	empty := t.TempDir()
	h2 := wrapStatic(apiHandler(), empty)
	srv2 := httptest.NewServer(h2)
	defer srv2.Close()
	resp2, err := http.Get(srv2.URL + "/api/ping")
	if err != nil {
		t.Fatalf("GET /api/ping (empty dir): %v", err)
	}
	defer resp2.Body.Close()
	buf2 := make([]byte, 16)
	n2, _ := resp2.Body.Read(buf2)
	if string(buf2[:n2]) != "api-ok" {
		t.Fatalf("api response (empty dir) = %q, want api-ok", string(buf2[:n2]))
	}
}
