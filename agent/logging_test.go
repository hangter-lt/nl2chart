package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// captureLogs 把全局默认记录器替换为写入内存缓冲区的 logger，
// 测试结束后恢复原记录器，返回缓冲区供断言。
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	old := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// TestAgentLogHandlerModelInteraction 验证模型调用前后分别记录
// llm 类别的 request 与 response 日志。
func TestAgentLogHandlerModelInteraction(t *testing.T) {
	buf := captureLogs(t)
	h := newAgentLogHandler()

	state := &adk.ChatModelAgentState{
		Messages: []*schema.Message{
			schema.SystemMessage("你是 NL2Chart 数据分析助手"),
			schema.UserMessage("统计华东区销售额"),
		},
	}
	ctx := context.Background()

	ctx, state, err := h.BeforeModelRewriteState(ctx, state, nil)
	if err != nil {
		t.Fatalf("BeforeModelRewriteState: %v", err)
	}

	state.Messages = append(state.Messages, schema.AssistantMessage("已为你生成华东区销售额统计图表", nil))
	if _, _, err := h.AfterModelRewriteState(ctx, state, nil); err != nil {
		t.Fatalf("AfterModelRewriteState: %v", err)
	}

	log := buf.String()
	for _, sub := range []string{
		"agent llm interaction", "category=llm", "layer=agent", "phase=request",
		"统计华东区销售额", "phase=response", "已为你生成华东区销售额统计图表",
	} {
		if !strings.Contains(log, sub) {
			t.Errorf("log should contain %q, got:\n%s", sub, log)
		}
	}
}

// TestAgentLogHandlerModelResponseToolCalls 验证模型响应声明工具调用时，
// response 日志包含工具调用列表。
func TestAgentLogHandlerModelResponseToolCalls(t *testing.T) {
	buf := captureLogs(t)
	h := newAgentLogHandler()

	state := &adk.ChatModelAgentState{Messages: []*schema.Message{schema.UserMessage("统计华东区销售额")}}
	ctx := context.Background()
	state.Messages = append(state.Messages, &schema.Message{
		Role: schema.Assistant,
		ToolCalls: []schema.ToolCall{{
			ID:   "call_nl2chart",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "nl2chart",
				Arguments: `{"nl":"统计华东区销售额"}`,
			},
		}},
	})
	if _, _, err := h.AfterModelRewriteState(ctx, state, nil); err != nil {
		t.Fatalf("AfterModelRewriteState: %v", err)
	}

	log := buf.String()
	for _, sub := range []string{"phase=response", "tool_calls=", "nl2chart", "统计华东区销售额"} {
		if !strings.Contains(log, sub) {
			t.Errorf("log should contain %q, got:\n%s", sub, log)
		}
	}
}

