// 入口级端到端测试：完全走 pipeline.NewWithDeps → 编译 Eino Graph → Runnable.Invoke
// 主入口链路，和 cmd/demo/main.go 中 runnable.Invoke(ctx, query, ...) 语义一致。
// 区别于节点级单元测试：任何节点内部函数都不被直接调用，只通过图入口触发链路。
package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/pipeline/nodes"
	"nl2chart/sandbox"
)

// e2eLogCapture 捕获 slog 文本日志（slog 默认 handler），测试结束时通过 t.Log
// 分段输出，绕开 PowerShell 将 stderr 包装为 CLIXML 的混乱格式。
type e2eLogCapture struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	orig *slog.Logger
}

func newE2ELogCapture() *e2eLogCapture {
	c := &e2eLogCapture{orig: slog.Default()}
	mw := io.MultiWriter(&c.buf)
	// 同时写入原始 logger，便于 CI 环境追溯；这里仅写入 buffer，t.Log 输出更清爽
	_ = mw
	logger := slog.New(slog.NewTextHandler(&lockedWriter{c: c}, &slog.HandlerOptions{Level: slog.LevelInfo, AddSource: false}))
	slog.SetDefault(logger)
	return c
}

type lockedWriter struct{ c *e2eLogCapture }

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	return w.c.buf.Write(p)
}

func (c *e2eLogCapture) Restore() { slog.SetDefault(c.orig) }

func (c *e2eLogCapture) DumpToLog(t *testing.T) {
	c.mu.Lock()
	text := c.buf.String()
	c.mu.Unlock()

	if strings.TrimSpace(text) == "" {
		t.Logf("  [日志] （空）")
		return
	}
	t.Logf("  ════════════════════ 入口链路 SLOG 日志 ════════════════════")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if line == "" {
			continue
		}
		// 过滤 metacache 的 INFO cache file not found 噪音（不影响链路）
		if strings.Contains(line, "cache file not found") || strings.Contains(line, "dumping from database") {
			continue
		}
		t.Logf("  %3d │ %s", i+1, formatSlogLine(line))
	}
	t.Logf("  ════════════════════════════════════════════════════════════")
}

// formatSlogLine 把 slog text handler 输出的 key=value 压缩成更短的日志。
func formatSlogLine(line string) string {
	// 典型格式：time=2026-08-12T06:10:26.000+08:00 level=INFO msg="llm interaction" category=llm node=router phase=request ...
	// 去掉前面的时间戳，简化显示
	if i := strings.Index(line, " level="); i >= 0 {
		line = line[i+1:]
	}
	// 截断过长的 messages=JSON
	if idx := strings.Index(line, " messages="); idx >= 0 {
		snippet := line[idx:]
		if len(snippet) > 160 {
			snippet = fmt.Sprintf(" messages=<len=%d, 截断: %s…>", len(snippet), escapeBrief(snippet[10:100]))
			line = line[:idx] + snippet
		}
	}
	if idx := strings.Index(line, " data="); idx >= 0 {
		snippet := line[idx:]
		if len(snippet) > 120 {
			snippet = fmt.Sprintf(" data=<len=%d, %s…>", len(snippet), escapeBrief(snippet[6:80]))
			line = line[:idx] + snippet
		}
	}
	return line
}

func escapeBrief(s string) string {
	s = strings.ReplaceAll(s, "\\\"", "\"")
	s = strings.ReplaceAll(s, "\\n", "↵")
	return s
}

type e2eRecordingChatModel struct {
	mu       sync.Mutex
	scripts  map[string]string
	calls    [][]*schema.Message
	callRole []string
}

func newE2ERecording(scripts map[string]string) *e2eRecordingChatModel {
	return &e2eRecordingChatModel{scripts: scripts}
}

func (m *e2eRecordingChatModel) classifyRole(in []*schema.Message) string {
	sys := ""
	for _, msg := range in {
		if msg.Role == schema.System {
			sys = sys + msg.Content
		}
	}
	switch {
	case strings.Contains(sys, "意图澄清"):
		return "clarify"
	case strings.Contains(sys, "SQL 专家") && strings.Contains(sys, "queries"):
		return "gen_queries"
	case strings.Contains(sys, "SQL 专家"):
		return "nl2sql"
	case strings.Contains(sys, "需求路由专家"):
		return "router"
	case strings.Contains(sys, "Python 数据分析专家"):
		return "gen_analysis"
	case strings.Contains(sys, "数据可视化专家"):
		return "option_gen"
	case strings.Contains(sys, "数据库分析专家"):
		return "table_enricher"
	}
	return "unknown"
}

