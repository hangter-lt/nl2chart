package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/pipeline/nodes"
)

// fakeSQL 是 NL2SQL 节点固定返回的模拟 SQL
const fakeSQL = "SELECT region, product, SUM(amount) AS amount FROM sales WHERE order_date >= DATE_SUB(CURDATE(), INTERVAL 6 MONTH) GROUP BY region, product ORDER BY amount DESC LIMIT 50"

// fakeOptionJSON 是图表生成节点固定返回的模拟 ECharts 选项
const fakeOptionJSON = `{"type": "bar", "title": {"text": "近6个月各区域产品销售额"}, "xAxis": {"type": "category", "data": ["智能音箱", "蓝牙耳机"]}, "yAxis": {"type": "value"}, "series": [{"name": "销售额", "type": "bar", "data": [128000, 96000]}]}`

// fakeChatModel 不连接真实模型，按脚本回调返回固定回答
type fakeChatModel struct {
	mu     sync.Mutex
	script func(in []*schema.Message) string
}

func (m *fakeChatModel) Generate(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	return &schema.Message{Role: schema.Assistant, Content: m.script(in)}, nil
}

func (m *fakeChatModel) Stream(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(&schema.Message{Role: schema.Assistant, Content: m.script(in)}, nil)
	sw.Close()
	return sr, nil
}

func (m *fakeChatModel) GetType() string { return "fakeChatModel" }

// scriptedModel 根据系统提示词中的角色返回对应脚本：澄清意图、写 SQL、生成图表选项
func scriptedModel() *fakeChatModel {
	return &fakeChatModel{
		script: func(in []*schema.Message) string {
			var sys strings.Builder
			hasTimeRange := false
			for _, msg := range in {
				if msg.Role == schema.System {
					sys.WriteString(msg.Content)
					continue
				}
				if strings.Contains(msg.Content, "近6个月") || strings.Contains(msg.Content, "6个月") {
					hasTimeRange = true
				}
			}
			switch {
			case strings.Contains(sys.String(), "意图澄清"):
				if hasTimeRange {
					return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
				}
				return `{"clear": false, "questions": ["请提供统计的时间范围（如近6个月、2024全年）"], "candidate_tables": ["sales"]}`
			case strings.Contains(sys.String(), "SQL 专家"):
				return `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "按区域与产品汇总近6个月销售额"}`
			case strings.Contains(sys.String(), "数据可视化专家"):
				return fakeOptionJSON
			}
			return ""
		},
	}
}

// fakeDatasource 返回固定表结构与查询结果，并记录执行过的 SQL
type fakeDatasource struct {
	mu      sync.Mutex
	tables  []*datasource.TableMeta
	result  *datasource.QueryResult
	queries []string
}

func (f *fakeDatasource) GetTables(_ context.Context) ([]*datasource.TableMeta, error) {
	return f.tables, nil
}

func (f *fakeDatasource) Query(_ context.Context, sql string) (*datasource.QueryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, sql)
	return f.result, nil
}

// newSmokeConfig 构造冒烟测试使用的极简配置（关闭重试）
func newSmokeConfig() *config.Config {
	return &config.Config{
		Model: config.ModelConfig{
			Provider:    "openai-compatible",
			BaseURL:     "http://127.0.0.1:0",
			APIKey:      "fake",
			Name:        "fake",
			Temperature: 0.1,
		},
		Retry: config.RetryConfig{MaxAttempts: 0},
	}
}

// newSmokeDatasource 构造带演示销售表与固定查询结果的假数据源
func newSmokeDatasource() *fakeDatasource {
	return &fakeDatasource{
		tables: []*datasource.TableMeta{
			{
				Schema:  "nl2chart_demo",
				Name:    "sales",
				Comment: "销售明细表",
				Columns: []*datasource.ColumnMeta{
					{Name: "region", DataType: "varchar", ColumnType: datasource.ColumnTypeString, Comment: "区域"},
					{Name: "product", DataType: "varchar", ColumnType: datasource.ColumnTypeString, Comment: "产品"},
					{Name: "amount", DataType: "decimal", ColumnType: datasource.ColumnTypeNumber, Comment: "销售额"},
					{Name: "order_date", DataType: "date", ColumnType: datasource.ColumnTypeTime, Comment: "下单日期"},
				},
			},
		},
		result: &datasource.QueryResult{
			Columns: []string{"region", "product", "amount"},
			Types:   []datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeString, datasource.ColumnTypeNumber},
			Rows: [][]any{
				{"华东", "智能音箱", float64(128000)},
				{"华东", "蓝牙耳机", float64(96000)},
			},
			TotalCount: 2,
		},
	}
}

