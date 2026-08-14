package nodes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/datasource"
)

// TestClassifyByKeywords 验证关键词规则兜底：命中复杂度关键词 → python，否则 → sql
func TestClassifyByKeywords(t *testing.T) {
	cases := []struct {
		nl   string
		want string
	}{
		{nl: "统计近6个月华东区各产品的销售额", want: ModeSQL},
		{nl: "对近一年各品类销量做 KMeans 聚类分析", want: ModePython},
		{nl: "分析销售额与广告投入的相关性", want: ModePython},
		{nl: "计算各产品的滚动平均", want: ModePython},
		{nl: "做一张透视表统计", want: ModePython},
		{nl: "对销售数据做异常检测", want: ModePython},
		{nl: "hello world", want: ModeSQL},
		{nl: "", want: ModeSQL},
	}
	for _, c := range cases {
		if got := classifyByKeywords(c.nl); got != c.want {
			t.Errorf("classifyByKeywords(%q) = %q, want %q", c.nl, got, c.want)
		}
	}
}

// TestRouterNodeSimpleToSQL 验证简单请求被分类为 sql 并写入 State
func TestRouterNodeSimpleToSQL(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "sql", "reason": "简单聚合，单条 SQL 可表达"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计近6个月华东区各产品的销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Mode != ModeSQL {
		t.Errorf("Mode = %q, want sql", st.Mode)
	}
	if st.Reason != "简单聚合，单条 SQL 可表达" {
		t.Errorf("Reason = %q", st.Reason)
	}
	if mc.manifestCalls != 1 {
		t.Errorf("manifest calls = %d, want 1", mc.manifestCalls)
	}
}

// TestRouterNodeComplexToPython 验证复杂请求被分类为 python 并写入 State
func TestRouterNodeComplexToPython(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "python", "reason": "需要 KMeans 聚类，SQL 无法实现"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "对近一年各品类销量做 KMeans 聚类分析"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Mode != ModePython {
		t.Errorf("Mode = %q, want python", st.Mode)
	}
	if st.Reason != "需要 KMeans 聚类，SQL 无法实现" {
		t.Errorf("Reason = %q", st.Reason)
	}
}

// TestRouterNodeUppercaseModeAccepted 验证模型输出大写 mode 被归一化为小写并接受
func TestRouterNodeUppercaseModeAccepted(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "SQL", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Mode != ModeSQL {
		t.Errorf("Mode = %q, want sql", st.Mode)
	}
}

// TestRouterNodeInvalidOutputKeywordFallback 验证 LLM 输出非法 JSON 时按关键词
// 兜底：请求命中复杂度关键词 → python，不阻断主链路
func TestRouterNodeInvalidOutputKeywordFallback(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return "not a json" },
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "对销量做聚类分析"})
	if err != nil {
		t.Fatalf("Invoke should not fail when keyword fallback applies, got %v", err)
	}
	if st.Mode != ModePython {
		t.Errorf("Mode = %q, want python via keyword fallback", st.Mode)
	}
	if !strings.Contains(st.Reason, "fallback by keywords") {
		t.Errorf("Reason should mention keyword fallback, got %q", st.Reason)
	}
}

// TestRouterNodeInvalidModeFallback 验证 mode 越界时按关键词兜底
func TestRouterNodeInvalidModeFallback(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "ruby", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "做主成分分析"})
	if err != nil {
		t.Fatalf("Invoke should not fail when keyword fallback applies, got %v", err)
	}
	if st.Mode != ModePython {
		t.Errorf("Mode = %q, want python via keyword fallback", st.Mode)
	}
}

// TestRouterNodeKeywordFallbackToSQL 验证兜底失败（无关键词命中）回退 sql
func TestRouterNodeKeywordFallbackToSQL(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return "not a json" },
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计近6个月销售额"})
	if err != nil {
		t.Fatalf("Invoke should not fail on sql fallback, got %v", err)
	}
	if st.Mode != ModeSQL {
		t.Errorf("Mode = %q, want sql fallback", st.Mode)
	}
}

