package nodes

import (
	"context"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
)

// fakeChatModel 不连接真实模型，按脚本回调返回固定回答；err 非 nil 时
// Generate 直接返回该错误，用于模拟模型调用失败。
type fakeChatModel struct {
	script func(in []*schema.Message) string
	err    error
}

func (m *fakeChatModel) Generate(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &schema.Message{Role: schema.Assistant, Content: m.script(in)}, nil
}

func (m *fakeChatModel) Stream(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if m.err != nil {
		return nil, m.err
	}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(&schema.Message{Role: schema.Assistant, Content: m.script(in)}, nil)
	sw.Close()
	return sr, nil
}

func (m *fakeChatModel) GetType() string { return "fakeChatModel" }

// fakeExecutor 返回固定查询结果并记录执行过的 SQL，err 非 nil 时返回错误。
type fakeExecutor struct {
	result *datasource.QueryResult
	err    error
	sqls   []string
}

func (f *fakeExecutor) Query(_ context.Context, sql string) (*datasource.QueryResult, error) {
	f.sqls = append(f.sqls, sql)
	return f.result, f.err
}

// sq 构造携带目标数据源的单条 ScriptQuery，减少测试样板。
func sq(source, sql string) ScriptQuery {
	return ScriptQuery{DataSource: source, SQL: sql}
}

// testRegistry 构造注册了单一数据源（name）的注册表，Executor 挂载到该源名下。
// 节点仅使用 Exec 路由，Meta 置 nil 即可。
func testRegistry(name string, exec datasource.Executor) *datasource.Registry {
	r := datasource.NewRegistry()
	_ = r.Add(&datasource.Source{Name: name, Type: config.TypeMySQL, Exec: exec})
	return r
}

// testConfig 构造节点单元测试使用的极简配置（重试次数可指定）。
func testConfig(maxAttempts int) *config.Config {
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

// sampleTables 构造一组演示表元数据，供节点测试使用。
func sampleTables() []*datasource.TableMeta {
	return []*datasource.TableMeta{
		{
			Source:  "demo",
			Schema:  "nl2chart_demo",
			Name:    "sales",
			Comment: "销售明细表",
			Columns: []*datasource.ColumnMeta{
				{Name: "region", DataType: "varchar", ColumnType: datasource.ColumnTypeString, Comment: "区域"},
				{Name: "amount", DataType: "decimal", ColumnType: datasource.ColumnTypeNumber, Comment: "销售额"},
			},
		},
	}
}

// sampleResult 构造一组演示查询结果，供节点测试使用。
func sampleResult() *datasource.QueryResult {
	return &datasource.QueryResult{
		Columns: []string{"region", "amount"},
		Types:   []datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		Rows: [][]any{
			{"华东", float64(128000)},
			{"华北", float64(96000)},
		},
		TotalCount: 2,
	}
}

// fakeMetaCache 实现 MetaCache 接口，返回固定的 manifest 与表元数据，
// 并记录各类方法的调用次数，用于验证按需加载路径。各 *Err 字段非 nil 时
// 对应方法返回该错误，用于模拟加载失败。
type fakeMetaCache struct {
	manifests          []*datasource.TableManifest
	tables             []*datasource.TableMeta
	manifestErr        error
	tablesByNamesErr   error
	allTablesErr       error
	manifestCalls      int
	tablesByNamesCalls int
	allTablesCalls     int
	refreshCalls       int
}

func (f *fakeMetaCache) GetManifest(_ context.Context) ([]*datasource.TableManifest, error) {
	f.manifestCalls++
	if f.manifestErr != nil {
		return nil, f.manifestErr
	}
	return f.manifests, nil
}

func (f *fakeMetaCache) GetTablesByNames(_ context.Context, names []string) ([]*datasource.TableMeta, error) {
	f.tablesByNamesCalls++
	if f.tablesByNamesErr != nil {
		return nil, f.tablesByNamesErr
	}
	want := make(map[string]bool, len(names))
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
	f.allTablesCalls++
	if f.allTablesErr != nil {
		return nil, f.allTablesErr
	}
	return f.tables, nil
}

func (f *fakeMetaCache) Refresh(_ context.Context) error {
	f.refreshCalls++
	return nil
}

// sampleManifests 构造一组演示表 manifest 头信息，与 sampleTables 对应，
// 供按需加载模式的节点测试使用。
func sampleManifests() []*datasource.TableManifest {
	return []*datasource.TableManifest{
		{Source: "demo", Schema: "nl2chart_demo", Name: "sales", Comment: "销售明细表", ColumnCount: 2, ColumnKeywords: []string{"区域", "销售额"}},
	}
}