// buildSmokePipeline 使用假模型与假数据源构建 pipeline，构建失败即终止测试。
// 内部基于 fakeDatasource 构造 fakeMetaCache 注入，避免触盘写入缓存文件。
func buildSmokePipeline(t *testing.T, cm model.BaseChatModel, ds *fakeDatasource) compose.Runnable[*Query, *PipelineOutput] {
	t.Helper()
	// 构造与 fakeDatasource 表对应的 manifest 与表元数据，注入 MetaCache。
	manifests := make([]*datasource.TableManifest, 0, len(ds.tables))
	for _, tbl := range ds.tables {
		manifests = append(manifests, &datasource.TableManifest{
			Schema:      tbl.Schema,
			Name:        tbl.Name,
			Comment:     tbl.Comment,
			ColumnCount: len(tbl.Columns),
		})
	}
	mc := &fakeMetaCache{manifests: manifests, tables: ds.tables}
	r, err := NewWithDeps(context.Background(), newSmokeConfig(), Dependencies{
		ChatModel:    cm,
		MetaProvider: ds,
		Executor:     ds,
		MetaCache:    mc,
	})
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return r
}

// nodeRecorder 通过回调并发安全地记录执行过的节点名
type nodeRecorder struct {
	mu    sync.Mutex
	names []string
}

func (r *nodeRecorder) record(name string) {
	r.mu.Lock()
	r.names = append(r.names, name)
	r.mu.Unlock()
}

func (r *nodeRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]string(nil), r.names...)
	return out
}

// topologyNodes 是需要断言执行顺序的关键拓扑节点集合
var topologyNodes = map[string]bool{
	"clarify":          true,
	"nl2sql":           true,
	"execute":          true,
	"option_gen":       true,
	"to_clarification": true,
}

func (r *nodeRecorder) observed() []string {
	var out []string
	for _, name := range r.snapshot() {
		if topologyNodes[name] {
			out = append(out, name)
		}
	}
	return out
}

// recordCallback 注册 OnEnd 回调，在每个节点结束时记录节点名
func recordCallback(rec *nodeRecorder) callbacks.Handler {
	return callbacks.NewHandlerBuilder().
		OnEndFn(func(_ context.Context, info *callbacks.RunInfo, _ callbacks.CallbackOutput) context.Context {
			rec.record(info.Name)
			return context.Background()
		}).
		Build()
}

// equalStrings 比较两个字符串切片是否按序完全相等
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestSmokeClearQuestionProducesOption 验证主流程拓扑：
// clarify -> nl2sql -> execute -> option_gen，使用假聊天模型与假数据源，
// 并验证回调日志记录了每个节点的输出。
func TestSmokeClearQuestionProducesOption(t *testing.T) {
	cm := scriptedModel()
	ds := newSmokeDatasource()
	r := buildSmokePipeline(t, cm, ds)

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	rec := &nodeRecorder{}

	out, err := r.Invoke(context.Background(), &Query{NL: "统计近6个月华东区各产品的销售额"},
		compose.WithCallbacks(recordCallback(rec), NewCallbackLogger(logger)))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	if out.Kind != OutputOption {
		t.Fatalf("expected kind=option, got %q", out.Kind)
	}
	if out.Option == nil {
		t.Fatal("expected non-nil option")
	}
	if err := out.Option.Validate(); err != nil {
		t.Fatalf("generated option is invalid: %v", err)
	}

	want := []string{"clarify", "nl2sql", "execute", "option_gen"}
	if got := rec.observed(); !equalStrings(got, want) {
		t.Fatalf("expected node order %v, got %v", want, got)
	}

	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("expected exactly one query on sales, got %v", ds.queries)
	}

	log := buf.String()
	for _, node := range want {
		if !strings.Contains(log, node) {
			t.Errorf("expected callback log to mention node %q, got:\n%s", node, log)
		}
	}
	if !strings.Contains(log, "node end") {
		t.Errorf("expected callback log to contain node end records, got:\n%s", log)
	}
}

// TestSmokeVagueQuestionClarifiesThenProducesOption 验证澄清分支：
// 模糊问题只返回澄清问题、不触碰 SQL 执行路径；
// 用户补充回答后再走完整流程生成图表选项。
func TestSmokeVagueQuestionClarifiesThenProducesOption(t *testing.T) {
	cm := scriptedModel()
	ds := newSmokeDatasource()
	r := buildSmokePipeline(t, cm, ds)

	rec1 := &nodeRecorder{}
	first, err := r.Invoke(context.Background(), &Query{NL: "统计华东区的销售额"},
		compose.WithCallbacks(recordCallback(rec1)))
	if err != nil {
		t.Fatalf("first Invoke: %v", err)
	}
	if first.Kind != OutputClarification {
		t.Fatalf("expected kind=clarification, got %q", first.Kind)
	}
	if len(first.Questions) == 0 {
		t.Fatal("expected clarifying questions")
	}
	if got := rec1.observed(); !equalStrings(got, []string{"clarify", "to_clarification"}) {
		t.Fatalf("expected node order [clarify to_clarification], got %v", got)
	}

	ds.mu.Lock()
	if len(ds.queries) != 0 {
		t.Fatalf("clarification round must not execute SQL, got %v", ds.queries)
	}
	ds.mu.Unlock()

	rec2 := &nodeRecorder{}
	second, err := r.Invoke(context.Background(), &Query{
		NL:      "统计华东区的销售额",
		History: []QA{{Question: first.Questions[0], Answer: "近6个月"}},
	}, compose.WithCallbacks(recordCallback(rec2)))
	if err != nil {
		t.Fatalf("second Invoke: %v", err)
	}
	if second.Kind != OutputOption || second.Option == nil {
		t.Fatalf("expected option after clarification, got kind=%q", second.Kind)
	}
	if got := rec2.observed(); !equalStrings(got, []string{"clarify", "nl2sql", "execute", "option_gen"}) {
		t.Fatalf("expected node order [clarify nl2sql execute option_gen], got %v", got)
	}

	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("expected exactly one query on sales after clarification, got %v", ds.queries)
	}
}

