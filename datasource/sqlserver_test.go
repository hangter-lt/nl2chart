package datasource

import "testing"

// TestClassifySQLServerDataType 验证 SQL Server 类型的归一化分类。
func TestClassifySQLServerDataType(t *testing.T) {
	cases := []struct {
		raw  string
		want ColumnType
	}{
		{"bit", ColumnTypeBoolean},
		{"tinyint", ColumnTypeNumber},
		{"smallint", ColumnTypeNumber},
		{"int", ColumnTypeNumber},
		{"bigint", ColumnTypeNumber},
		{"decimal", ColumnTypeNumber},
		{"decimal(18,2)", ColumnTypeNumber},
		{"numeric", ColumnTypeNumber},
		{"float", ColumnTypeNumber},
		{"real", ColumnTypeNumber},
		{"money", ColumnTypeNumber},
		{"smallmoney", ColumnTypeNumber},
		{"date", ColumnTypeTime},
		{"datetime", ColumnTypeTime},
		{"datetime2", ColumnTypeTime},
		{"datetime2(7)", ColumnTypeTime},
		{"smalldatetime", ColumnTypeTime},
		{"datetimeoffset", ColumnTypeTime},
		{"datetimeoffset(7)", ColumnTypeTime},
		{"time", ColumnTypeTime},
		{"char", ColumnTypeString},
		{"varchar", ColumnTypeString},
		{"varchar(255)", ColumnTypeString},
		{"nchar", ColumnTypeString},
		{"nvarchar", ColumnTypeString},
		{"nvarchar(max)", ColumnTypeString},
		{"text", ColumnTypeString},
		{"ntext", ColumnTypeString},
		{"xml", ColumnTypeString},
		{"uniqueidentifier", ColumnTypeString},
		{"binary", ColumnTypeString},
		{"varbinary", ColumnTypeString},
		{"sql_variant", ColumnTypeString},
		{"hierarchyid", ColumnTypeString},
		{"geometry", ColumnTypeString},
		{"geography", ColumnTypeString},
		{"json", ColumnTypeString},
		{"image", ColumnTypeString},
		{"CURSOR", ColumnTypeUnknown},
		{"table", ColumnTypeUnknown},
	}
	for _, c := range cases {
		if got := classifySQLServerDataType(c.raw); got != c.want {
			t.Errorf("classifySQLServerDataType(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

// TestSQLServerPlaceholders 验证 SQL Server 占位符的生成。
func TestSQLServerPlaceholders(t *testing.T) {
	if got := sqlserverPlaceholders(0); got != "" {
		t.Errorf("sqlserverPlaceholders(0) = %q, want empty", got)
	}
	if got := sqlserverPlaceholders(1); got != "@p1" {
		t.Errorf("sqlserverPlaceholders(1) = %q, want %q", got, "@p1")
	}
	if got := sqlserverPlaceholders(3); got != "@p1,@p2,@p3" {
		t.Errorf("sqlserverPlaceholders(3) = %q, want %q", got, "@p1,@p2,@p3")
	}
}