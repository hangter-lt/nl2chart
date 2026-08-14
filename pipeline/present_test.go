package pipeline

import (
	"reflect"
	"testing"

	"nl2chart/datasource"
)

// TestBuildTableData 验证查询结果确定性映射为 TableData
func TestBuildTableData(t *testing.T) {
	r := &datasource.QueryResult{
		Columns:    []string{"region", "sales"},
		Types:      []datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		Rows:       [][]any{{"华东", int64(128000)}, {"华北", int64(96000)}},
		TotalCount: 2,
		Truncated:  false,
	}
	td := buildTableData(r)
	if td == nil {
		t.Fatal("table data should not be nil")
	}
	if !reflect.DeepEqual(td.Columns, []string{"region", "sales"}) {
		t.Errorf("Columns = %v", td.Columns)
	}
	if !reflect.DeepEqual(td.Types, []string{"string", "number"}) {
		t.Errorf("Types = %v", td.Types)
	}
	if len(td.Rows) != 2 || !reflect.DeepEqual(td.Rows[0], []any{"华东", int64(128000)}) {
		t.Errorf("Rows = %v", td.Rows)
	}
	if td.TotalCount != 2 || td.Truncated {
		t.Errorf("TotalCount/Truncated = %d/%v", td.TotalCount, td.Truncated)
	}
}

// TestBuildTableDataNil 验证 nil 结果返回 nil
func TestBuildTableDataNil(t *testing.T) {
	if td := buildTableData(nil); td != nil {
		t.Errorf("buildTableData(nil) = %v, want nil", td)
	}
}

// TestBuildRawSingleValue 验证单行单列提取为单个值
func TestBuildRawSingleValue(t *testing.T) {
	r := &datasource.QueryResult{
		Columns: []string{"total"},
		Rows:    [][]any{{int64(224000)}},
	}
	if got := buildRaw(r); got != int64(224000) {
		t.Errorf("buildRaw = %v, want 224000", got)
	}
}

// TestBuildRawSingleRowObject 验证单行多列提取为键值对对象
func TestBuildRawSingleRowObject(t *testing.T) {
	r := &datasource.QueryResult{
		Columns: []string{"region", "sales"},
		Rows:    [][]any{{"华东", int64(128000)}},
	}
	got, ok := buildRaw(r).(map[string]any)
	if !ok {
		t.Fatalf("buildRaw = %T, want map[string]any", buildRaw(r))
	}
	if got["region"] != "华东" || got["sales"] != int64(128000) {
		t.Errorf("buildRaw = %v", got)
	}
}

// TestBuildRawMultiRowArray 验证多行提取为对象数组
func TestBuildRawMultiRowArray(t *testing.T) {
	r := &datasource.QueryResult{
		Columns: []string{"region", "sales"},
		Rows:    [][]any{{"华东", int64(1)}, {"华北", int64(2)}},
	}
	got, ok := buildRaw(r).([]map[string]any)
	if !ok {
		t.Fatalf("buildRaw = %T, want []map[string]any", buildRaw(r))
	}
	if len(got) != 2 || got[1]["region"] != "华北" {
		t.Errorf("buildRaw = %v", got)
	}
}

// TestBuildRawEmpty 验证空结果返回空数组而非 nil
func TestBuildRawEmpty(t *testing.T) {
	r := &datasource.QueryResult{Columns: []string{"a", "b"}}
	got, ok := buildRaw(r).([]any)
	if !ok || len(got) != 0 {
		t.Errorf("buildRaw(empty) = %v (%T), want empty []any", buildRaw(r), buildRaw(r))
	}
	if got := buildRaw(nil); got == nil {
		t.Error("buildRaw(nil) should return empty []any, got nil")
	}
}

// TestBuildRawShortRow 验证行长度不足时取值安全不越界
func TestBuildRawShortRow(t *testing.T) {
	r := &datasource.QueryResult{
		Columns: []string{"a", "b", "c"},
		Rows:    [][]any{{"x"}},
	}
	got, ok := buildRaw(r).(map[string]any)
	if !ok {
		t.Fatalf("buildRaw = %T, want map[string]any", buildRaw(r))
	}
	if got["b"] != nil || got["c"] != nil {
		t.Errorf("short row should fill missing columns with nil, got %v", got)
	}
}
