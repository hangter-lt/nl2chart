package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// conversationMessages 构造一个典型的澄清多轮会话消息序列：
// system → user(原始请求) → assistant(tool_call) → tool(澄清问题)
// → assistant(转发问题) → user(用户回答) → assistant(新的 tool_call)。
func conversationMessages(toolArguments string) []*schema.Message {
	return []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"clarification","questions":["请选择时间范围：近6个月或近1年？","请选择分组维度：区域或产品？"]}`},
		schema.AssistantMessage("需要你补充：请选择时间范围、请选择分组维度", nil),
		schema.UserMessage("近6个月，按区域"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_2",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: toolArguments,
				},
			}},
		},
	}
}

// TestBuildConversation 验证从会话消息中提取当前段的首条用户请求与澄清问答历史。
func TestBuildConversation(t *testing.T) {
	msgs := conversationMessages(`{"nl":"近6个月，按区域"}`)
	conv := buildConversation(msgs)

	if conv.firstUser != "统计华东区销售额" {
		t.Errorf("firstUser = %q, want %q", conv.firstUser, "统计华东区销售额")
	}
	if len(conv.hist) != 1 {
		t.Fatalf("history length = %d, want 1", len(conv.hist))
	}
	if !strings.Contains(conv.hist[0].Question, "请选择时间范围") || !strings.Contains(conv.hist[0].Question, "请选择分组维度") {
		t.Errorf("history question = %q, want both clarification questions", conv.hist[0].Question)
	}
	if conv.hist[0].Answer != "近6个月，按区域" {
		t.Errorf("history answer = %q, want %q", conv.hist[0].Answer, "近6个月，按区域")
	}
}

// abandonMessages 构造用户忽略澄清问题直接换话题的会话消息序列：
// 华东区请求 → 澄清问题 → 用户"算了，统计华南区销售额" → 模型按新请求调用工具。
func abandonMessages(toolArguments string) []*schema.Message {
	return []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"clarification","questions":["请选择时间范围：近6个月或近1年？","请选择分组维度：区域或产品？"]}`},
		schema.AssistantMessage("需要你补充：请选择时间范围、请选择分组维度", nil),
		schema.UserMessage("算了，统计华南区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_2",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: toolArguments,
				},
			}},
		},
	}
}

// TestIsAbandonMessage 验证放弃/换话题语气词启发式的判定结果。
func TestIsAbandonMessage(t *testing.T) {
	cases := []struct {
		content string
		want    bool
	}{
		{"算了，统计华南区销售额", true},
		{"算了算了", true},
		{"换个思路，统计华南区销售额", true},
		{"换一个统计维度", true},
		{"不用了，谢谢", true},
		{"不要了", true},
		{"不问了", true},
		{"统计华南区销售额", false},
		{"近6个月，按区域", false},
		{"是的，就按这个来", false},
	}
	for _, c := range cases {
		if got := isAbandonMessage(c.content); got != c.want {
			t.Errorf("isAbandonMessage(%q) = %v, want %v", c.content, got, c.want)
		}
	}
}

// TestBuildConversationAbandonsPendingQuestion 验证用户忽略澄清问题直接换话题时，
// 该消息不会作为对 pending 问题的回答记入历史，而是作为新请求开启新段。
func TestBuildConversationAbandonsPendingQuestion(t *testing.T) {
	conv := buildConversation(abandonMessages(`{"nl":"统计华南区销售额"}`))

	if conv.firstUser != "统计华南区销售额" {
		t.Errorf("firstUser = %q, want new request %q", conv.firstUser, "统计华南区销售额")
	}
	if len(conv.hist) != 0 {
		t.Errorf("history length = %d, want 0 (abandon message must not be recorded as answer)", len(conv.hist))
	}
}

