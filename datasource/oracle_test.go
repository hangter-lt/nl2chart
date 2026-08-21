package datasource

import "testing"

// TestClassifyOracleDataType 验证 Oracle 类型的归一化分类。
func TestClassifyOracleDataType(t *testing.T) {
	cases := []struct {
		raw  string
		want ColumnType
	}{
		{"NUMBER", ColumnTypeNumber},
		{"NUMBER(10)", ColumnTypeNumber},
		{"NUMBER(10,2)", ColumnTypeNumber},
		{"INTEGER", ColumnTypeNumber},
		{"INT", ColumnTypeNumber},
		{"SMALLINT", ColumnTypeNumber},
		{"DECIMAL", ColumnTypeNumber},
		{"NUMERIC", ColumnTypeNumber},
		{"DEC", ColumnTypeNumber},
		{"FLOAT", ColumnTypeNumber},
		{"BINARY_FLOAT", ColumnTypeNumber},
		{"BINARY_DOUBLE", ColumnTypeNumber},
		{"REAL", ColumnTypeNumber},
		{"DOUBLE PRECISION", ColumnTypeNumber},
		{"PLS_INTEGER", ColumnTypeNumber},
		{"DATE", ColumnTypeTime},
		{"TIMESTAMP", ColumnTypeTime},
		{"TIMESTAMP(6)", ColumnTypeTime},
		{"TIMESTAMP(6) WITH TIME ZONE", ColumnTypeTime},
		{"TIMESTAMP(6) WITH LOCAL TIME ZONE", ColumnTypeTime},
		{"INTERVAL DAY TO SECOND", ColumnTypeTime},
		{"INTERVAL YEAR TO MONTH", ColumnTypeTime},
		{"VARCHAR2", ColumnTypeString},
		{"VARCHAR2(255)", ColumnTypeString},
		{"NVARCHAR2", ColumnTypeString},
		{"VARCHAR", ColumnTypeString},
		{"CHAR", ColumnTypeString},
		{"NCHAR", ColumnTypeString},
		{"CHARACTER", ColumnTypeString},
		{"CHARACTER VARYING", ColumnTypeString},
		{"CLOB", ColumnTypeString},
		{"NCLOB", ColumnTypeString},
		{"LONG", ColumnTypeString},
		{"RAW", ColumnTypeString},
		{"LONG RAW", ColumnTypeString},
		{"BLOB", ColumnTypeString},
		{"BFILE", ColumnTypeString},
		{"ROWID", ColumnTypeString},
		{"UROWID", ColumnTypeString},
		{"XMLTYPE", ColumnTypeString},
		{"JSON", ColumnTypeString},
		{"BINARY", ColumnTypeUnknown},
		{"SYS.ANYDATA", ColumnTypeUnknown},
		{"OBJECT", ColumnTypeUnknown},
	}
	for _, c := range cases {
		if got := classifyOracleDataType(c.raw); got != c.want {
			t.Errorf("classifyOracleDataType(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

// TestOraclePlaceholders 验证 Oracle 占位符的生成。
func TestOraclePlaceholders(t *testing.T) {
	if got := oraclePlaceholders(0); got != "" {
		t.Errorf("oraclePlaceholders(0) = %q, want empty", got)
	}
	if got := oraclePlaceholders(1); got != ":1" {
		t.Errorf("oraclePlaceholders(1) = %q, want %q", got, ":1")
	}
	if got := oraclePlaceholders(3); got != ":1,:2,:3" {
		t.Errorf("oraclePlaceholders(3) = %q, want %q", got, ":1,:2,:3")
	}
}

// TestToRowCount 验证 Oracle NUM_ROWS 扫描值的归一化。
func TestToRowCount(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want int64
	}{
		{"int64", int64(42), 42},
		{"int", int(7), 7},
		{"float64", float64(100), 100},
		{"string valid", "123", 123},
		{"string with spaces", "  456  ", 456},
		{"string invalid", "abc", 0},
		{"string empty", "", 0},
		{"bytes valid", []byte("89"), 89},
		{"bytes invalid", []byte("xyz"), 0},
		{"nil", nil, 0},
		{"other type", 1.5, 1},
	}
	for _, c := range cases {
		if got := toRowCount(c.v); got != c.want {
			t.Errorf("toRowCount(%v) [%s] = %d, want %d", c.v, c.name, got, c.want)
		}
	}
}
