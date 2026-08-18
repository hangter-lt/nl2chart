// Package server 实现 Web 后端 HTTP API 服务：会话 JSON 文件持久化、
// Chat Runner 事件流与 REST/SSE 接口。
package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"
)

// 会话默认标题与会话/消息/标题文本的长度上限。
const (
	// defaultConversationTitle 新会话的默认标题。
	defaultConversationTitle = "新会话"
	// maxTitleRunes 由首条 user 消息生成的标题最大字符数。
	maxTitleRunes = 20
	// maxPreviewRunes 会话列表预览的最大字符数。
	maxPreviewRunes = 40
)

// ErrNotFound 会话不存在时返回的哨兵错误。
var ErrNotFound = errors.New("conversation not found")

// ProgressStep 一轮对话的处理过程步骤（对应 SSE progress 事件），
// 持久化在最后一条 assistant 消息上，供历史回显展示。
type ProgressStep struct {
	// Node 节点名（clarify/nl2sql/execute/option_gen 等）。
	Node string `json:"node"`
	// Phase 阶段：start / end / error。
	Phase string `json:"phase"`
	// DurationMS 节点耗时（毫秒）；start 阶段为 0。
	DurationMS int64 `json:"duration_ms"`
	// Summary end 阶段的中间产物摘要；error 阶段为错误信息。
	Summary any `json:"summary,omitempty"`
}

// Message 是会话中单条消息的持久化形态。
type Message struct {
	// ID 消息唯一标识。
	ID string `json:"id"`
	// Role 消息角色：user / assistant / tool。
	Role string `json:"role"`
	// Content 消息文本内容；tool 消息为 PipelineOutput 的原始 JSON。
	Content string `json:"content"`
	// Kind 工具结果事件的类型（option/table/raw/clarification），仅 tool 消息有值。
	Kind string `json:"kind,omitempty"`
	// Payload 结构化内容（与前端 SSE result 事件共用契约），仅 tool 消息有值。
	Payload any `json:"payload,omitempty"`
	// ToolCallID 工具调用 ID（OpenAI 兼容 API 要求 tool 消息携带），仅 tool 消息有值。
	ToolCallID string `json:"tool_call_id,omitempty"`
	// ToolCalls 助手消息发起工具调用的声明（用于下一轮还原 assistant 的 tool_calls），仅 assistant 消息有值。
	ToolCalls []schema.ToolCall `json:"tool_calls,omitempty"`
	// Steps 本轮处理过程步骤（仅最后一条 assistant 消息有值），用于切换会话后回显。
	Steps []ProgressStep `json:"steps,omitempty"`
}

// Conversation 是持久化的会话：元信息 + 消息列表。
type Conversation struct {
	// ID 会话唯一标识。
	ID string `json:"id"`
	// Title 会话标题，缺省为"新会话"，追加首条 user 消息后自动生成。
	Title string `json:"title"`
	// CreatedAt 会话创建时间。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 会话最近更新时间（消息追加/删除时刷新）。
	UpdatedAt time.Time `json:"updated_at"`
	// Messages 会话消息列表，按追加顺序排列。
	Messages []Message `json:"messages"`
	// Preview 会话列表展示用预览：首条 user 消息截断到 ≤40 字符。派生字段，
	// 仅 List 时计算，不写入磁盘。
	Preview string `json:"preview,omitempty"`
	// MessageCount 消息条数。派生字段，仅 List 时计算，不写入磁盘。
	MessageCount int `json:"message_count,omitempty"`
}

// Store 是会话的 JSON 文件持久化存储：内存 map 缓存 + 每次写操作后
// 以"临时文件写 + os.Rename 原子替换"的方式落盘到 <dataDir>/<id>.json。
type Store struct {
	dir   string
	mu    sync.RWMutex
	items map[string]*Conversation
}

// NewStore 创建会话存储：确保数据目录存在，并扫描目录下全部 *.json 文件
// 恢复到内存 map。损坏或无法读取的文件跳过并以 warn 记录，不影响启动。
func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("store: create data dir %s: %w", dataDir, err)
	}

	s := &Store{dir: dataDir, items: make(map[string]*Conversation)}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return nil, fmt.Errorf("store: scan data dir %s: %w", dataDir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		data, err := os.ReadFile(filepath.Join(dataDir, e.Name()))
		if err != nil {
			slog.Warn("store: skip conversation file", "id", id, "error", err)
			continue
		}
		var c Conversation
		if err := json.Unmarshal(data, &c); err != nil {
			slog.Warn("store: skip corrupted conversation file", "id", id, "error", err)
			continue
		}
		if c.ID == "" {
			c.ID = id
		}
		if c.Title == "" {
			c.Title = defaultConversationTitle
		}
		s.items[id] = &c
	}
	slog.Info("store: conversations loaded", "dir", dataDir, "count", len(s.items))
	return s, nil
}

