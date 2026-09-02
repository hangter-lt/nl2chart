package nodes

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

// TestExtractJSON 验证从模型输出中提取 JSON 的各种形态
func TestExtractJSON(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain json", in: `{"a":1}`, want: `{"a":1}`},
		{name: "fenced json", in: "```json\n{\"a\":1}\n```", want: `{"a":1}`},
		{name: "fenced without lang", in: "```\n{\"a\":1}\n```", want: `{"a":1}`},
		{name: "text before and after", in: "here is {\"a\":1} done", want: `{"a":1}`},
		{name: "nested braces", in: `{"a":{"b":2}}`, want: `{"a":{"b":2}}`},
		{name: "leading newline", in: "\n\n{\"a\":1}\n", want: `{"a":1}`},
		{name: "no braces", in: "plain text", want: "plain text"},
		{name: "empty input", in: "   ", want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := extractJSON(c.in); got != c.want {
				t.Errorf("extractJSON(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestBuildClarifyMessages 验证澄清消息的结构：系统提示（含 manifest 头信息） + 历史 + 当前请求
func TestBuildClarifyMessages(t *testing.T) {
	st := &State{
		NL:      "统计销售额",
		History: []QA{{Question: "时间范围?", Answer: "近6个月"}},
	}
	msgs := buildClarifyMessages(st, sampleManifests())

	if len(msgs) != 4 {
		t.Fatalf("message count = %d, want 4", len(msgs))
	}
	if msgs[0].Role != schema.System {
		t.Errorf("msgs[0].Role = %v, want system", msgs[0].Role)
	}
	// 系统提示应包含候选表字段说明与 manifest 头信息（不含完整列结构）。
	if !strings.Contains(msgs[0].Content, "candidate_tables") {
		t.Errorf("system message should mention candidate_tables, got:\n%s", msgs[0].Content)
	}
	if !strings.Contains(msgs[0].Content, "TABLE demo.nl2chart_demo.sales -- 销售明细表 (2 columns, keywords: 区域,销售额)") {
		t.Errorf("system message should contain manifest header, got:\n%s", msgs[0].Content)
	}
	// manifest 模式下不应出现完整列结构。
	if strings.Contains(msgs[0].Content, "- region (varchar)") {
		t.Errorf("system message should not contain full column details, got:\n%s", msgs[0].Content)
	}
	if !strings.Contains(msgs[0].Content, "当前时间：") {
		t.Errorf("system message should contain current time, got:\n%s", msgs[0].Content)
	}
	// 时间策略：涉时间强制追问、禁止默认兜底、不涉时间不追问。
	if !strings.Contains(msgs[0].Content, "时间范围按以下规则") {
		t.Errorf("system message should contain time policy rules, got:\n%s", msgs[0].Content)
	}
	if !strings.Contains(msgs[0].Content, "默认时间范围") {
		t.Errorf("system message should forbid default time range, got:\n%s", msgs[0].Content)
	}
	if !strings.Contains(msgs[0].Content, "不要追问时间") {
		t.Errorf("system message should not ask time for non-time requests, got:\n%s", msgs[0].Content)
	}
	// 已明确的时间范围（如"本月""去年"）应视为已提供，不得追问；仅未提供/含糊才追问。
	if !strings.Contains(msgs[0].Content, "已给出明确时间范围") {
		t.Errorf("system message should treat explicit time ranges as provided, got:\n%s", msgs[0].Content)
	}
	if !strings.Contains(msgs[0].Content, "未提供时间范围或范围含糊") {
		t.Errorf("system message should only ask when time range is missing or ambiguous, got:\n%s", msgs[0].Content)
	}
	if msgs[1].Role != schema.Assistant || msgs[1].Content != "时间范围?" {
		t.Errorf("msgs[1] = %v %q, want assistant question", msgs[1].Role, msgs[1].Content)
	}
	if msgs[2].Role != schema.User || !strings.Contains(msgs[2].Content, "近6个月") {
		t.Errorf("msgs[2] = %v %q, want user answer", msgs[2].Role, msgs[2].Content)
	}
	if msgs[3].Role != schema.User || !strings.Contains(msgs[3].Content, "统计销售额") {
		t.Errorf("msgs[3] = %v %q, want current request", msgs[3].Role, msgs[3].Content)
	}
}

// TestClarifyNodeClear 验证清晰意图直接放行
func TestClarifyNodeClear(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"clear": true, "questions": []}` },
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计近6个月销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !st.Clear {
		t.Error("Clear = false, want true")
	}
	if len(st.Questions) != 0 {
		t.Errorf("Questions = %v, want empty", st.Questions)
	}
	if mc.manifestCalls != 1 {
		t.Errorf("manifest calls = %d, want 1", mc.manifestCalls)
	}
}

// TestClarifyNodeUnclear 验证模糊意图返回澄清问题
func TestClarifyNodeUnclear(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"clear": false, "questions": ["请提供统计的时间范围"]}`
		},
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Clear {
		t.Error("Clear = true, want false")
	}
	if len(st.Questions) != 1 || st.Questions[0] != "请提供统计的时间范围" {
		t.Errorf("Questions = %v, want single clarifying question", st.Questions)
	}
}

// TestClarifyNodeUnclearWithoutQuestions 验证判定不清晰却无追问问题时报错
func TestClarifyNodeUnclearWithoutQuestions(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"clear": false, "questions": []}` },
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "统计销售额"}); err == nil {
		t.Fatal("Invoke should fail when unclear without questions, got nil error")
	}
}

// TestClarifyNodeInvalidJSON 验证模型输出非法 JSON 时报错
func TestClarifyNodeInvalidJSON(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return "not a json" },
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "统计销售额"}); err == nil {
		t.Fatal("Invoke should fail on invalid JSON, got nil error")
	}
}

// TestClarifyNodeModelError 验证模型调用失败时错误被透传
func TestClarifyNodeModelError(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		err: context.DeadlineExceeded,
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	_, err = n.Invoke(context.Background(), &State{NL: "统计销售额"})
	if err == nil {
		t.Fatal("Invoke should fail on model error, got nil error")
	}
	if !strings.Contains(err.Error(), "clarify: generate") {
		t.Errorf("error should be wrapped with node context, got %v", err)
	}
}

// TestClarifyNodeManifestError 验证 manifest 加载失败时报错
func TestClarifyNodeManifestError(t *testing.T) {
	mc := &fakeMetaCache{manifestErr: context.DeadlineExceeded}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"clear": true, "questions": []}` },
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "统计销售额"}); err == nil {
		t.Fatal("Invoke should fail on manifest error, got nil error")
	}
}