func (m *e2eRecordingChatModel) Generate(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	role := m.classifyRole(in)
	m.callRole = append(m.callRole, role)
	m.calls = append(m.calls, in)
	ret, ok := m.scripts[role]
	if !ok {
		return nil, errors.New("e2e: no scripted response for role=" + role)
	}
	return &schema.Message{Role: schema.Assistant, Content: ret}, nil
}

func (m *e2eRecordingChatModel) Stream(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(context.Background(), in)
	if err != nil {
		return nil, err
	}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

func (m *e2eRecordingChatModel) GetType() string {
	return "e2eRecordingChatModel"
}

type e2eFakeExecutor struct {
	lastScript string
	lastData   []byte
	result     *datasource.QueryResult
	forceErr   error
}

func (e *e2eFakeExecutor) Execute(_ context.Context, script string, data []byte) (*datasource.QueryResult, error) {
	e.lastScript = script
	e.lastData = data
	if e.forceErr != nil {
		return nil, e.forceErr
	}
	return e.result, nil
}

func (e *e2eFakeExecutor) LastScriptPath() string {
	if e.lastScript == "" {
		return ""
	}
	return "./scripts/py_sandbox_e2e.py"
}

func salesTableMetas() []*datasource.TableMeta {
	c1 := &datasource.ColumnMeta{Name: "region", DataType: "varchar", ColumnType: datasource.ColumnTypeString, Comment: "区域"}
	c2 := &datasource.ColumnMeta{Name: "product", DataType: "varchar", ColumnType: datasource.ColumnTypeString, Comment: "产品"}
	c3 := &datasource.ColumnMeta{Name: "amount", DataType: "decimal", ColumnType: datasource.ColumnTypeNumber, Comment: "销售额"}
	c4 := &datasource.ColumnMeta{Name: "order_date", DataType: "date", ColumnType: datasource.ColumnTypeTime, Comment: "下单日期"}
	t1 := &datasource.TableMeta{Schema: "nl2chart_demo", Name: "sales", Comment: "销售明细表", Columns: []*datasource.ColumnMeta{c1, c2, c3, c4}}
	return []*datasource.TableMeta{t1}
}

func newSQLResult(cols []string, types []datasource.ColumnType, rows [][]any) *datasource.QueryResult {
	return &datasource.QueryResult{Columns: cols, Types: types, Rows: rows, TotalCount: int64(len(rows))}
}

// e2eMetaCache 实现 datasource.MetaCache，直接绕开文件缓存，直接从 MetaProvider 返回表元数据。
type e2eMetaCache struct {
	tables []*datasource.TableMeta
}

func (m *e2eMetaCache) GetManifest(_ context.Context) ([]*datasource.TableManifest, error) {
	out := make([]*datasource.TableManifest, 0, len(m.tables))
	for _, t := range m.tables {
		kws := make([]string, 0, len(t.Columns))
		for _, c := range t.Columns {
			if c.Comment != "" {
				kws = append(kws, c.Comment)
			}
		}
		out = append(out, &datasource.TableManifest{Schema: t.Schema, Name: t.Name, Comment: t.Comment, ColumnCount: len(t.Columns), ColumnKeywords: kws})
	}
	return out, nil
}

func (m *e2eMetaCache) GetTablesByNames(_ context.Context, names []string) ([]*datasource.TableMeta, error) {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}
	var out []*datasource.TableMeta
	for _, t := range m.tables {
		if want[strings.ToLower(t.Name)] {
			out = append(out, t)
		}
	}
	return out, nil
}

func (m *e2eMetaCache) GetAllTables(_ context.Context) ([]*datasource.TableMeta, error) {
	return append([]*datasource.TableMeta(nil), m.tables...), nil
}

func (m *e2eMetaCache) Refresh(_ context.Context) error { return nil }

