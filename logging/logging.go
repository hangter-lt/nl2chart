// Package logging 提供按业务类别分流的日志输出。
//
// 日志按类别写入独立文件（文件名带当天日期后缀）：llm 记录与 LLM 的
// 交互、sql 记录 SQL 的生成与执行、session 记录会话内容；同时所有日志
// （含未标记类别的框架日志）汇总写入 all 文件。业务代码通过
// slog.String("category", logging.CategoryXXX) 标记记录所属类别。
//
// 若调用 context 中带会话 ID（见 WithConversationID），每条日志记录会
// 自动附加 conversation_id 属性，便于按会话检索任意类别日志。
package logging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// 日志类别常量，配合记录中的 "category" 属性使用。
const (
	// CategoryLLM 与 LLM 交互的日志（请求消息概况与模型响应）。
	CategoryLLM = "llm"
	// CategorySQL SQL 生成与执行情况的日志。
	CategorySQL = "sql"
	// CategorySession 会话内容日志（用户请求、澄清问答、最终输出）。
	CategorySession = "session"
)

// conversationIDKey 是 context 中存放会话 ID 的键类型，避免与第三方包冲突。
type conversationIDKey struct{}

// WithConversationID 返回带会话 ID 的 context：经该 context 发出的日志
// 会自动附带 conversation_id 属性，便于把所有类别的日志关联到具体会话。
// 设计为从入口（HTTP handler）注入一次，由框架沿调用链自动传播。
func WithConversationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, conversationIDKey{}, id)
}

// conversationIDFromContext 从 context 中提取会话 ID；未注入时返回空串。
func conversationIDFromContext(ctx context.Context) string {
	if id, ok := ctx.Value(conversationIDKey{}).(string); ok {
		return id
	}
	return ""
}

// Options 日志输出的配置项。
type Options struct {
	// Dir 日志输出目录（不存在时自动创建）。
	Dir string
	// Level 日志级别（低于该级别的记录被丢弃）。
	Level slog.Level
}

// Logging 是按类别分流的日志记录器，组合了 *slog.Logger；不再使用时应
// 调用 Close 释放底层日志文件句柄。
type Logging struct {
	*slog.Logger
	files []*os.File
}

// Close 关闭所有日志文件并返回关闭过程中遇到的错误。
func (l *Logging) Close() error {
	var errs []error
	for _, f := range l.files {
		if err := f.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Setup 创建按类别分流的日志记录器：为 llm/sql/session 三个类别各打开
// 一个文件，并打开汇总用的 all 文件；返回的 Logging 可将记录路由到对应
// 文件，也可通过 slog.SetDefault(logs.Logger) 设为全局默认记录器。
func Setup(opts Options) (*Logging, error) {
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("logging: create dir %s: %w", opts.Dir, err)
	}

	suffix := time.Now().Format("2006-01-02")
	open := func(name string) (*os.File, error) {
		path := filepath.Join(opts.Dir, fmt.Sprintf("%s_%s.log", name, suffix))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, fmt.Errorf("logging: open %s: %w", path, err)
		}
		return f, nil
	}

	lg := &Logging{}
	handlers := make([]slog.Handler, 0, 5)
	// 三个类别文件：只有带匹配 category 属性的记录才会写入对应文件。
	for _, def := range []struct{ name, category string }{
		{name: "llm", category: CategoryLLM},
		{name: "sql", category: CategorySQL},
		{name: "session", category: CategorySession},
	} {
		f, err := open(def.name)
		if err != nil {
			_ = lg.Close()
			return nil, err
		}
		lg.files = append(lg.files, f)
		handlers = append(handlers, &categoryHandler{
			category: def.category,
			inner:    newTextHandler(f, opts.Level),
		})
	}

	// 汇总文件：全部记录（含无类别标记的启动/框架日志）都写入 all 文件。
	allFile, err := open("all")
	if err != nil {
		_ = lg.Close()
		return nil, err
	}
	lg.files = append(lg.files, allFile)
	handlers = append(handlers, newTextHandler(allFile, opts.Level))

	// 最外层先由 ctxAttrsHandler 从 context 注入会话 ID，再分发给类别文件。
	lg.Logger = slog.New(&ctxAttrsHandler{inner: &multiHandler{handlers: handlers}})
	return lg, nil
}

// ParseLevel 把字符串形式（debug/info/warn/error）解析为 slog.Level。
func ParseLevel(s string) (slog.Level, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return 0, fmt.Errorf("logging: invalid level %q", s)
	}
	return l, nil
}

// newTextHandler 创建写往指定目标的文本格式 handler。
func newTextHandler(w io.Writer, level slog.Level) slog.Handler {
	return slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})
}

// categoryHandler 是带类别过滤的 handler：只有记录的 category 属性与本
// 类别一致时才把记录交给内部 handler 输出，否则丢弃。
type categoryHandler struct {
	category string
	inner    slog.Handler
}

func (h *categoryHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *categoryHandler) Handle(ctx context.Context, r slog.Record) error {
	if categoryOf(r) != h.category {
		return nil
	}
	return h.inner.Handle(ctx, r)
}

func (h *categoryHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &categoryHandler{category: h.category, inner: h.inner.WithAttrs(attrs)}
}

func (h *categoryHandler) WithGroup(name string) slog.Handler {
	return &categoryHandler{category: h.category, inner: h.inner.WithGroup(name)}
}

// multiHandler 把同一记录分发给多个 handler，实现多目标输出。
type multiHandler struct {
	handlers []slog.Handler
}

func (h *multiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, hh := range h.handlers {
		if hh.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (h *multiHandler) Handle(ctx context.Context, r slog.Record) error {
	for _, hh := range h.handlers {
		if err := hh.Handle(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

func (h *multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	hs := make([]slog.Handler, len(h.handlers))
	for i, hh := range h.handlers {
		hs[i] = hh.WithAttrs(attrs)
	}
	return &multiHandler{handlers: hs}
}

func (h *multiHandler) WithGroup(name string) slog.Handler {
	hs := make([]slog.Handler, len(h.handlers))
	for i, hh := range h.handlers {
		hs[i] = hh.WithGroup(name)
	}
	return &multiHandler{handlers: hs}
}

// ctxAttrsHandler 从调用 context 提取会话 ID，注入到每条日志记录后再
// 交给内部 handler，实现"入口注入一次、全链路日志自动关联会话"。
type ctxAttrsHandler struct {
	inner slog.Handler
}

func (h *ctxAttrsHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *ctxAttrsHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := conversationIDFromContext(ctx); id != "" {
		r.AddAttrs(slog.String("conversation_id", id))
	}
	return h.inner.Handle(ctx, r)
}

func (h *ctxAttrsHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &ctxAttrsHandler{inner: h.inner.WithAttrs(attrs)}
}

func (h *ctxAttrsHandler) WithGroup(name string) slog.Handler {
	return &ctxAttrsHandler{inner: h.inner.WithGroup(name)}
}

// categoryOf 从日志记录中提取顶层的 category 属性值。
func categoryOf(r slog.Record) string {
	cat := ""
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "category" {
			cat, _ = a.Value.Any().(string)
			return false
		}
		return true
	})
	return cat
}
