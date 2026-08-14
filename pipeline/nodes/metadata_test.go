package nodes

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"nl2chart/datasource"
)

// TestFormatMetadataEmpty 验证无元数据时的占位输出
func TestFormatMetadataEmpty(t *testing.T) {
	if got := formatMetadata(nil); got != "(no table metadata)" {
		t.Errorf("formatMetadata(nil) = %q", got)
	}
	if got := formatMetadata([]*datasource.TableMeta{}); got != "(no table metadata)" {
		t.Errorf("formatMetadata(empty) = %q", got)
	}
}

// TestFormatMetadata 验证表名、列名、类型与注释均被格式化输出
func TestFormatMetadata(t *testing.T) {
	out := formatMetadata(sampleTables())
	for _, sub := range []string{
		"TABLE demo.nl2chart_demo.sales -- 销售明细表",
		"- region (varchar): 区域",
		"- amount (decimal): 销售额",
	} {
		if !strings.Contains(out, sub) {
			t.Errorf("formatMetadata output should contain %q, got:\n%s", sub, out)
		}
	}
}

// TestFormatMetadataNoComment 验证无注释时省略注释部分
func TestFormatMetadataNoComment(t *testing.T) {
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "t", Columns: []*datasource.ColumnMeta{{Name: "c", DataType: "int"}}},
	}
	out := formatMetadata(tables)
	if !strings.Contains(out, "TABLE db.t\n  - c (int)") {
		t.Errorf("formatMetadata output mismatch, got:\n%s", out)
	}
	if strings.Contains(out, "--") {
		t.Errorf("formatMetadata should not print comment markers when absent, got:\n%s", out)
	}
}

// TestFormatMetadataWithPrimaryKey 验证主键列输出 [PK] 标记
func TestFormatMetadataWithPrimaryKey(t *testing.T) {
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t", Comment: "test table",
			Columns: []*datasource.ColumnMeta{
				{Name: "id", DataType: "bigint", IsPrimaryKey: true, Comment: "主键"},
			},
		},
	}
	out := formatMetadata(tables)
	if !strings.Contains(out, "  - id (bigint) [PK]: 主键") {
		t.Errorf("formatMetadata should contain PK marker, got:\n%s", out)
	}
}

// TestFormatMetadataWithEnum 验证 ENUM 列输出 [enum: ...] 标记
func TestFormatMetadataWithEnum(t *testing.T) {
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t",
			Columns: []*datasource.ColumnMeta{
				{Name: "status", DataType: "enum", Comment: "状态", EnumValues: []string{"active", "inactive"}},
			},
		},
	}
	out := formatMetadata(tables)
	if !strings.Contains(out, "[enum: active, inactive]") {
		t.Errorf("formatMetadata should contain enum values, got:\n%s", out)
	}
}

// TestFormatMetadataWithSampleValues 验证低基数列输出 [values: ...] 标记
func TestFormatMetadataWithSampleValues(t *testing.T) {
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t",
			Columns: []*datasource.ColumnMeta{
				{Name: "region", DataType: "varchar", Comment: "区域", SampleValues: []string{"华东", "华北"}},
			},
		},
	}
	out := formatMetadata(tables)
	if !strings.Contains(out, "[values: 华东, 华北]") {
		t.Errorf("formatMetadata should contain sample values, got:\n%s", out)
	}
}

// TestFormatMetadataWithRowCount 验证表行数被附加到表注释后
func TestFormatMetadataWithRowCount(t *testing.T) {
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t", Comment: "test", RowCount: 12500,
			Columns: []*datasource.ColumnMeta{{Name: "c", DataType: "int"}},
		},
	}
	out := formatMetadata(tables)
	if !strings.Contains(out, "(~12500 rows)") {
		t.Errorf("formatMetadata should contain row count, got:\n%s", out)
	}
}

