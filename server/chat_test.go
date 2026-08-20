package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/chart"
	"nl2chart/pipeline"
)

// TestDiffText 验证文本增量差分函数：prev 是 full 的前缀时只返回新增片段
func TestDiffText(t *testing.T) {
	cases := []struct {
		name string
		prev string
		full string
		want string
	}{
		{name: "empty prev", prev: "", full: "hello", want: "hello"},
		{name: "full equals prev", prev: "hello", full: "hello", want: ""},
		{name: "full shorter than prev", prev: "hello world", full: "hello", want: ""},
		{name: "prefix growth", prev: "你好", full: "你好世界", want: "世界"},
		{name: "multi-byte boundary", prev: "你好世", full: "你好世界", want: "界"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := diffText(c.prev, c.full); got != c.want {
				t.Errorf("diffText(%q, %q) = %q, want %q", c.prev, c.full, got, c.want)
			}
		})
	}
}

// collectEvents 收集 onEvent 回调的事件序列，用于验证事件顺序。
type collectEvents struct {
	events []ChatEvent
}

func (c *collectEvents) onEvent(ev ChatEvent) error {
	c.events = append(c.events, ev)
	return nil
}

// toolMessage 构造指定 kind 的工具结果消息（Content 为 PipelineOutput JSON）。
func toolMessage(t *testing.T, out pipeline.PipelineOutput) *schema.Message {
	t.Helper()
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal pipeline output: %v", err)
	}
	return &schema.Message{Role: schema.Tool, Content: string(b)}
}

// TestEmitResultKinds 验证 emitResult 对四种合法 kind 分别回调正确的 result 事件字段
func TestEmitResultKinds(t *testing.T) {
	col := &collectEvents{}

	// option：携带 ECharts 配置
	optionMsg := toolMessage(t, pipeline.PipelineOutput{
		Kind:   pipeline.OutputOption,
		Option: &chart.EChartsOption{"type": "bar"},
	})
	if err := emitResult(context.Background(), optionMsg, col.onEvent); err != nil {
		t.Fatalf("emitResult(option): %v", err)
	}
	if len(col.events) != 1 || col.events[0].Type != EventResult || col.events[0].Kind != "option" {
		t.Fatalf("option event = %+v", col.events)
	}
	if col.events[0].Option == nil {
		t.Error("option event should carry Option payload")
	}

	// table：携带列与行
	tableMsg := toolMessage(t, pipeline.PipelineOutput{
		Kind:  pipeline.OutputTable,
		Table: &pipeline.TableData{Columns: []string{"a"}, Rows: [][]any{{"x"}}},
	})
	if err := emitResult(context.Background(), tableMsg, col.onEvent); err != nil {
		t.Fatalf("emitResult(table): %v", err)
	}
	if len(col.events) != 2 || col.events[1].Type != EventResult || col.events[1].Kind != "table" {
		t.Fatalf("table event = %+v", col.events)
	}
	if col.events[1].Table == nil {
		t.Error("table event should carry Table payload")
	}

	// raw：携带直接结果
	rawMsg := toolMessage(t, pipeline.PipelineOutput{Kind: pipeline.OutputRaw, Raw: 42})
	if err := emitResult(context.Background(), rawMsg, col.onEvent); err != nil {
		t.Fatalf("emitResult(raw): %v", err)
	}
	if len(col.events) != 3 || col.events[2].Type != EventResult || col.events[2].Kind != "raw" {
		t.Fatalf("raw event = %+v", col.events)
	}
	if col.events[2].Raw != float64(42) {
		t.Errorf("raw payload = %v, want 42", col.events[2].Raw)
	}

	// clarification：携带澄清问题列表
	clrMsg := toolMessage(t, pipeline.PipelineOutput{Kind: pipeline.OutputClarification, Questions: []string{"q1", "q2"}})
	if err := emitResult(context.Background(), clrMsg, col.onEvent); err != nil {
		t.Fatalf("emitResult(clarification): %v", err)
	}
	if len(col.events) != 4 || col.events[3].Type != EventResult || col.events[3].Kind != "clarification" {
		t.Fatalf("clarification event = %+v", col.events)
	}
	if len(col.events[3].Questions) != 2 {
		t.Errorf("questions = %v, want 2 items", col.events[3].Questions)
	}
}

// TestEmitResultInvalid 验证非法 kind 与无法解析的 Content 不回调事件（不报错）
func TestEmitResultInvalid(t *testing.T) {
	col := &collectEvents{}

	// 非法 kind：不回调，仅记录日志
	badKind := toolMessage(t, pipeline.PipelineOutput{Kind: "unknown-kind"})
	if err := emitResult(context.Background(), badKind, col.onEvent); err != nil {
		t.Fatalf("emitResult(bad kind): %v", err)
	}

	// 无法解析的 JSON：不回调，仅记录日志
	notJSON := &schema.Message{Role: schema.Tool, Content: "not a pipeline output"}
	if err := emitResult(context.Background(), notJSON, col.onEvent); err != nil {
		t.Fatalf("emitResult(not json): %v", err)
	}

	if len(col.events) != 0 {
		t.Errorf("events = %+v, want none", col.events)
	}
}

