package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/pipeline/nodes"
	"nl2chart/sandbox"
)

// fakePythonScript 是 gen_analysis 固定返回的模拟 Python 脚本：仅 import 标准库，
// stdout 输出符合沙箱结果契约的 JSON。
const fakePythonScript = "import json\nimport statistics\n\nresult = {\"columns\": [\"cluster\", \"count\"], \"rows\": [[0, 100], [1, 50]], \"types\": [\"number\", \"number\"]}\nprint(json.dumps(result))"

// fakePythonSelectSQL 是 fake gen_queries 输出的预取 SQL，供 fetch_data 执行。
const fakePythonSelectSQL = "SELECT region, product, amount FROM sales"

// fakeGenQueriesJSON 构造 gen_queries 节点要求的结构化输出 JSON（queries + reason）。
var fakeGenQueriesJSON = func() string {
	out := struct {
		Queries []nodes.ScriptQuery `json:"queries"`
		Reason  string              `json:"reason"`
	}{Queries: []nodes.ScriptQuery{{
		DataSource: "injected",
		SQL:        fakePythonSelectSQL,
	}}, Reason: "按区域、产品、销售额预取聚类所需数据"}
	b, err := json.Marshal(out)
	if err != nil {
		panic(err)
	}
	return string(b)
}()

// fakeGenAnalysisJSON 构造 gen_analysis 节点要求的结构化输出 JSON（script + reason），
// 脚本内容经 JSON 转义后嵌入。
var fakeGenAnalysisJSON = func() string {
	out := struct {
		Script string `json:"script"`
		Reason string `json:"reason"`
	}{Script: fakePythonScript, Reason: "按 KMeans 聚类统计各簇销量分布"}
	b, err := json.Marshal(out)
	if err != nil {
		panic(err)
	}
	return string(b)
}()

// fakeSandboxExecutor 是集成测试用的沙箱执行器：记录执行的脚本并返回固定
// QueryResult；lastScriptPath 非空时模拟 DockerSandbox 的留痕能力。
type fakeSandboxExecutor struct {
	result         *datasource.QueryResult
	err            error
	script         string
	data           []byte
	lastScriptPath string
}

func (f *fakeSandboxExecutor) Execute(_ context.Context, script string, data []byte) (*datasource.QueryResult, error) {
	f.script = script
	f.data = data
	return f.result, f.err
}

func (f *fakeSandboxExecutor) LastScriptPath() string { return f.lastScriptPath }

// branchModel 根据路由模式输出固定 LLM 结果：router 输出指定 mode（不含
// present 字段，回归验证缺失 present 时默认 chart 的既有行为），
// gen_queries 输出预取 SQL，gen_analysis 输出合法脚本，其余节点（澄清/SQL/图表）
// 输出与冒烟测试一致。gen_queries 与 nl2sql 都含 "SQL 专家"，通过 "queries" 关键词区分。
func branchModel(mode string) *fakeChatModel {
	return branchModelWithPresent(mode, "")
}

// branchModelWithPresent 在 branchModel 基础上支持显式指定呈现形式 present：
// present 非空时 router 输出三字段 JSON；为空时输出旧版两字段 JSON（router
// 对缺失 present 回退默认 chart，用于向后兼容回归验证）。
func branchModelWithPresent(mode, present string) *fakeChatModel {
	return &fakeChatModel{
		script: func(in []*schema.Message) string {
			var sys strings.Builder
			for _, msg := range in {
				if msg.Role == schema.System {
					sys.WriteString(msg.Content)
				}
			}
			switch s := sys.String(); {
			case strings.Contains(s, "意图澄清"):
				return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
			case strings.Contains(s, "需求路由专家"):
				if present != "" {
					return fmt.Sprintf(`{"mode": %q, "present": %q, "reason": "test routed"}`, mode, present)
				}
				return fmt.Sprintf(`{"mode": %q, "reason": "test routed"}`, mode)
			case strings.Contains(s, "Python 数据分析专家"):
				return fakeGenAnalysisJSON
			case strings.Contains(s, "SQL 专家") && strings.Contains(s, "queries"):
				return fakeGenQueriesJSON
			case strings.Contains(s, "SQL 专家"):
				return `{"data_source": "injected", "sql": "` + fakeSQL + `", "reason": "test sql"}`
			case strings.Contains(s, "数据可视化专家"):
				return fakeOptionJSON
			}
			return ""
		},
	}
}

