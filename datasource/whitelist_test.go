package datasource

import (
	"strings"
	"testing"
)

// TestWhitelistAllow 验证白名单条目的匹配分支（不含全局 * 条目）。
func TestWhitelistAllow(t *testing.T) {
	w, err := NewWhitelist([]string{"public.orders", "public.*", "users"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}

	cases := []struct {
		schema string
		table  string
		want   bool
	}{
		{"public", "orders", true},     // schema.table 精确匹配
		{"public", "any", true},        // schema.* 匹配该 schema 下所有表
		{"app", "users", true},         // 裸表名匹配任意 schema 下同名表
		{"", "users", true},            // 空 schema 下的裸表名
		{"other", "x", false},          // 无任何规则命中
		{"app", "unknown", false},      // 无任何规则命中
		{"public", "secret", true},     // schema.* 仍生效
		{"secret", "users", true},      // 裸表名跨 schema
	}
	for _, c := range cases {
		if got := w.Allow(c.schema, c.table); got != c.want {
			t.Errorf("Allow(%q, %q) = %v, want %v", c.schema, c.table, got, c.want)
		}
	}
}

// TestWhitelistAll 验证 "*" 条目匹配所有表。
func TestWhitelistAll(t *testing.T) {
	w, err := NewWhitelist([]string{"*"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	for _, c := range []struct {
		schema, table string
	}{
		{"public", "orders"},
		{"app", "unknown"},
		{"", "anything"},
		{"any", "x"},
	} {
		if !w.Allow(c.schema, c.table) {
			t.Errorf("Allow(%q, %q) should be true under * entry", c.schema, c.table)
		}
	}
}

// TestWhitelistEmpty 验证空白名单与空条目。
func TestWhitelistEmpty(t *testing.T) {
	w, err := NewWhitelist(nil)
	if err != nil {
		t.Fatalf("NewWhitelist(nil): %v", err)
	}
	if !w.Empty() {
		t.Error("Empty() should be true for nil entries")
	}
	if w.Allow("public", "orders") {
		t.Error("Allow on empty whitelist should be false")
	}
}

// TestWhitelistQuotedEntries 验证带引号条目匹配前剥离标识符引号。
func TestWhitelistQuotedEntries(t *testing.T) {
	w, err := NewWhitelist([]string{"`public`.`orders`", `"users"`})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	if !w.Allow("public", "orders") {
		t.Error("Allow(public, orders) should match quoted entry")
	}
	if !w.Allow("any", "users") {
		t.Error("Allow(any, users) should match quoted bare entry")
	}
	if w.Allow("public", "unknown") {
		t.Error("Allow(public, unknown) should not match")
	}
}

// TestNewWhitelistInvalid 验证非法条目被拒绝。
func TestNewWhitelistInvalid(t *testing.T) {
	for _, entries := range [][]string{
		{""},
		{"db.table.*"},
		{"a.b.c"},
		{".t"},
		{"schema."},
		{"a..b"},
	} {
		if _, err := NewWhitelist(entries); err == nil {
			t.Errorf("NewWhitelist(%v) should fail, got nil error", entries)
		}
	}
}

// TestWhitelistSignature 验证白名单签名的确定性与变化敏感性。
func TestWhitelistSignature(t *testing.T) {
	// nil 与空条目均返回空串。
	var nilWl *Whitelist
	if got := nilWl.Signature(); got != "" {
		t.Errorf("nil whitelist signature = %q, want empty", got)
	}
	emptyWl, err := NewWhitelist(nil)
	if err != nil {
		t.Fatalf("NewWhitelist(nil): %v", err)
	}
	if got := emptyWl.Signature(); got != "" {
		t.Errorf("empty whitelist signature = %q, want empty", got)
	}

	// 相同条目（不同顺序）签名一致。
	w1, err := NewWhitelist([]string{"public.orders", "public.customers"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	w2, err := NewWhitelist([]string{"public.customers", "public.orders"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	if w1.Signature() != w2.Signature() {
		t.Errorf("signature should be order-insensitive: %q vs %q", w1.Signature(), w2.Signature())
	}

	// 条目变化签名必然变化。
	w3, err := NewWhitelist([]string{"public.orders"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	if w1.Signature() == w3.Signature() {
		t.Error("signature should differ when whitelist entries change")
	}
}

// TestExtractTableRefs 验证表引用提取的各分支。
func TestExtractTableRefs(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []TableRef
	}{
		{
			name: "single table",
			sql:  "SELECT * FROM orders",
			want: []TableRef{{Name: "orders"}},
		},
		{
			name: "bare alias",
			sql:  "SELECT o.id FROM orders o WHERE o.id = 1",
			want: []TableRef{{Name: "orders"}},
		},
		{
			name: "as alias",
			sql:  "SELECT * FROM orders AS o",
			want: []TableRef{{Name: "orders"}},
		},
		{
			name: "schema qualified",
			sql:  "SELECT * FROM public.orders",
			want: []TableRef{{Schema: "public", Name: "orders"}},
		},
		{
			name: "comma list",
			sql:  "SELECT * FROM a, b AS x, c",
			want: []TableRef{{Name: "a"}, {Name: "b"}, {Name: "c"}},
		},
		{
			name: "joins",
			sql:  "SELECT * FROM a JOIN b ON a.id = b.id LEFT JOIN c ON b.id = c.id RIGHT OUTER JOIN d ON c.id = d.id",
			want: []TableRef{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}},
		},
		{
			name: "subquery nested from",
			sql:  "SELECT * FROM (SELECT id FROM users WHERE active = 1) AS u",
			want: []TableRef{{Name: "users"}},
		},
		{
			name: "cte excluded",
			sql:  "WITH recent AS (SELECT * FROM public.orders) SELECT * FROM recent WHERE amount > 100",
			want: []TableRef{{Schema: "public", Name: "orders"}},
		},
		{
			name: "cte multiple",
			sql:  "WITH a AS (SELECT * FROM t1), b AS (SELECT * FROM t2) SELECT * FROM a JOIN b ON a.id = b.id",
			want: []TableRef{{Name: "t1"}, {Name: "t2"}},
		},
		{
			name: "quoted identifiers",
			sql:  `SELECT * FROM "public"."orders"`,
			want: []TableRef{{Schema: "public", Name: "orders"}},
		},
		{
			name: "backtick identifiers",
			sql:  "SELECT * FROM `orders` WHERE `status` = 'active'",
			want: []TableRef{{Name: "orders"}},
		},
		{
			name: "string literal ignored",
			sql:  "SELECT 'FROM secret' AS x FROM orders",
			want: []TableRef{{Name: "orders"}},
		},
		{
			name: "comment ignored",
			sql:  "SELECT * FROM orders -- FROM secret\n",
			want: []TableRef{{Name: "orders"}},
		},
		{
			name: "where from not extracted",
			sql:  "SELECT * FROM orders WHERE created_at >= '2025-01-01'",
			want: []TableRef{{Name: "orders"}},
		},
		{
			name: "schema wildcard query",
			sql:  "SELECT * FROM sales.recent JOIN marketing.campaign ON 1=1",
			want: []TableRef{{Schema: "sales", Name: "recent"}, {Schema: "marketing", Name: "campaign"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := extractTableRefs(c.sql)
			if err != nil {
				t.Fatalf("extractTableRefs: %v", err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("extractTableRefs(%q) = %v, want %v", c.sql, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("extractTableRefs(%q)[%d] = %+v, want %+v", c.sql, i, got[i], c.want[i])
				}
			}
		})
	}
}

// TestExtractTableRefsMalformed 验证未闭合字面量/注释返回错误。
func TestExtractTableRefsMalformed(t *testing.T) {
	for _, sql := range []string{
		"SELECT * FROM orders WHERE x = 'unterminated",
		"SELECT * FROM orders /* unterminated",
		"SELECT * FROM `orders",
	} {
		if _, err := extractTableRefs(sql); err == nil {
			t.Errorf("extractTableRefs(%q) should fail, got nil error", sql)
		}
	}
}

// TestValidateSQLTables 验证白名单校验的放行/拒绝。
func TestValidateSQLTables(t *testing.T) {
	w, err := NewWhitelist([]string{"public.orders", "public.customers"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	allow := w.Allow

	cases := []struct {
		name string
		sql  string
		want bool // true=放行
	}{
		{
			name: "whitelisted single",
			sql:  "SELECT * FROM public.orders",
			want: true,
		},
		{
			name: "whitelisted join",
			sql:  "SELECT * FROM public.orders JOIN public.customers ON orders.id = customers.id",
			want: true,
		},
		{
			name: "non whitelisted table",
			sql:  "SELECT * FROM public.secret_table",
			want: false,
		},
		{
			name: "non whitelisted in join",
			sql:  "SELECT * FROM public.orders JOIN public.audit_log ON orders.id = audit_log.order_id",
			want: false,
		},
		{
			name: "non whitelisted in subquery",
			sql:  "SELECT * FROM (SELECT * FROM public.orders) AS o WHERE o.id > (SELECT MAX(id) FROM public.payments)",
			want: false,
		},
		{
			name: "cte inner non whitelisted",
			sql:  "WITH recent AS (SELECT * FROM public.payments) SELECT * FROM recent",
			want: false,
		},
		{
			name: "bare table without schema defaulting",
			sql:  "SELECT * FROM orders",
			want: false, // 裸表名无默认 schema 回填时无法命中精确条目（回填逻辑由执行端 allow 闭包承担）
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateSQLTables(c.sql, allow)
			if c.want && err != nil {
				t.Errorf("ValidateSQLTables(%q) unexpected error: %v", c.sql, err)
			}
			if !c.want && err == nil {
				t.Errorf("ValidateSQLTables(%q) should fail, got nil error", c.sql)
			}
		})
	}
}

// TestValidateSQLTablesErrorDetail 验证拒绝错误包含表名与白名单上下文。
func TestValidateSQLTablesErrorDetail(t *testing.T) {
	w, _ := NewWhitelist([]string{"public.orders"})
	err := ValidateSQLTables("SELECT * FROM public.secret", w.Allow)
	if err == nil {
		t.Fatal("ValidateSQLTables should fail, got nil error")
	}
	if !strings.Contains(err.Error(), "secret") {
		t.Errorf("error %q should mention table name", err.Error())
	}
	if !strings.Contains(err.Error(), "whitelist") {
		t.Errorf("error %q should mention whitelist", err.Error())
	}

	// 未限定表名的错误同样携带表名
	err = ValidateSQLTables("SELECT * FROM secret", w.Allow)
	if err == nil {
		t.Fatal("ValidateSQLTables should fail, got nil error")
	}
	if !strings.Contains(err.Error(), "secret") {
		t.Errorf("error %q should mention table name", err.Error())
	}
}

// TestValidateSQLTablesEmpty 验证空 SQL 不产生表引用（通过校验）。
func TestValidateSQLTablesEmpty(t *testing.T) {
	w, _ := NewWhitelist([]string{"public.orders"})
	if err := ValidateSQLTables("", w.Allow); err != nil {
		t.Errorf("ValidateSQLTables(\"\") unexpected error: %v", err)
	}
}

// TestExtractTableRefsWithDefaultSchema 模拟执行端将裸表名回填默认 schema 后校验。
func TestExtractTableRefsWithDefaultSchema(t *testing.T) {
	w, err := NewWhitelist([]string{"public.orders"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	allow := func(schema, table string) bool {
		if schema == "" {
			schema = "public"
		}
		return w.Allow(schema, table)
	}
	// 裸表名 orders 回填默认 schema public 后命中白名单
	if err := ValidateSQLTables("SELECT * FROM orders", allow); err != nil {
		t.Errorf("bare table with default schema should pass: %v", err)
	}
	// 裸表名 secret 回填后仍不命中
	if err := ValidateSQLTables("SELECT * FROM secret", allow); err == nil {
		t.Error("bare non-whitelisted table should fail")
	}
}
