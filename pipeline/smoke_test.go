package pipeline

import (
	"bytes"
	"context"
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
				return `{"sql": "` + fakeSQL + `", "reason": "按区域与产品汇总近6个月销售额"}`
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