// TestFormatMetadataTruncation 验证超过 10 个值时截断为前 10 个并追加省略号
func TestFormatMetadataTruncation(t *testing.T) {
	enumVals := make([]string, 15)
	for i := range enumVals {
		enumVals[i] = fmt.Sprintf("v%d", i)
	}
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t",
			Columns: []*datasource.ColumnMeta{
				{Name: "c", DataType: "enum", EnumValues: enumVals},
			},
		},
	}
	out := formatMetadata(tables)
	want := "v0, v1, v2, v3, v4, v5, v6, v7, v8, v9..."
	if !strings.Contains(out, want) {
		t.Errorf("formatMetadata should contain truncated list %q, got:\n%s", want, out)
	}
	if strings.Contains(out, "v10") {
		t.Errorf("formatMetadata should not contain v10 after truncation, got:\n%s", out)
	}
}

// TestFormatMetadataEnumAndSampleMutuallyExclusive 验证 EnumValues 与 SampleValues 同时存在时优先显示 enum
func TestFormatMetadataEnumAndSampleMutuallyExclusive(t *testing.T) {
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t",
			Columns: []*datasource.ColumnMeta{
				{Name: "c", DataType: "enum", EnumValues: []string{"a"}, SampleValues: []string{"x"}},
			},
		},
	}
	out := formatMetadata(tables)
	if !strings.Contains(out, "[enum: a]") {
		t.Errorf("formatMetadata should contain enum values when both set, got:\n%s", out)
	}
	if strings.Contains(out, "[values: x]") {
		t.Errorf("formatMetadata should not contain sample values when enum is set, got:\n%s", out)
	}
}

// TestFormatMetadataWithDescription 验证表描述行出现在 TABLE 行之后、列列表之前
func TestFormatMetadataWithDescription(t *testing.T) {
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t", Comment: "test table", Description: "这是一张测试表，记录用户行为。",
			Columns: []*datasource.ColumnMeta{
				{Name: "id", DataType: "int"},
			},
		},
	}
	out := formatMetadata(tables)
	descLine := "  描述: 这是一张测试表，记录用户行为。"
	if !strings.Contains(out, descLine) {
		t.Errorf("formatMetadata should contain description line %q, got:\n%s", descLine, out)
	}
	// 验证描述行出现在 TABLE 行之后、列行之前
	tableIdx := strings.Index(out, "TABLE db.t -- test table")
	descIdx := strings.Index(out, descLine)
	colIdx := strings.Index(out, "  - id (int)")
	if tableIdx < 0 || descIdx < 0 || colIdx < 0 {
		t.Fatalf("missing expected segments in output:\n%s", out)
	}
	if !(tableIdx < descIdx && descIdx < colIdx) {
		t.Errorf("description line should appear after TABLE line and before column line, got:\n%s", out)
	}
}

// TestFormatMetadataNoDescription 验证无描述时不输出描述行
func TestFormatMetadataNoDescription(t *testing.T) {
	tables := []*datasource.TableMeta{
		{
			Schema: "db", Name: "t", Comment: "test",
			Columns: []*datasource.ColumnMeta{{Name: "c", DataType: "int"}},
		},
	}
	out := formatMetadata(tables)
	if strings.Contains(out, "描述:") {
		t.Errorf("formatMetadata should not print description line when absent, got:\n%s", out)
	}
}

// TestFormatQAEmpty 验证无对话历史时的占位输出
func TestFormatQAEmpty(t *testing.T) {
	if got := formatQA(nil); got != "(none)" {
		t.Errorf("formatQA(nil) = %q", got)
	}
}

// TestFormatQA 验证历史按序号与 Q/A 格式输出
func TestFormatQA(t *testing.T) {
	out := formatQA([]QA{
		{Question: "时间范围?", Answer: "近6个月"},
		{Question: "哪个区域?", Answer: "华东"},
	})
	for _, sub := range []string{
		"1. Q: 时间范围?",
		"   A: 近6个月",
		"2. Q: 哪个区域?",
		"   A: 华东",
	} {
		if !strings.Contains(out, sub) {
			t.Errorf("formatQA output should contain %q, got:\n%s", sub, out)
		}
	}
}

// TestFormatQueryResultNil 验证 nil 结果的占位输出
func TestFormatQueryResultNil(t *testing.T) {
	if got := formatQueryResult(nil); got != "(no data)" {
		t.Errorf("formatQueryResult(nil) = %q", got)
	}
}

