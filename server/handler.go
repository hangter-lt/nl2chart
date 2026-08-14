package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// writeJSON 以 JSON 形式写入响应；序列化失败时兜底写 500。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("handler: encode json response", "error", err)
	}
}

// writeError 以统一的 JSON 错误形态 {"error": "..."} 写响应。
func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// withRecover 包装 handler：捕获 panic 并统一返回 500 JSON 错误，避免服务崩溃。
func withRecover(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("handler: panic recovered", "path", r.URL.Path, "panic", rec)
				writeError(w, http.StatusInternalServerError, errors.New("internal server error"))
			}
		}()
		next(w, r)
	}
}

// chatRequest chat SSE 接口的请求体。
type chatRequest struct {
	Content string `json:"content"`
}

// conversationSummary REST 接口返回的会话形态（不含消息列表）。
type conversationSummary struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	Preview      string    `json:"preview,omitempty"`
	MessageCount int       `json:"message_count,omitempty"`
}

// summaryOf 由会话生成 REST 响应形态。
func summaryOf(c *Conversation) conversationSummary {
	return conversationSummary{
		ID:           c.ID,
		Title:        c.Title,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
		Preview:      c.Preview,
		MessageCount: c.MessageCount,
	}
}

// Handler 组合会话 REST 接口与 chat SSE 接口，底层依赖 Store 与 Runner。
type Handler struct {
	store  *Store
	runner Runner
}

// NewHandler 注册全部 API 路由（Go 1.22+ 方法路由）并返回 http.Handler。
// 静态资源托管与 SPA fallback 由服务入口（cmd/server）按配置决定是否挂载。
func NewHandler(store *Store, runner Runner) http.Handler {
	h := &Handler{store: store, runner: runner}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/conversations", withRecover(h.handleCreate))
	mux.HandleFunc("GET /api/conversations", withRecover(h.handleList))
	mux.HandleFunc("GET /api/conversations/{id}/messages", withRecover(h.handleGetMessages))
	mux.HandleFunc("DELETE /api/conversations/{id}", withRecover(h.handleDelete))
	mux.HandleFunc("POST /api/conversations/{id}/chat", withRecover(h.handleChat))
	return mux
}

// handleCreate POST /api/conversations → 201 新建会话。
func (h *Handler) handleCreate(w http.ResponseWriter, _ *http.Request) {
	c, err := h.store.Create()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	logChatSession("conversation_created", slog.String("conversation_id", c.ID))
	writeJSON(w, http.StatusCreated, summaryOf(c))
}

// handleList GET /api/conversations → 200 会话列表（按 UpdatedAt 倒序）。
func (h *Handler) handleList(w http.ResponseWriter, _ *http.Request) {
	list := h.store.List()
	out := make([]conversationSummary, 0, len(list))
	for _, c := range list {
		out = append(out, summaryOf(c))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGetMessages GET /api/conversations/{id}/messages → 200 消息列表；404 会话不存在。
func (h *Handler) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	c, err := h.store.Get(r.PathValue("id"))
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	msgs := c.Messages
	if msgs == nil {
		msgs = make([]Message, 0)
	}
	writeJSON(w, http.StatusOK, msgs)
}

// handleDelete DELETE /api/conversations/{id} → 204；404 会话不存在。
func (h *Handler) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Delete(r.PathValue("id")); err != nil {
		h.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleChat POST /api/conversations/{id}/chat：以 SSE 流式执行一轮对话。
//   - body {"content":"..."}，content 为空 → 400；
//   - 会话不存在 → 404（尚未进入 SSE 流，返回普通 JSON 错误）；
//   - 先把 user 消息追加到 store，再调用 runner.Run（传入请求上下文，客户端
//     断开即取消执行）；事件逐个以 data: {json} 写入并 Flush；
//   - runner 返回的新增消息逐条持久化（assistant 存 content；tool 存
//     kind/payload 结构化）；写响应出错（客户端断开）即中止。
func (h *Handler) handleChat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	var req chatRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		writeError(w, http.StatusBadRequest, errors.New("content is required"))
		return
	}

	// 会话不存在：尚未进入 SSE 流，返回普通 JSON 错误
	c, err := h.store.Get(id)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	// 历史消息还原为 ADK 输入（不含本轮 user 消息，由 Runner.Run 追加）
	history := schemaMessagesFromHistory(c.Messages)

	// 调用 runner 前先把 user 消息写入会话存储
	if err := h.store.AppendMessage(id, Message{Role: "user", Content: content}); err != nil {
		h.writeStoreError(w, err)
		return
	}

	setSSEHeaders(w)
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}

	ctx := r.Context()
	newMessages, runErr := h.runner.Run(ctx, history, content, func(ev ChatEvent) error {
		if err := writeSSE(w, ev); err != nil {
			return err // 客户端断开等写错误：中止事件流
		}
		flusher.Flush()
		return nil
	})

	// runner 产出的消息逐条持久化（即使中途出错也保存已产出的部分）
	for _, m := range newMessages {
		if err := h.store.AppendMessage(id, messageFromSchema(m)); err != nil {
			slog.Error("handler: persist chat message", "conversation_id", id, "error", err)
		}
	}
	logChatSession("chat_finished",
		slog.String("conversation_id", id),
		slog.Int("message_count", len(newMessages)))

	if runErr != nil {
		// error 事件已回调（或回调失败即客户端断开）；流已结束，无需再写响应
		slog.Debug("handler: chat run finished with error", "conversation_id", id, "error", runErr)
	}
}

// writeStoreError 把 store 错误映射为 HTTP 响应：ErrNotFound → 404，其余 500。
func (h *Handler) writeStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeError(w, http.StatusInternalServerError, err)
}
