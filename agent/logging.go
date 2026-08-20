package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"nl2chart/logging"
)

// maxLogLength 是工具参数/输出写入日志时的最大字符数，超出部分截断。
const maxLogLength = 2000

// logLLM 记录 agent 层与对话模型的交互日志（写入 llm 类别文件）。
// attrs 追加在公共字段之后，公共字段包含类别、层级与阶段。
// ctx 携带会话 ID 时日志自动附带 conversation_id。
func logLLM(ctx context.Context, phase string, attrs ...any) {
	base := []any{
		slog.String("category", logging.CategoryLLM),
		slog.String("layer", "agent"),
		slog.String("phase", phase),
	}
	slog.Log(ctx, slog.LevelInfo, "agent llm interaction", append(base, attrs...)...)
}

// logSession 记录 agent 层会话内容日志（写入 session 类别文件），
// 阶段包括工具调用开始/结束/出错与会话最终输出。
// ctx 携带会话 ID 时日志自动附带 conversation_id。
func logSession(ctx context.Context, phase string, level slog.Level, attrs ...any) {
	base := []any{
		slog.String("category", logging.CategorySession),
		slog.String("layer", "agent"),
		slog.String("phase", phase),
	}
	slog.Log(ctx, level, "agent session", append(base, attrs...)...)
}

// agentLogHandler 通过 adk.ChatModelAgentMiddleware 接入 ChatModelAgent 运行
// 生命周期：在模型调用前后记录 LLM 请求/响应（llm 类别），在工具调用前后与
// 会话结束时记录工具参数/输出与最终回答（session 类别）。
type agentLogHandler struct {
	*adk.BaseChatModelAgentMiddleware
}

// newAgentLogHandler 创建 agent 层日志处理器。
func newAgentLogHandler() *agentLogHandler {
	return &agentLogHandler{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}}
}

// BeforeModelRewriteState 在每次对话模型调用前记录待发送的完整消息列表。
func (h *agentLogHandler) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	logLLM(ctx, "request",
		slog.Int("message_count", len(state.Messages)),
		slog.String("messages", messagesJSON(state.Messages)),
	)
	return ctx, state, nil
}

// AfterModelRewriteState 在每次对话模型调用后记录模型响应内容与工具调用声明。
func (h *agentLogHandler) AfterModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if len(state.Messages) == 0 {
		return ctx, state, nil
	}
	last := state.Messages[len(state.Messages)-1]
	logLLM(ctx, "response",
		slog.String("content", last.Content),
		slog.String("tool_calls", toolCallsJSON(last.ToolCalls)),
	)
	return ctx, state, nil
}

// WrapInvokableToolCall 包裹工具同步调用：记录调用参数、耗时与返回结果；
// 工具执行出错时以 error 级别记录错误信息。
func (h *agentLogHandler) WrapInvokableToolCall(ctx context.Context, endpoint adk.InvokableToolCallEndpoint, tCtx *adk.ToolContext) (adk.InvokableToolCallEndpoint, error) {
	return func(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
		logSession(ctx, "tool_start", slog.LevelInfo,
			slog.String("tool", tCtx.Name),
			slog.String("call_id", tCtx.CallID),
			slog.String("arguments", truncate(argumentsInJSON, maxLogLength)),
		)
		started := time.Now()
		out, err := endpoint(ctx, argumentsInJSON, opts...)
		if err != nil {
			logSession(ctx, "tool_error", slog.LevelError,
				slog.String("tool", tCtx.Name),
				slog.String("call_id", tCtx.CallID),
				slog.Int64("duration_ms", time.Since(started).Milliseconds()),
				slog.String("error", err.Error()),
			)
			return out, err
		}
		logSession(ctx, "tool_end", slog.LevelInfo,
			slog.String("tool", tCtx.Name),
			slog.String("call_id", tCtx.CallID),
			slog.Int64("duration_ms", time.Since(started).Milliseconds()),
			slog.String("output", truncate(out, maxLogLength)),
		)
		return out, nil
	}, nil
}

// AfterAgent 在会话成功结束时记录最终的助手回答文本。
func (h *agentLogHandler) AfterAgent(ctx context.Context, state *adk.ChatModelAgentState) (context.Context, error) {
	if len(state.Messages) == 0 {
		return ctx, nil
	}
	last := state.Messages[len(state.Messages)-1]
	logSession(ctx, "output", slog.LevelInfo, slog.String("content", last.Content))
	return ctx, nil
}

// messagesJSON 把待发送的消息列表序列化为 JSON 数组（role + content，工具
// 调用消息附 tool_calls 字段），供 llm 类日志完整记录一次 agent 模型交互的输入内容。
func messagesJSON(msgs []*schema.Message) string {
	type toolCall struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	type item struct {
		Role      string     `json:"role"`
		Content   string     `json:"content"`
		ToolCalls []toolCall `json:"tool_calls,omitempty"`
	}
	out := make([]item, 0, len(msgs))
	for _, m := range msgs {
		it := item{Role: string(m.Role), Content: m.Content}
		if len(m.ToolCalls) > 0 {
			it.ToolCalls = make([]toolCall, 0, len(m.ToolCalls))
			for _, c := range m.ToolCalls {
				it.ToolCalls = append(it.ToolCalls, toolCall{ID: c.ID, Name: c.Function.Name, Arguments: c.Function.Arguments})
			}
		}
		out = append(out, it)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return fmt.Sprintf("(failed to marshal messages: %v)", err)
	}
	return string(b)
}

// toolCallsJSON 把模型声明的工具调用列表序列化为 JSON 数组
// （工具名 + 参数），供 llm 类日志记录模型选择调用的工具。
func toolCallsJSON(calls []schema.ToolCall) string {
	type item struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	out := make([]item, 0, len(calls))
	for _, c := range calls {
		out = append(out, item{ID: c.ID, Name: c.Function.Name, Arguments: c.Function.Arguments})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return fmt.Sprintf("(failed to marshal tool calls: %v)", err)
	}
	return string(b)
}

// truncate 把长文本截断到 maxLen 字符，超出部分以 … 结尾。
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "…"
}