// TestEnrichArgumentsAbandonmentStaysClean 验证放弃澄清换话题时工具参数保持干净：
// nl 以模型为准（新请求），不被旧请求覆盖，也不携带旧澄清问答。
func TestEnrichArgumentsAbandonmentStaysClean(t *testing.T) {
	got, err := enrichArguments(abandonMessages(`{"nl":"统计华南区销售额"}`), `{"nl":"统计华南区销售额"}`)
	if err != nil {
		t.Fatalf("enrichArguments: %v", err)
	}

	var req chatRequest
	if err := json.Unmarshal([]byte(got), &req); err != nil {
		t.Fatalf("unmarshal rewritten arguments: %v", err)
	}
	if req.NL != "统计华南区销售额" {
		t.Errorf("NL = %q, want new request kept %q", req.NL, "统计华南区销售额")
	}
	if len(req.History) != 0 {
		t.Errorf("history = %+v, want empty after abandon", req.History)
	}
}

// TestEnrichArgumentsAfterAbandonmentClarificationFollowUp 验证放弃换话题后，
// 新请求再次触发澄清时，后续回答轮次的 firstUser 已重置为新请求，
// 不会回退到被放弃的旧请求。
func TestEnrichArgumentsAfterAbandonmentClarificationFollowUp(t *testing.T) {
	msgs := []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"clarification","questions":["请选择时间范围：近6个月或近1年？"]}`},
		schema.AssistantMessage("需要你补充：请选择时间范围", nil),
		schema.UserMessage("算了，统计华南区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_2",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华南区销售额"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"clarification","questions":["请选择统计周期"]}`},
		schema.AssistantMessage("需要你补充：请选择统计周期", nil),
		schema.UserMessage("近6个月"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_3",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"近6个月"}`,
				},
			}},
		},
	}

	got, err := enrichArguments(msgs, `{"nl":"近6个月"}`)
	if err != nil {
		t.Fatalf("enrichArguments: %v", err)
	}

	var req chatRequest
	if err := json.Unmarshal([]byte(got), &req); err != nil {
		t.Fatalf("unmarshal rewritten arguments: %v", err)
	}
	if req.NL != "统计华南区销售额" {
		t.Errorf("NL = %q, want follow-up of new request %q", req.NL, "统计华南区销售额")
	}
	if len(req.History) != 1 || req.History[0].Question != "请选择统计周期" || req.History[0].Answer != "近6个月" {
		t.Errorf("history = %+v, want only the new request's clarification QA", req.History)
	}
}

