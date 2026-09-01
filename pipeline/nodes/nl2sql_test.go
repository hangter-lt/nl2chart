package nodes

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/datasource"
)

// TestBuildQAMessages 验证对话历史被转换为 Assistant/User 交替的消息序列
func TestBuildQAMessages(t *testing.T) {
	msgs := buildQAMessages([]QA{
		{Question: "q1", Answer: "a1"},
		{Question: "q2", Answer: "a2"},
	})
	if len(msgs) != 4 {
		t.Fatalf("message count = %d, want 4", len(msgs))
	}
	want := []struct {
		role    schema.RoleType
		content string
		exact   bool
	}{
		{schema.Assistant, "q1", true},
		{schema.User, "a1", false},
		{schema.Assistant, "q2", true},
		{schema.User, "a2", false},
	}
	for i, w := range want {
		if msgs[i].Role != w.role {
			t.Errorf("msgs[%d].Role = %v, want %v", i, msgs[i].Role, w.role)
		}
		switch {
		case w.exact && msgs[i].Content != w.content:
			t.Errorf("msgs[%d].Content = %q, want %q", i, msgs[i].Content, w.content)
		case !w.exact && !strings.Contains(msgs[i].Content, w.content):
			t.Errorf("msgs[%d].Content = %q, want to contain %q", i, msgs[i].Content, w.content)
		}
	}

	if got := buildQAMessages(nil); len(got) != 0 {
		t.Errorf("buildQAMessages(nil) = %d messages, want 0", len(got))
	}
}

// TestNl2SqlNodeSuccess 验证正常路径：结构化输出被写入 State
func TestNl2SqlNodeSuccess(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"data_source": "demo", "sql": "SELECT region, SUM(amount) FROM sales GROUP BY region", "reason": "按区域汇总销售额"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "各区域销售额", CandidateTables: []string{"sales"}})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(st.SQL.SQL, "SELECT region") {
		t.Errorf("SQL = %q, want SELECT on region", st.SQL.SQL)
	}
	if st.Reason != "按区域汇总销售额" {
		t.Errorf("Reason = %q", st.Reason)
	}
	if st.SqlAttempts != 1 {
		t.Errorf("SqlAttempts = %d, want 1", st.SqlAttempts)
	}
}

