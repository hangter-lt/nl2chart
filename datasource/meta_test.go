package datasource

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestClassifyDataType 验证 MySQL 原始类型到通用分类的映射
func TestClassifyDataType(t *testing.T) {
	cases := []struct {
		raw  string
		want ColumnType
	}{
		// 布尔类型
		{"BOOL", ColumnTypeBoolean},
		{"BOOLEAN", ColumnTypeBoolean},
		{"BIT(1)", ColumnTypeBoolean},
		{"TINYINT(1)", ColumnTypeBoolean},
		// 数值类型
		{"BIT", ColumnTypeNumber},
		{"BIT(8)", ColumnTypeNumber},
		{"TINYINT", ColumnTypeNumber},
		{"SMALLINT", ColumnTypeNumber},
		{"MEDIUMINT", ColumnTypeNumber},
		{"INT", ColumnTypeNumber},
		{"INTEGER", ColumnTypeNumber},
		{"BIGINT", ColumnTypeNumber},
		{"FLOAT", ColumnTypeNumber},
		{"DOUBLE", ColumnTypeNumber},
		{"REAL", ColumnTypeNumber},
		{"DECIMAL", ColumnTypeNumber},
		{"DECIMAL(10,2)", ColumnTypeNumber},
		{"NUMERIC", ColumnTypeNumber},
		{"YEAR", ColumnTypeNumber},
		// 时间类型
		{"DATE", ColumnTypeTime},
		{"DATETIME", ColumnTypeTime},
		{"TIMESTAMP", ColumnTypeTime},
		{"TIME", ColumnTypeTime},
		// 字符串类型
		{"CHAR", ColumnTypeString},
		{"CHAR(10)", ColumnTypeString},
		{"VARCHAR", ColumnTypeString},
		{"VARCHAR(255)", ColumnTypeString},
		{"TEXT", ColumnTypeString},
		{"LONGTEXT", ColumnTypeString},
		{"JSON", ColumnTypeString},
		{"ENUM('a','b')", ColumnTypeString},
		{"SET('a','b')", ColumnTypeString},
		{"UUID", ColumnTypeString},
		{"GEOMETRY", ColumnTypeString},
		{"BLOB", ColumnTypeString},
		// 大小写与空白不敏感
		{"  varchar(64) ", ColumnTypeString},
		{"Int", ColumnTypeNumber},
		// 无法识别
		{"FOO", ColumnTypeUnknown},
		{"", ColumnTypeUnknown},
	}
	for _, c := range cases {
		if got := classifyDataType(c.raw); got != c.want {
			t.Errorf("classifyDataType(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

// TestInPlaceholders 验证 IN 子句占位符生成
func TestInPlaceholders(t *testing.T) {
	cases := []struct {
		n    int
		want string
	}{
		{0, ""},
		{1, "?"},
		{3, "?,?,?"},
		{5, "?,?,?,?,?"},
	}
	for _, c := range cases {
		if got := inPlaceholders(c.n); got != c.want {
			t.Errorf("inPlaceholders(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

// TestToArgs 验证字符串切片到参数切片的转换
func TestToArgs(t *testing.T) {
	got := toArgs([]string{"db1", "db2"})
	want := []any{"db1", "db2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("toArgs() = %v, want %v", got, want)
	}

	if got := toArgs(nil); len(got) != 0 {
		t.Errorf("toArgs(nil) = %v, want empty", got)
	}
}

// TestParseEnumValues 验证 ENUM/SET 类型 COLUMN_TYPE 字符串的解析。
func TestParseEnumValues(t *testing.T) {
	// 构造超过 50 个枚举值的输入，验证截断。
	var manyParts []string
	var manyExpected []string
	for i := 0; i < 60; i++ {
		val := fmt.Sprintf("v%d", i)
		manyParts = append(manyParts, "'"+val+"'")
		if i < 50 {
			manyExpected = append(manyExpected, val)
		}
	}
	manyType := "enum(" + strings.Join(manyParts, ",") + ")"

	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"enum normal", "enum('active','inactive')", []string{"active", "inactive"}},
		{"set normal", "set('a','b','c')", []string{"a", "b", "c"}},
		{"varchar", "varchar(255)", nil},
		{"int", "int", nil},
		{"enum uppercase", "ENUM('Yes','No')", []string{"Yes", "No"}},
		{"set uppercase", "SET('X','Y')", []string{"X", "Y"}},
		{"enum empty", "enum()", nil},
		{"empty string", "", nil},
		{"non enum type", "text", nil},
		{"enum 50+ truncated", manyType, manyExpected},
		{"enum single value", "enum('only')", []string{"only"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := parseEnumValues(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("parseEnumValues(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}