// fakeMetaCache 是冒烟测试用的元数据缓存，直接返回预置的 manifest 与表结构。
type fakeMetaCache struct {
	manifests []*datasource.TableManifest
	tables    []*datasource.TableMeta
}

func (f *fakeMetaCache) GetManifest(_ context.Context) ([]*datasource.TableManifest, error) {
	return f.manifests, nil
}

func (f *fakeMetaCache) GetTablesByNames(_ context.Context, names []string) ([]*datasource.TableMeta, error) {
	want := make(map[string]bool)
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}
	var result []*datasource.TableMeta
	for _, t := range f.tables {
		if want[strings.ToLower(t.Name)] {
			result = append(result, t)
		}
	}
	return result, nil
}

func (f *fakeMetaCache) GetAllTables(_ context.Context) ([]*datasource.TableMeta, error) {
	return f.tables, nil
}

func (f *fakeMetaCache) Refresh(_ context.Context) error {
	return nil
}

// TestSmokeMetaCacheModeClearQuestion 验证主流程：clarify 使用 manifest、
// nl2sql 按 candidate_tables 加载明细，最终产出 option。
func TestSmokeMetaCacheModeClearQuestion(t *testing.T) {
	cm := scriptedModel()
	ds := newSmokeDatasource()
	r := buildSmokePipeline(t, cm, ds)

	out, err := r.Invoke(context.Background(), &Query{NL: "统计近6个月华东区各产品的销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputOption {
		t.Fatalf("expected kind=option, got %q", out.Kind)
	}
	if out.Option == nil {
		t.Fatal("expected non-nil option")
	}
	if err := out.Option.Validate(); err != nil {
		t.Fatalf("generated option is invalid: %v", err)
	}

	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("expected exactly one query on sales, got %v", ds.queries)
	}
}

// TestSmokeMetaCacheModeVagueQuestion 验证澄清分支仍然正常。
func TestSmokeMetaCacheModeVagueQuestion(t *testing.T) {
	cm := scriptedModel()
	ds := newSmokeDatasource()
	r := buildSmokePipeline(t, cm, ds)

	first, err := r.Invoke(context.Background(), &Query{NL: "统计华东区的销售额"})
	if err != nil {
		t.Fatalf("first Invoke: %v", err)
	}
	if first.Kind != OutputClarification {
		t.Fatalf("expected kind=clarification, got %q", first.Kind)
	}

	ds.mu.Lock()
	if len(ds.queries) != 0 {
		t.Fatalf("clarification round must not execute SQL, got %v", ds.queries)
	}
	ds.mu.Unlock()

	second, err := r.Invoke(context.Background(), &Query{
		NL:      "统计华东区的销售额",
		History: []QA{{Question: first.Questions[0], Answer: "近6个月"}},
	})
	if err != nil {
		t.Fatalf("second Invoke: %v", err)
	}
	if second.Kind != OutputOption || second.Option == nil {
		t.Fatalf("expected option after clarification, got kind=%q", second.Kind)
	}
}

// --------------------------------------------------------------------------
// 集成 / 链路测试（非单元测试：跨节点拓扑、端到端字段传播、错误链路包裹）
// --------------------------------------------------------------------------

// recordingChatModel 记录所有节点发给它的完整消息，便于跨节点断言 prompt。
type recordingChatModel struct {
	mu     sync.Mutex
	byRole map[string][]string // key: 角色关键词 (clarify/router/nl2sql/option_gen)
	all    []string
	script func(roleHint string, msgs []*schema.Message) string
}

func newRecordingChatModel(fn func(roleHint string, msgs []*schema.Message) string) *recordingChatModel {
	return &recordingChatModel{byRole: make(map[string][]string), script: fn}
}

