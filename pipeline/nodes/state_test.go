package nodes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestResolveChatModelProvided 验证显式传入的模型被优先使用
func TestResolveChatModelProvided(t *testing.T) {
	fake := &fakeChatModel{}
	got, err := resolveChatModel(context.Background(), testConfig(0), fake)
	if err != nil {
		t.Fatalf("resolveChatModel: %v", err)
	}
	if got != fake {
		t.Error("resolveChatModel should return the provided model")
	}
}

// TestResolveChatModelNilProvided 验证未传模型时按配置创建
func TestResolveChatModelNilProvided(t *testing.T) {
	got, err := resolveChatModel(context.Background(), testConfig(0))
	if err != nil {
		t.Fatalf("resolveChatModel: %v", err)
	}
	if got == nil {
		t.Fatal("resolveChatModel should create a model from config")
	}
}

// TestResolveChatModelMissingAPIKey 验证配置缺 API Key 时创建失败
func TestResolveChatModelMissingAPIKey(t *testing.T) {
	cfg := testConfig(0)
	cfg.Model.APIKey = ""
	if _, err := resolveChatModel(context.Background(), cfg); err == nil {
		t.Error("resolveChatModel with empty api_key should fail, got nil error")
	}
}

// TestStateFields 验证 State 关键字段类型契约（防止误改导致下游断裂）
func TestStateFields(t *testing.T) {
	st := &State{
		NL:              "统计销售额",
		History:         []QA{{Question: "q", Answer: "a"}},
		Clear:           true,
		Questions:       []string{"q1"},
		CandidateTables: []string{"sales", "orders"},
		SQL:             ScriptQuery{DataSource: "demo", SQL: "SELECT 1"},
		Reason:          "r",
		SqlAttempts:     3,
	}
	if st.NL != "统计销售额" || !st.Clear || st.SqlAttempts != 3 {
		t.Errorf("unexpected State field values: %+v", st)
	}
	if st.SQL.DataSource != "demo" || st.SQL.SQL != "SELECT 1" {
		t.Errorf("unexpected SQL: %+v", st.SQL)
	}
	if len(st.History) != 1 || st.History[0].Question != "q" {
		t.Errorf("unexpected History: %+v", st.History)
	}
	if len(st.CandidateTables) != 2 || st.CandidateTables[0] != "sales" || st.CandidateTables[1] != "orders" {
		t.Errorf("unexpected CandidateTables: %+v", st.CandidateTables)
	}
}

// TestStateJSONSerialization 验证 State 新增字段不影响现有 JSON 契约：
// ScriptQueries 正常序列化，ScriptInputData 因 json:"-" 被排除。
func TestStateJSONSerialization(t *testing.T) {
	st := &State{
		NL:              "统计销售额",
		ScriptQueries:   []ScriptQuery{sq("demo", "SELECT 1"), sq("demo", "SELECT 2")},
		ScriptInputData: []byte(`{"rows":[]}`),
	}
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	str := string(data)
	if !strings.Contains(str, `"script_queries":`) {
		t.Errorf("JSON should contain script_queries, got %s", str)
	}
	if strings.Contains(str, "ScriptInputData") || strings.Contains(str, `"rows":[]`) {
		t.Errorf("ScriptInputData should not appear in JSON, got %s", str)
	}

	// 反序列化后 ScriptQueries 应被恢复，ScriptInputData 保持零值。
	var parsed State
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if len(parsed.ScriptQueries) != 2 || parsed.ScriptQueries[0].DataSource != "demo" || parsed.ScriptQueries[0].SQL != "SELECT 1" {
		t.Errorf("ScriptQueries after unmarshal = %v", parsed.ScriptQueries)
	}
	if len(parsed.ScriptInputData) != 0 {
		t.Errorf("ScriptInputData after unmarshal = %q, want empty", parsed.ScriptInputData)
	}
}