// TestRouterNodeRetryThenSuccess 验证分类失败后重试成功（按配置最多重试次数）
func TestRouterNodeRetryThenSuccess(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	calls := 0
	n, err := NewRouter(context.Background(), testConfig(1), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			calls++
			if calls == 1 {
				// 首次输出非法 mode，触发重试。
				return `{"mode": "unknown", "reason": "x"}`
			}
			return `{"mode": "sql", "reason": "ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if calls != 2 {
		t.Errorf("generate calls = %d, want 2", calls)
	}
	if st.Mode != ModeSQL {
		t.Errorf("Mode = %q, want sql after retry", st.Mode)
	}
}

// TestRouterNodeModelErrorFallback 验证模型调用失败且重试耗尽时按关键词兜底
func TestRouterNodeModelErrorFallback(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		err: context.DeadlineExceeded,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "对销量做回归分析"})
	if err != nil {
		t.Fatalf("Invoke should not fail when keyword fallback applies, got %v", err)
	}
	if st.Mode != ModePython {
		t.Errorf("Mode = %q, want python via keyword fallback", st.Mode)
	}
}

// TestRouterNodeMetaCacheErrorFallback 验证元数据加载失败时回退 sql，不阻断主链路
func TestRouterNodeMetaCacheErrorFallback(t *testing.T) {
	mc := &fakeMetaCache{manifestErr: context.DeadlineExceeded}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"mode": "sql", "reason": "x"}` },
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "对销量做聚类分析"})
	if err != nil {
		t.Fatalf("Invoke should not fail on manifest error, got %v", err)
	}
	if st.Mode != ModeSQL {
		t.Errorf("Mode = %q, want sql fallback on manifest error", st.Mode)
	}
	if !strings.Contains(st.Reason, "fallback to sql") {
		t.Errorf("Reason should mention sql fallback, got %q", st.Reason)
	}
}

// TestRouterNodeCandidateTablesFiltered 验证有候选表时仅将候选表的 manifest 放入系统提示
func TestRouterNodeCandidateTablesFiltered(t *testing.T) {
	manifests := []*datasource.TableManifest{
		{Schema: "db", Name: "sales", Comment: "销售表", ColumnCount: 2, ColumnKeywords: []string{"销售额"}},
		{Schema: "db", Name: "orders", Comment: "订单表", ColumnCount: 2, ColumnKeywords: []string{"订单"}},
	}
	mc := &fakeMetaCache{manifests: manifests, tables: sampleTables()}
	var seenSystem string
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			if len(msgs) > 0 {
				seenSystem = msgs[0].Content
			}
			return `{"mode": "sql", "reason": "ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计销售额", CandidateTables: []string{"sales"}})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Mode != ModeSQL {
		t.Errorf("Mode = %q, want sql", st.Mode)
	}
	if mc.manifestCalls != 1 {
		t.Errorf("manifest calls = %d, want 1", mc.manifestCalls)
	}
	if !strings.Contains(seenSystem, "TABLE db.sales") {
		t.Errorf("system message should contain candidate sales manifest, got:\n%s", seenSystem)
	}
	if strings.Contains(seenSystem, "TABLE db.orders") {
		t.Errorf("system message should not contain non-candidate orders manifest, got:\n%s", seenSystem)
	}
}

// TestRouterNodeNoCandidateTablesFullManifest 验证无候选表时使用全量 manifest
func TestRouterNodeNoCandidateTablesFullManifest(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	var seenSystem string
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			if len(msgs) > 0 {
				seenSystem = msgs[0].Content
			}
			return `{"mode": "sql", "reason": "ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "统计销售额"}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(seenSystem, "TABLE demo.nl2chart_demo.sales -- 销售明细表 (2 columns, keywords: 区域,销售额)") {
		t.Errorf("system message should contain full manifest, got:\n%s", seenSystem)
	}
}