// TestMessageFromSchemaAssistant 验证 assistant 消息持久化：Kind 留空、Content 原文
func TestMessageFromSchemaAssistant(t *testing.T) {
	m := messageFromSchema(context.Background(), &schema.Message{Role: schema.Assistant, Content: "图表已生成"})
	if m.Role != "assistant" || m.Content != "图表已生成" {
		t.Errorf("assistant message = %+v", m)
	}
	if m.Kind != "" || m.Payload != nil {
		t.Errorf("assistant message should not carry kind/payload: %+v", m)
	}
}

// TestMessageFromSchemaTool 验证 tool 消息持久化：解析 kind 与结构化 payload
func TestMessageFromSchemaTool(t *testing.T) {
	msg := toolMessage(t, pipeline.PipelineOutput{
		Kind:   pipeline.OutputOption,
		Option: &chart.EChartsOption{"type": "bar", "series": []any{1, 2}},
	})
	m := messageFromSchema(context.Background(), msg)
	if m.Role != "tool" || m.Kind != "option" {
		t.Errorf("tool message = %+v, want role=tool kind=option", m)
	}
	if m.Payload == nil {
		t.Fatal("tool message should carry structured payload")
	}
	opt, ok := m.Payload.(*chart.EChartsOption)
	if !ok {
		t.Fatalf("payload type = %T, want *chart.EChartsOption", m.Payload)
	}
	if (*opt)["type"] != "bar" {
		t.Errorf("payload type field = %v, want bar", (*opt)["type"])
	}
}

// TestMessageFromSchemaToolParseFailure 验证 tool 消息解析失败时按原文存储
func TestMessageFromSchemaToolParseFailure(t *testing.T) {
	m := messageFromSchema(context.Background(), &schema.Message{Role: schema.Tool, Content: "{broken"})
	if m.Role != "tool" || m.Content != "{broken" {
		t.Errorf("parse-failed tool message = %+v", m)
	}
	if m.Kind != "" || m.Payload != nil {
		t.Errorf("parse-failed tool message should not carry kind/payload: %+v", m)
	}
}

// TestSchemaMessagesFromHistory 验证持久化消息可还原为 ADK 输入消息列表
func TestSchemaMessagesFromHistory(t *testing.T) {
	msgs := schemaMessagesFromHistory([]Message{
		{Role: "user", Content: "你好"},
		{Role: "assistant", Content: "世界"},
		{Role: "tool", Content: `{"kind":"table"}`},
	})
	if len(msgs) != 3 {
		t.Fatalf("len = %d, want 3", len(msgs))
	}
	if msgs[0].Role != schema.User || msgs[0].Content != "你好" {
		t.Errorf("msgs[0] = (%q, %q)", msgs[0].Role, msgs[0].Content)
	}
	if msgs[1].Role != schema.Assistant || msgs[1].Content != "世界" {
		t.Errorf("msgs[1] = (%q, %q)", msgs[1].Role, msgs[1].Content)
	}
	if msgs[2].Role != schema.Tool || msgs[2].Content != `{"kind":"table"}` {
		t.Errorf("msgs[2] = (%q, %q)", msgs[2].Role, msgs[2].Content)
	}
}

// TestChatEventProgressJSON 验证 progress 事件序列化为平铺结构（node/phase/duration_ms/summary
// 位于顶层，不嵌套在 progress 键下）且字段名为小写
func TestChatEventProgressJSON(t *testing.T) {
	ev := ChatEvent{
		Type:       EventProgress,
		Node:       "nl2sql",
		Phase:      "end",
		DurationMS: 123,
		Summary:    map[string]any{"sql": "SELECT 1"},
	}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	got := string(b)
	for _, sub := range []string{
		`"type":"progress"`,
		`"node":"nl2sql"`,
		`"phase":"end"`,
		`"duration_ms":123`,
		`"summary":{`,
	} {
		if !strings.Contains(got, sub) {
			t.Errorf("marshaled JSON should contain %q, got %s", sub, got)
		}
	}
	if strings.Contains(got, `"progress":{`) {
		t.Errorf("marshaled JSON should not nest payload under progress key, got %s", got)
	}
}

// TestProgressSinkEmit 验证 progressSink 把 pipeline 节点过程事件原样转发给 emit 回调
func TestProgressSinkEmit(t *testing.T) {
	var got pipeline.ProgressEvent
	s := &progressSink{emit: func(ev pipeline.ProgressEvent) { got = ev }}
	s.Emit(pipeline.ProgressEvent{Node: "execute", Phase: "start", DurationMS: 0})
	if got.Node != "execute" || got.Phase != "start" || got.DurationMS != 0 {
		t.Errorf("progressSink.Emit() = %+v, want node=execute phase=start duration=0", got)
	}
}
