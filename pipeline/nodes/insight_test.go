package nodes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/datasource"
)

// TestInsightNodeSuccess 验证合法 JSON 输出被正确解析为 Insight。
func TestInsightNodeSuccess(t *testing.T) {
	cm := &fakeChatModel{script: func(in []*schema.Message) string {
		if len(in) == 0 || !strings.Contains(in[0].Content, "数据分析洞察专家") {
			t.Errorf("expected insight system prompt, got %v", in)
		}
		return `{"summary":"华东区销售额最高，达 128000","points":[{"label":"最高值","value":"华东 128000"},{"label":"最低值","value":"华北 96000"}]}`
	}}
	n, err := NewInsight(context.Background(), testConfig(0), cm)
	if err != nil {
		t.Fatalf("NewInsight: %v", err)
	}
	out, err := n.Invoke(context.Background(), &State{NL: "各地区销售额", Result: sampleResult()})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Summary != "华东区销售额最高，达 128000" {
		t.Errorf("unexpected summary: %q", out.Summary)
	}
	if len(out.Points) != 2 || out.Points[0].Label != "最高值" {
		t.Errorf("unexpected points: %+v", out.Points)
	}
}

// TestInsightNodeEmptyResult 验证无可用数据时返回占位洞察且不调用模型。
func TestInsightNodeEmptyResult(t *testing.T) {
	called := false
	cm := &fakeChatModel{script: func([]*schema.Message) string { called = true; return "" }}
	n, _ := NewInsight(context.Background(), testConfig(0), cm)

	// nil Result
	out, err := n.Invoke(context.Background(), &State{NL: "x"})
	if err != nil {
		t.Fatalf("Invoke nil result: %v", err)
	}
	if out.Summary != "当前查询无可用数据" {
		t.Errorf("expected placeholder summary, got %q", out.Summary)
	}
	// 无列
	if _, err := n.Invoke(context.Background(), &State{NL: "x", Result: &datasource.QueryResult{}}); err != nil {
		t.Fatalf("Invoke empty columns: %v", err)
	}
	// 无行
	if _, err := n.Invoke(context.Background(), &State{NL: "x", Result: &datasource.QueryResult{Columns: []string{"a"}}}); err != nil {
		t.Fatalf("Invoke empty rows: %v", err)
	}
	if called {
		t.Errorf("model must not be called when result is empty")
	}
}

// TestInsightNodeInvalidJSON 验证非法 JSON 输出被拒绝并报解析错误。
func TestInsightNodeInvalidJSON(t *testing.T) {
	cm := &fakeChatModel{script: func([]*schema.Message) string { return "not json" }}
	n, _ := NewInsight(context.Background(), testConfig(0), cm)
	_, err := n.Invoke(context.Background(), &State{NL: "x", Result: sampleResult()})
	if err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("expected parse error, got %v", err)
	}
}

// TestInsightNodeModelError 验证模型调用错误被透传。
func TestInsightNodeModelError(t *testing.T) {
	cm := &fakeChatModel{err: errors.New("boom")}
	n, _ := NewInsight(context.Background(), testConfig(0), cm)
	_, err := n.Invoke(context.Background(), &State{NL: "x", Result: sampleResult()})
	if err == nil || !strings.Contains(err.Error(), "generate") {
		t.Fatalf("expected generate error, got %v", err)
	}
}

// TestInsightNodeEmptySummaryAndPoints 验证 summary 与 points 同时为空被拒绝。
func TestInsightNodeEmptySummaryAndPoints(t *testing.T) {
	cm := &fakeChatModel{script: func([]*schema.Message) string { return `{"summary":"","points":[]}` }}
	n, _ := NewInsight(context.Background(), testConfig(0), cm)
	_, err := n.Invoke(context.Background(), &State{NL: "x", Result: sampleResult()})
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("expected empty error, got %v", err)
	}
}

// TestInsightNodeRetryThenSuccess 验证首次解析失败后重试成功，且重试消息
// 携带上一次拒绝原因。
func TestInsightNodeRetryThenSuccess(t *testing.T) {
	calls := 0
	cm := &fakeChatModel{script: func(in []*schema.Message) string {
		calls++
		if calls == 1 {
			return "invalid"
		}
		last := in[len(in)-1].Content
		if !strings.Contains(last, "上一次的输出被拒绝") {
			t.Errorf("retry prompt missing rejection hint: %q", last)
		}
		return `{"summary":"华东最高","points":[]}`
	}}
	n, _ := NewInsight(context.Background(), testConfig(1), cm)
	out, err := n.Invoke(context.Background(), &State{NL: "x", Result: sampleResult()})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if calls != 2 {
		t.Errorf("expected 2 attempts, got %d", calls)
	}
	if out.Summary != "华东最高" {
		t.Errorf("unexpected summary: %q", out.Summary)
	}
}

// TestBuildInsightMessages 验证消息结构：系统提示 + 历史问答 + 用户请求与结果。
func TestBuildInsightMessages(t *testing.T) {
	st := &State{
		NL:      "各地区销售额",
		History: []QA{{Question: "时间范围?", Answer: "2024年"}},
		Result:  sampleResult(),
	}
	msgs := buildInsightMessages(st)
	if len(msgs) != 4 { // system + assistant + user(history) + user(request)
		t.Fatalf("expected 4 messages, got %d", len(msgs))
	}
	if msgs[0].Role != schema.System || !strings.Contains(msgs[0].Content, "数据分析洞察专家") {
		t.Errorf("system message mismatch: %v", msgs[0])
	}
	if !strings.Contains(msgs[0].Content, "当前时间：") {
		t.Errorf("system message should contain current time, got:\n%s", msgs[0].Content)
	}
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.Content, "各地区销售额") || !strings.Contains(last.Content, "查询结果") {
		t.Errorf("user message missing request or result: %q", last.Content)
	}
}

// TestBuildInsightMessagesTruncated 验证结果被截断时用户消息含截断提示。
func TestBuildInsightMessagesTruncated(t *testing.T) {
	r := sampleResult()
	r.Truncated = true
	st := &State{NL: "x", Result: r}
	msgs := buildInsightMessages(st)
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.Content, "截断") {
		t.Errorf("expected truncated hint in user message: %q", last.Content)
	}
}
