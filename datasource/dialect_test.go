package datasource

import "testing"

// TestClassifyPGDataType 验证 PostgreSQL 类型的归一化分类。
func TestClassifyPGDataType(t *testing.T) {
	cases := []struct {
		raw  string
		want ColumnType
	}{
		{"boolean", ColumnTypeBoolean},
		{"bool", ColumnTypeBoolean},
		{"smallint", ColumnTypeNumber},
		{"integer", ColumnTypeNumber},
		{"bigint", ColumnTypeNumber},
		{"numeric(10,2)", ColumnTypeNumber},
		{"decimal", ColumnTypeNumber},
		{"real", ColumnTypeNumber},
		{"double precision", ColumnTypeNumber},
		{"serial", ColumnTypeNumber},
		{"date", ColumnTypeTime},
		{"timestamp without time zone", ColumnTypeTime},
		{"timestamptz", ColumnTypeTime},
		{"time", ColumnTypeTime},
		{"interval", ColumnTypeTime},
		{"character varying(255)", ColumnTypeString},
		{"varchar", ColumnTypeString},
		{"text", ColumnTypeString},
		{"uuid", ColumnTypeString},
		{"jsonb", ColumnTypeString},
		{"bytea", ColumnTypeString},
		{"inet", ColumnTypeString},
		{"point", ColumnTypeUnknown},
	}
	for _, c := range cases {
		if got := classifyPGDataType(c.raw); got != c.want {
			t.Errorf("classifyPGDataType(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

// TestClassifyCHDataType 验证 ClickHouse 类型的归一化分类（含包装类型剥离）。
func TestClassifyCHDataType(t *testing.T) {
	cases := []struct {
		raw  string
		want ColumnType
	}{
		{"Bool", ColumnTypeBoolean},
		{"UInt64", ColumnTypeNumber},
		{"Int32", ColumnTypeNumber},
		{"Float64", ColumnTypeNumber},
		{"Decimal(10,2)", ColumnTypeNumber},
		{"Date", ColumnTypeTime},
		{"DateTime", ColumnTypeTime},
		{"DateTime64(3)", ColumnTypeTime},
		{"String", ColumnTypeString},
		{"FixedString(16)", ColumnTypeString},
		{"Enum8('a' = 1, 'b' = 2)", ColumnTypeString},
		{"UUID", ColumnTypeString},
		{"Nullable(UInt64)", ColumnTypeNumber},     // 剥离 Nullable
		{"Array(String)", ColumnTypeString},        // 剥离 Array
		{"LowCardinality(String)", ColumnTypeString}, // 剥离 LowCardinality
		{"Nullable(DateTime)", ColumnTypeTime},     // 剥离 Nullable
		{"Point", ColumnTypeUnknown},
	}
	for _, c := range cases {
		if got := classifyCHDataType(c.raw); got != c.want {
			t.Errorf("classifyCHDataType(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

// TestFilterTablesByWhitelist 验证白名单过滤保留内表、剔除外表。
func TestFilterTablesByWhitelist(t *testing.T) {
	tables := []*TableMeta{
		{Schema: "public", Name: "orders"},
		{Schema: "public", Name: "secret"},
		{Schema: "sales", Name: "orders"},
	}
	w, err := NewWhitelist([]string{"public.orders", "sales.*"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}

	got := filterTablesByWhitelist(tables, w)
	if len(got) != 2 {
		t.Fatalf("filtered count = %d, want 2", len(got))
	}
	names := map[string]bool{}
	for _, tb := range got {
		names[tb.Schema+"."+tb.Name] = true
	}
	if !names["public.orders"] || !names["sales.orders"] {
		t.Errorf("filtered = %v, want public.orders and sales.orders", names)
	}
	if names["public.secret"] {
		t.Error("public.secret should be filtered out")
	}
}

// TestFilterTablesByWhitelistNil 验证 nil 或空白名单原样返回。
func TestFilterTablesByWhitelistNil(t *testing.T) {
	tables := []*TableMeta{{Schema: "public", Name: "orders"}}
	if got := filterTablesByWhitelist(tables, nil); len(got) != 1 {
		t.Error("nil whitelist should return tables unchanged")
	}
	empty, _ := NewWhitelist(nil)
	if got := filterTablesByWhitelist(tables, empty); len(got) != 1 {
		t.Error("empty whitelist should return tables unchanged")
	}
}