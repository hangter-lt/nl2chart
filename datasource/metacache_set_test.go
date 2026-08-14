package datasource

import (
	"context"
	"testing"
)

// fakeMetaCache 是测试用的 MetaCache 桩，基于内存表切片实现各接口方法。
type fakeMetaCache struct {
	tables []*TableMeta
}

func (f *fakeMetaCache) GetManifest(_ context.Context) ([]*TableManifest, error) {
	var out []*TableManifest
	for _, t := range f.tables {
		out = append(out, &TableManifest{Source: t.Source, Schema: t.Schema, Name: t.Name, ColumnCount: len(t.Columns)})
	}
	return out, nil
}

func (f *fakeMetaCache) GetTablesByNames(_ context.Context, names []string) ([]*TableMeta, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var out []*TableMeta
	for _, t := range f.tables {
		if want[t.Name] || want[t.Schema+"."+t.Name] {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeMetaCache) GetAllTables(_ context.Context) ([]*TableMeta, error) {
	return f.tables, nil
}

func (f *fakeMetaCache) Refresh(_ context.Context) error { return nil }

// TestMetaCacheSetGetManifest 验证合并视角包含所有源的表 manifest。
func TestMetaCacheSetGetManifest(t *testing.T) {
	mysql := &fakeMetaCache{tables: []*TableMeta{{Source: "orders_mysql", Schema: "shop", Name: "orders"}}}
	pg := &fakeMetaCache{tables: []*TableMeta{{Source: "sales_pg", Schema: "public", Name: "users"}}}
	set := NewMetaCacheSet(map[string]MetaCache{"orders_mysql": mysql, "sales_pg": pg})

	manifests, err := set.GetManifest(context.Background())
	if err != nil {
		t.Fatalf("GetManifest: %v", err)
	}
	if len(manifests) != 2 {
		t.Fatalf("manifest count = %d, want 2", len(manifests))
	}
	sources := map[string]bool{}
	for _, m := range manifests {
		sources[m.Source] = true
	}
	if !sources["orders_mysql"] || !sources["sales_pg"] {
		t.Errorf("manifests sources = %v, want both sources", sources)
	}
}

// TestMetaCacheSetGetTablesByNamesQualified 验证限定名 <源>.<库>.<表> 路由到对应源。
func TestMetaCacheSetGetTablesByNamesQualified(t *testing.T) {
	mysql := &fakeMetaCache{tables: []*TableMeta{{Source: "orders_mysql", Schema: "shop", Name: "orders"}}}
	pg := &fakeMetaCache{tables: []*TableMeta{{Source: "sales_pg", Schema: "public", Name: "orders"}}}
	set := NewMetaCacheSet(map[string]MetaCache{"orders_mysql": mysql, "sales_pg": pg})

	// 限定名只命中对应源的同名表。
	got, err := set.GetTablesByNames(context.Background(), []string{"orders_mysql.shop.orders"})
	if err != nil {
		t.Fatalf("GetTablesByNames: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("qualified lookup got %d tables, want 1", len(got))
	}
	if got[0].Source != "orders_mysql" {
		t.Errorf("qualified lookup source = %q, want orders_mysql", got[0].Source)
	}
}

// TestMetaCacheSetGetTablesByNamesUnqualified 验证未限定名在所有源中匹配（跨源同名表全部返回）。
func TestMetaCacheSetGetTablesByNamesUnqualified(t *testing.T) {
	mysql := &fakeMetaCache{tables: []*TableMeta{{Source: "orders_mysql", Schema: "shop", Name: "orders"}}}
	pg := &fakeMetaCache{tables: []*TableMeta{{Source: "sales_pg", Schema: "public", Name: "orders"}}}
	set := NewMetaCacheSet(map[string]MetaCache{"orders_mysql": mysql, "sales_pg": pg})

	got, err := set.GetTablesByNames(context.Background(), []string{"orders"})
	if err != nil {
		t.Fatalf("GetTablesByNames: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("unqualified lookup got %d tables, want 2 (cross-source same-name)", len(got))
	}
}

// TestMetaCacheSetUnknownQualifiedSource 验证限定名使用未知源名时按未限定名处理，
// 由源内 schema.table 感知匹配兜底（此处 "shop" 非源名，按 schema.table 匹配命中）。
func TestMetaCacheSetUnknownQualifiedSource(t *testing.T) {
	mysql := &fakeMetaCache{tables: []*TableMeta{{Source: "orders_mysql", Schema: "shop", Name: "orders"}}}
	set := NewMetaCacheSet(map[string]MetaCache{"orders_mysql": mysql})

	// "shop.orders" 的 "shop" 不是已知源，整体作为未限定名下发给各源，
	// 源的 schema.table 感知匹配命中 shop.orders。
	got, err := set.GetTablesByNames(context.Background(), []string{"shop.orders"})
	if err != nil {
		t.Fatalf("GetTablesByNames: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d tables, want 1 (schema.table matched via schema-aware lookup)", len(got))
	}
}

// TestMetaCacheSetGetAllTables 验证全量加载合并所有源。
func TestMetaCacheSetGetAllTables(t *testing.T) {
	mysql := &fakeMetaCache{tables: []*TableMeta{{Source: "a", Schema: "s1", Name: "t1"}}}
	pg := &fakeMetaCache{tables: []*TableMeta{{Source: "b", Schema: "s2", Name: "t2"}}}
	set := NewMetaCacheSet(map[string]MetaCache{"a": mysql, "b": pg})

	got, err := set.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("GetAllTables count = %d, want 2", len(got))
	}
}

// TestMetaCacheSetNil 验证空 / nil set 返回空结果且不 panic。
func TestMetaCacheSetNil(t *testing.T) {
	var set *MetaCacheSet
	if got, _ := set.GetAllTables(context.Background()); got != nil {
		t.Errorf("nil set GetAllTables = %v, want nil", got)
	}
	if got, _ := set.GetManifest(context.Background()); got != nil {
		t.Errorf("nil set GetManifest = %v, want nil", got)
	}
	if got, _ := set.GetTablesByNames(context.Background(), []string{"x"}); got != nil {
		t.Errorf("nil set GetTablesByNames = %v, want nil", got)
	}
}