// rewrittenNLMessages 构造模型把段内请求改写合并成新 nl 的会话消息序列：
// "统计今年的销售类别" → 澄清 → 用户回答 → 模型按改写后的完整请求调用工具
// （对应 logs/llm_2026-08-13.log 第 8-9 行的实证场景）。
func rewrittenNLMessages(toolArguments string) []*schema.Message {
	return []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计今年的销售类别"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计今年的销售类别"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"clarification","questions":["请明确需要统计的指标，例如按销售类别统计销售额还是销售数量？","请确认'今年'是指当前自然年（2025年）吗？"]}`},
		schema.AssistantMessage("在为您生成图表前，需要您补充两点：请明确需要统计的指标；请确认'今年'的时间范围", nil),
		schema.UserMessage("按销售类别统计，2025年全年"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_2",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: toolArguments,
				},
			}},
		},
	}
}

// TestOverlapRatio 验证公共字符占比计算：改写合并请求与原始请求重叠率高，
// 纯回答片段与原始请求几乎无重叠。
func TestOverlapRatio(t *testing.T) {
	cases := []struct {
		nl        string
		firstUser string
		want      float64
	}{
		{"统计2025年全年的销售类别", "统计今年的销售类别", 8.0 / 9.0},
		{"近6个月，按区域", "统计华东区销售额", 1.0 / 8.0},
		{"统计华东区销售额，近6个月，按区域", "统计华东区销售额", 1.0},
	}
	for _, c := range cases {
		got := overlapRatio(c.nl, c.firstUser)
		if got < c.want-1e-9 || got > c.want+1e-9 {
			t.Errorf("overlapRatio(%q, %q) = %.4f, want %.4f", c.nl, c.firstUser, got, c.want)
		}
	}
}

// TestNeedNlFallback 验证 nl 回退判定：空/空白与纯回答片段需要回退，
// 上下文改写合并出的完整请求予以保留。
func TestNeedNlFallback(t *testing.T) {
	cases := []struct {
		nl        string
		firstUser string
		want      bool
	}{
		{"", "统计华东区销售额", true},
		{"   ", "统计华东区销售额", true},
		{"近6个月，按区域", "统计华东区销售额", true},
		{"统计2025年全年的销售类别", "统计今年的销售类别", false},
		{"统计华东区销售额，近6个月，按区域", "统计华东区销售额", false},
	}
	for _, c := range cases {
		if got := needNlFallback(c.nl, c.firstUser); got != c.want {
			t.Errorf("needNlFallback(%q, %q) = %v, want %v", c.nl, c.firstUser, got, c.want)
		}
	}
}

// TestEnrichArgumentsKeepsRewrittenMergedNL 验证模型把段内请求改写合并成新 nl
// （不包含原始请求子串）时，好改写不会被回退（logs/llm_2026-08-13.log 回归）：
// nl 保留改写结果，history 仍补全为段内澄清问答。
func TestEnrichArgumentsKeepsRewrittenMergedNL(t *testing.T) {
	msgs := rewrittenNLMessages(`{"nl":"统计2025年全年的销售类别"}`)
	got, err := enrichArguments(msgs, `{"nl":"统计2025年全年的销售类别"}`)
	if err != nil {
		t.Fatalf("enrichArguments: %v", err)
	}

	var req chatRequest
	if err := json.Unmarshal([]byte(got), &req); err != nil {
		t.Fatalf("unmarshal rewritten arguments: %v", err)
	}
	if req.NL != "统计2025年全年的销售类别" {
		t.Errorf("NL = %q, want merged rewrite kept %q", req.NL, "统计2025年全年的销售类别")
	}
	if len(req.History) != 1 || req.History[0].Answer != "按销售类别统计，2025年全年" {
		t.Errorf("history = %+v, want one QA with the clarification answer", req.History)
	}
}

// TestBuildConversationSegments 验证请求分段：第一段以 kind=option 工具结果
// 结束后，第二段的首条用户请求成为新的 firstUser，且不再携带第一段的澄清历史。
func TestBuildConversationSegments(t *testing.T) {
	msgs := []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"option","title":{"text":"华东区销售额"}}`},
		schema.AssistantMessage("已为你生成华东区销售额图表", nil),
		schema.UserMessage("统计华南区销售额，近6个月，按区域"),
	}

	conv := buildConversation(msgs)
	if conv.firstUser != "统计华南区销售额，近6个月，按区域" {
		t.Errorf("firstUser = %q, want second-segment request %q", conv.firstUser, "统计华南区销售额，近6个月，按区域")
	}
	if len(conv.hist) != 0 {
		t.Errorf("history length = %d, want 0 for new segment", len(conv.hist))
	}
}