// Create 新建一个会话（标题为默认"新会话"）并立即落盘。
func (s *Store) Create() (*Conversation, error) {
	now := time.Now()
	c := &Conversation{
		ID:        newID(),
		Title:     defaultConversationTitle,
		CreatedAt: now,
		UpdatedAt: now,
		Messages:  make([]Message, 0),
	}

	s.mu.Lock()
	if _, ok := s.items[c.ID]; ok {
		s.mu.Unlock()
		return nil, fmt.Errorf("store: duplicated conversation id %s", c.ID)
	}
	s.items[c.ID] = c
	s.mu.Unlock()

	if err := s.save(c); err != nil {
		s.mu.Lock()
		delete(s.items, c.ID)
		s.mu.Unlock()
		return nil, err
	}
	return c, nil
}

// List 返回全部会话的副本，按 UpdatedAt 倒序排列；每条附带派生字段
// Preview（首条 user 消息截断 ≤40 字符）与 MessageCount。
func (s *Store) List() []*Conversation {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*Conversation, 0, len(s.items))
	for _, c := range s.items {
		cp := *c
		cp.Messages = append([]Message(nil), c.Messages...)
		cp.Preview = previewOf(c)
		cp.MessageCount = len(c.Messages)
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// Get 返回指定会话的副本；不存在时返回 ErrNotFound。
func (s *Store) Get(id string) (*Conversation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	c, ok := s.items[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *c
	cp.Messages = append([]Message(nil), c.Messages...)
	return &cp, nil
}

// Delete 删除指定会话：内存移除并删除磁盘文件；不存在时返回 ErrNotFound。
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	if _, ok := s.items[id]; !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	delete(s.items, id)
	s.mu.Unlock()

	// 文件可能因异常缺失：此时忽略 IsNotExist，其余错误上报。
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("store: remove conversation file: %w", err)
	}
	return nil
}

// AppendMessage 向指定会话追加一条消息并刷新 UpdatedAt；标题为默认值时，
// 若这是会话首条 user 消息，自动以该消息内容生成标题（截断 ≤20 字符）。
// 追加后立即全量落盘。不存在时返回 ErrNotFound。
func (s *Store) AppendMessage(id string, msg Message) error {
	s.mu.Lock()
	c, ok := s.items[id]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	if msg.ID == "" {
		msg.ID = newID()
	}
	if c.Title == defaultConversationTitle && msg.Role == "user" && !hasUserMessage(c) {
		c.Title = truncateRunes(msg.Content, maxTitleRunes)
	}
	c.Messages = append(c.Messages, msg)
	c.UpdatedAt = time.Now()
	s.mu.Unlock()

	return s.save(c)
}

// save 把单个会话全量序列化并以原子方式写入 <dir>/<id>.json：
// 先写临时文件 <id>.json.tmp，成功后 os.Rename 替换，避免写一半的
// 半成品文件被加载逻辑读到。JSON 使用 MarshalIndent 便于人工审计。
func (s *Store) save(c *Conversation) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("store: marshal conversation %s: %w", c.ID, err)
	}
	path := filepath.Join(s.dir, c.ID+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("store: write temp file for conversation %s: %w", c.ID, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp) // 尽力清理临时文件，不影响主错误返回
		return fmt.Errorf("store: rename temp file for conversation %s: %w", c.ID, err)
	}
	return nil
}

// hasUserMessage 判断会话是否已存在 user 消息（用于首条 user 消息的标题生成）。
func hasUserMessage(c *Conversation) bool {
	for _, m := range c.Messages {
		if m.Role == "user" {
			return true
		}
	}
	return false
}

// previewOf 计算会话预览：首条 user 消息的内容截断到 ≤40 字符。
func previewOf(c *Conversation) string {
	for _, m := range c.Messages {
		if m.Role == "user" {
			return truncateRunes(m.Content, maxPreviewRunes)
		}
	}
	return ""
}

// newID 生成会话/消息 ID：8 字节 crypto/rand 随机数编码为 16 位十六进制串。
// crypto/rand 理论上不可用时退化为纳秒时间戳，保证调用不失败。
func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("c%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// truncateRunes 按字符（而非字节）截断字符串到 maxLen 字符，超出以 … 结尾，
// 保证中文等多字节字符不被截断破坏。
func truncateRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "…"
}