// TestFormatQueryResult 验证查询结果被格式化为含 columns/types/rows/total_count 的 JSON
func TestFormatQueryResult(t *testing.T) {
	out := formatQueryResult(sampleResult())
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("formatQueryResult output is not valid JSON: %v\n%s", err, out)
	}
	cols, ok := payload["columns"].([]any)
	if !ok || len(cols) != 2 {
		t.Errorf("columns = %v, want 2 entries", payload["columns"])
	}
	rows, ok := payload["rows"].([]any)
	if !ok || len(rows) != 2 {
		t.Errorf("rows = %v, want 2 entries", payload["rows"])
	}
	if payload["total_count"].(float64) != 2 {
		t.Errorf("total_count = %v, want 2", payload["total_count"])
	}
	types := payload["types"].([]any)
	if len(types) != 2 || types[0] != "string" || types[1] != "number" {
		t.Errorf("types = %v, want [string number]", types)
	}
}

// TestFormatQueryResultTruncated 验证超过 50 行时只保留前 50 行样本
func TestFormatQueryResultTruncated(t *testing.T) {
	rows := make([][]any, 0, 60)
	for i := 0; i < 60; i++ {
		rows = append(rows, []any{i})
	}
	out := formatQueryResult(&datasource.QueryResult{
		Columns:    []string{"n"},
		Types:      []datasource.ColumnType{datasource.ColumnTypeNumber},
		Rows:       rows,
		TotalCount: 60,
	})
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("formatQueryResult output is not valid JSON: %v", err)
	}
	got := len(payload["rows"].([]any))
	if got != 50 {
		t.Errorf("sampled rows = %d, want 50", got)
	}
}

// TestFormatQueryResultMarshalFailure 验证无法序列化时返回占位错误信息
func TestFormatQueryResultMarshalFailure(t *testing.T) {
	out := formatQueryResult(&datasource.QueryResult{
		Columns: []string{"c"},
		Rows:    [][]any{{make(chan int)}},
	})
	if !strings.HasPrefix(out, "(failed to format query result:") {
		t.Errorf("formatQueryResult output = %q, want failure prefix", out)
	}
}

// TestFormatManifestEmpty 验证无 manifest 时的占位输出
func TestFormatManifestEmpty(t *testing.T) {
	if got := formatManifest(nil); got != "(no table manifest)" {
		t.Errorf("formatManifest(nil) = %q", got)
	}
	if got := formatManifest([]*datasource.TableManifest{}); got != "(no table manifest)" {
		t.Errorf("formatManifest(empty) = %q", got)
	}
}

// TestFormatManifest 验证表名、注释、列数与关键词均被格式化输出
func TestFormatManifest(t *testing.T) {
	out := formatManifest(sampleManifests())
	if !strings.Contains(out, "TABLE demo.nl2chart_demo.sales -- 销售明细表 (2 columns, keywords: 区域,销售额)") {
		t.Errorf("formatManifest output should contain full manifest line, got:\n%s", out)
	}
}

// TestFormatManifestNoComment 验证无注释但有关键词时的格式
func TestFormatManifestNoComment(t *testing.T) {
	manifests := []*datasource.TableManifest{
		{Schema: "db", Name: "orders", ColumnCount: 3, ColumnKeywords: []string{"订单", "金额"}},
	}
	out := formatManifest(manifests)
	if !strings.Contains(out, "TABLE db.orders (3 columns, keywords: 订单,金额)") {
		t.Errorf("formatManifest output should contain manifest without comment, got:\n%s", out)
	}
	if strings.Contains(out, "--") {
		t.Errorf("formatManifest should not print comment markers when absent, got:\n%s", out)
	}
}

// TestFormatManifestNoKeywords 验证有注释但无关键词时的格式
func TestFormatManifestNoKeywords(t *testing.T) {
	manifests := []*datasource.TableManifest{
		{Schema: "db", Name: "products", Comment: "产品表", ColumnCount: 5},
	}
	out := formatManifest(manifests)
	if !strings.Contains(out, "TABLE db.products -- 产品表 (5 columns)") {
		t.Errorf("formatManifest output should contain manifest without keywords, got:\n%s", out)
	}
	if strings.Contains(out, "keywords:") {
		t.Errorf("formatManifest should not print keywords when absent, got:\n%s", out)
	}
}

