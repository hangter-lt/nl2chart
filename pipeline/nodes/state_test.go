package nodes

import (
	"context"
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
		SQL:             "SELECT 1",
		Reason:          "r",
		SqlAttempts:     3,
	}
	if st.NL != "统计销售额" || !st.Clear || st.SqlAttempts != 3 {
		t.Errorf("unexpected State field values: %+v", st)
	}
	if len(st.History) != 1 || st.History[0].Question != "q" {
		t.Errorf("unexpected History: %+v", st.History)
	}
	if len(st.CandidateTables) != 2 || st.CandidateTables[0] != "sales" || st.CandidateTables[1] != "orders" {
		t.Errorf("unexpected CandidateTables: %+v", st.CandidateTables)
	}
}