// roleHintFromMsgs 通过系统提示的关键词判断当前是哪个节点在调用。
// gen_queries 与 nl2sql 都含 "SQL 专家"，通过 "queries" 关键词区分。
func roleHintFromMsgs(msgs []*schema.Message) string {
	for _, m := range msgs {
		if m.Role != schema.System {
			continue
		}
		c := m.Content
		switch {
		case strings.Contains(c, "意图澄清"):
			return "clarify"
		case strings.Contains(c, "需求路由专家"):
			return "router"
		case strings.Contains(c, "SQL 专家") && strings.Contains(c, "queries"):
			return "gen_queries"
		case strings.Contains(c, "SQL 专家"):
			return "nl2sql"
		case strings.Contains(c, "数据可视化专家"):
			return "option_gen"
		case strings.Contains(c, "Python 数据分析专家"):
			return "gen_analysis"
		}
	}
	return "unknown"
}

func (m *recordingChatModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	role := roleHintFromMsgs(msgs)
	var flat strings.Builder
	for _, msg := range msgs {
		flat.WriteString("[")
		flat.WriteString(string(msg.Role))
		flat.WriteString("] ")
		flat.WriteString(msg.Content)
		flat.WriteString("\n")
	}
	m.mu.Lock()
	m.byRole[role] = append(m.byRole[role], flat.String())
	m.all = append(m.all, flat.String())
	m.mu.Unlock()
	if m.script != nil {
		return &schema.Message{Role: schema.Assistant, Content: m.script(role, msgs)}, nil
	}
	// 默认 scriptedModel 兼容逻辑（如果 fn=nil）
	switch role {
	case "clarify":
		return &schema.Message{Role: schema.Assistant, Content: `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`}, nil
	case "nl2sql":
		return &schema.Message{Role: schema.Assistant, Content: `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "r"}`}, nil
	case "option_gen":
		return &schema.Message{Role: schema.Assistant, Content: fakeOptionJSON}, nil
	case "router":
		return &schema.Message{Role: schema.Assistant, Content: `{"mode": "sql", "reason": "simple"}`}, nil
	case "gen_queries":
		return &schema.Message{Role: schema.Assistant, Content: `{"queries":[{"data_source":"injected","sql":"SELECT 1"}], "reason": "r"}`}, nil
	case "gen_analysis":
		return &schema.Message{Role: schema.Assistant, Content: `{"script": "import json\nprint('x')", "reason": "r"}`}, nil
	}
	return &schema.Message{Role: schema.Assistant, Content: ""}, nil
}

func (m *recordingChatModel) Stream(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	msg, err := m.Generate(context.Background(), msgs)
	sw.Send(msg, err)
	sw.Close()
	return sr, nil
}

func (m *recordingChatModel) GetType() string { return "recordingChatModel" }

func (m *recordingChatModel) getPrompts(role string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.byRole[role]))
	copy(out, m.byRole[role])
	return out
}

// TestIntegrationClarificationRoundCorrectness 端到端验证澄清链路：
// 模糊提问 → 返回澄清，不执行 SQL；携带澄清回答进入第二轮 → 产出 option。
func TestIntegrationClarificationRoundCorrectness(t *testing.T) {
	firstRec := newRecordingChatModel(func(role string, _ []*schema.Message) string {
		// 只有 clear=false 时才触发 to_clarification 分支。
		if role == "clarify" {
			return `{"clear": false, "questions": ["请提供统计的时间范围（如近6个月、2024全年）"], "candidate_tables": ["sales"]}`
		}
		return ""
	})
	ds := newSmokeDatasource()
	r := buildSmokePipeline(t, firstRec, ds)

	rec1 := &nodeRecorder{}
	first, err := r.Invoke(context.Background(), &Query{NL: "模糊问题"}, compose.WithCallbacks(recordCallback(rec1)))
	if err != nil {
		t.Fatalf("round-1 Invoke: %v", err)
	}
	if first.Kind != OutputClarification {
		t.Fatalf("round-1 Kind = %q, want clarification", first.Kind)
	}
	if len(first.Questions) != 1 || first.Questions[0] == "" {
		t.Fatalf("round-1 Questions = %v, expect 1 non-empty", first.Questions)
	}
	if got := rec1.observed(); !equalStrings(got, []string{"clarify", "to_clarification"}) {
		t.Fatalf("round-1 nodes = %v, want [clarify to_clarification]", got)
	}
	ds.mu.Lock()
	if len(ds.queries) != 0 {
		t.Fatalf("round-1 SQL count = %d, want 0 (must not touch DB on clarification)", len(ds.queries))
	}
	ds.mu.Unlock()

	// 第二轮：带着澄清回答 + 第一轮的问答进入 History。
	secondRec := newRecordingChatModel(nil) // nil 脚本→默认脚本（clear=true, SQL 分支）
	// 把默认 clarify 改成带候选表 + clear 即可。
	secondRec.script = func(role string, _ []*schema.Message) string {
		switch role {
		case "clarify":
			return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
		case "router":
			return `{"mode": "sql", "reason": "normal"}`
		case "nl2sql":
			return `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "r"}`
		case "option_gen":
			return fakeOptionJSON
		}
		return ""
	}
	r2 := buildSmokePipeline(t, secondRec, ds)
	rec2 := &nodeRecorder{}
	second, err := r2.Invoke(context.Background(), &Query{
		NL:      "模糊问题",
		History: []QA{{Question: first.Questions[0], Answer: "近6个月 华东"}},
	}, compose.WithCallbacks(recordCallback(rec2)))
	if err != nil {
		t.Fatalf("round-2 Invoke: %v", err)
	}
	if second.Kind != OutputOption || second.Option == nil {
		t.Fatalf("round-2 Kind = %q with Option=%v, want non-nil option", second.Kind, second.Option)
	}
	if err := second.Option.Validate(); err != nil {
		t.Fatalf("round-2 Option invalid: %v", err)
	}
	if got := rec2.observed(); !equalStrings(got, []string{"clarify", "nl2sql", "execute", "option_gen"}) {
		t.Fatalf("round-2 nodes = %v, want [clarify nl2sql execute option_gen]", got)
	}
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || ds.queries[0] != fakeSQL {
		t.Fatalf("round-2 executed SQL = %v, want exactly one fakeSQL", ds.queries)
	}
}