// TestEnrichArgumentsNewRequestStripsHistory 验证新请求（段内无澄清问答）时，
// 即使模型显式携带 history，工具参数中的 history 也会被剥离、nl 原样保留。
func TestEnrichArgumentsNewRequestStripsHistory(t *testing.T) {
	msgs := []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
		{Role: schema.Tool, Content: `{"kind":"option","title":{"text":"华东区销售额"}}`},
		schema.AssistantMessage("已为你生成华东区销售额图表", nil),
		schema.UserMessage("统计华南区销售额，近6个月，按区域"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_2",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华南区销售额，近6个月，按区域","history":[{"question":"旧问题","answer":"旧回答"}]}`,
				},
			}},
		},
	}
	args := `{"nl":"统计华南区销售额，近6个月，按区域","history":[{"question":"旧问题","answer":"旧回答"}]}`
	got, err := enrichArguments(msgs, args)
	if err != nil {
		t.Fatalf("enrichArguments: %v", err)
	}

	var req chatRequest
	if err := json.Unmarshal([]byte(got), &req); err != nil {
		t.Fatalf("unmarshal rewritten arguments: %v", err)
	}
	if req.NL != "统计华南区销售额，近6个月，按区域" {
		t.Errorf("NL = %q, want new request kept %q", req.NL, "统计华南区销售额，近6个月，按区域")
	}
	if len(req.History) != 0 {
		t.Errorf("history = %+v, want stripped for new request", req.History)
	}
}

// TestEnrichArgumentsClarificationFollowUpMergedNL 验证澄清后续轮中，模型已把
// 段内原始请求合并进 nl 时 nl 不被覆盖，history 仍补全为段内澄清问答。
func TestEnrichArgumentsClarificationFollowUpMergedNL(t *testing.T) {
	msgs := conversationMessages(`{"nl":"统计华东区销售额，近6个月，按区域"}`)
	got, err := enrichArguments(msgs, `{"nl":"统计华东区销售额，近6个月，按区域"}`)
	if err != nil {
		t.Fatalf("enrichArguments: %v", err)
	}

	var req chatRequest
	if err := json.Unmarshal([]byte(got), &req); err != nil {
		t.Fatalf("unmarshal rewritten arguments: %v", err)
	}
	if req.NL != "统计华东区销售额，近6个月，按区域" {
		t.Errorf("NL = %q, want merged NL kept %q", req.NL, "统计华东区销售额，近6个月，按区域")
	}
	if len(req.History) != 1 || req.History[0].Answer != "近6个月，按区域" {
		t.Errorf("history = %+v, want one QA with answer 近6个月，按区域", req.History)
	}
}

// TestEnrichArgumentsRewritesWhenClarificationExists 验证存在澄清轮次时，
// 工具参数被重写：nl 补回原始请求，history 携带澄清问答。
func TestEnrichArgumentsRewritesWhenClarificationExists(t *testing.T) {
	msgs := conversationMessages(`{"nl":"近6个月，按区域"}`)
	got, err := enrichArguments(msgs, `{"nl":"近6个月，按区域"}`)
	if err != nil {
		t.Fatalf("enrichArguments: %v", err)
	}

	var req chatRequest
	if err := json.Unmarshal([]byte(got), &req); err != nil {
		t.Fatalf("unmarshal rewritten arguments: %v", err)
	}
	if req.NL != "统计华东区销售额" {
		t.Errorf("rewritten NL = %q, want original request %q", req.NL, "统计华东区销售额")
	}
	if len(req.History) != 1 {
		t.Fatalf("rewritten history length = %d, want 1", len(req.History))
	}
	if req.History[0].Answer != "近6个月，按区域" {
		t.Errorf("rewritten history answer = %q, want %q", req.History[0].Answer, "近6个月，按区域")
	}
}

// TestEnrichArgumentsKeepsFirstRound 验证首轮（无澄清轮次）时工具参数保持不变。
func TestEnrichArgumentsKeepsFirstRound(t *testing.T) {
	msgs := []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
	}
	args := `{"nl":"统计华东区销售额"}`
	got, err := enrichArguments(msgs, args)
	if err != nil {
		t.Fatalf("enrichArguments: %v", err)
	}
	if got != args {
		t.Errorf("arguments should stay unchanged, got %q", got)
	}
}

// TestHistoryEnrichHandlerRewritesToolCall 验证中间件在模型响应声明
// nl2chart 工具调用时重写其参数；非 nl2chart 工具不受影响。
func TestHistoryEnrichHandlerRewritesToolCall(t *testing.T) {
	h := newHistoryEnrichHandler()

	state := &adk.ChatModelAgentState{
		Messages: conversationMessages(`{"nl":"近6个月，按区域"}`),
	}
	if _, _, err := h.AfterModelRewriteState(context.Background(), state, nil); err != nil {
		t.Fatalf("AfterModelRewriteState: %v", err)
	}

	last := state.Messages[len(state.Messages)-1]
	if len(last.ToolCalls) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(last.ToolCalls))
	}
	tc := last.ToolCalls[0]
	if tc.Function.Name != "nl2chart" {
		t.Fatalf("tool name = %q, want nl2chart", tc.Function.Name)
	}
	var req chatRequest
	if err := json.Unmarshal([]byte(tc.Function.Arguments), &req); err != nil {
		t.Fatalf("unmarshal rewritten arguments: %v", err)
	}
	if req.NL != "统计华东区销售额" {
		t.Errorf("NL = %q, want %q", req.NL, "统计华东区销售额")
	}
	if len(req.History) != 1 || req.History[0].Answer != "近6个月，按区域" {
		t.Errorf("history = %+v, want one QA with answer 近6个月，按区域", req.History)
	}
}

// TestHistoryEnrichHandlerIgnoresFirstRound 验证首轮工具调用参数不被修改。
func TestHistoryEnrichHandlerIgnoresFirstRound(t *testing.T) {
	h := newHistoryEnrichHandler()

	msgs := []*schema.Message{
		schema.SystemMessage("你是 NL2Chart 数据分析助手"),
		schema.UserMessage("统计华东区销售额"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		},
	}
	state := &adk.ChatModelAgentState{Messages: msgs}
	if _, _, err := h.AfterModelRewriteState(context.Background(), state, nil); err != nil {
		t.Fatalf("AfterModelRewriteState: %v", err)
	}

	last := state.Messages[len(state.Messages)-1]
	if got := last.ToolCalls[0].Function.Arguments; got != `{"nl":"统计华东区销售额"}` {
		t.Errorf("arguments should stay unchanged, got %q", got)
	}
}

// roundMessages 收集一轮事件流中的助手消息与工具结果并追加到 out，
// 模拟 demo REPL 维护跨轮会话历史的逻辑。
func roundMessages(t *testing.T, iter *adk.AsyncIterator[*adk.AgentEvent], out []*schema.Message) []*schema.Message {
	t.Helper()
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			t.Fatalf("agent event error: %v", ev.Err)
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil || ev.Output.MessageOutput.Message == nil {
			continue
		}
		mo := ev.Output.MessageOutput
		if mo.Role == schema.Assistant || mo.Role == schema.Tool {
			out = append(out, mo.Message)
		}
	}
	return out
}

// TestAgentMultiTurnClarificationContext 集成验证多轮澄清会话中，用户回答后
// agent 再次调用工具时，即使模型只携带最新回答构造参数，中间件也会把
// 原始请求与澄清问答补全进工具参数，使 pipeline 收到完整上下文。
func TestAgentMultiTurnClarificationContext(t *testing.T) {
	agentModel := &agentFakeModel{
		script: []*schema.Message{
			// 第 1 次模型调用：声明调用 nl2chart（第一轮，无澄清历史）
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_1",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"统计华东区销售额"}`,
					},
				}},
			},
			// 第 2 次模型调用：把工具返回的澄清问题转发给用户
			schema.AssistantMessage("需要你补充：请选择时间范围、请选择分组维度", nil),
			// 第 3 次模型调用：模拟 bug 场景——模型只携带最新回答构造工具参数
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_2",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"近6个月，按区域"}`,
					},
				}},
			},
			// 第 4 次模型调用：总结图表要点
			schema.AssistantMessage("已为你生成华东区销售额图表（近6个月，按区域）", nil),
		},
	}
	pipelineModel := &pipelineFakeModel{
		clarifyJSON: `{"clear": false, "questions": ["请选择时间范围：近6个月或近1年？", "请选择分组维度：区域或产品？"], "candidate_tables": ["sales"]}`,
	}
	ag := buildAgent(t, agentModel, pipelineModel)
	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag})

	// 第一轮：携带原始请求执行，pipeline 返回澄清问题，agent 转发给用户
	var allMessages []*schema.Message
	allMessages = append(allMessages, schema.UserMessage("统计华东区销售额"))
	allMessages = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第二轮：用户回答后，模拟 demo REPL 携带完整历史再次执行；
	// historyEnrichHandler 应在工具执行前补全 nl 与澄清问答
	allMessages = append(allMessages, schema.UserMessage("近6个月，按区域"))
	_ = assistantContents(t, runner.Run(context.Background(), allMessages))

	// 第二轮 pipeline 的澄清节点应同时收到原始请求与澄清回答
	if !pipelineModel.inputsContain(1, "统计华东区销售额", "近6个月，按区域") {
		t.Errorf("pipeline round-2 clarify input should carry original NL and clarification answer")
	}
	// 澄清收敛后应继续走图表生成链路
	if !pipelineModel.hit("option_gen") {
		t.Error("expected option_gen (数据可视化专家) branch invoked after clarification converged")
	}
}

