package nodes

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/datasource"
)

// TestEnrichTablesGeneratesDescription 验证为空描述的表生成 LLM 描述
func TestEnrichTablesGeneratesDescription(t *testing.T) {
	want := "这是销售明细表，记录各区域产品销售额。"
	cm := &fakeChatModel{
		script: func(in []*schema.Message) string { return want },
	}
	e, err := NewTableEnricher(context.Background(), testConfig(1), cm)
	if err != nil {
		t.Fatalf("NewTableEnricher: %v", err)
	}
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "t1", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
		{Schema: "db", Name: "t2", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
		{Schema: "db", Name: "t3", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	if err := e.EnrichTables(context.Background(), tables); err != nil {
		t.Fatalf("EnrichTables: %v", err)
	}
	for _, tbl := range tables {
		if tbl.Description != want {
			t.Errorf("table %s.%s description = %q, want %q", tbl.Schema, tbl.Name, tbl.Description, want)
		}
	}
}

// TestEnrichTablesSkipsExisting 验证已有描述的表不会被重新生成
func TestEnrichTablesSkipsExisting(t *testing.T) {
	existing := "existing desc"
	newDesc := "new desc"
	cm := &fakeChatModel{
		script: func(in []*schema.Message) string { return newDesc },
	}
	e, err := NewTableEnricher(context.Background(), testConfig(1), cm)
	if err != nil {
		t.Fatalf("NewTableEnricher: %v", err)
	}
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "t1", Description: existing, Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
		{Schema: "db", Name: "t2", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	if err := e.EnrichTables(context.Background(), tables); err != nil {
		t.Fatalf("EnrichTables: %v", err)
	}
	if tables[0].Description != existing {
		t.Errorf("table t1 description should be unchanged = %q, got %q", existing, tables[0].Description)
	}
	if tables[1].Description != newDesc {
		t.Errorf("table t2 description = %q, want %q", tables[1].Description, newDesc)
	}
}

// TestEnrichTablesPartialFailure 验证模型全部失败时返回错误且描述保持为空
func TestEnrichTablesPartialFailure(t *testing.T) {
	cm := &fakeChatModel{
		err: errors.New("model unavailable"),
	}
	e, err := NewTableEnricher(context.Background(), testConfig(1), cm)
	if err != nil {
		t.Fatalf("NewTableEnricher: %v", err)
	}
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "t1", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
		{Schema: "db", Name: "t2", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	if err := e.EnrichTables(context.Background(), tables); err == nil {
		t.Fatal("EnrichTables should return error when model fails, got nil")
	}
	for _, tbl := range tables {
		if tbl.Description != "" {
			t.Errorf("table %s.%s description should be empty on failure, got %q", tbl.Schema, tbl.Name, tbl.Description)
		}
	}
}

// TestEnrichTablesEmptyList 验证空表列表时立即返回 nil
func TestEnrichTablesEmptyList(t *testing.T) {
	cm := &fakeChatModel{
		script: func(in []*schema.Message) string { return "should not be called" },
	}
	e, err := NewTableEnricher(context.Background(), testConfig(1), cm)
	if err != nil {
		t.Fatalf("NewTableEnricher: %v", err)
	}
	if err := e.EnrichTables(context.Background(), nil); err != nil {
		t.Errorf("EnrichTables(nil) should return nil, got %v", err)
	}
	if err := e.EnrichTables(context.Background(), []*datasource.TableMeta{}); err != nil {
		t.Errorf("EnrichTables(empty) should return nil, got %v", err)
	}
}

// TestEnrichTablesAllHaveDescriptions 验证所有表已有描述时不调用 LLM
func TestEnrichTablesAllHaveDescriptions(t *testing.T) {
	var calls int
	cm := &fakeChatModel{
		script: func(in []*schema.Message) string {
			calls++
			return "should not be called"
		},
	}
	e, err := NewTableEnricher(context.Background(), testConfig(1), cm)
	if err != nil {
		t.Fatalf("NewTableEnricher: %v", err)
	}
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "t1", Description: "desc1", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
		{Schema: "db", Name: "t2", Description: "desc2", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	if err := e.EnrichTables(context.Background(), tables); err != nil {
		t.Errorf("EnrichTables should return nil when all have descriptions, got %v", err)
	}
	if calls != 0 {
		t.Errorf("LLM should not be called when all tables have descriptions, got %d calls", calls)
	}
}

// TestEnrichTablesMarkdownFenceStripped 验证 LLM 输出的 markdown 代码块围栏被去除
func TestEnrichTablesMarkdownFenceStripped(t *testing.T) {
	cm := &fakeChatModel{
		script: func(in []*schema.Message) string {
			return "```text\n这是描述文本。\n```"
		},
	}
	e, err := NewTableEnricher(context.Background(), testConfig(1), cm)
	if err != nil {
		t.Fatalf("NewTableEnricher: %v", err)
	}
	tables := []*datasource.TableMeta{
		{Schema: "db", Name: "t1", Columns: []*datasource.ColumnMeta{{Name: "id", DataType: "int"}}},
	}
	if err := e.EnrichTables(context.Background(), tables); err != nil {
		t.Fatalf("EnrichTables: %v", err)
	}
	if tables[0].Description != "这是描述文本。" {
		t.Errorf("description should strip markdown fences, got %q", tables[0].Description)
	}
}
