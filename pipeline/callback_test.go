package pipeline

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/callbacks"

	"nl2chart/chart"
	"nl2chart/datasource"
	"nl2chart/pipeline/nodes"
)

// TestSummarizeNodeOutputClarify 验证 clarify 节点的日志摘要
func TestSummarizeNodeOutputClarify(t *testing.T) {
	st := &nodes.State{Clear: false, Questions: []string{"时间范围?"}}
	got, ok := summarizeNodeOutput("clarify", st).(map[string]any)
	if !ok {
		t.Fatalf("summarize output type = %T, want map[string]any", got)
	}
	if got["clear"] != false {
		t.Errorf("clear = %v, want false", got["clear"])
	}
	if len(got["questions"].([]string)) != 1 {
		t.Errorf("questions = %v, want 1 entry", got["questions"])
	}
}

// TestSummarizeNodeOutputNl2Sql 验证 nl2sql 节点的日志摘要
func TestSummarizeNodeOutputNl2Sql(t *testing.T) {
	st := &nodes.State{SQL: nodes.ScriptQuery{DataSource: "demo", SQL: "SELECT 1"}, Reason: "ok", SqlAttempts: 2}
	got := summarizeNodeOutput("nl2sql", st).(map[string]any)
	if got["reason"] != "ok" || got["attempts"] != 2 {
		t.Errorf("nl2sql summary = %v", got)
	}
	if sq, ok := got["sql"].(nodes.ScriptQuery); !ok || sq.SQL != "SELECT 1" || sq.DataSource != "demo" {
		t.Errorf("nl2sql sql summary = %v", got["sql"])
	}
}

// TestSummarizeNodeOutputExecute 验证 execute 节点行数、截断与列信息
func TestSummarizeNodeOutputExecute(t *testing.T) {
	st := &nodes.State{Result: &datasource.QueryResult{
		Columns:    []string{"region"},
		Rows:       [][]any{{"华东"}, {"华南"}},
		TotalCount: 5,
		Truncated:  true,
	}}
	got := summarizeNodeOutput("execute", st).(map[string]any)
	if got["total_count"] != int64(5) || got["truncated"] != true {
		t.Errorf("execute summary = %v", got)
	}
	if len(got["columns"].([]string)) != 1 {
		t.Errorf("columns = %v", got["columns"])
	}
	if rows, ok := got["rows"].([][]any); !ok || len(rows) != 2 || rows[0][0] != "华东" {
		t.Errorf("rows preview = %v", got["rows"])
	}
}

// TestPreviewRows 验证结果行预览：空行、不足上限、超上限截断
func TestPreviewRows(t *testing.T) {
	if got := previewRows(nil); got != nil {
		t.Errorf("previewRows(nil) = %v, want nil", got)
	}
	if got := previewRows([][]any{}); len(got) != 0 {
		t.Errorf("previewRows(empty) = %v, want empty", got)
	}
	small := make([][]any, 5)
	if got := previewRows(small); len(got) != 5 {
		t.Errorf("previewRows(5) = %v rows, want 5", len(got))
	}
	big := make([][]any, 50)
	if got := previewRows(big); len(got) != 20 {
		t.Errorf("previewRows(50) = %v rows, want 20", len(got))
	}
}

// TestSummarizeNodeOutputExecuteNilResult 验证 execute 节点结果为空时的摘要
func TestSummarizeNodeOutputExecuteNilResult(t *testing.T) {
	got := summarizeNodeOutput("execute", &nodes.State{}).(map[string]any)
	if _, ok := got["result"]; !ok {
		t.Errorf("execute summary = %v, want result key", got)
	}
}

// TestSummarizeNodeOutputOptionGen 验证 option_gen 节点的日志摘要
func TestSummarizeNodeOutputOptionGen(t *testing.T) {
	opt := chart.EChartsOption{"type": "bar"}
	out := &PipelineOutput{Kind: OutputOption, Option: &opt}
	got := summarizeNodeOutput("option_gen", out).(map[string]any)
	if got["kind"] != string(OutputOption) {
		t.Errorf("kind = %v, want %q", got["kind"], OutputOption)
	}
	if _, ok := got["option"]; !ok {
		t.Errorf("option summary missing, got %v", got)
	}
}

// TestSummarizeNodeOutputFallback 验证未知节点与类型不匹配时回退为类型字符串
func TestSummarizeNodeOutputFallback(t *testing.T) {
	if got := summarizeNodeOutput("unknown_node", 42); got != "int" {
		t.Errorf("unknown node summary = %v, want %q", got, "int")
	}
	if got := summarizeNodeOutput("clarify", &PipelineOutput{}); got != "*pipeline.PipelineOutput" {
		t.Errorf("type mismatch summary = %v, want %q", got, "*pipeline.PipelineOutput")
	}
}

// TestNodeDurationMilliseconds 验证耗时统计：无开始时间时返回 0
func TestNodeDurationMilliseconds(t *testing.T) {
	if got := nodeDurationMilliseconds(context.Background()); got != 0 {
		t.Errorf("nodeDurationMilliseconds(empty ctx) = %d, want 0", got)
	}

	ctx := context.WithValue(context.Background(), nodeTimingKey{}, time.Now().Add(-10*time.Millisecond))
	if got := nodeDurationMilliseconds(ctx); got < 5 {
		t.Errorf("nodeDurationMilliseconds = %d, want >= 5", got)
	}
}