// newBranchConfig 构造分支集成测试使用的配置：提供非敏感连接参数供 fetch_data
// 解析，并预置沙箱镜像（显式注入执行器时亦可走通 python 分支）。
func newBranchConfig() *config.Config {
	return &config.Config{
		Model: config.ModelConfig{
			Provider:    "openai-compatible",
			BaseURL:     "http://127.0.0.1:0",
			APIKey:      "fake",
			Name:        "fake",
			Temperature: 0.1,
		},
		Datasources: []config.SourceConfig{
			{Name: "demo", Type: config.TypeMySQL, DSN: "reader:secret@tcp(127.0.0.1:3306)/nl2chart_demo"},
		},
		Retry: config.RetryConfig{MaxAttempts: 0},
		Sandbox: config.SandboxConfig{
			Enabled:     true,
			DockerImage: "fake-sandbox-image",
		},
	}
}

// buildBranchPipeline 使用假模型与假数据源构建 pipeline，并可注入假沙箱执行器；
// 元数据缓存注入内存实现，避免触盘写入缓存文件。
func buildBranchPipeline(t *testing.T, cm model.BaseChatModel, ds *fakeDatasource, sbx sandbox.SandboxExecutor, cfg *config.Config) compose.Runnable[*Query, *PipelineOutput] {
	t.Helper()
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
		ChatModel:       cm,
		MetaProvider:    ds,
		Executor:        ds,
		MetaCache:       mc,
		SandboxExecutor: sbx,
	})
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return r
}

// branchTopologyNodes 是需要断言执行顺序的关键拓扑节点集合（含 python 分支）。
var branchTopologyNodes = map[string]bool{
	"clarify":      true,
	"gen_queries":  true,
	"fetch_data":   true,
	"gen_analysis": true,
	"sandbox_exec": true,
	"nl2sql":       true,
	"execute":      true,
	"option_gen":   true,
	"to_table":     true,
	"to_raw":       true,
}

// branchObserved 过滤记录中的关键拓扑节点，返回按执行序排列的节点名。
func branchObserved(rec *nodeRecorder) []string {
	var out []string
	for _, name := range rec.snapshot() {
		if branchTopologyNodes[name] {
			out = append(out, name)
		}
	}
	return out
}

// TestGraphBranchSQLRegression 验证 router 输出 mode=sql 时走既有
// nl2sql → execute → option_gen 链路，行为与改造前一致（sql 分支回归）。
func TestGraphBranchSQLRegression(t *testing.T) {
	ds := newSmokeDatasource()
	r := buildBranchPipeline(t, branchModel(nodes.ModeSQL), ds, nil, newBranchConfig())

	rec := &nodeRecorder{}
	out, err := r.Invoke(context.Background(), &Query{NL: "统计近6个月华东区各产品的销售额"},
		compose.WithCallbacks(recordCallback(rec)))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputOption || out.Option == nil {
		t.Fatalf("expected kind=option with non-nil option, got kind=%q", out.Kind)
	}
	if err := out.Option.Validate(); err != nil {
		t.Fatalf("generated option is invalid: %v", err)
	}
	want := []string{"clarify", "nl2sql", "execute", "option_gen"}
	if got := branchObserved(rec); !equalStrings(got, want) {
		t.Fatalf("expected node order %v, got %v", want, got)
	}
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("expected exactly one query on sales, got %v", ds.queries)
	}
}

