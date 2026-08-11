package logging

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readLog 读取指定类别文件当天日期后缀的日志内容。
func readLog(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name+"_"+time.Now().Format("2006-01-02")+".log")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// TestSetupRoutesByCategory 验证记录按 category 属性分流到对应文件，
// 且全部记录（含无类别的）都写入 all 汇总文件。
func TestSetupRoutesByCategory(t *testing.T) {
	dir := t.TempDir()
	logs, err := Setup(Options{Dir: dir, Level: slog.LevelInfo, Console: false})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	defer logs.Close()
	logger := logs.Logger

	logger.Info("llm message", slog.String("category", CategoryLLM), slog.String("phase", "request"))
	logger.Info("sql message", slog.String("category", CategorySQL))
	logger.Info("session message", slog.String("category", CategorySession))
	logger.Info("plain message")

	llm := readLog(t, dir, "llm")
	if !strings.Contains(llm, "llm message") {
		t.Errorf("llm.log should contain llm message, got:\n%s", llm)
	}
	for _, sub := range []string{"sql message", "session message", "plain message"} {
		if strings.Contains(llm, sub) {
			t.Errorf("llm.log should NOT contain %q, got:\n%s", sub, llm)
		}
	}

	sql := readLog(t, dir, "sql")
	if !strings.Contains(sql, "sql message") {
		t.Errorf("sql.log should contain sql message, got:\n%s", sql)
	}
	if strings.Contains(sql, "llm message") {
		t.Errorf("sql.log should NOT contain llm message, got:\n%s", sql)
	}

	session := readLog(t, dir, "session")
	if !strings.Contains(session, "session message") {
		t.Errorf("session.log should contain session message, got:\n%s", session)
	}
	if strings.Contains(session, "llm message") {
		t.Errorf("session.log should NOT contain llm message, got:\n%s", session)
	}

	all := readLog(t, dir, "all")
	for _, sub := range []string{"llm message", "sql message", "session message", "plain message"} {
		if !strings.Contains(all, sub) {
			t.Errorf("all.log should contain %q, got:\n%s", sub, all)
		}
	}
}

// TestSetupLevelFilter 验证低于设定级别的记录被丢弃。
func TestSetupLevelFilter(t *testing.T) {
	dir := t.TempDir()
	logs, err := Setup(Options{Dir: dir, Level: slog.LevelWarn, Console: false})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	defer logs.Close()

	logs.Info("info message", slog.String("category", CategoryLLM))
	logs.Warn("warn message", slog.String("category", CategoryLLM))

	llm := readLog(t, dir, "llm")
	if strings.Contains(llm, "info message") {
		t.Errorf("llm.log should NOT contain info message at warn level, got:\n%s", llm)
	}
	if !strings.Contains(llm, "warn message") {
		t.Errorf("llm.log should contain warn message, got:\n%s", llm)
	}
}

// TestParseLevel 验证级别字符串解析。
func TestParseLevel(t *testing.T) {
	cases := []struct {
		raw  string
		want slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"error", slog.LevelError},
		{"WARN", slog.LevelWarn},
	}
	for _, c := range cases {
		got, err := ParseLevel(c.raw)
		if err != nil {
			t.Errorf("ParseLevel(%q): %v", c.raw, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseLevel(%q) = %v, want %v", c.raw, got, c.want)
		}
	}

	if _, err := ParseLevel("verbose"); err == nil {
		t.Error("ParseLevel(verbose) should fail, got nil error")
	}
}