// TestRouterNodeInvalidInput 验证空请求与 nil 状态被拒绝
func TestRouterNodeInvalidInput(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return `{"mode": "sql", "reason": "x"}` },
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{}); err == nil {
		t.Error("Invoke with empty NL should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
}

// TestNewRouterNilMetaCache 验证元数据缓存为 nil 时创建失败
func TestNewRouterNilMetaCache(t *testing.T) {
	if _, err := NewRouter(context.Background(), testConfig(0), nil); err == nil {
		t.Error("NewRouter with nil meta cache should fail, got nil error")
	}
}

// TestRouterNodeHistoryPassedToPrompt 验证多轮历史会被正确组装并传入模型提示。
func TestRouterNodeHistoryPassedToPrompt(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	var seenFlat string
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(msgs []*schema.Message) string {
			var sb strings.Builder
			for _, m := range msgs {
				sb.WriteString(m.Content)
				sb.WriteString("|")
			}
			seenFlat = sb.String()
			return `{"mode": "sql", "reason": "ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	history := []QA{
		{Question: "上一轮问题", Answer: "上一轮回答"},
	}
	st := &State{NL: "统计销售额", History: history}
	if _, err := n.Invoke(context.Background(), st); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(seenFlat, "上一轮问题") || !strings.Contains(seenFlat, "上一轮回答") {
		t.Errorf("history QA should appear in model messages, got:\n%s", seenFlat)
	}
}

// TestRouterNodeTemplateFormatFallbackSQL 验证两类关键词兜底/回退路径：
//   - 模型返回非法 JSON，且 NL 无复杂度关键词命中 → 按关键词兜底为 sql
//   - 候选表完全不在 manifest 中（过滤后空）仍可渲染成功、不阻断主链路
func TestRouterNodeTemplateFormatFallbackSQL(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	// A) 模型输出非法 JSON：NL 不包含任何复杂度关键词 → 关键词兜底 sql。
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return "not a json at all" },
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	st, err := n.Invoke(context.Background(), &State{NL: "简单查一下各区域销售总额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Mode != ModeSQL {
		t.Errorf("Mode = %q, want sql via keyword fallback", st.Mode)
	}
	if !strings.Contains(st.Reason, "fallback by keywords") {
		t.Errorf("Reason should mention keyword fallback, got %q", st.Reason)
	}

	// B) 候选表不在 manifest 中：过滤后 manifest 为空，但模板仍可渲染；
	//    模型返回合法 json → 不触发回退，尊重模型判定。
	n2, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "sql", "reason": "filtered manifest ok"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter#2: %v", err)
	}
	st2, err := n2.Invoke(context.Background(), &State{NL: "查 unknown", CandidateTables: []string{"non_existent_table"}})
	if err != nil {
		t.Fatalf("Invoke#2: %v", err)
	}
	if st2.Mode != ModeSQL || st2.Reason != "filtered manifest ok" {
		t.Errorf("filtered manifest should still route normally: mode=%q reason=%q", st2.Mode, st2.Reason)
	}
}

// TestClassifyPresentByKeywords 验证呈现形式关键词兜底：图表词→chart、
// 表格词→table、单值强词→raw，否则默认 chart
func TestClassifyPresentByKeywords(t *testing.T) {
	cases := []struct {
		nl   string
		want string
	}{
		{nl: "统计销售额", want: PresentChart},
		{nl: "画一张柱状图", want: PresentChart},
		{nl: "列出所有订单明细", want: PresentTable},
		{nl: "给我一张清单", want: PresentTable},
		{nl: "总销售额是多少", want: PresentRaw},
		{nl: "各区域平均销量", want: PresentRaw},
		{nl: "hello world", want: PresentChart},
		{nl: "", want: PresentChart},
	}
	for _, c := range cases {
		if got := classifyPresentByKeywords(c.nl); got != c.want {
			t.Errorf("classifyPresentByKeywords(%q) = %q, want %q", c.nl, got, c.want)
		}
	}
}

// TestExplicitPresent 验证显式强意图词检测：图表强词优先于表格强词，未命中返回空串
func TestExplicitPresent(t *testing.T) {
	cases := []struct {
		nl   string
		want string
	}{
		{nl: "把各区域销售额画成柱状图", want: PresentChart},
		{nl: "画个图表看看", want: PresentChart},
		{nl: "列出订单明细", want: PresentTable},
		{nl: "给我一份列表", want: PresentTable},
		{nl: "表格里画图", want: PresentChart}, // 图表强词优先
		{nl: "统计各区域销售额", want: ""},
		{nl: "平均销售额趋势", want: ""}, // 单值词不强覆盖，避免误伤
	}
	for _, c := range cases {
		if got := explicitPresent(c.nl); got != c.want {
			t.Errorf("explicitPresent(%q) = %q, want %q", c.nl, got, c.want)
		}
	}
}

// TestRouterNodePresentTable 验证 LLM 判定 present=table 并写入 State
func TestRouterNodePresentTable(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "sql", "present": "table", "reason": "明细列表"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "列出所有订单"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Present != PresentTable {
		t.Errorf("Present = %q, want table", st.Present)
	}
}

// TestRouterNodePresentMissingDefaultsChart 验证 present 缺失时默认 chart（兼容旧输出）
func TestRouterNodePresentMissingDefaultsChart(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "sql", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Present != PresentChart {
		t.Errorf("Present = %q, want default chart", st.Present)
	}
}

// TestRouterNodePresentInvalidDefaultsChart 验证 present 越界时默认 chart
func TestRouterNodePresentInvalidDefaultsChart(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "sql", "present": "video", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "统计销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Present != PresentChart {
		t.Errorf("Present = %q, want default chart", st.Present)
	}
}

// TestRouterNodeExplicitChartOverridesLLM 验证用户显式要求图表时硬覆盖 LLM 的
// table 判定：即使 LLM 输出 present=table，请求含强图表词仍强制 chart
func TestRouterNodeExplicitChartOverridesLLM(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "sql", "present": "table", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "把订单列表画成柱状图"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Present != PresentChart {
		t.Errorf("Present = %q, want chart (explicit user intent overrides)", st.Present)
	}
}

// TestRouterNodeExplicitTableOverridesLLM 验证用户显式要求表格时硬覆盖 LLM 的
// chart 判定
func TestRouterNodeExplicitTableOverridesLLM(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string {
			return `{"mode": "sql", "present": "chart", "reason": "x"}`
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "我要订单的明细列表"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Present != PresentTable {
		t.Errorf("Present = %q, want table (explicit user intent overrides)", st.Present)
	}
}

// TestRouterNodePresentKeywordFallback 验证 LLM 输出非法 JSON 时，关键词兜底
// 同时判定 mode 与 present
func TestRouterNodePresentKeywordFallback(t *testing.T) {
	mc := &fakeMetaCache{manifests: sampleManifests(), tables: sampleTables()}
	n, err := NewRouter(context.Background(), testConfig(0), mc, &fakeChatModel{
		script: func(_ []*schema.Message) string { return "not a json" },
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "列出所有订单明细"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Present != PresentTable {
		t.Errorf("Present = %q, want table via keyword fallback", st.Present)
	}
}

// TestStateJSONRoundTrip 验证 State JSON round-trip 后关键字段保持一致。
// 覆盖 sql / python 两种 mode 的字段，确保中间状态可序列化（便于调试与日志）。
func TestStateJSONRoundTrip(t *testing.T) {
	orig := &State{
		NL:              "做聚类分析",
		History:         []QA{{Question: "q", Answer: "a"}},
		Clear:           true,
		CandidateTables: []string{"sales", "orders"},
		SQL:             ScriptQuery{DataSource: "demo", SQL: "SELECT * FROM sales"},
		Reason:          "router reason",
		SqlAttempts:     1,
		Mode:            ModePython,
		Present:         PresentRaw,
		Script:          "import json\nprint(1)",
		ScriptReason:    "gen_analysis reason",
		ScriptAttempts:  2,
		ScriptFile:      "script_123_abc.py",
		Result: &datasource.QueryResult{
			Columns:    []string{"a", "b"},
			Types:      []datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
			Rows:       [][]any{{"x", int64(1)}},
			TotalCount: 1,
		},
	}
	b, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("Marshal State: %v", err)
	}
	var got State
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("Unmarshal State: %v", err)
	}
	if got.NL != orig.NL || got.Mode != orig.Mode || got.Present != orig.Present || got.Script != orig.Script || got.ScriptFile != orig.ScriptFile {
		t.Errorf("round-trip mismatch: orig=%#v got=%#v", orig, got)
	}
	if len(got.History) != 1 || got.History[0].Question != "q" {
		t.Errorf("history round-trip failed: %+v", got.History)
	}
	if got.Result == nil || got.Result.TotalCount != 1 || len(got.Result.Rows) != 1 {
		t.Errorf("result round-trip failed: %+v", got.Result)
	}
}

// TestStatePasswordNotSerialized 验证 State 中不含密码字段：JSON 序列化后
// 明文密码绝不应该出现（即确保密码从未直接写入 State 结构，仅通过环境变量注入）。
func TestStatePasswordNotSerialized(t *testing.T) {
	st := &State{
		NL:     "各区域销售额",
		Script: "import os\npw = os.environ['DB_PASSWORD']\nprint(pw)",
		Mode:   ModePython,
	}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	s := string(b)
	// 典型敏感词不应该出现在 State JSON 自身里（Script 是业务字段，单独审查）。
	for _, word := range []string{`"password"`, `"pwd"`, `"secret"`} {
		if strings.Contains(strings.ToLower(s), word) {
			t.Errorf("State JSON should not contain sensitive key %q, got: %s", word, s)
		}
	}
}