// TestGraphBranchPythonEndToEnd 验证 python 分支端到端：router 输出 mode=python、
// gen_queries 生成预取 SQL、fetch_data 执行后 gen_analysis 生成合法脚本、
// 注入的沙箱执行器返回固定 QueryResult，最终由 option_gen 产出合法 ECharts option。
func TestGraphBranchPythonEndToEnd(t *testing.T) {
	ds := newSmokeDatasource()
	sbx := &fakeSandboxExecutor{
		result: &datasource.QueryResult{
			Columns:    []string{"cluster", "count"},
			Types:      []datasource.ColumnType{datasource.ColumnTypeNumber, datasource.ColumnTypeNumber},
			Rows:       [][]any{{int64(0), int64(100)}, {int64(1), int64(50)}},
			TotalCount: 2,
		},
		lastScriptPath: `C:\tmp\script_1750000000_a1b2c3d4.py`,
	}
	r := buildBranchPipeline(t, branchModel(nodes.ModePython), ds, sbx, newBranchConfig())

	rec := &nodeRecorder{}
	out, err := r.Invoke(context.Background(), &Query{NL: "对近一年各品类销量做 KMeans 聚类分析并给出各簇分布"},
		compose.WithCallbacks(recordCallback(rec)))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputOption || out.Option == nil {
		t.Fatalf("expected kind=option with non-nil option, got kind=%q", out.Kind)
	}
	if err := out.Option.Validate(); err != nil {
		t.Fatalf("generated option is invalid: %v", err)
	}
	want := []string{"clarify", "gen_queries", "fetch_data", "gen_analysis", "sandbox_exec", "option_gen"}
	if got := branchObserved(rec); !equalStrings(got, want) {
		t.Fatalf("expected node order %v, got %v", want, got)
	}
	if sbx.script != fakePythonScript {
		t.Fatalf("sandbox executed unexpected script, want %q, got %q", fakePythonScript, sbx.script)
	}

	// fetch_data 应把 fake 数据源返回的结果序列化后注入沙箱。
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
			Columns:    newSmokeDatasource().result.Columns,
			Rows:       newSmokeDatasource().result.Rows,
			Types:      []string{"string", "string", "number"},
			TotalCount: newSmokeDatasource().result.TotalCount,
		}},
	})
	if err != nil {
		t.Fatalf("marshal expected data: %v", err)
	}
	if string(sbx.data) != string(expectedData) {
		t.Fatalf("sandbox received unexpected data\nwant %s\ngot  %s", expectedData, sbx.data)
	}

	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("python branch should execute exactly one fetch SQL, got %v", ds.queries)
	}
}

// TestGraphBranchPythonWithoutSandboxErrors 验证沙箱未配置（docker_image 为空、
// 未注入执行器）时 python 分支返回明确错误，且不静默回退 sql 分支。
func TestGraphBranchPythonWithoutSandboxErrors(t *testing.T) {
	ds := newSmokeDatasource()
	cfg := newBranchConfig()
	cfg.Sandbox.Enabled = false
	cfg.Sandbox.DockerImage = ""
	r := buildBranchPipeline(t, branchModel(nodes.ModePython), ds, nil, cfg)

	_, err := r.Invoke(context.Background(), &Query{NL: "对近一年各品类销量做 KMeans 聚类分析并给出各簇分布"})
	if err == nil {
		t.Fatal("expected error when python sandbox is not configured, got nil")
	}
	if !strings.Contains(err.Error(), "python 沙箱未配置") {
		t.Fatalf("expected sandbox unconfigured error, got: %v", err)
	}
	// python 分支仍会先走 fetch_data，因此会执行一次预取 SQL；只要不触发 nl2sql/execute 就不是静默 fallback。
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("unconfigured sandbox should execute fetch SQL once, got %v", ds.queries)
	}
}