// e2eBuildRunnable 用入口 NewWithDeps 真实编译 Eino Graph，并返回注入的依赖实例方便断言。
// 该函数同时接管全局 slog 输出，写入内部 buffer，并在 t.Cleanup 时通过 t.Log 分段打印日志，
// 解决 PowerShell 包装 stderr 导致日志看不清的问题。
func e2eBuildRunnable(t *testing.T, ctx context.Context, scripts map[string]string, sqlResult *datasource.QueryResult, pyResult *datasource.QueryResult, pyErr error) (compose.Runnable[*Query, *PipelineOutput], *e2eRecordingChatModel, *fakeDatasource, *e2eFakeExecutor) {
	t.Helper()
	capture := newE2ELogCapture()
	t.Cleanup(func() {
		capture.Restore()
		capture.DumpToLog(t)
	})
	cfg := &config.Config{
		Model: config.ModelConfig{Provider: "openai-compatible", BaseURL: "http://127.0.0.1:0", APIKey: "e2e-fake", Name: "e2e", Temperature: 0.0},
		Retry: config.RetryConfig{MaxAttempts: 0},
		Sandbox: config.SandboxConfig{Enabled: true, DockerImage: "e2e-dummy", Timeout: 60000000000, PidsLimit: 64, KeepScripts: 20, MaxOutputBytes: 1048576, MemoryLimit: "512m", CPULimit: 1},
		Datasources: []config.SourceConfig{{Name: "demo", Type: config.TypeMySQL, DSN: "e2e_user:Super_Secret_PWD_99!@tcp(127.0.0.1:3306)/nl2chart_demo"}},
	}
	// cfg.applyDefaults 是私有方法，e2eBuildRunnable 内所有字段已手动补齐
	cfg.Model.APIKey = ""

	recorder := newE2ERecording(scripts)
	ds := &fakeDatasource{tables: salesTableMetas(), result: sqlResult, queries: nil}
	mc := &e2eMetaCache{tables: ds.tables}

	var sbExe sandbox.SandboxExecutor
	var sbImpl *e2eFakeExecutor
	if pyResult != nil || pyErr != nil {
		sbImpl = &e2eFakeExecutor{result: pyResult, forceErr: pyErr}
		sbExe = sbImpl
	}
	deps := Dependencies{
		ChatModel:       recorder,
		MetaProvider:    ds,
		Executor:        ds,
		MetaCache:       mc,
		SandboxExecutor: sbExe,
	}
	runnable, err := NewWithDeps(ctx, cfg, deps)
	if err != nil {
		t.Fatalf("E2E 入口构建失败 NewWithDeps: %v", err)
	}
	return runnable, recorder, ds, sbImpl
}

// ================ 入口 E2E 1：清晰 SQL 请求单轮出 Option ================
func TestE2E_Entry_SQLBranch_ClearToOption(t *testing.T) {
	ctx := context.Background()
	r1 := []any{"华东", "智能音箱", float64(128000)}
	r2 := []any{"华北", "蓝牙耳机", float64(96000)}
	rows := [][]any{r1, r2}
	sqlRes := newSQLResult(
		[]string{"region", "product", "amount"},
		[]datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		rows,
	)
	scripts := make(map[string]string)
	scripts["clarify"] = `{"clear":true,"questions":[],"candidate_tables":["sales"]}`
	scripts["router"] = `{"mode":"sql","reason":"简单聚合"}`
	scripts["nl2sql"] = `{"data_source":"injected","sql":"SELECT region,product,SUM(amount) FROM sales GROUP BY region,product","reason":"聚合"}`
	scripts["option_gen"] = fakeOptionJSON

	runnable, rec, ds, _ := e2eBuildRunnable(t, ctx, scripts, sqlRes, nil, nil)
	out, err := runnable.Invoke(ctx, &Query{NL: "统计近6个月华东各区域产品销售额"})
	if err != nil {
		t.Fatalf("入口 runnable.Invoke 返回错误: %v", err)
	}
	if out.Kind != OutputOption {
		t.Fatalf("期望 Kind=option，实际=%v Questions=%v", out.Kind, out.Questions)
	}
	if out.Option == nil || len(*out.Option) == 0 {
		t.Fatalf("option 字段不完整: %+v", out.Option)
	}
	want := []string{"clarify", "router", "nl2sql", "option_gen"}
	if len(rec.callRole) < len(want) {
		t.Fatalf("入口 LLM 调用顺序太短，想=%v 实际=%v", want, rec.callRole)
	}
	for i := range want {
		if rec.callRole[i] != want[i] {
			t.Errorf("入口链路顺序错误 @%d: 想=%s 实际=%s 全链路=%v", i, want[i], rec.callRole[i], rec.callRole)
		}
	}
	for _, r := range rec.callRole {
		if r == "gen_queries" || r == "gen_analysis" {
			t.Errorf("SQL 分支入口链路不应触发 %s，实际=%v", r, rec.callRole)
		}
	}
	if len(ds.queries) != 1 {
		t.Errorf("入口 SQL 分支期望执行 1 次 SQL，实际=%d queries=%v", len(ds.queries), ds.queries)
	}
}