// TestClarifyNodeInvalidInput 验证空请求与 nil 状态被拒绝
func TestClarifyNodeInvalidInput(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"clear": true, "questions": []}` },
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{}); err == nil {
		t.Error("Invoke with empty NL should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
}

// TestNewClarifyNilMetaCache 验证元数据缓存为 nil 时创建失败
func TestNewClarifyNilMetaCache(t *testing.T) {
	if _, err := NewClarify(context.Background(), testConfig(0), nil); err == nil {
		t.Error("NewClarify with nil meta cache should fail, got nil error")
	}
}

// TestClarifyNodeCandidateTablesStored 验证 LLM 返回的 candidate_tables 被存入 State
func TestClarifyNodeCandidateTablesStored(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"clear": false, "questions": ["请提供时间范围"], "candidate_tables": ["sales", "orders"]}`
		},
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if len(st.CandidateTables) != 2 || st.CandidateTables[0] != "sales" || st.CandidateTables[1] != "orders" {
		t.Errorf("CandidateTables = %v, want [sales orders]", st.CandidateTables)
	}
}

// TestClarifyNodeCandidateTablesEmptyOk 验证 LLM 返回空 candidate_tables 时不报错
func TestClarifyNodeCandidateTablesEmptyOk(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewClarify(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"clear": true, "questions": [], "candidate_tables": []}`
		},
	})
	if err != nil {
		t.Fatalf("NewClarify: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计近6个月销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !st.Clear {
		t.Error("Clear = false, want true")
	}
	if len(st.CandidateTables) != 0 {
		t.Errorf("CandidateTables = %v, want empty", st.CandidateTables)
	}
}