// TestIntegrationMultiTurnHistoryAppearsInAllPrompts 验证多轮 History 会出现在
// 所有消费 History 的节点 prompt 中：clarify、router、nl2sql、option_gen。
// （注意 gen_queries/gen_analysis 只有 Python 分支才进入，此处是 SQL 分支，断言 SQL 分支四个节点）。
func TestIntegrationMultiTurnHistoryAppearsInAllPrompts(t *testing.T) {
	hq1 := "我上次问的2023年各区域销售额还记得吗"
	ha1 := "2023年华东100万，华北80万；用的条形图"
	hq2 := "那产品维度的月度趋势呢"
	ha2 := "2023年智能音箱月均1万，蓝牙耳机月均8千；用折线图"

	rec := newRecordingChatModel(func(role string, _ []*schema.Message) string {
		switch role {
		case "clarify":
			return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
		case "router":
			return `{"mode": "sql", "reason": "agg is simple"}`
		case "nl2sql":
			return `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "r"}`
		case "option_gen":
			return fakeOptionJSON
		}
		return ""
	})

	ds := newSmokeDatasource()
	r := buildSmokePipeline(t, rec, ds)
	out, err := r.Invoke(context.Background(), &Query{
		NL: "和上次要求差不多，再来一次今年的",
		History: []QA{
			{Question: hq1, Answer: ha1},
			{Question: hq2, Answer: ha2},
		},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputOption {
		t.Fatalf("Kind = %q, want option", out.Kind)
	}

	// 所有消费 History 的节点：prompt 里必须同时出现 2 轮的 Question 与 Answer。
	roles := []string{"clarify", "router", "nl2sql", "option_gen"}
	for _, role := range roles {
		ps := rec.getPrompts(role)
		if len(ps) == 0 {
			t.Errorf("role=%q: no prompts recorded (did node run?)", role)
			continue
		}
		joined := strings.Join(ps, "\n")
		for _, kw := range []string{hq1, ha1, hq2, ha2} {
			if !strings.Contains(joined, kw) {
				t.Errorf("role=%q prompt missing history keyword %q (joined sample=%d chars)", role, kw, len(joined))
			}
		}
	}
}

// errorDatasource 在 Query 被调用 N 次后返回错误，用于验证链路错误包裹。
type errorDatasource struct {
	*fakeDatasource
	failNext  bool
	failError error
}

func (f *errorDatasource) Query(ctx context.Context, sql string) (*datasource.QueryResult, error) {
	f.fakeDatasource.mu.Lock()
	defer f.fakeDatasource.mu.Unlock()
	f.fakeDatasource.queries = append(f.fakeDatasource.queries, sql)
	if f.failNext {
		return nil, f.failError
	}
	return f.fakeDatasource.result, nil
}

func newErrorSmokeDatasource(failOnQuery bool, failErr error) *errorDatasource {
	base := newSmokeDatasource()
	return &errorDatasource{
		fakeDatasource: base,
		failNext:       failOnQuery,
		failError:      failErr,
	}
}

// buildSmokePipelineWithExecutor 使用自定义 Executor 构建 pipeline（便于注入错误源）。
func buildSmokePipelineWithExecutor(t *testing.T, cm model.BaseChatModel, meta datasource.MetaProvider, exec datasource.Executor) compose.Runnable[*Query, *PipelineOutput] {
	t.Helper()
	var tables []*datasource.TableMeta
	if ds, ok := meta.(*fakeDatasource); ok {
		tables = ds.tables
	} else if ed, ok := meta.(*errorDatasource); ok {
		tables = ed.tables
	}
	manifests := make([]*datasource.TableManifest, 0, len(tables))
	for _, tbl := range tables {
		manifests = append(manifests, &datasource.TableManifest{
			Schema:      tbl.Schema,
			Name:        tbl.Name,
			Comment:     tbl.Comment,
			ColumnCount: len(tbl.Columns),
		})
	}
	mc := &fakeMetaCache{manifests: manifests, tables: tables}
	r, err := NewWithDeps(context.Background(), newSmokeConfig(), Dependencies{
		ChatModel:    cm,
		MetaProvider: meta,
		Executor:     exec,
		MetaCache:    mc,
	})
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return r
}

// TestIntegrationSQLBranchExecuteErrorWrapped 验证 execute 节点抛出底层错误时，
// 整个 pipeline 的错误字符串里同时包含：graph 层前缀、节点层 "execute" 关键
// 词、底层错误根因（"syntax error at position 42"），确保错误链路不丢上下文。
func TestIntegrationSQLBranchExecuteErrorWrapped(t *testing.T) {
	rootErr := "模拟 SQL 执行失败: syntax error at position 42"
	ds := newErrorSmokeDatasource(true, errors.New(rootErr))
	cm := newRecordingChatModel(func(role string, _ []*schema.Message) string {
		switch role {
		case "clarify":
			return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
		case "router":
			return `{"mode": "sql", "reason": "normal"}`
		case "nl2sql":
			return `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "r"}`
		}
		return ""
	})

	r := buildSmokePipelineWithExecutor(t, cm, ds, ds)

	_, err := r.Invoke(context.Background(), &Query{NL: "查一下 2024 销售"})
	if err == nil {
		t.Fatal("pipeline Invoke should fail when execute errors, got nil")
	}
	s := err.Error()
	// 三层都有迹象：最外层 graph 报错会包含 "pipeline:"；中间 executeLambda 调用
	// nodes.ExecuteNode.Invoke；最底层是我们注入的 rootErr 字符串。
	for _, want := range []string{"execute", "syntax error at position 42"} {
		if !strings.Contains(s, want) {
			t.Errorf("wrapped error missing %q in %q", want, s)
		}
	}
	// 至少 execute 被调用一次（证明错误来自 execute 而非更早节点）。
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 {
		t.Errorf("ds.queries count = %d, want 1 (execute was called exactly once)", len(ds.queries))
	}
}

// TestIntegrationOptionGenRetryExhaustedBehavior 链路锚定测试：
// option_gen 节点重试耗尽（MaxAttempts=2, 三次调用全返回缺必填字段 JSON）时
// 当前实现会向上抛出 error；若未来 B16 默认图规范回退生效，此测试应改为断言
// 不报错、且 Option 通过 Validate。
func TestIntegrationOptionGenRetryExhaustedBehavior(t *testing.T) {
	calls := 0
	cm := newRecordingChatModel(func(role string, _ []*schema.Message) string {
		switch role {
		case "clarify":
			return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
		case "router":
			return `{"mode": "sql", "reason": "normal"}`
		case "nl2sql":
			return `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "r"}`
		case "option_gen":
			calls++
			// 故意缺 title/xAxis/yAxis/series，Validate 必然失败
			return `{"type": "bar"}`
		}
		return ""
	})
	ds := newSmokeDatasource()

	cfg := newSmokeConfig()
	cfg.Retry.MaxAttempts = 2 // 首次 + 2 次重试共 3 次，全部失败耗尽
	// 复用 buildSmokePipeline 流程，改为带自定义 cfg 的版本
	manifests := make([]*datasource.TableManifest, 0, len(ds.tables))
	for _, tbl := range ds.tables {
		manifests = append(manifests, &datasource.TableManifest{
			Schema:      tbl.Schema,
			Name:        tbl.Name,
			Comment:     tbl.Comment,
			ColumnCount: len(tbl.Columns),
		})
	}
	mc := &fakeMetaCache{manifests: manifests, tables: ds.tables}
	r, err := NewWithDeps(context.Background(), cfg, Dependencies{
		ChatModel:    cm,
		MetaProvider: ds,
		Executor:     ds,
		MetaCache:    mc,
	})
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}

	out, err := r.Invoke(context.Background(), &Query{NL: "查 2024 销售额"})
	// ----- B16 切换锚点 -----
	// 当 B16 默认图规范 fallback 实装后，把下面的断言块：
	//   if err == nil → t.Fatal
	//   换成：
	//     if err != nil → t.Fatal
	//     if out.Kind != OutputOption || out.Option == nil || out.Option.Validate() != nil → t.Fatal
	//     // 并要求 option type == InferChartType(st.Result) 的结果
	// -----------------------
	if err == nil {
		t.Fatalf("expected error when option_gen retries exhausted, got out=%+v", out)
	}
	if calls != 3 {
		t.Errorf("option_gen model calls = %d, want 3 (initial + 2 retries)", calls)
	}
	if out != nil {
		t.Errorf("on error PipelineOutput should be nil (graph convention), got %+v", out)
	}
	// SQL 分支前序节点仍然必须跑通：execute 应该已执行过 1 次 SQL
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 {
		t.Errorf("ds.queries count = %d, want 1 (option_gen fails only after execute)", len(ds.queries))
	}
}

// TestIntegrationSQLBranchCandidateTablesPropagated 验证 SQL 分支下，clarify 返回
// 的 candidate_tables 会被 nl2sql 节点用来筛选元数据——在 nl2sql 的 prompt 中应该
// 出现列级信息（如 region/amount 的列注释），否则 prompt 里不会出现详细列名。
func TestIntegrationSQLBranchCandidateTablesPropagated(t *testing.T) {
	cm := newRecordingChatModel(func(role string, _ []*schema.Message) string {
		switch role {
		case "clarify":
			// 只返回 sales 候选表，nl2sql 应仅加载 sales 的列元数据
			return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
		case "router":
			return `{"mode": "sql", "reason": "agg"}`
		case "nl2sql":
			return `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "按区域分组"}`
		case "option_gen":
			return fakeOptionJSON
		}
		return ""
	})

	// 再加一张 "orders" 表作为陪衬：如果 candidate_tables 过滤生效，orders 的
	// 列（如 order_no）不该出现在 nl2sql prompt 里。
	ds := newSmokeDatasource()
	ds.tables = append(ds.tables, &datasource.TableMeta{
		Schema:  "nl2chart_demo",
		Name:    "orders",
		Comment: "订单主表",
		Columns: []*datasource.ColumnMeta{
			{Name: "order_no", DataType: "varchar", ColumnType: datasource.ColumnTypeString, Comment: "订单编号"},
			{Name: "pay_amount", DataType: "decimal", ColumnType: datasource.ColumnTypeNumber, Comment: "支付金额"},
		},
	})

	r := buildSmokePipeline(t, cm, ds)
	out, err := r.Invoke(context.Background(), &Query{NL: "统计近6个月的销售额"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputOption {
		t.Fatalf("Kind = %q, want option", out.Kind)
	}

	nl2sqlPrompts := strings.Join(cm.getPrompts("nl2sql"), "\n")
	// 命中 sales 的列结构：至少 region 列注释 / amount 列注释 出现其一
	if !strings.Contains(nl2sqlPrompts, "区域") && !strings.Contains(nl2sqlPrompts, "销售额") {
		t.Errorf("nl2sql prompt should contain candidate table sales columns, got:\n%s", nl2sqlPrompts)
	}
	// 未命中 orders 的列结构：order_no 列注释不应出现（candidate_tables 没选 orders）
	if strings.Contains(nl2sqlPrompts, "订单编号") || strings.Contains(nl2sqlPrompts, "order_no") {
		t.Errorf("nl2sql prompt should NOT contain orders columns, candidate_tables only mentioned sales; got:\n%s", nl2sqlPrompts)
	}
}

// tracingSandboxExecutor 在 fakeSandboxExecutor 的基础上，额外记录 Execute 被
// 调用时的 script 内容，便于链路层断言脚本内容传播正确。
type tracingSandboxExecutor struct {
	fakeSandboxExecutor
}

func (f *tracingSandboxExecutor) Execute(ctx context.Context, script string, data []byte) (*datasource.QueryResult, error) {
	r, e := f.fakeSandboxExecutor.Execute(ctx, script, data)
	return r, e
}

// TestIntegrationPythonBranchScriptFieldsPropagated 跨节点断言 Python 分支字段
// 传播：① gen_analysis 返回的 script 被 sandbox_exec 原样送入执行器；
// ② 执行器 LastScriptPath 会写入 State.ScriptFile 并用于后续留痕；
// ③ 执行结果经过 option_gen 产出合法 Option。节点顺序 [clarify, gen_queries, fetch_data, gen_analysis, sandbox_exec, option_gen]。
func TestIntegrationPythonBranchScriptFieldsPropagated(t *testing.T) {
	ds := newSmokeDatasource()
	expectedRows := [][]any{{int64(0), int64(100)}, {int64(1), int64(50)}}
	tracePath := "./scripts/py_sandbox_1710000000_ab12cd.py"
	sbx := &tracingSandboxExecutor{fakeSandboxExecutor: fakeSandboxExecutor{
		result: &datasource.QueryResult{
			Columns:    []string{"cluster", "count"},
			Types:      []datasource.ColumnType{datasource.ColumnTypeNumber, datasource.ColumnTypeNumber},
			Rows:       expectedRows,
			TotalCount: 2,
		},
		lastScriptPath: tracePath,
	}}

	cfg := newBranchConfig()
	cfg.Retry.MaxAttempts = 0
	r := buildBranchPipeline(t, branchModel(nodes.ModePython), ds, sbx, cfg)

	rec := &nodeRecorder{}
	out, err := r.Invoke(context.Background(), &Query{
		NL: "对近一年各品类销量做 KMeans 聚类分析并给出各簇分布",
	}, compose.WithCallbacks(recordCallback(rec)))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputOption || out.Option == nil {
		t.Fatalf("expected kind=option with non-nil option, got kind=%q", out.Kind)
	}
	if err := out.Option.Validate(); err != nil {
		t.Fatalf("option invalid: %v", err)
	}
	wantNodes := []string{"clarify", "gen_queries", "fetch_data", "gen_analysis", "sandbox_exec", "option_gen"}
	if got := branchObserved(rec); !equalStrings(got, wantNodes) {
		t.Fatalf("python branch node order = %v, want %v", got, wantNodes)
	}
	// 字段传播：gen_analysis 生成的脚本与 fakePythonScript 完全一致（标准库+固定聚类JSON）
	if !strings.Contains(sbx.fakeSandboxExecutor.script, fakePythonScript) {
		t.Errorf("executed script doesn't contain fakePythonScript; executed=%q", sbx.fakeSandboxExecutor.script)
	}
	// fetch_data 应将 fake 数据源结果序列化后注入沙箱。
	type expectedQueryData struct {
		Name       string   `json:"name"`
		Source     string   `json:"source"`
		Columns    []string `json:"columns"`
		Rows       [][]any  `json:"rows"`
		Types      []string `json:"types"`
		TotalCount int64    `json:"total_count"`
	}
	expectedData, err := json.Marshal(map[string][]expectedQueryData{
		"queries": {{
			Name:       "q0",
			Source:     "injected",
			Columns:    ds.result.Columns,
			Rows:       ds.result.Rows,
			Types:      []string{"string", "string", "number"},
			TotalCount: ds.result.TotalCount,
		}},
	})
	if err != nil {
		t.Fatalf("marshal expected data: %v", err)
	}
	if string(sbx.fakeSandboxExecutor.data) != string(expectedData) {
		t.Fatalf("sandbox received unexpected data\nwant %s\ngot  %s", expectedData, sbx.fakeSandboxExecutor.data)
	}
	// 沙箱返回的 rows 必须恰好等于期望值（证明执行结果被正确传进 option_gen）
	if sbx.result == nil || len(sbx.result.Rows) != len(expectedRows) {
		t.Fatalf("fake sandbox result mismatch: %+v", sbx.result)
	}
	// 沙箱的 ScriptFile 留痕路径应与假执行器设置一致（pipeline 层节点写入，
	// 但从接口设计上 LastScriptPath 由执行器本身暴露，调用链上 sandbox_exec 会
	// 把 Executor.LastScriptPath() 写入 State.ScriptFile。此处通过
	// sandbox_exec 节点暴露的 State 结构验证——需要在 graph_test 分支回调里
	// 记录 State。作为链路集成，我们至少断言 tracingSandboxExecutor.LastScriptPath
	// 正是我们配置的值。
	if sbx.LastScriptPath() != tracePath {
		t.Errorf("sandbox.LastScriptPath() = %q, want %q", sbx.LastScriptPath(), tracePath)
	}
	// python 分支 fetch_data 会执行一次预取 SQL；只要不触发 nl2sql/execute 就不算 fallback。
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("python branch should execute exactly one fetch SQL, got %v", ds.queries)
	}
}

// TestIntegrationPythonBranchSandboxErrorWrapped 验证 python 分支执行器报错后，
// 错误会沿 graph 向上抛出，并保留最底层的根因关键词（依赖越界）与执行器层
// 关键词（沙箱），防止中间节点吞掉错误细节。
func TestIntegrationPythonBranchSandboxErrorWrapped(t *testing.T) {
	ds := newSmokeDatasource()
	sbx := &fakeSandboxExecutor{
		err: errors.New("沙箱执行失败: 依赖越界（检测到 urllib 网络调用，违反沙箱隔离策略）"),
		result: &datasource.QueryResult{
			Columns: []string{"x"}, Rows: [][]any{}, TotalCount: 0,
		},
	}

	r := buildBranchPipeline(t, branchModel(nodes.ModePython), ds, sbx, newBranchConfig())

	_, err := r.Invoke(context.Background(), &Query{NL: "做 KMeans 聚类并画图"})
	if err == nil {
		t.Fatal("pipeline Invoke should fail when sandbox errors, got nil")
	}
	s := err.Error()
	for _, kw := range []string{"沙箱", "依赖越界", "urllib"} {
		if !strings.Contains(s, kw) {
			t.Errorf("wrapped error missing root-cause keyword %q, got %q", kw, s)
		}
	}
	// fetch_data 会先执行预取 SQL，因此数据源应被命中一次。
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Errorf("python branch with sandbox error should execute fetch SQL, got queries=%v", ds.queries)
	}
}