// TestNewCallbackLoggerObserved 验证被观察节点的 OnStart/OnEnd 有日志输出
func TestNewCallbackLoggerObserved(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	handler := NewCallbackLogger(logger)

	info := &callbacks.RunInfo{Name: "nl2sql"}
	ctx := handler.OnStart(context.Background(), info, nil)
	handler.OnEnd(ctx, info, &nodes.State{SQL: nodes.ScriptQuery{DataSource: "demo", SQL: "SELECT 1"}, Reason: "r", SqlAttempts: 1})

	log := buf.String()
	for _, sub := range []string{"node start", "nl2sql", "node end", "duration_ms", "SELECT 1"} {
		if !strings.Contains(log, sub) {
			t.Errorf("callback log should contain %q, got:\n%s", sub, log)
		}
	}
}

// TestNewCallbackLoggerUnobserved 验证未被观察的节点不产生日志
func TestNewCallbackLoggerUnobserved(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	handler := NewCallbackLogger(logger)

	info := &callbacks.RunInfo{Name: "to_state"}
	ctx := handler.OnStart(context.Background(), info, nil)
	handler.OnEnd(ctx, info, nil)

	if buf.Len() != 0 {
		t.Errorf("unobserved node should produce no logs, got:\n%s", buf.String())
	}
}

// TestNewCallbackLoggerOnError 验证节点错误被记录为 error 级别日志
func TestNewCallbackLoggerOnError(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	handler := NewCallbackLogger(logger)

	info := &callbacks.RunInfo{Name: "execute"}
	ctx := handler.OnStart(context.Background(), info, nil)
	handler.OnError(ctx, info, context.DeadlineExceeded)

	log := buf.String()
	for _, sub := range []string{"node error", "execute", "context deadline exceeded"} {
		if !strings.Contains(log, sub) {
			t.Errorf("error log should contain %q, got:\n%s", sub, log)
		}
	}
}

// recordingSink 记录收到的 progress 事件，供进度转发测试断言。
type recordingSink struct {
	events []ProgressEvent
}

func (s *recordingSink) Emit(ev ProgressEvent) { s.events = append(s.events, ev) }

// TestProgressHandlerEmitOnStartEnd 验证注入 sink 后对观察节点发送 start/end 事件：
// start 事件耗时为 0，end 事件携带节点耗时与输出摘要（含 sql 键）。
func TestProgressHandlerEmitOnStartEnd(t *testing.T) {
	sink := &recordingSink{}
	handler := NewProgressHandler()

	info := &callbacks.RunInfo{Name: "nl2sql"}
	ctx := WithProgressSink(context.Background(), sink)
	ctx = handler.OnStart(ctx, info, nil)
	handler.OnEnd(ctx, info, &nodes.State{SQL: nodes.ScriptQuery{SQL: "SELECT 1"}, Reason: "test", SqlAttempts: 1})

	if len(sink.events) != 2 {
		t.Fatalf("events count = %d, want 2: %+v", len(sink.events), sink.events)
	}
	if first := sink.events[0]; first.Node != "nl2sql" || first.Phase != "start" || first.DurationMS != 0 {
		t.Errorf("start event = %+v, want node=nl2sql phase=start duration=0", first)
	}
	second := sink.events[1]
	if second.Node != "nl2sql" || second.Phase != "end" {
		t.Errorf("end event = %+v, want node=nl2sql phase=end", second)
	}
	summary, ok := second.Summary.(map[string]any)
	if !ok {
		t.Fatalf("end summary type = %T, want map[string]any", second.Summary)
	}
	if _, ok := summary["sql"]; !ok {
		t.Errorf("end summary should contain sql key, got %v", summary)
	}
}

// TestProgressHandlerSilentWithoutSink 验证未注入 sink 时 handler 完全静默：
// 不产生事件也不 panic。
func TestProgressHandlerSilentWithoutSink(t *testing.T) {
	sink := &recordingSink{}
	handler := NewProgressHandler()

	info := &callbacks.RunInfo{Name: "nl2sql"}
	ctx := handler.OnStart(context.Background(), info, nil)
	handler.OnEnd(ctx, info, &nodes.State{SQL: nodes.ScriptQuery{SQL: "SELECT 1"}})
	handler.OnError(ctx, info, context.DeadlineExceeded)

	if len(sink.events) != 0 {
		t.Errorf("events = %+v, want none", sink.events)
	}
}

// TestProgressHandlerUnobservedNode 验证非观察节点即使有 sink 也不产生事件。
func TestProgressHandlerUnobservedNode(t *testing.T) {
	sink := &recordingSink{}
	handler := NewProgressHandler()

	info := &callbacks.RunInfo{Name: "unknown_node"}
	ctx := handler.OnStart(WithProgressSink(context.Background(), sink), info, nil)
	handler.OnEnd(ctx, info, nil)

	if len(sink.events) != 0 {
		t.Errorf("events = %+v, want none for unobserved node", sink.events)
	}
}