// ================ 入口 E2E 2：模糊→澄清→第二轮重跑（模拟 main.go for 循环） ================
func TestE2E_Entry_VagueThenClarifyToOption(t *testing.T) {
	ctx := context.Background()
	r1 := []any{"华东", float64(188000)}
	r2 := []any{"华南", float64(142000)}
	sqlRes := newSQLResult(
		[]string{"region", "amount"},
		[]datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		[][]any{r1, r2},
	)
	scripts := make(map[string]string)
	scripts["clarify"] = "" // 动态：第 1 轮和第 2 轮不同，用闭包覆盖
	scripts["router"] = `{"mode":"sql","reason":"SQL聚合"}`
	scripts["nl2sql"] = `{"data_source":"injected","sql":"SELECT region,SUM(amount) FROM sales GROUP BY region","reason":"区域销售额"}`
	scripts["option_gen"] = fakeOptionJSON

	runnable, rec, ds, _ := e2eBuildRunnable(t, ctx, scripts, sqlRes, nil, nil)

	// 第 1 轮：模糊 → 澄清
	rec.mu.Lock()
	rec.scripts["clarify"] = `{"clear":false,"questions":["请提供统计的时间范围（如近6个月、2024全年）"],"candidate_tables":["sales"]}`
	rec.mu.Unlock()

	q := &Query{NL: "统计华东销售"}
	out1, err := runnable.Invoke(ctx, q)
	if err != nil {
		t.Fatalf("第 1 轮入口 invoke 错误: %v", err)
	}
	if out1.Kind != OutputClarification {
		t.Fatalf("第 1 轮期望 Kind=clarification，实际=%v Option=%v", out1.Kind, out1.Option)
	}
	if len(out1.Questions) != 1 || !strings.Contains(out1.Questions[0], "时间范围") {
		t.Errorf("第 1 轮澄清问题不匹配: %v", out1.Questions)
	}

	// 追加 History → 第 2 轮 clear=true
	q.History = append(q.History, QA{Question: out1.Questions[0], Answer: "近6个月"})
	rec.mu.Lock()
	rec.scripts["clarify"] = `{"clear":true,"questions":[],"candidate_tables":["sales"]}`
	rec.mu.Unlock()

	out2, err := runnable.Invoke(ctx, q)
	if err != nil {
		t.Fatalf("第 2 轮入口 invoke 错误: %v", err)
	}
	if out2.Kind != OutputOption {
		t.Fatalf("第 2 轮期望 Kind=option，实际=%v Questions=%v", out2.Kind, out2.Questions)
	}
	if len(ds.queries) != 1 {
		t.Errorf("入口第 2 轮期望 SQL 执行 1 次，实际=%d", len(ds.queries))
	}
}