// TestMessagesJSONIncludesToolCalls 验证请求日志中带工具调用的助手消息会附上
// tool_calls 字段，不再显示为仅含空 content 的消息。
func TestMessagesJSONIncludesToolCalls(t *testing.T) {
	msgs := []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_nl2chart",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"clarification"}`},
	}
	got := messagesJSON(msgs)

	var out []struct {
		Role      string `json:"role"`
		Content   string `json:"content"`
		ToolCalls []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"tool_calls"`
	}
	if err := json.Unmarshal([]byte(got), &out); err != nil {
		t.Fatalf("messagesJSON output is not valid JSON: %v\n%s", err, got)
	}
	if len(out) != 4 {
		t.Fatalf("message count = %d, want 4", len(out))
	}
	if out[2].Role != "assistant" || out[2].Content != "" {
		t.Errorf("msgs[2] = %+v, want assistant tool-call message with empty content", out[2])
	}
	if len(out[2].ToolCalls) != 1 {
		t.Fatalf("msgs[2] tool_calls = %+v, want 1 entry", out[2].ToolCalls)
	}
	if out[2].ToolCalls[0].Name != "nl2chart" || !strings.Contains(out[2].ToolCalls[0].Arguments, "统计华东区销售额") {
		t.Errorf("msgs[2] tool_calls = %+v, want nl2chart with arguments", out[2].ToolCalls)
	}
}

// TestAgentLogHandlerToolCall 验证工具调用前后分别记录 session 类别的
// tool_start 与 tool_end 日志，包含参数、耗时与输出。
func TestAgentLogHandlerToolCall(t *testing.T) {
	buf := captureLogs(t)
	h := newAgentLogHandler()

	var called bool
	wrapped, err := h.WrapInvokableToolCall(context.Background(),
		func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
			called = true
			return `{"kind":"option"}`, nil
		},
		&adk.ToolContext{Name: "nl2chart", CallID: "call_nl2chart"},
	)
	if err != nil {
		t.Fatalf("WrapInvokableToolCall: %v", err)
	}

	out, err := wrapped(context.Background(), `{"nl":"统计华东区销售额"}`)
	if err != nil {
		t.Fatalf("wrapped endpoint: %v", err)
	}
	if !called {
		t.Error("inner endpoint should be called")
	}
	if out != `{"kind":"option"}` {
		t.Errorf("output = %q, want %q", out, `{"kind":"option"}`)
	}

	log := buf.String()
	for _, sub := range []string{
		"agent session", "category=session", "layer=agent",
		"phase=tool_start", "tool=nl2chart", "call_id=call_nl2chart",
		"统计华东区销售额", "phase=tool_end", "option", "duration_ms",
	} {
		if !strings.Contains(log, sub) {
			t.Errorf("log should contain %q, got:\n%s", sub, log)
		}
	}
}

// TestAgentLogHandlerToolCallError 验证工具调用出错时以 error 级别记录错误。
func TestAgentLogHandlerToolCallError(t *testing.T) {
	buf := captureLogs(t)
	h := newAgentLogHandler()

	wrapped, err := h.WrapInvokableToolCall(context.Background(),
		func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
			return "", errors.New("graph invoke failed")
		},
		&adk.ToolContext{Name: "nl2chart", CallID: "call_nl2chart"},
	)
	if err != nil {
		t.Fatalf("WrapInvokableToolCall: %v", err)
	}

	if _, err := wrapped(context.Background(), `{}`); err == nil {
		t.Fatal("expected error from tool endpoint")
	}

	log := buf.String()
	for _, sub := range []string{"agent session", "phase=tool_error", "level=ERROR", "graph invoke failed"} {
		if !strings.Contains(log, sub) {
			t.Errorf("log should contain %q, got:\n%s", sub, log)
		}
	}
}

// TestAgentLogHandlerAfterAgent 验证会话成功结束时记录最终输出。
func TestAgentLogHandlerAfterAgent(t *testing.T) {
	buf := captureLogs(t)
	h := newAgentLogHandler()

	state := &adk.ChatModelAgentState{
		Messages: []*schema.Message{
			schema.SystemMessage("你是 NL2Chart 数据分析助手"),
			schema.UserMessage("统计华东区销售额"),
			schema.AssistantMessage("已为你生成华东区销售额统计图表", nil),
		},
	}
	if _, err := h.AfterAgent(context.Background(), state); err != nil {
		t.Fatalf("AfterAgent: %v", err)
	}

	log := buf.String()
	for _, sub := range []string{"agent session", "category=session", "phase=output", "已为你生成华东区销售额统计图表"} {
		if !strings.Contains(log, sub) {
			t.Errorf("log should contain %q, got:\n%s", sub, log)
		}
	}
}

// TestAgentConversationLogs 验证完整会话链路会产出 agent 层的 llm 与
// session 类别日志：模型请求/响应、工具调用与最终输出。
func TestAgentConversationLogs(t *testing.T) {
	buf := captureLogs(t)

	agentModel := &agentFakeModel{finalContent: "已为你生成华东区销售额统计图表（柱状图）"}
	pipelineModel := &pipelineFakeModel{}
	ag := buildAgent(t, agentModel, pipelineModel)

	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag})
	iter := runner.Query(context.Background(), "统计华东区销售额")
	_ = assistantContents(t, iter)

	log := buf.String()
	for _, sub := range []string{
		"agent llm interaction", "phase=request", "phase=response",
		"agent session", "phase=tool_start", "phase=tool_end", "phase=output",
		"tool=nl2chart", "category=llm", "category=session",
	} {
		if !strings.Contains(log, sub) {
			t.Errorf("agent log should contain %q, got:\n%s", sub, log)
		}
	}
}