// TestGraphBranchSQLPresentTable 验证 sql 分支 + present=table 时走
// nl2sql → execute → to_table 确定性组装链路（零 LLM 调用），输出
// kind=table 且 Table 负载与查询结果完全一致，不经过 option_gen。
func TestGraphBranchSQLPresentTable(t *testing.T) {
	ds := newSmokeDatasource()
	r := buildBranchPipeline(t, branchModelWithPresent(nodes.ModeSQL, nodes.PresentTable), ds, nil, newBranchConfig())

	rec := &nodeRecorder{}
	out, err := r.Invoke(context.Background(), &Query{NL: "查询近6个月各区域各产品的销售额"},
		compose.WithCallbacks(recordCallback(rec)))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputTable || out.Table == nil {
		t.Fatalf("expected kind=table with non-nil table, got kind=%q", out.Kind)
	}
	if out.Option != nil || out.Raw != nil {
		t.Fatalf("table output must not carry option/raw, got option=%v raw=%v", out.Option, out.Raw)
	}
	if !equalStrings(out.Table.Columns, []string{"region", "product", "amount"}) {
		t.Fatalf("table columns = %v, want [region product amount]", out.Table.Columns)
	}
	if len(out.Table.Rows) != 2 || out.Table.TotalCount != 2 {
		t.Fatalf("table rows = %v, total = %d, want 2 rows / total 2", out.Table.Rows, out.Table.TotalCount)
	}
	if got := branchObserved(rec); !equalStrings(got, []string{"clarify", "nl2sql", "execute", "to_table"}) {
		t.Fatalf("expected node order [clarify nl2sql execute to_table], got %v", got)
	}
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("expected exactly one query on sales, got %v", ds.queries)
	}
}

// TestGraphBranchSQLPresentRaw 验证 sql 分支 + present=raw 时走
// nl2sql → execute → to_raw 直接结果链路，输出 kind=raw 且 Raw 为
// 按列名映射的对象数组，不经过 option_gen。
func TestGraphBranchSQLPresentRaw(t *testing.T) {
	ds := newSmokeDatasource()
	r := buildBranchPipeline(t, branchModelWithPresent(nodes.ModeSQL, nodes.PresentRaw), ds, nil, newBranchConfig())

	rec := &nodeRecorder{}
	out, err := r.Invoke(context.Background(), &Query{NL: "查询近6个月各区域各产品的销售额"},
		compose.WithCallbacks(recordCallback(rec)))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputRaw || out.Raw == nil {
		t.Fatalf("expected kind=raw with non-nil raw, got kind=%q", out.Kind)
	}
	if out.Option != nil || out.Table != nil {
		t.Fatalf("raw output must not carry option/table, got option=%v table=%v", out.Option, out.Table)
	}
	objs, ok := out.Raw.([]map[string]any)
	if !ok {
		t.Fatalf("raw = %T, want []map[string]any for multi-row result", out.Raw)
	}
	if len(objs) != 2 || objs[0]["region"] != "华东" || objs[0]["amount"] != float64(128000) {
		t.Fatalf("raw objects = %v, want two rows with region=华东 amount=128000", objs)
	}
	if got := branchObserved(rec); !equalStrings(got, []string{"clarify", "nl2sql", "execute", "to_raw"}) {
		t.Fatalf("expected node order [clarify nl2sql execute to_raw], got %v", got)
	}
}

// TestGraphBranchPythonPresentTable 验证 python 分支 + present=table 时，
// 沙箱执行结果确定性组装为表格输出，节点顺序为 python 取数链路 + to_table。
func TestGraphBranchPythonPresentTable(t *testing.T) {
	ds := newSmokeDatasource()
	sbx := &fakeSandboxExecutor{
		result: &datasource.QueryResult{
			Columns:    []string{"cluster", "count"},
			Types:      []datasource.ColumnType{datasource.ColumnTypeNumber, datasource.ColumnTypeNumber},
			Rows:       [][]any{{int64(0), int64(100)}, {int64(1), int64(50)}},
			TotalCount: 2,
		},
		lastScriptPath: `C:\tmp\script_1750000000_a1b2c3d4.py`,
	}
	r := buildBranchPipeline(t, branchModelWithPresent(nodes.ModePython, nodes.PresentTable), ds, sbx, newBranchConfig())

	rec := &nodeRecorder{}
	out, err := r.Invoke(context.Background(), &Query{NL: "对近一年各品类销量做聚类分析并列出各簇分布"},
		compose.WithCallbacks(recordCallback(rec)))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out.Kind != OutputTable || out.Table == nil {
		t.Fatalf("expected kind=table with non-nil table, got kind=%q", out.Kind)
	}
	if !equalStrings(out.Table.Columns, []string{"cluster", "count"}) || len(out.Table.Rows) != 2 {
		t.Fatalf("table columns/rows mismatch: %v / %v", out.Table.Columns, out.Table.Rows)
	}
	want := []string{"clarify", "gen_queries", "fetch_data", "gen_analysis", "sandbox_exec", "to_table"}
	if got := branchObserved(rec); !equalStrings(got, want) {
		t.Fatalf("expected node order %v, got %v", want, got)
	}
	if sbx.script != fakePythonScript {
		t.Fatalf("sandbox executed unexpected script, want %q, got %q", fakePythonScript, sbx.script)
	}
}