// ================ 入口 E2E 3：清晰 → router=python → gen_queries → fetch_data → gen_analysis → sandbox_exec(mock) → option_gen ================
func TestE2E_Entry_PythonBranch_FakeSandbox(t *testing.T) {
	ctx := context.Background()
	r1 := []any{float64(0), float64(100)}
	r2 := []any{float64(1), float64(50)}
	pyRes := newSQLResult(
		[]string{"cluster", "count"},
		[]datasource.ColumnType{datasource.ColumnTypeNumber, datasource.ColumnTypeNumber},
		[][]any{r1, r2},
	)
	scripts := make(map[string]string)
	scripts["clarify"] = `{"clear":true,"questions":[],"candidate_tables":["sales"]}`
	scripts["router"] = `{"mode":"python","reason":"KMeans聚类属于复杂分析"}`
	scripts["gen_queries"] = `{"queries":[{"data_source":"injected","sql":"SELECT region, product, amount FROM sales"}],"reason":"按区域产品销售额预取聚类数据"}`
	scripts["gen_analysis"] = `{"script":"import json\nprint(json.dumps({\"columns\":[\"cluster\",\"count\"],\"rows\":[[0,100],[1,50]]}))\n","reason":"按 KMeans 聚类"}`
	scripts["option_gen"] = fakeOptionJSON

	fetchRes := newSQLResult(
		[]string{"region", "product", "amount"},
		[]datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		[][]any{{"华东", "智能音箱", float64(128000)}, {"华北", "蓝牙耳机", float64(96000)}},
	)
	runnable, rec, ds, sbExe := e2eBuildRunnable(t, ctx, scripts, fetchRes, pyRes, nil)

	out, err := runnable.Invoke(ctx, &Query{NL: "对近一年各品类销量做 KMeans 聚类分析并给出各簇分布"})
	if err != nil {
		t.Fatalf("Python 分支入口 invoke 返回错误: %v", err)
	}
	if out.Kind != OutputOption {
		t.Fatalf("期望 Kind=option，实际=%v Questions=%v", out.Kind, out.Questions)
	}
	hasGenQueries := false
	hasGenAnalysis := false
	hasNl2sql := false
	for _, r := range rec.callRole {
		if r == "gen_queries" {
			hasGenQueries = true
		}
		if r == "gen_analysis" {
			hasGenAnalysis = true
		}
		if r == "nl2sql" {
			hasNl2sql = true
		}
	}
	if !hasGenQueries {
		t.Errorf("Python 分支入口链路缺 gen_queries 调用，全角色=%v", rec.callRole)
	}
	if !hasGenAnalysis {
		t.Errorf("Python 分支入口链路缺 gen_analysis 调用，全角色=%v", rec.callRole)
	}
	if hasNl2sql {
		t.Errorf("Python 分支入口链路不应触发 nl2sql，全角色=%v", rec.callRole)
	}
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Errorf("Python 分支入口应执行 1 次 fetch SQL，实际 queries=%v", ds.queries)
	}
	if sbExe == nil {
		t.Fatalf("入口注入的 e2eFakeExecutor 为 nil（pyRes 非空本应创建）")
	}
	if sbExe.lastScript == "" {
		t.Errorf("入口 Python 分支没调用 SandboxExecutor.Execute，lastScript 为空")
	}
	if !strings.Contains(sbExe.lastScript, "json") {
		t.Errorf("沙箱执行脚本未包含 LLM 生成的脚本内容，lastScript=%q", sbExe.lastScript)
	}
	if len(sbExe.lastData) == 0 {
		t.Errorf("沙箱执行未收到输入数据，lastData 为空")
	}
}

// ================ 入口 E2E 4：多轮 History 出现在入口全链路 4 个 LLM 节点 prompt ================
func TestE2E_Entry_MultiTurnHistoryAppearsInAllPrompts(t *testing.T) {
	ctx := context.Background()
	sqlRes := newSQLResult(
		[]string{"product", "amount"},
		[]datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		[][]any{[]any{"智能音箱", float64(128000)}},
	)
	scripts := make(map[string]string)
	scripts["clarify"] = `{"clear":true,"questions":[],"candidate_tables":["sales"]}`
	scripts["router"] = `{"mode":"sql","reason":"SQL"}`
	scripts["nl2sql"] = `{"data_source":"injected","sql":"SELECT product,amount FROM sales","reason":"x"}`
	scripts["option_gen"] = fakeOptionJSON

	runnable, rec, _, _ := e2eBuildRunnable(t, ctx, scripts, sqlRes, nil, nil)

	history := make([]QA, 2)
	history[0] = QA{Question: "hq1_question_xxxxx", Answer: "ha1_answer_yyyyy"}
	history[1] = QA{Question: "hq2_question_aaaaa", Answer: "ha2_answer_bbbbb"}
	q := &Query{NL: "统计近6个月各产品销售额", History: history}

	_, err := runnable.Invoke(ctx, q)
	if err != nil {
		t.Fatalf("入口 invoke 返回错误: %v", err)
	}

	keywords := []string{"hq1_question_xxxxx", "ha1_answer_yyyyy", "hq2_question_aaaaa", "ha2_answer_bbbbb"}
	requiredRoles := map[string]bool{"clarify": false, "router": false, "nl2sql": false, "option_gen": false}
	visited := 0
	for i, role := range rec.callRole {
		_, need := requiredRoles[role]
		if !need || requiredRoles[role] {
			continue
		}
		visited++
		var buf strings.Builder
		for _, m := range rec.calls[i] {
			buf.WriteString(m.Content)
		}
		allThere := true
		for _, k := range keywords {
			if !strings.Contains(buf.String(), k) {
				allThere = false
				t.Errorf("入口角色=%s 的 prompt 缺失 history 关键词=%q", role, k)
			}
		}
		requiredRoles[role] = allThere
	}
	if visited != len(requiredRoles) {
		t.Errorf("入口 4 个角色没全部被调用: visited=%d, callRole=%v", visited, rec.callRole)
	}
	for role, ok := range requiredRoles {
		if !ok {
			t.Errorf("入口角色=%s 的 history 至少一个关键词缺失", role)
		}
	}
}