// TestAgentMultiTurnNewRequestAfterChart 集成验证跨段新请求：同一会话完成一张
// 图表后发起新图表请求，中间件按段重建上下文——新请求 nl 干净透传（不携带旧
// 请求的澄清上下文），pipeline 直接收敛出图表，旧请求不再污染新请求。
func TestAgentMultiTurnNewRequestAfterChart(t *testing.T) {
	agentModel := &agentFakeModel{
		script: []*schema.Message{
			// 第 1 次调用：第一段发起，声明调用 nl2chart
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_1",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"统计华东区销售额"}`,
					},
				}},
			},
			// 第 2 次调用：把工具返回的澄清问题转发给用户
			schema.AssistantMessage("需要你补充：请选择时间范围、请选择分组维度", nil),
			// 第 3 次调用：模拟 bug 场景——模型只携带最新回答构造工具参数
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_2",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"近6个月，按区域"}`,
					},
				}},
			},
			// 第 4 次调用：总结第一段图表要点（第一段以 option 产出结束）
			schema.AssistantMessage("已为你生成华东区销售额图表（近6个月，按区域）", nil),
			// 第 5 次调用：第二段新请求，声明调用 nl2chart
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_3",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"统计华南区销售额，近6个月，按区域"}`,
					},
				}},
			},
			// 第 6 次调用：总结第二段图表要点
			schema.AssistantMessage("已为你生成华南区销售额图表（近6个月，按区域）", nil),
		},
	}
	pipelineModel := &pipelineFakeModel{
		clarifyJSON:   `{"clear": false, "questions": ["请选择时间范围：近6个月或近1年？", "请选择分组维度：区域或产品？"], "candidate_tables": ["sales"]}`,
		clearKeywords: []string{"华南区", "近6个月", "按区域"},
	}
	ag := buildAgent(t, agentModel, pipelineModel)
	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag})

	// 第一轮：华东区请求，pipeline 返回澄清问题
	var allMessages []*schema.Message
	allMessages = append(allMessages, schema.UserMessage("统计华东区销售额"))
	allMessages = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第二轮：用户回答澄清问题，中间件补全上下文，pipeline 收敛出图表（段结束）
	allMessages = append(allMessages, schema.UserMessage("近6个月，按区域"))
	allMessages = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第三轮：新请求（华南区），中间件按新段透传，pipeline 直接收敛出图表
	allMessages = append(allMessages, schema.UserMessage("统计华南区销售额，近6个月，按区域"))
	_ = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第三段 pipeline 澄清节点输入（调用序号 5）应只含新请求，不含旧段上下文
	if !pipelineModel.inputsContain(5, "统计华南区销售额") {
		t.Errorf("round-3 clarify input should carry the new request NL")
	}
	if !pipelineModel.inputsLack(5, "华东区") {
		t.Errorf("round-3 clarify input should not carry previous-segment context")
	}
	// 新请求直接收敛并走到图表生成链路
	if !pipelineModel.hit("option_gen") {
		t.Error("expected option_gen (数据可视化专家) branch invoked after new request")
	}
}