// TestNl2SqlNodeRetryThenSuccess 验证生成失败后重试成功并记录尝试次数
func TestNl2SqlNodeRetryThenSuccess(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	calls := 0
	n, err := NewNl2Sql(context.Background(), testConfig(1), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				// 首次输出非法写入语句，触发重试
				return `{"data_source": "demo", "sql": "DELETE FROM sales", "reason": "x"}`
			}
			return `{"data_source": "demo", "sql": "SELECT * FROM sales", "reason": "ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "查一下", CandidateTables: []string{"sales"}})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.SqlAttempts != 2 {
		t.Errorf("SqlAttempts = %d, want 2", st.SqlAttempts)
	}
	if st.SQL.SQL != "SELECT * FROM sales" {
		t.Errorf("SQL = %q", st.SQL.SQL)
	}
}

// TestNl2SqlNodeInvalidSQL 验证生成的 SQL 非法时最终报错
func TestNl2SqlNodeInvalidSQL(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"data_source": "demo", "sql": "DROP TABLE sales", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "查一下", CandidateTables: []string{"sales"}}); err == nil {
		t.Fatal("Invoke should fail on invalid SQL, got nil error")
	}
}

// TestNl2SqlNodeEmptyFields 验证 sql 或 reason 为空时触发失败
func TestNl2SqlNodeEmptyFields(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	for _, out := range []string{
		`{"data_source": "demo", "sql": "", "reason": "x"}`,
		`{"data_source": "demo", "sql": "SELECT 1", "reason": ""}`,
	} {
		n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
			script: func(_ []*schema.Message) string { return out },
		})
		if err != nil {
			t.Fatalf("NewNl2Sql: %v", err)
		}
		if _, err := n.Invoke(context.Background(), &State{NL: "查一下", CandidateTables: []string{"sales"}}); err == nil {
			t.Errorf("Invoke with output %s should fail, got nil error", out)
		}
	}
}

// TestNl2SqlNodeInvalidJSON 验证模型输出非法 JSON 时报错
func TestNl2SqlNodeInvalidJSON(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return "not json" },
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "查一下", CandidateTables: []string{"sales"}}); err == nil {
		t.Fatal("Invoke should fail on invalid JSON, got nil error")
	}
}

// TestNl2SqlNodeModelError 验证模型调用失败时错误被透传
func TestNl2SqlNodeModelError(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{err: context.DeadlineExceeded})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "查一下", CandidateTables: []string{"sales"}}); err == nil {
		t.Fatal("Invoke should fail on model error, got nil error")
	}
}

// TestNl2SqlNodeInvalidInput 验证空请求与 nil 状态被拒绝
func TestNl2SqlNodeInvalidInput(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"data_source": "demo", "sql": "SELECT 1", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{}); err == nil {
		t.Error("Invoke with empty NL should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
}

// TestNewNl2SqlNilMetaCache 验证元数据缓存为 nil 时创建失败
func TestNewNl2SqlNilMetaCache(t *testing.T) {
	if _, err := NewNl2Sql(context.Background(), testConfig(0), nil); err == nil {
		t.Error("NewNl2Sql with nil meta cache should fail, got nil error")
	}
}

// TestNl2SqlNodeCandidateTablesMode 验证有候选表时：只加载候选表明细，不加载全量
func TestNl2SqlNodeCandidateTablesMode(t *testing.T) {
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "sales", Columns: []*datasource.ColumnMeta{{Name: "amount", DataType: "decimal"}}},
		{Schema: "db", Name: "orders", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	mc := &fakeMetaCache{tables: tables}
	var seenSchema string
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			if len(msgs) > 0 {
				seenSchema = msgs[0].Content
			}
			return `{"data_source": "demo", "sql": "SELECT amount FROM sales", "reason": "ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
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
	if !strings.Contains(seenSchema, "当前时间：") {
		t.Errorf("prompt should contain current time, got:\n%s", seenSchema)
	}
	if !strings.Contains(st.SQL.SQL, "SELECT amount") {
		t.Errorf("SQL = %q", st.SQL.SQL)
	}
}

// TestNl2SqlNodeCandidateEmptyFallback 验证无候选表时：回退到全量加载
func TestNl2SqlNodeCandidateEmptyFallback(t *testing.T) {
	mc := &fakeMetaCache{tables: sampleTables()}
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"data_source": "demo", "sql": "SELECT * FROM sales", "reason": "ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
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
	if !strings.Contains(st.SQL.SQL, "SELECT * FROM sales") {
		t.Errorf("SQL = %q", st.SQL.SQL)
	}
}

// TestNl2SqlNodeFallbackOnNonCandidateTable 验证 SQL 引用候选集外表时回退到全量结构重试
func TestNl2SqlNodeFallbackOnNonCandidateTable(t *testing.T) {
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "sales", Columns: []*datasource.ColumnMeta{{Name: "amount", DataType: "decimal"}}},
		{Schema: "db", Name: "orders", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	mc := &fakeMetaCache{tables: tables}
	calls := 0
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				// 首次生成引用候选集外的 orders 表，触发回退。
				return `{"data_source": "demo", "sql": "SELECT * FROM orders", "reason": "orders table"}`
			}
			// 回退后生成引用 sales 表的有效 SQL。
			return `{"data_source": "demo", "sql": "SELECT amount FROM sales", "reason": "sales table"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "查订单", CandidateTables: []string{"sales"}})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if calls != 2 {
		t.Errorf("generate calls = %d, want 2 (main + fallback)", calls)
	}
	// 回退时应调用 GetAllTables 加载全量。
	if mc.allTablesCalls != 1 {
		t.Errorf("GetAllTables calls = %d, want 1 (fallback)", mc.allTablesCalls)
	}
	if !strings.Contains(st.SQL.SQL, "SELECT amount FROM sales") {
		t.Errorf("SQL = %q, want fallback result", st.SQL.SQL)
	}
	if st.SqlAttempts != 2 {
		t.Errorf("SqlAttempts = %d, want 2", st.SqlAttempts)
	}
}

// TestNl2SqlNodeFallbackStillFails 验证回退后仍生成非法 SQL 时返回错误
func TestNl2SqlNodeFallbackStillFails(t *testing.T) {
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "sales", Columns: []*datasource.ColumnMeta{{Name: "amount", DataType: "decimal"}}},
		{Schema: "db", Name: "orders", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	mc := &fakeMetaCache{tables: tables}
	calls := 0
	n, err := NewNl2Sql(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				// 首次引用候选集外的表，触发回退。
				return `{"data_source": "demo", "sql": "SELECT * FROM orders", "reason": "x"}`
			}
			// 回退后生成非法 SQL（DROP），应返回错误。
			return `{"data_source": "demo", "sql": "DROP TABLE sales", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewNl2Sql: %v", err)
	}

	_, err = n.Invoke(context.Background(), &State{NL: "查订单", CandidateTables: []string{"sales"}})
	if err == nil {
		t.Fatal("Invoke should fail when fallback generates invalid SQL, got nil error")
	}
	if !strings.Contains(err.Error(), "fallback generation failed") {
		t.Errorf("error should mention fallback failure, got %v", err)
	}
}