// ================ 入口 E2E 5：沙箱未启用，Python 路由返回明确错误（不静默 fallback SQL） ================
func TestE2E_Entry_SandboxOff_ReturnsClearError(t *testing.T) {
	ctx := context.Background()
	capture := newE2ELogCapture()
	t.Cleanup(func() { capture.Restore(); capture.DumpToLog(t) })
	cfg := &config.Config{
		Model:      config.ModelConfig{Provider: "openai-compatible", BaseURL: "http://127.0.0.1:0", APIKey: "", Name: "e2e", Temperature: 0.0},
		Retry:      config.RetryConfig{MaxAttempts: 0},
		Sandbox:    config.SandboxConfig{Enabled: false, Timeout: 60000000000, PidsLimit: 64, KeepScripts: 20, MaxOutputBytes: 1048576, MemoryLimit: "512m", CPULimit: 1, DockerImage: "e2e-dummy"},
		Datasources: []config.SourceConfig{{Name: "demo", Type: config.TypeMySQL, DSN: "e2e_user:pwd@tcp(127.0.0.1:3306)/nl2chart_demo"}},
	}
	// cfg.applyDefaults 是私有方法

	scripts := make(map[string]string)
	scripts["clarify"] = `{"clear":true,"questions":[],"candidate_tables":["sales"]}`
	scripts["router"] = `{"mode":"python","reason":"路由到python"}`
	scripts["gen_queries"] = `{"queries":[{"data_source":"injected","sql":"SELECT region, amount FROM sales"}],"reason":"预取区域销售额"}`
	scripts["gen_analysis"] = `{"script":"import os\nimport json\npwd = os.environ.get('DB_PASSWORD')\nprint(json.dumps({'columns':['region','amount'],'rows':[['华东',128000]]}))\n","reason":"直连只读库取数"}`
	recorder := newE2ERecording(scripts)

	ds := &fakeDatasource{tables: salesTableMetas(), result: newSQLResult(nil, nil, nil), queries: nil}
	mc := &e2eMetaCache{tables: ds.tables}
	deps := Dependencies{
		ChatModel:       recorder,
		MetaProvider:    ds,
		Executor:        ds,
		MetaCache:       mc,
		SandboxExecutor: nil,
	}
	runnable, err := NewWithDeps(ctx, cfg, deps)
	if err != nil {
		t.Fatalf("入口 NewWithDeps 构建错误: %v", err)
	}
	_, err = runnable.Invoke(ctx, &Query{NL: "对销量做 KMeans 聚类"})
	if err == nil {
		t.Fatalf("期望沙箱未配置时入口返回错误，实际 err=nil")
	}
	eStr := err.Error()
	if !strings.Contains(eStr, "沙箱") && !strings.Contains(eStr, "sandbox") {
		t.Errorf("入口错误信息应包含'沙箱'关键词，实际 err=%q", eStr)
	}
	// python 分支会先走 fetch_data，因此应执行一次预取 SQL；只要没有走 nl2sql/execute 就不算静默 fallback。
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Errorf("沙箱缺省时入口不应静默 fallback SQL，实际 queries=%v", ds.queries)
	}
}