// TestBuildConversationTableRawSegments 验证 kind=table 与 kind=raw 的产出与
// kind=option 一样作为段边界：产出后的新用户请求开启新段、不携带旧段澄清
// 上下文，避免被误判为对上一段澄清的回答。
func TestBuildConversationTableRawSegments(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"table", `"columns":["region","amount"],"rows":[["华东",128000],["华北",96000]],"total_count":2`},
		{"raw", `"raw":[{"region":"华东","amount":128000}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msgs := []*schema.Message{
				schema.SystemMessage("你是 NL2Chart 数据分析助手"),
				schema.UserMessage("统计华东区销售额"),
				{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{{
						ID:   "call_1",
						Type: "function",
						Function: schema.FunctionCall{
							Name:      "nl2chart",
							Arguments: `{"nl":"统计华东区销售额"}`,
						},
					}},
				},
				{Role: schema.Tool, Content: `{"kind":"` + tc.name + `",` + tc.body + `}`},
				schema.AssistantMessage("已为你输出结果", nil),
				schema.UserMessage("统计华南区销售额，近6个月，按区域"),
			}

			conv := buildConversation(msgs)
			if conv.firstUser != "统计华南区销售额，近6个月，按区域" {
				t.Errorf("firstUser = %q, want second-segment request %q", conv.firstUser, "统计华南区销售额，近6个月，按区域")
			}
			if len(conv.hist) != 0 {
				t.Errorf("history length = %d, want 0 for new segment", len(conv.hist))
			}
		})
	}
}
