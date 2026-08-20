package nodes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
)

// genQueriesTestConfig 构造 gen_queries 单测使用的配置。
func genQueriesTestConfig(maxAttempts int) *config.Config {
	return &config.Config{
		Model: config.ModelConfig{
			Provider:    "openai-compatible",
			BaseURL:     "http://127.0.0.1:0",
			APIKey:      "fake",
			Name:        "fake",
			Temperature: 0.1,
		},
		Retry: config.RetryConfig{MaxAttempts: maxAttempts},
	}
}

// genQueriesOutput 构造 gen_queries 期望的 LLM 输出 JSON。
func genQueriesOutput(queries []ScriptQuery, reason string) string {
	out := struct {
		Queries []ScriptQuery `json:"queries"`
		Reason  string        `json:"reason"`
	}{Queries: queries, Reason: reason}
	b, _ := json.Marshal(out)
	return string(b)
}

// genQueriesSQL 便捷构造脚本查询列表，统一使用 demo 数据源。
func genQueriesSQL(sqls ...string) []ScriptQuery {
	qs := make([]ScriptQuery, 0, len(sqls))
	for _, s := range sqls {
		qs = append(qs, sq("demo", s))
	}
	return qs
}

// TestGenQueriesNodeSuccess 验证正常路径：有效 SELECT 查询被写入 State。
func TestGenQueriesNodeSuccess(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	var seenMessages string
	n, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			if len(msgs) > 0 {
				seenMessages = msgs[0].Content
			}
			return genQueriesOutput(
				genQueriesSQL("SELECT region, amount FROM sales"),
				"按区域取数",
			)
		},
	})
	if err != nil {
		t.Fatalf("NewGenQueries: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "各区域销售额", CandidateTables: []string{"sales"}})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if len(st.ScriptQueries) != 1 || st.ScriptQueries[0].SQL != "SELECT region, amount FROM sales" {
		t.Errorf("ScriptQueries = %v, want one SELECT query", st.ScriptQueries)
	}
	if st.ScriptReason != "按区域取数" {
		t.Errorf("ScriptReason = %q", st.ScriptReason)
	}
	if st.ScriptAttempts != 1 {
		t.Errorf("ScriptAttempts = %d, want 1", st.ScriptAttempts)
	}
	if !strings.Contains(seenMessages, "可用数据库表结构") {
		t.Errorf("prompt should contain schema header, got:\n%s", seenMessages)
	}
	if !strings.Contains(seenMessages, "当前时间：") {
		t.Errorf("prompt should contain current time, got:\n%s", seenMessages)
	}
}

// TestGenQueriesNodeCandidateTablesMode 验证有候选表时只加载候选表明细。
func TestGenQueriesNodeCandidateTablesMode(t *testing.T) {
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "sales", Columns: []*datasource.ColumnMeta{{Name: "amount", DataType: "decimal"}}},
		{Schema: "db", Name: "orders", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	mc := &fakeMetaCache{tables: tables}
	var seenSchema string
	n, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			if len(msgs) > 0 {
				seenSchema = msgs[0].Content
			}
			return genQueriesOutput(genQueriesSQL("SELECT amount FROM sales"), "ok")
		},
	})
	if err != nil {
		t.Fatalf("NewGenQueries: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "查销售额", CandidateTables: []string{"sales"}})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if mc.tablesByNamesCalls != 1 {
		t.Errorf("GetTablesByNames calls = %d, want 1", mc.tablesByNamesCalls)
	}
	if mc.allTablesCalls != 0 {
		t.Errorf("GetAllTables calls = %d, want 0", mc.allTablesCalls)
	}
	if !strings.Contains(seenSchema, "TABLE db.sales") {
		t.Errorf("schema should contain sales table, got:\n%s", seenSchema)
	}
	if strings.Contains(seenSchema, "TABLE db.orders") {
		t.Errorf("schema should not contain orders table (not a candidate), got:\n%s", seenSchema)
	}
	if len(st.ScriptQueries) != 1 || st.ScriptQueries[0].SQL != "SELECT amount FROM sales" {
		t.Errorf("ScriptQueries = %v", st.ScriptQueries)
	}
}

// TestGenQueriesNodeEmptyFallback 验证无候选表时回退到全量加载。
func TestGenQueriesNodeEmptyFallback(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return genQueriesOutput(genQueriesSQL("SELECT 1"), "ok")
		},
	})
	if err != nil {
		t.Fatalf("NewGenQueries: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "查一下"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if mc.allTablesCalls != 1 {
		t.Errorf("GetAllTables calls = %d, want 1", mc.allTablesCalls)
	}
	if mc.tablesByNamesCalls != 0 {
		t.Errorf("GetTablesByNames calls = %d, want 0", mc.tablesByNamesCalls)
	}
	if len(st.ScriptQueries) != 1 || st.ScriptQueries[0].SQL != "SELECT 1" {
		t.Errorf("ScriptQueries = %v", st.ScriptQueries)
	}
}