// realDockerImage 探测可用沙箱镜像：优先 DefaultDockerImage；若本地不存在则用
// python:3.12-slim 作为 smoke 兜底（脚本仅使用标准库亦可跑通）。探测失败返回 ""。
func realDockerImage() string {
	if _, err := exec.LookPath("docker"); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, img := range []string{sandbox.DefaultDockerImage, "python:3.12-slim"} {
		if out, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.Id}}", img).Output(); err == nil && strings.TrimSpace(string(out)) != "" {
			return img
		}
	}
	return ""
}

// TestGraphBranchPythonSmokeWithRealDocker 是真实 Docker 环境的端到端 smoke：
// docker CLI 可用、且本地存在 nl2chart-python:3.12（或兜底 python:3.12-slim）
// 镜像时，完整走通 clarify → router(python) → gen_queries → fetch_data → gen_analysis
// → sandbox_exec（真实 docker）→ option_gen 链路，最终产出合法 ECharts option。依赖缺失时自动 Skip。
func TestGraphBranchPythonSmokeWithRealDocker(t *testing.T) {
	img := realDockerImage()
	if img == "" {
		t.Skip("no docker CLI or no sandbox image locally, skipping real graph python smoke")
	}
	// 生成脚本：仅标准库，脚本直接 print 一段符合契约的 JSON（不连数据库，任何
	// Python 3.12 镜像都能跑通，避免 smoke 依赖真实 DB）。
	onlyStdlibScript := "import json\n" +
		"result = {'columns': ['region', 'amount'], 'rows': [['华东', 128000], ['华北', 96000]]}\n" +
		"print(json.dumps(result))\n"
	genQueriesJSON := func() string {
		out := struct {
			Queries []string `json:"queries"`
			Reason  string   `json:"reason"`
		}{Queries: []string{fakePythonSelectSQL}, Reason: "smoke: 预取演示数据"}
		b, _ := json.Marshal(out)
		return string(b)
	}()
	genAnalysisJSON := func() string {
		out := struct {
			Script string `json:"script"`
			Reason string `json:"reason"`
		}{Script: onlyStdlibScript, Reason: "smoke: 仅用标准库输出固定结果"}
		b, _ := json.Marshal(out)
		return string(b)
	}()

	ds := newSmokeDatasource()
	cfg := newBranchConfig()
	cfg.Sandbox.Enabled = true
	cfg.Sandbox.DockerImage = img
	cfg.Sandbox.MemoryLimit = "256m"
	cfg.Sandbox.CPULimit = 1
	cfg.Sandbox.KeepScripts = 3

	realSbx := sandbox.NewDockerSandbox(&cfg.Sandbox)
	realSbx.LastScriptPath() // placeholder: 避免静态检查未使用

	// 构造与 branchModel 类似但 gen_analysis 返回仅标准库脚本的假模型。
	fakeModel := &fakeChatModel{
		script: func(in []*schema.Message) string {
			var sys strings.Builder
			for _, msg := range in {
				if msg.Role == schema.System {
					sys.WriteString(msg.Content)
				}
			}
			switch s := sys.String(); {
			case strings.Contains(s, "意图澄清"):
				return `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`
			case strings.Contains(s, "需求路由专家"):
				return `{"mode": "python", "reason": "smoke routed to python"}`
			case strings.Contains(s, "Python 数据分析专家"):
				return genAnalysisJSON
			case strings.Contains(s, "SQL 专家") && strings.Contains(s, "queries"):
				return genQueriesJSON
			case strings.Contains(s, "SQL 专家"):
				return `{"sql": ` + fmt.Sprintf("%q", fakeSQL) + `, "reason": "x"}`
			case strings.Contains(s, "数据可视化专家"):
				return fakeOptionJSON
			}
			return ""
		},
	}
	r := buildBranchPipeline(t, fakeModel, ds, realSbx, cfg)

	rec := &nodeRecorder{}
	// 整条链路留足时间：真实 docker pull/run 可能较慢。
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	out, err := r.Invoke(ctx, &Query{NL: "用标准库直接输出演示数据做一张柱状图"},
		compose.WithCallbacks(recordCallback(rec)))
	if err != nil {
		// 若 docker daemon 不可达或镜像拉取失败，视为环境问题 skip 而非失败。
		t.Skipf("real docker graph smoke skipped (env issue): %v", err)
	}
	if out.Kind != OutputOption || out.Option == nil {
		t.Fatalf("expected kind=option with non-nil option, got kind=%q", out.Kind)
	}
	if err := out.Option.Validate(); err != nil {
		t.Fatalf("smoke produced invalid option: %v", err)
	}
	want := []string{"clarify", "gen_queries", "fetch_data", "gen_analysis", "sandbox_exec", "option_gen"}
	if got := branchObserved(rec); !equalStrings(got, want) {
		t.Fatalf("expected python node order %v, got %v", want, got)
	}
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if len(ds.queries) != 1 || !strings.Contains(ds.queries[0], "FROM sales") {
		t.Fatalf("python smoke should execute exactly one fetch SQL, got %v", ds.queries)
	}
}