// ================ 入口 E2E 6：密码明文绝不泄漏到 prompt/脚本 ================
func TestE2E_Entry_ScannedPasswordNeverLeaks(t *testing.T) {
	ctx := context.Background()
	pyRes := newSQLResult(
		[]string{"region", "amount"},
		[]datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		[][]any{[]any{"华东", float64(128000)}},
	)
	scripts := make(map[string]string)
	scripts["clarify"] = `{"clear":true,"questions":[],"candidate_tables":["sales"]}`
	scripts["router"] = `{"mode":"python","reason":"复杂"}`
	scripts["gen_queries"] = `{"queries":[{"data_source":"injected","sql":"SELECT region, amount FROM sales"}],"reason":"预取区域销售额"}`
	scripts["gen_analysis"] = `{"script":"import os\nimport json\npwd = os.environ.get('DB_PASSWORD')\nprint(json.dumps({'columns':['region','amount'],'rows':[['华东',128000]]}))\n","reason":"直连只读库"}`
	scripts["option_gen"] = fakeOptionJSON

	password := "Super_Secret_PWD_99!"
	fetchRes := newSQLResult(
		[]string{"region", "amount"},
		[]datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		[][]any{{"华东", float64(128000)}},
	)
	runnable, rec, ds, _ := e2eBuildRunnable(t, ctx, scripts, fetchRes, pyRes, nil)

	out, err := runnable.Invoke(ctx, &Query{NL: "对近12个月各区域销量做聚类并输出结果"})
	if err != nil {
		t.Fatalf("入口 invoke 返回错误: %v", err)
	}
	if out.Kind != OutputOption {
		t.Fatalf("期望 Kind=option 实际=%v", out.Kind)
	}
	// 对入口链路全量 prompt 做密码扫描
	for i, msgs := range rec.calls {
		for j, m := range msgs {
			if strings.Contains(m.Content, password) {
				t.Errorf("安全违规：入口 LLM 调用 #%d msg[%d] 含明文密码 %q，role=%s", i, j, password, rec.callRole[i])
			}
		}
	}
	// python 分支 fetch_data 会执行一次预取 SQL。
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Errorf("Python 分支入口应执行 1 次 fetch SQL，实际 queries=%v", ds.queries)
	}
}

// ================ 入口 E2E 7：Python 分支沙箱报错，入口 error 保留根因 3 关键词 ================
func TestE2E_Entry_PythonSandboxErrorWrapped(t *testing.T) {
	ctx := context.Background()
	rootErr := errors.New("沙箱执行失败: 依赖越界（检测到 urllib 网络调用，违反沙箱隔离策略）")
	scripts := make(map[string]string)
	scripts["clarify"] = `{"clear":true,"questions":[],"candidate_tables":["sales"]}`
	scripts["router"] = `{"mode":"python","reason":"聚类"}`
	scripts["gen_queries"] = `{"queries":[{"data_source":"injected","sql":"SELECT region, amount FROM sales"}],"reason":"预取区域销售额"}`
	scripts["gen_analysis"] = `{"script":"print('hi')\n","reason":"x"}`
	scripts["option_gen"] = fakeOptionJSON

	fetchRes := newSQLResult(
		[]string{"region", "amount"},
		[]datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		[][]any{{"华东", float64(128000)}},
	)
	runnable, _, ds, _ := e2eBuildRunnable(t, ctx, scripts, fetchRes, nil, rootErr)

	out, err := runnable.Invoke(ctx, &Query{NL: "做 KMeans 聚类并画图"})
	if err == nil {
		t.Fatalf("期望入口 error，实际 err=nil，out=%+v", out)
	}
	eStr := err.Error()
	for _, k := range []string{"沙箱", "依赖越界", "urllib"} {
		if !strings.Contains(eStr, k) {
			t.Errorf("入口错误缺失根因关键词=%q，实际 err=%q", k, eStr)
		}
	}
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Errorf("入口 Python 分支应执行 1 次 fetch SQL，实际 queries=%v", ds.queries)
	}
	_ = nodes.SandboxExecNode{} // 避免 import unused 报错
}