// TestGenQueriesNodeInvalidQueriesFails 验证生成的 queries 缺失、为空或包含非
// SELECT SQL 时失败。
func TestGenQueriesNodeInvalidQueriesFails(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	cases := []struct {
		name    string
		queries []ScriptQuery
	}{
		{"missing queries", nil},
		{"empty queries", genQueriesSQL()},
		{"non-select", genQueriesSQL("DELETE FROM sales")},
		{"mixed non-select", genQueriesSQL("SELECT 1", "UPDATE sales SET x=1")},
		{"whitespace only", genQueriesSQL("  ")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), mc, &fakeChatModel{
				script: func(_ []*schema.Message) string {
					return genQueriesOutput(c.queries, "x")
				},
			})
			if err != nil {
				t.Fatalf("NewGenQueries: %v", err)
			}
			if _, err := n.Invoke(context.Background(), &State{NL: "查一下"}); err == nil {
				t.Errorf("Invoke with queries=%v should fail", c.queries)
			}
		})
	}
}

// TestGenQueriesNodeEmptyReasonRetries 验证空 reason 触发重试，重试成功后
// ScriptAttempts 计数正确。
func TestGenQueriesNodeEmptyReasonRetries(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	calls := 0
	n, err := NewGenQueries(context.Background(), genQueriesTestConfig(1), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			switch calls {
			case 1:
				return genQueriesOutput(genQueriesSQL("SELECT 1"), "")
			case 2:
				return genQueriesOutput(genQueriesSQL("SELECT 1"), "ok")
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("NewGenQueries: %v", err)
	}
	st, err := n.Invoke(context.Background(), &State{NL: "查一下"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if calls != 2 {
		t.Errorf("model calls = %d, want 2", calls)
	}
	if st.ScriptAttempts != 2 {
		t.Errorf("ScriptAttempts = %d, want 2 (attempts includes all tries)", st.ScriptAttempts)
	}
}

// TestGenQueriesNodeHistoryPassed 验证多轮历史会传入模板提示。
func TestGenQueriesNodeHistoryPassed(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	var seenFlat string
	n, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			var sb strings.Builder
			for _, m := range msgs {
				sb.WriteString(m.Content)
			}
			seenFlat = sb.String()
			return genQueriesOutput(genQueriesSQL("SELECT 1"), "ok")
		},
	})
	if err != nil {
		t.Fatalf("NewGenQueries: %v", err)
	}
	st := &State{
		NL:      "聚类",
		History: []QA{{Question: "上次问了什么", Answer: "回答了聚类"}},
	}
	if _, err := n.Invoke(context.Background(), st); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(seenFlat, "上次问了什么") || !strings.Contains(seenFlat, "回答了聚类") {
		t.Errorf("gen_queries prompt should contain history, got:\n%s", seenFlat)
	}
}

// TestGenQueriesNodeMarkdownOutputExtracted 验证 LLM 输出含 ```json 代码块
// 围栏时能正确剥离并解析，不触发重试。
func TestGenQueriesNodeMarkdownOutputExtracted(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return "```json\n" +
				genQueriesOutput(genQueriesSQL("SELECT 1"), "md fenced output") +
				"\n```"
		},
	})
	if err != nil {
		t.Fatalf("NewGenQueries: %v", err)
	}
	st, err := n.Invoke(context.Background(), &State{NL: "查一下"})
	if err != nil {
		t.Fatalf("Invoke should succeed with md fenced output, got %v", err)
	}
	if st.ScriptAttempts != 1 {
		t.Errorf("ScriptAttempts = %d, want 1 (md fenced output must not trigger retry)", st.ScriptAttempts)
	}
	if st.ScriptReason != "md fenced output" {
		t.Errorf("ScriptReason = %q", st.ScriptReason)
	}
}

// TestGenQueriesNodeNilMetaCache 验证元数据缓存为 nil 时创建失败。
func TestGenQueriesNodeNilMetaCache(t *testing.T) {
	if _, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), nil); err == nil {
		t.Error("NewGenQueries with nil meta cache should fail, got nil error")
	}
}

// TestGenQueriesNodeInvalidInput 验证空请求与 nil 状态被拒绝。
func TestGenQueriesNodeInvalidInput(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewGenQueries(context.Background(), genQueriesTestConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return genQueriesOutput(genQueriesSQL("SELECT 1"), "x")
		},
	})
	if err != nil {
		t.Fatalf("NewGenQueries: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{}); err == nil {
		t.Error("Invoke with empty NL should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
}