// TestFormatManifestWithDescription 验证 manifest 描述行出现在表头行之后
func TestFormatManifestWithDescription(t *testing.T) {
	manifests := []*datasource.TableManifest{
		{Schema: "db", Name: "t", Comment: "test", ColumnCount: 3, Description: "测试表描述。"},
	}
	out := formatManifest(manifests)
	descLine := "  描述: 测试表描述。"
	if !strings.Contains(out, descLine) {
		t.Errorf("formatManifest should contain description line %q, got:\n%s", descLine, out)
	}
	// 验证描述行出现在 manifest 头行之后
	headerIdx := strings.Index(out, "TABLE db.t -- test (3 columns)")
	descIdx := strings.Index(out, descLine)
	if headerIdx < 0 || descIdx < 0 {
		t.Fatalf("missing expected segments in output:\n%s", out)
	}
	if headerIdx >= descIdx {
		t.Errorf("description line should appear after manifest header, got:\n%s", out)
	}
}

// TestReferencesNonCandidateTablesTrue 验证 SQL 引用候选集外表时返回 true
func TestReferencesNonCandidateTablesTrue(t *testing.T) {
	sql := "SELECT * FROM orders"
	candidates := []string{"sales"}
	if !referencesNonCandidateTables(sql, candidates) {
		t.Error("referencesNonCandidateTables should return true when SQL references non-candidate table")
	}
}

// TestReferencesNonCandidateTablesFalse 验证 SQL 仅引用候选表时返回 false
func TestReferencesNonCandidateTablesFalse(t *testing.T) {
	sql := "SELECT region, SUM(amount) FROM sales GROUP BY region"
	candidates := []string{"sales"}
	if referencesNonCandidateTables(sql, candidates) {
		t.Error("referencesNonCandidateTables should return false when SQL only references candidate tables")
	}
}

// TestReferencesNonCandidateTablesWithSchema 验证 schema.table 格式的匹配
func TestReferencesNonCandidateTablesWithSchema(t *testing.T) {
	// 候选表以 schema.table 形式给出，SQL 也用 schema.table 形式。
	sql := "SELECT * FROM nl2chart_demo.sales"
	candidates := []string{"nl2chart_demo.sales"}
	if referencesNonCandidateTables(sql, candidates) {
		t.Error("referencesNonCandidateTables should return false for schema.table candidate match")
	}
	// 候选表用 schema.table，SQL 引用其他 schema 下的表。
	sql2 := "SELECT * FROM nl2chart_demo.orders"
	if !referencesNonCandidateTables(sql2, candidates) {
		t.Error("referencesNonCandidateTables should return true when SQL references a different table")
	}
}

// TestReferencesNonCandidateTablesBacktickSchema 验证反引号包裹的 schema.table
// 形式（如 `db`.`sales`）也能正确识别为候选表，不触发误回退。
func TestReferencesNonCandidateTablesBacktickSchema(t *testing.T) {
	// 模型常见的反引号写法：FROM `nl2chart_demo`.`sales`
	sql := "SELECT `category`, SUM(`amount`) FROM `nl2chart_demo`.`sales` WHERE `order_date` >= '2026-01-01' GROUP BY `category`"
	candidates := []string{"sales"}
	if referencesNonCandidateTables(sql, candidates) {
		t.Error("referencesNonCandidateTables should return false for backtick-qualified schema.table candidate")
	}
	// 反引号包裹但引用非候选表
	sql2 := "SELECT * FROM `nl2chart_demo`.`orders`"
	if !referencesNonCandidateTables(sql2, candidates) {
		t.Error("referencesNonCandidateTables should return true for backtick-qualified non-candidate table")
	}
	// 仅反引号包裹表名（无 schema 前缀）
	sql3 := "SELECT * FROM `sales`"
	if referencesNonCandidateTables(sql3, candidates) {
		t.Error("referencesNonCandidateTables should return false for backtick-wrapped candidate table name")
	}
}
