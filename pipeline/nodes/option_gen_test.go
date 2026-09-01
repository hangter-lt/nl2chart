package nodes

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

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

// validOptionJSON 是一个可通过 chart.Validate 校验的合法 ECharts option JSON。
const validOptionJSON = `{"type": "bar", "title": {"text": "销售额"}, "xAxis": {"type": "category", "data": ["华东", "华北"]}, "yAxis": {"type": "value"}, "series": [{"name": "销售额", "type": "bar", "data": [128000, 96000]}]}`

// TestBuildOptionGenMessages 验证图表生成消息的结构
func TestBuildOptionGenMessages(t *testing.T) {
	st := &State{
		NL:      "各区域销售额",
		History: []QA{{Question: "时间范围?", Answer: "近6个月"}},
		Result:  sampleResult(),
	}
	msgs := buildOptionGenMessages(st)

	if len(msgs) != 5 {
		t.Fatalf("message count = %d, want 5", len(msgs))
	}
	if msgs[0].Role != schema.System || !strings.Contains(msgs[0].Content, "数据可视化") {
		t.Errorf("msgs[0] should be the system prompt, got role=%v", msgs[0].Role)
	}
	if msgs[1].Content != "时间范围?" || !strings.Contains(msgs[2].Content, "近6个月") {
		t.Errorf("history messages wrong: %q / %q", msgs[1].Content, msgs[2].Content)
	}
	if !strings.Contains(msgs[3].Content, "用户请求：") || !strings.Contains(msgs[3].Content, "各区域销售额") {
		t.Errorf("request message = %q", msgs[3].Content)
	}
	if !strings.Contains(msgs[4].Content, "查询结果：") || !strings.Contains(msgs[4].Content, "total_count") {
		t.Errorf("query result message = %q", msgs[4].Content)
	}
}

// TestOptionGenNodeSuccess 验证正常路径：生成合法 option
func TestOptionGenNodeSuccess(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string { return validOptionJSON },
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	st := &State{NL: "各区域销售额", Result: sampleResult()}
	res, err := n.Invoke(context.Background(), st)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if res.Display != PresentChart {
		t.Errorf("Display = %q, want chart", res.Display)
	}
	if res.Option == nil {
		t.Fatal("option should not be nil")
	}
	if err := res.Option.Validate(); err != nil {
		t.Fatalf("generated option should be valid: %v", err)
	}
}

// TestOptionGenNodeRetryThenSuccess 验证生成失败后重试成功
func TestOptionGenNodeRetryThenSuccess(t *testing.T) {
	calls := 0
	n, err := NewOptionGen(context.Background(), testConfig(1), &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				// 首次输出缺必填字段的非法 option，触发重试
				return `{"type": "bar"}`
			}
			return validOptionJSON
		},
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	res, err := n.Invoke(context.Background(), &State{NL: "各区域销售额", Result: sampleResult()})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if res.Option == nil {
		t.Fatal("option should not be nil")
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 (retry happened)", calls)
	}
}

// TestOptionGenNodeDowngradeToTable 验证模型判断数据不适合可视化时降级为表格
func TestOptionGenNodeDowngradeToTable(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"display": "table", "reason": "明细列表，无可视化价值"}`
		},
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	res, err := n.Invoke(context.Background(), &State{NL: "列出订单明细", Result: sampleResult()})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if res.Display != PresentTable {
		t.Errorf("Display = %q, want table", res.Display)
	}
	if res.Option != nil {
		t.Errorf("option should be nil for table display, got %v", res.Option)
	}
}

// TestOptionGenNodeDowngradeToRaw 验证单值结果降级为直接输出
func TestOptionGenNodeDowngradeToRaw(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"display": "raw"}` },
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	res, err := n.Invoke(context.Background(), &State{NL: "总销售额是多少", Result: sampleResult()})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if res.Display != PresentRaw {
		t.Errorf("Display = %q, want raw", res.Display)
	}
}

// TestOptionGenNodeExplicitChartNoDowngrade 验证用户显式要求图表时禁止降级：
// 模型输出 table/raw 视为本次尝试失败（无重试时直接报错）
func TestOptionGenNodeExplicitChartNoDowngrade(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"display": "table"}` },
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	_, err = n.Invoke(context.Background(), &State{NL: "把各区域销售额画成柱状图", Result: sampleResult()})
	if err == nil {
		t.Fatal("Invoke should fail when user explicitly requires a chart but model downgrades")
	}
	if !strings.Contains(err.Error(), "user explicitly requires a chart") {
		t.Errorf("error should mention explicit chart requirement, got %v", err)
	}
}

// TestOptionGenNodeExplicitChartDowngradeRetry 验证显式要图被降级后重试成功生成图表
func TestOptionGenNodeExplicitChartDowngradeRetry(t *testing.T) {
	calls := 0
	n, err := NewOptionGen(context.Background(), testConfig(1), &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				return `{"display": "table"}`
			}
			return validOptionJSON
		},
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	res, err := n.Invoke(context.Background(), &State{NL: "把各区域销售额画成柱状图", Result: sampleResult()})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if res.Display != PresentChart || res.Option == nil {
		t.Errorf("Display = %q, Option = %v, want chart with option after retry", res.Display, res.Option)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 (retry happened)", calls)
	}
}

// TestOptionGenNodeInvalidOption 验证非法 option 在重试耗尽后报错
func TestOptionGenNodeInvalidOption(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"type": "bar"}` },
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "各区域销售额", Result: sampleResult()}); err == nil {
		t.Fatal("Invoke should fail on invalid option, got nil error")
	}
}

// TestOptionGenNodeInvalidOptionLogsResponseInvalid 验证生成 JSON 合法但校验
// 失败时，会记录 response_invalid 日志（含被拒的原始输出），便于排查重试原因。
func TestOptionGenNodeInvalidOptionLogsResponseInvalid(t *testing.T) {
	buf := captureLogs(t)
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"type": "bar"}` },
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "各区域销售额", Result: sampleResult()}); err == nil {
		t.Fatal("Invoke should fail on invalid option, got nil error")
	}

	log := buf.String()
	for _, sub := range []string{"llm interaction", "node=option_gen", "phase=response_invalid", "option missing required field", "raw="} {
		if !strings.Contains(log, sub) {
			t.Errorf("log should contain %q, got:\n%s", sub, log)
		}
	}
}

// TestOptionGenNodeInvalidJSON 验证模型输出非法 JSON 时报错
func TestOptionGenNodeInvalidJSON(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string { return "not json" },
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "各区域销售额", Result: sampleResult()}); err == nil {
		t.Fatal("Invoke should fail on invalid JSON, got nil error")
	}
}

// TestOptionGenNodeModelError 验证模型调用失败时错误被透传
func TestOptionGenNodeModelError(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{err: context.DeadlineExceeded})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "各区域销售额", Result: sampleResult()}); err == nil {
		t.Fatal("Invoke should fail on model error, got nil error")
	}
}

// TestOptionGenNodeInvalidInput 验证空请求与 nil 状态被拒绝
func TestOptionGenNodeInvalidInput(t *testing.T) {
	n, err := NewOptionGen(context.Background(), testConfig(0), &fakeChatModel{
		script: func(_ []*schema.Message) string { return validOptionJSON },
	})
	if err != nil {
		t.Fatalf("NewOptionGen: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{Result: sampleResult()}); err == nil {
		t.Error("Invoke with empty NL should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
}