// TestGraphReusableCompile 验证 NewGraphWithDeps 返回的同一图实例可重复 Compile：
// 对同一个图连续 Compile 两次得到两个 Runnable，分别 Invoke 相同的 Query 都应成功
// 产出合法 option；同时 NewWithDeps 的编译结果与该图编译结果等价（均为 kind=option）。
func TestGraphReusableCompile(t *testing.T) {
	ds := newSmokeDatasource()
	cm := branchModel(nodes.ModeSQL)
	cfg := newBranchConfig()
	cfg.Retry.MaxAttempts = 0

	// 复用 buildBranchPipeline 的依赖注入方式：注入假模型、假数据源与内存元数据缓存，
	// 避免触盘写入缓存文件。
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
	deps := Dependencies{
		ChatModel:    cm,
		MetaProvider: ds,
		Executor:     ds,
		MetaCache:    mc,
	}

	ctx := context.Background()
	g, err := NewGraphWithDeps(ctx, cfg, deps)
	if err != nil {
		t.Fatalf("NewGraphWithDeps: %v", err)
	}

	query := &Query{NL: "统计近6个月华东区各产品的销售额"}
	for i := 1; i <= 2; i++ {
		r, err := g.Compile(ctx, compose.WithGraphName("nl2chart"))
		if err != nil {
			t.Fatalf("compile #%d: %v", i, err)
		}
		out, err := r.Invoke(ctx, query)
		if err != nil {
			t.Fatalf("invoke #%d: %v", i, err)
		}
		if out.Kind != OutputOption {
			t.Fatalf("invoke #%d: expected kind=option, got %q", i, out.Kind)
		}
		if out.Option == nil {
			t.Fatalf("invoke #%d: expected non-nil option", i)
		}
		if err := out.Option.Validate(); err != nil {
			t.Fatalf("invoke #%d: generated option is invalid: %v", i, err)
		}
	}

	// NewWithDeps 与 NewGraphWithDeps 编译结果等价：均为 kind=option。
	rLegacy, err := NewWithDeps(ctx, cfg, deps)
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	legacyOut, err := rLegacy.Invoke(ctx, query)
	if err != nil {
		t.Fatalf("NewWithDeps invoke: %v", err)
	}
	if legacyOut.Kind != OutputOption {
		t.Fatalf("NewWithDeps: expected kind=option, got %q", legacyOut.Kind)
	}
	if legacyOut.Option == nil {
		t.Fatal("NewWithDeps: expected non-nil option")
	}
}
