package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"nl2chart/logging"
	"nl2chart/pipeline"
)

// ChatEvent 描述一轮执行中下发给前端的单个事件。
type ChatEvent struct {
	// Type 事件类型："text"（助手文本增量）/ "result"（工具结果）/
	// "progress"（pipeline 节点过程）/ "done"（本轮结束）/ "error"（执行出错）。
	Type string `json:"type"`
	// Content text 事件的增量内容。
	Content string `json:"content"`
	// Kind result 事件的类型：option/table/raw/clarification。
	Kind string `json:"kind,omitempty"`
	// Option ECharts 图表配置（kind=option 时非空）。
	Option any `json:"option,omitempty"`
	// Table 结构化表格数据（kind=table 时非空）。
	Table any `json:"table,omitempty"`
	// Raw 直接结果（kind=raw 时非空）。
	Raw any `json:"raw,omitempty"`
	// Questions 澄清问题列表（kind=clarification 时非空）。
	Questions []string `json:"questions,omitempty"`
	// Error error 事件的错误描述。
	Error string `json:"error,omitempty"`
	// Node / Phase / DurationMS / Summary 仅在 progress 事件中携带（平铺契约）。
	Node       string `json:"node,omitempty"`
	Phase      string `json:"phase,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Summary    any    `json:"summary,omitempty"`
}

// Runner 执行一轮对话并把事件按序回调给 onEvent。
type Runner interface {
	// Run 把 userContent 追加为 user 消息并与 history 一起交给 agent 执行；
	// 事件按序回调 onEvent；返回的 []*schema.Message 是本轮新增的
	// assistant/tool 消息（不含 user 消息），由调用方负责追加持久化。
	Run(ctx context.Context, history []*schema.Message, userContent string, onEvent func(ChatEvent) error) ([]*schema.Message, error)
}

// AgentRunner 是基于 Eino ADK Runner 的 Runner 实现。
type AgentRunner struct {
	runner *adk.Runner
}

// NewAgentRunner 用 ChatModelAgent 构建 AgentRunner。
func NewAgentRunner(ag *adk.ChatModelAgent) *AgentRunner {
	return &AgentRunner{
		runner: adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag}),
	}
}

// Run 执行 agent 一轮：遍历 ADK 事件，把助手文本增量与工具结果按序
// 回调 onEvent，收集本轮新增的 assistant/tool 消息返回。
//   - Role==assistant 且 Content 非空：做文本增量差分（同一助手消息只回调
//     新增片段），并把完整消息收集到输出 history；
//   - Role==tool：解析 Content 为 pipeline.PipelineOutput，Kind 合法时回调
//     result 事件；消息保留原始 JSON Content 收集到输出 history；
//   - 事件/执行出错：回调 error 事件并终止；
//   - 正常结束后回调一次 done 事件。
func (r *AgentRunner) Run(ctx context.Context, history []*schema.Message, userContent string, onEvent func(ChatEvent) error) ([]*schema.Message, error) {
	// 工具执行 goroutine 中的回调 handler 与主事件循环都会调用 onEvent，
	// 用互斥锁串行化，保证写 SSE 的事件顺序一致。
	var mu sync.Mutex
	emit := func(ev ChatEvent) error {
		mu.Lock()
		defer mu.Unlock()
		return onEvent(ev)
	}

	// 注入 ProgressSink，把 pipeline 节点过程事件实时转发为 progress 事件。
	ctx = pipeline.WithProgressSink(ctx, &progressSink{emit: func(ev pipeline.ProgressEvent) {
		_ = emit(ChatEvent{Type: EventProgress, Node: ev.Node, Phase: ev.Phase, DurationMS: ev.DurationMS, Summary: ev.Summary})
	}})

	messages := make([]*schema.Message, 0, len(history)+1)
	messages = append(messages, history...)
	messages = append(messages, schema.UserMessage(userContent))

	var newMessages []*schema.Message
	// 同一次 Run 内对同一助手消息记录已发送的文本，只回调新增片段
	sentText := make(map[*schema.Message]string)

	iter := r.runner.Run(ctx, messages)
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			if err := emit(ChatEvent{Type: EventError, Error: ev.Err.Error()}); err != nil {
				return newMessages, err
			}
			return newMessages, fmt.Errorf("agent run: %w", ev.Err)
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil || ev.Output.MessageOutput.Message == nil {
			continue
		}
		msg := ev.Output.MessageOutput.Message

		switch ev.Output.MessageOutput.Role {
		case schema.Assistant:
			if msg.Content == "" {
				// 工具调用声明消息：内容为空但携带 tool_calls，不产生文本事件，
				// 但必须收集进输出 history，否则下一轮还原时 tool 消息前缺少
				// 对应的 assistant tool_calls 声明（OpenAI 兼容 API 返回 400）。
				if len(msg.ToolCalls) > 0 {
					newMessages = append(newMessages, msg)
				}
				continue
			}
			prev := sentText[msg]
			if len(msg.Content) <= len(prev) {
				continue
			}
			inc := diffText(prev, msg.Content)
			sentText[msg] = msg.Content
			newMessages = append(newMessages, msg)
			if err := emit(ChatEvent{Type: EventText, Content: inc}); err != nil {
				return newMessages, err
			}
		case schema.Tool:
			// 先收集再回调：即使事件写失败（客户端断开/切换会话），
			// 工具结果也已在 newMessages 中，持久化时不丢失；
			// 同时保留原始 JSON Content，供下一轮工具上下文使用。
			newMessages = append(newMessages, msg)
			if err := emitResult(ctx, msg, emit); err != nil {
				return newMessages, err
			}
		}
	}

	if err := emit(ChatEvent{Type: EventDone}); err != nil {
		return newMessages, err
	}
	return newMessages, nil
}

// progressSink 将 pipeline 节点过程事件转发为 SSE progress 事件。
type progressSink struct {
	emit func(ev pipeline.ProgressEvent)
}

func (s *progressSink) Emit(ev pipeline.ProgressEvent) { s.emit(ev) }

// diffText 返回 full 相对 prev 的新增片段：同一次 Run 内同一助手消息只回调
// 内容的新增部分，保证前端追加不重复。prev 必须是 full 的前缀。
func diffText(prev, full string) string {
	if len(full) <= len(prev) {
		return ""
	}
	return full[len(prev):]
}

// emitResult 解析工具消息内容并回调 result 事件：Kind 合法
// （option/table/raw/clarification）时才回调；解析失败或 Kind 非法时仅记录
// warn 日志（消息本身仍会被收集进输出 history）。ctx 用于日志关联会话。
func emitResult(ctx context.Context, msg *schema.Message, onEvent func(ChatEvent) error) error {
	var out pipeline.PipelineOutput
	if err := json.Unmarshal([]byte(msg.Content), &out); err != nil {
		slog.WarnContext(ctx, "chat: parse tool output failed", "error", err)
		return nil
	}

	ev := ChatEvent{Type: EventResult, Kind: string(out.Kind)}
	switch out.Kind {
	case pipeline.OutputOption:
		ev.Option = out.Option
	case pipeline.OutputTable:
		ev.Table = out.Table
	case pipeline.OutputRaw:
		ev.Raw = out.Raw
	case pipeline.OutputClarification:
		ev.Questions = out.Questions
	default:
		slog.WarnContext(ctx, "chat: unknown tool output kind", "kind", out.Kind)
		return nil
	}
	return onEvent(ev)
}

// messageFromSchema 把 ADK 事件消息转换为持久化形态：
//   - assistant：Kind 留空，Content 为自然语言文本；保留 ToolCalls（发起
//     工具调用的声明，下一轮还原 assistant 消息时必需）；
//   - tool：解析 Content 为 PipelineOutput，存 Kind 与结构化 Payload；
//     保留 ToolCallID（OpenAI 兼容 API 要求 tool 消息携带）；
//     解析失败时按 role=tool、content 原文存储。
//
// ctx 用于告警日志关联会话。
func messageFromSchema(ctx context.Context, m *schema.Message) Message {
	switch m.Role {
	case schema.Assistant:
		return Message{Role: "assistant", Content: m.Content, ToolCalls: m.ToolCalls}
	case schema.Tool:
		msg := Message{Role: "tool", Content: m.Content, ToolCallID: m.ToolCallID}
		var out pipeline.PipelineOutput
		if err := json.Unmarshal([]byte(m.Content), &out); err != nil {
			slog.WarnContext(ctx, "chat: persist tool message without kind (parse failed)", "error", err)
			return msg
		}
		msg.Kind = string(out.Kind)
		switch out.Kind {
		case pipeline.OutputOption:
			msg.Payload = out.Option
		case pipeline.OutputTable:
			msg.Payload = out.Table
		case pipeline.OutputRaw:
			msg.Payload = out.Raw
		case pipeline.OutputClarification:
			msg.Payload = out.Questions
		}
		return msg
	default:
		// 理论不会出现（ADK 仅产出 assistant/tool），兜底按原始角色存储
		return Message{Role: string(m.Role), Content: m.Content}
	}
}

// schemaMessagesFromHistory 把已持久化的消息还原为 ADK 输入消息列表，
// 供下一轮对话携带完整上下文执行。assistant 消息恢复 ToolCalls、tool 消息
// 恢复 ToolCallID，保证 OpenAI 兼容 API 的 tool 消息结构完整。
func schemaMessagesFromHistory(msgs []Message) []*schema.Message {
	out := make([]*schema.Message, 0, len(msgs))
	for _, m := range msgs {
		msg := &schema.Message{
			Role:       schema.RoleType(m.Role),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
		}
		if len(m.ToolCalls) > 0 {
			msg.ToolCalls = m.ToolCalls
		}
		out = append(out, msg)
	}
	return out
}

// logChatSession 记录 server 层会话内容日志（写入 session 类别文件）。
// ctx 携带会话 ID 时日志自动附带 conversation_id。
func logChatSession(ctx context.Context, phase string, attrs ...any) {
	slog.Log(ctx, slog.LevelInfo, "server chat",
		append([]any{slog.String("category", logging.CategorySession), slog.String("phase", phase)}, attrs...)...)
}

// 保证编译期约束：*AgentRunner 实现 Runner 接口。
var _ Runner = (*AgentRunner)(nil)

// 以下常量供测试与外部识别事件类型，避免魔法字符串散落。
const (
	// EventText 助手文本增量事件。
	EventText = "text"
	// EventResult 工具结果事件。
	EventResult = "result"
	// EventProgress pipeline 节点过程事件。
	EventProgress = "progress"
	// EventDone 本轮结束事件。
	EventDone = "done"
	// EventError 执行出错事件。
	EventError = "error"
)
