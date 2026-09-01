package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/cloudwego/eino/schema"

	"nl2chart/guard"
	"nl2chart/logging"
)

// chatRunTimeout 单轮对话执行的最长耗时。客户端断开后计算转入后台执行，
// 该超时兜底防止执行无限挂起。
const chatRunTimeout = 10 * time.Minute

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
func (h *Handler) handleCreate(w http.ResponseWriter, r *http.Request) {
	c, err := h.store.Create()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	logChatSession(r.Context(), "conversation_created", slog.String("conversation_id", c.ID))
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
//   - 先把 user 消息追加到 store，再调用 runner.Run。执行上下文与客户端
//     断开解耦（WithoutCancel + 超时）：计算与持久化不受断开影响，避免
//     中途切换会话导致结果/节点丢失；事件逐个以 data: {json} 写入并 Flush，
//     客户端断开后只停止写 SSE，继续收集消息与步骤；
//   - runner 返回的新增消息逐条持久化（assistant 存 content；tool 存
//     kind/payload 结构化）。
func (h *Handler) handleChat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	var req chatRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	content := guard.Sanitize(req.Content)
	if content == "" {
		writeError(w, http.StatusBadRequest, errors.New("content is required"))
		return
	}
	switch guard.Detect(content) {
	case guard.LevelBlock:
		writeError(w, http.StatusBadRequest, errors.New("检测到可疑的提示词注入内容，请重新描述你的数据分析需求"))
		return
	case guard.LevelAudit:
		slog.WarnContext(r.Context(), "handler: suspicious input",
			"conversation_id", id,
			"content", content)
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
	// 客户端断开（切换会话/关闭页面）会取消 r.Context()，若直接用于驱动
	// runner，计算与事件产出会随之中断，导致该轮结果与节点缺失。这里与
	// 请求取消解耦：无取消 + 整体超时，保证断开后计算照常完成、持久化完整。
	detached := context.WithoutCancel(ctx)
	// 把会话 ID 注入执行上下文：agent/pipeline/数据源等链条上的全部日志
	// 自动附带 conversation_id，支持跨类别按会话检索。
	detached = logging.WithConversationID(detached, id)
	detachedCtx, detachedCancel := context.WithTimeout(detached, chatRunTimeout)
	defer detachedCancel()

	// 收集本轮处理过程步骤（SSE progress 事件），随后挂到最后一条 assistant 消息上持久化
	var steps []ProgressStep
	disconnected := false
	newMessages, runErr := h.runner.Run(detachedCtx, history, content, func(ev ChatEvent) error {
		if ev.Type == EventProgress {
			steps = append(steps, ProgressStep{
				Node:       ev.Node,
				Phase:      ev.Phase,
				DurationMS: ev.DurationMS,
				Summary:    ev.Summary,
			})
		}
		if disconnected {
			// 客户端已断开：事件只做收集（steps/消息），不再写 SSE，
			// 保证后续节点与结果仍能产出并被持久化。
			return nil
		}
		if err := writeSSE(w, ev); err != nil {
			// 写错误（客户端断开等）：标记已断开，但不中止 runner，
			// 让本轮计算继续跑完并完整落盘。
			disconnected = true
			return nil
		}
		flusher.Flush()
		return nil
	})

	// runner 产出的消息逐条持久化（即使中途出错也保存已产出的部分）；
	// 本轮处理步骤挂到最后一条 assistant 消息上，供切换会话后回显。
	// 持久化前压缩为每节点一条最终记录（去掉 start 瞬态）：start+end 两条
	// 会让回显出现“进行中 + 已完成”重复行；中断残留的只有 start 的节点丢弃。
	steps = filterDanglingSteps(steps)
	lastAssistant := -1
	for i, m := range newMessages {
		if m.Role == schema.Assistant {
			lastAssistant = i
		}
	}
	for i, m := range newMessages {
		msg := messageFromSchema(detachedCtx, m)
		if i == lastAssistant && len(steps) > 0 {
			msg.Steps = steps
		}
		if err := h.store.AppendMessage(id, msg); err != nil {
			slog.ErrorContext(detachedCtx, "handler: persist chat message", "conversation_id", id, "error", err)
		}
	}
	logChatSession(detachedCtx, "chat_finished",
		slog.String("conversation_id", id),
		slog.Int("message_count", len(newMessages)))

	if runErr != nil {
		// error 事件已回调（或回调失败即客户端断开）；流已结束，无需再写响应
		slog.DebugContext(detachedCtx, "handler: chat run finished with error", "conversation_id", id, "error", runErr)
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

// filterDanglingSteps 压缩步骤事件序列为每个节点一条最终记录：
// 只保留 end/error 阶段（携带耗时与摘要），start 是流式期间的“进行中”瞬态，
// 历史回显无需保留，否则每个节点会出现“进行中 + 已完成”重复行；
// 只有 start 没有收尾（中断轮次）的节点一并丢弃。
func filterDanglingSteps(steps []ProgressStep) []ProgressStep {
	if len(steps) == 0 {
		return steps
	}
	out := make([]ProgressStep, 0, len(steps)/2+1)
	for _, s := range steps {
		if s.Phase != "start" {
			out = append(out, s)
		}
	}
	return out
}
