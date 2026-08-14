package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newTestStore 在临时目录创建会话存储，测试结束自动清理。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s
}

// TestStoreCreateAndGet 验证创建后可通过 Get 读取，字段完整
func TestStoreCreateAndGet(t *testing.T) {
	s := newTestStore(t)

	c, err := s.Create()
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if c.ID == "" {
		t.Error("Create: id should not be empty")
	}
	if c.Title != defaultConversationTitle {
		t.Errorf("Create: title = %q, want %q", c.Title, defaultConversationTitle)
	}
	if c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
		t.Error("Create: created_at/updated_at should be set")
	}

	got, err := s.Get(c.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != c.ID || got.Title != c.Title {
		t.Errorf("Get: got (%q, %q), want (%q, %q)", got.ID, got.Title, c.ID, c.Title)
	}
}

// TestStoreGetNotFound 验证不存在的会话返回 ErrNotFound
func TestStoreGetNotFound(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Get("missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(missing) = %v, want ErrNotFound", err)
	}
}

// TestStoreListOrdered 验证列表按 UpdatedAt 倒序且附带 Preview/MessageCount
func TestStoreListOrdered(t *testing.T) {
	s := newTestStore(t)

	c1, _ := s.Create()
	c2, _ := s.Create()
	c3, _ := s.Create()

	// 显式设置 UpdatedAt 模拟不同更新时间，避免依赖系统时钟精度
	s.mu.Lock()
	s.items[c1.ID].UpdatedAt = time.Now().Add(-2 * time.Minute)
	s.items[c2.ID].UpdatedAt = time.Now().Add(-1 * time.Minute)
	s.items[c3.ID].UpdatedAt = time.Now().Add(-3 * time.Minute)
	s.mu.Unlock()

	// 追加消息刷新 UpdatedAt，使 c2 最新
	if err := s.AppendMessage(c2.ID, Message{Role: "user", Content: "统计各地区销售额"}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	list := s.List()
	if len(list) != 3 {
		t.Fatalf("List len = %d, want 3", len(list))
	}
	if list[0].ID != c2.ID {
		t.Errorf("List[0] = %q, want %q (most recently updated)", list[0].ID, c2.ID)
	}
	if list[1].ID != c1.ID {
		t.Errorf("List[1] = %q, want %q", list[1].ID, c1.ID)
	}
	if list[2].ID != c3.ID {
		t.Errorf("List[2] = %q, want %q", list[2].ID, c3.ID)
	}

	// 派生字段：预览为首条 user 消息，条数为 1
	if list[0].Preview != "统计各地区销售额" {
		t.Errorf("List[0].Preview = %q, want %q", list[0].Preview, "统计各地区销售额")
	}
	if list[0].MessageCount != 1 {
		t.Errorf("List[0].MessageCount = %d, want 1", list[0].MessageCount)
	}
	// 未追加消息的会话预览为空、条数为 0
	if list[1].MessageCount != 0 || list[1].Preview != "" {
		t.Errorf("List[1].Preview/MessageCount = (%q, %d), want (\"\", 0)", list[1].Preview, list[1].MessageCount)
	}
}

// TestStoreListPreviewTruncate 验证长消息预览被截断到 ≤40 字符
func TestStoreListPreviewTruncate(t *testing.T) {
	s := newTestStore(t)
	c, _ := s.Create()
	long := strings.Repeat("这是一个很长的用户问题用于测试预览截断逻辑", 10)
	if err := s.AppendMessage(c.ID, Message{Role: "user", Content: long}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	preview := s.List()[0].Preview
	if got := len([]rune(preview)); got > maxPreviewRunes+1 { // +1 为省略号
		t.Errorf("preview runes = %d, want <= %d", got, maxPreviewRunes+1)
	}
	if !strings.HasSuffix(preview, "…") {
		t.Errorf("preview %q should end with …", preview)
	}
}

// TestStoreTitleGeneration 验证首条 user 消息自动生成标题（截断 ≤20 字符），
// 非首条 user 消息与 assistant 消息不覆盖标题
func TestStoreTitleGeneration(t *testing.T) {
	s := newTestStore(t)
	c, _ := s.Create()

	// 首条 user 消息生成标题（截断到 20 字符）
	first := strings.Repeat("统计", 30)
	if err := s.AppendMessage(c.ID, Message{Role: "user", Content: first}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	got, _ := s.Get(c.ID)
	if got.Title == defaultConversationTitle {
		t.Error("title should be auto generated from first user message")
	}
	if n := len([]rune(got.Title)); n > maxTitleRunes+1 { // +1 为省略号
		t.Errorf("title runes = %d, want <= %d", n, maxTitleRunes+1)
	}

	// 后续消息不覆盖标题
	if err := s.AppendMessage(c.ID, Message{Role: "user", Content: "换个问题"}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	got2, _ := s.Get(c.ID)
	if got2.Title != got.Title {
		t.Errorf("title changed = %q, want %q", got2.Title, got.Title)
	}
}

// TestStoreAppendAndPersist 验证消息追加后写入磁盘文件，且新 Store 重新加载能恢复
func TestStoreAppendAndPersist(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	c, _ := s.Create()
	if err := s.AppendMessage(c.ID, Message{Role: "user", Content: "hello"}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := s.AppendMessage(c.ID, Message{Role: "assistant", Content: "hi"}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	// 磁盘上应有 <id>.json 且无残留 .tmp 文件
	if _, err := os.Stat(filepath.Join(dir, c.ID+".json")); err != nil {
		t.Fatalf("conversation file should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, c.ID+".json.tmp")); !os.IsNotExist(err) {
		t.Error("temp file should be cleaned up after save")
	}

	// 用新的 Store 重新加载，验证恢复
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore reload: %v", err)
	}
	got, err := s2.Get(c.ID)
	if err != nil {
		t.Fatalf("Get after reload: %v", err)
	}
	if len(got.Messages) != 2 {
		t.Fatalf("reloaded messages = %d, want 2", len(got.Messages))
	}
	if got.Messages[0].Role != "user" || got.Messages[0].Content != "hello" {
		t.Errorf("reloaded messages[0] = (%q, %q)", got.Messages[0].Role, got.Messages[0].Content)
	}
	if got.Messages[1].Role != "assistant" || got.Messages[1].Content != "hi" {
		t.Errorf("reloaded messages[1] = (%q, %q)", got.Messages[1].Role, got.Messages[1].Content)
	}
	// 持久化的消息应带 ID（追加时自动生成）
	if got.Messages[0].ID == "" {
		t.Error("persisted message should have id")
	}
}

// TestStoreReloadSkipsCorrupted 验证损坏的 JSON 文件被跳过且不阻断加载
func TestStoreReloadSkipsCorrupted(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(dir)
	c, _ := s.Create()
	if err := s.AppendMessage(c.ID, Message{Role: "user", Content: "ok"}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	// 写入一个非法 JSON 文件 + 一个非 .json 文件，均不应阻断加载
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{not valid json"), 0o644); err != nil {
		t.Fatalf("write broken file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write txt file: %v", err)
	}

	s2, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore with corrupted file should succeed: %v", err)
	}
	list := s2.List()
	if len(list) != 1 {
		t.Fatalf("list len = %d, want 1 (corrupted skipped)", len(list))
	}
	if list[0].ID != c.ID {
		t.Errorf("recovered conversation = %q, want %q", list[0].ID, c.ID)
	}
}

// TestStoreDelete 验证删除后 Get/Delete 均返回 ErrNotFound，磁盘文件被移除
func TestStoreDelete(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(dir)
	c, _ := s.Create()
	if err := s.AppendMessage(c.ID, Message{Role: "user", Content: "x"}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	if err := s.Delete(c.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after delete = %v, want ErrNotFound", err)
	}
	if err := s.Delete(c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete twice = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(dir, c.ID+".json")); !os.IsNotExist(err) {
		t.Error("conversation file should be removed after delete")
	}
}

// TestStoreAppendNotFound 验证向不存在的会话追加消息返回 ErrNotFound
func TestStoreAppendNotFound(t *testing.T) {
	s := newTestStore(t)
	if err := s.AppendMessage("missing", Message{Role: "user", Content: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AppendMessage(missing) = %v, want ErrNotFound", err)
	}
}
