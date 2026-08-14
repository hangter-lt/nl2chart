package datasource

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fakeMetaProvider 是测试用的 MetaProvider 桩，记录 GetTables 调用次数。
type fakeMetaProvider struct {
	tables []*TableMeta
	calls  int
}

func (f *fakeMetaProvider) GetTables(_ context.Context) ([]*TableMeta, error) {
	f.calls++
	return f.tables, nil
}

// errorMetaProvider 是始终返回错误的 MetaProvider。
type errorMetaProvider struct{}

func (e *errorMetaProvider) GetTables(_ context.Context) ([]*TableMeta, error) {
	return nil, errFakeProvider
}

// errFakeProvider 是测试用的固定错误。
var errFakeProvider = &fakeErr{"meta provider failed"}

type fakeErr struct{ msg string }

func (e *fakeErr) Error() string { return e.msg }

// sampleTables 构造一份测试用的表元数据（sales 与 products 两张表）。
func sampleTables() []*TableMeta {
	return []*TableMeta{
		{
			Schema:  "shop",
			Name:    "sales",
			Comment: "销售记录表",
			Columns: []*ColumnMeta{
				{Name: "id", DataType: "bigint", ColumnType: ColumnTypeNumber, Comment: "主键ID"},
				{Name: "amount", DataType: "decimal", ColumnType: ColumnTypeNumber, Comment: "销售金额"},
				{Name: "sale_date", DataType: "date", ColumnType: ColumnTypeTime, Comment: "销售日期"},
			},
		},
		{
			Schema:  "shop",
			Name:    "products",
			Comment: "商品信息",
			Columns: []*ColumnMeta{
				{Name: "id", DataType: "bigint", ColumnType: ColumnTypeNumber, Comment: "商品ID"},
				{Name: "name", DataType: "varchar", ColumnType: ColumnTypeString, Comment: "商品名称"},
			},
		},
	}
}

// writeCacheFileForTest 在指定目录写入一份缓存文件，用于预置命中/失效场景。
func writeCacheFileForTest(t *testing.T, dir, source, schema string, tables []*TableMeta, hash string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	cf := &metaCacheFile{
		Schema: schema,
		Hash:   hash,
		Tables: tables,
	}
	data, err := json.MarshalIndent(cf, "", "  ")
	if err != nil {
		t.Fatalf("marshal cache file: %v", err)
	}
	path := filepath.Join(dir, source+"-"+schema+".json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write cache file %s: %v", path, err)
	}
}

// readCacheFileForTest 读取缓存文件内容用于断言。
func readCacheFileForTest(t *testing.T, dir, source, schema string) *metaCacheFile {
	t.Helper()
	path := filepath.Join(dir, source+"-"+schema+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cache file %s: %v", path, err)
	}
	var cf metaCacheFile
	if err := json.Unmarshal(data, &cf); err != nil {
		t.Fatalf("unmarshal cache file: %v", err)
	}
	return &cf
}

// tableNames 提取表元数据切片中的表名，便于断言。
func tableNames(tables []*TableMeta) []string {
	names := make([]string, 0, len(tables))
	for _, t := range tables {
		names = append(names, t.Name)
	}
	return names
}

// TestNewMetaCacheFirstRun 验证缓存文件不存在时从 MetaProvider 拉取并落盘。
func TestNewMetaCacheFirstRun(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	provider := &fakeMetaProvider{tables: tables}

	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	if provider.calls != 1 {
		t.Errorf("provider calls = %d, want 1", provider.calls)
	}

	// 缓存文件应当被创建。
	cf := readCacheFileForTest(t, dir, "demo", "shop")
	if cf.Schema != "shop" {
		t.Errorf("cache schema = %q, want %q", cf.Schema, "shop")
	}
	if cf.Hash == "" {
		t.Error("cache hash should not be empty")
	}
	if expectedHash := computeHash(tables); cf.Hash != expectedHash {
		t.Errorf("cache hash = %q, want %q", cf.Hash, expectedHash)
	}
	if len(cf.Tables) != len(tables) {
		t.Errorf("cache tables count = %d, want %d", len(cf.Tables), len(tables))
	}

	// 内存中的表应与 MetaProvider 返回的一致。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != len(tables) {
		t.Errorf("GetAllTables count = %d, want %d", len(got), len(tables))
	}
}

// TestNewMetaCacheCacheHit 验证缓存文件存在且 hash 一致时不调用 MetaProvider，直接复用文件。
func TestNewMetaCacheCacheHit(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	// 预写一份带正确 hash 的缓存文件。
	writeCacheFileForTest(t, dir, "demo", "shop", tables, computeHash(tables))

	provider := &fakeMetaProvider{tables: tables}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	// 缓存命中：不应调用 MetaProvider。
	if provider.calls != 0 {
		t.Errorf("provider calls = %d, want 0 (cache hit should not call MetaProvider)", provider.calls)
	}

	// 内存中的表应来自文件。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != len(tables) {
		t.Errorf("GetAllTables count = %d, want %d", len(got), len(tables))
	}
	if got[0].Name != "sales" {
		t.Errorf("first table name = %q, want %q", got[0].Name, "sales")
	}
}

// TestNewMetaCacheCacheStale 验证缓存文件存在但 hash 不一致时重新从 MetaProvider 拉取并覆盖。
func TestNewMetaCacheCacheStale(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	// 预写一份 hash 错误的缓存文件（模拟文件与表集合摘要不一致）。
	writeCacheFileForTest(t, dir, "demo", "shop", tables, "stale-hash")

	provider := &fakeMetaProvider{tables: tables}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	// 缓存失效：应调用 MetaProvider 重新拉取。
	if provider.calls != 1 {
		t.Errorf("provider calls = %d, want 1 (stale cache should re-dump from MetaProvider)", provider.calls)
	}

	// 缓存文件应被覆盖为正确 hash。
	cf := readCacheFileForTest(t, dir, "demo", "shop")
	if cf.Hash != computeHash(tables) {
		t.Errorf("cache hash = %q, want %q", cf.Hash, computeHash(tables))
	}

	// 内存表应来自 MetaProvider。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != len(tables) {
		t.Errorf("GetAllTables count = %d, want %d", len(got), len(tables))
	}
}

// TestNewMetaCacheWhitelistChanged 验证白名单变更（hash 未变）时缓存失效重建，
// 保证 include_tables 调整后元数据收敛同步生效。
func TestNewMetaCacheWhitelistChanged(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	// 预写缓存文件：表集合 hash 正确，但白名单签名为旧值（旧白名单只含 sales）。
	oldWl, err := NewWhitelist([]string{"shop.sales"})
	if err != nil {
		t.Fatalf("NewWhitelist(old): %v", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cf := &metaCacheFile{
		Schema:    "shop",
		Hash:      computeHash(tables),
		Whitelist: oldWl.Signature(),
		Tables:    tables,
	}
	data, err := json.MarshalIndent(cf, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo-shop.json"), data, 0o644); err != nil {
		t.Fatalf("write cache file: %v", err)
	}

	// 当前白名单新增 products：签名与文件不一致 → 应判定失效并重新拉取。
	newWl, err := NewWhitelist([]string{"shop.sales", "shop.products"})
	if err != nil {
		t.Fatalf("NewWhitelist(new): %v", err)
	}
	provider := &fakeMetaProvider{tables: tables}
	cache, err := NewMetaCache(provider, dir, "demo", "shop", WithWhitelist(newWl))
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	if provider.calls != 1 {
		t.Errorf("provider calls = %d, want 1 (whitelist change should re-dump)", provider.calls)
	}
	// 重新落盘的缓存文件应记录新白名单签名。
	cf2 := readCacheFileForTest(t, dir, "demo", "shop")
	if cf2.Whitelist != newWl.Signature() {
		t.Errorf("cache whitelist signature = %q, want %q", cf2.Whitelist, newWl.Signature())
	}
	// 内存表应来自新拉取的白名单过滤结果。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("GetAllTables count = %d, want 2", len(got))
	}
}

// TestNewMetaCacheWhitelistHit 验证白名单签名一致时缓存命中，不重复拉取。
func TestNewMetaCacheWhitelistHit(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	wl, err := NewWhitelist([]string{"shop.sales", "shop.products"})
	if err != nil {
		t.Fatalf("NewWhitelist: %v", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cf := &metaCacheFile{
		Schema:    "shop",
		Hash:      computeHash(tables),
		Whitelist: wl.Signature(),
		Tables:    tables,
	}
	data, err := json.MarshalIndent(cf, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo-shop.json"), data, 0o644); err != nil {
		t.Fatalf("write cache file: %v", err)
	}

	provider := &fakeMetaProvider{tables: tables}
	if _, err := NewMetaCache(provider, dir, "demo", "shop", WithWhitelist(wl)); err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	if provider.calls != 0 {
		t.Errorf("provider calls = %d, want 0 (same whitelist signature should hit cache)", provider.calls)
	}
}

// TestNewMetaCacheCorruptedFile 验证缓存文件为非法 JSON 时重新拉取。
func TestNewMetaCacheCorruptedFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, "demo-shop.json")
	if err := os.WriteFile(path, []byte("{not valid json"), 0o644); err != nil {
		t.Fatalf("write corrupted file: %v", err)
	}

	tables := sampleTables()
	provider := &fakeMetaProvider{tables: tables}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	if provider.calls != 1 {
		t.Errorf("provider calls = %d, want 1 (corrupted file should re-dump)", provider.calls)
	}
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != len(tables) {
		t.Errorf("GetAllTables count = %d, want %d", len(got), len(tables))
	}
}

// TestRefresh 验证 Refresh 无条件从 MetaProvider 重新拉取并覆盖缓存文件。
func TestRefresh(t *testing.T) {
	dir := t.TempDir()
	provider := &fakeMetaProvider{tables: sampleTables()}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	callsAfterInit := provider.calls

	// 更新 MetaProvider 的表数据，模拟数据库变更。
	provider.tables = []*TableMeta{
		{
			Schema:  "shop",
			Name:    "orders",
			Comment: "订单表",
			Columns: []*ColumnMeta{{Name: "id", DataType: "bigint", ColumnType: ColumnTypeNumber}},
		},
	}

	if err := cache.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if provider.calls != callsAfterInit+1 {
		t.Errorf("provider calls after refresh = %d, want %d", provider.calls, callsAfterInit+1)
	}

	// 缓存文件应被新表覆盖。
	cf := readCacheFileForTest(t, dir, "demo", "shop")
	if len(cf.Tables) != 1 || cf.Tables[0].Name != "orders" {
		t.Errorf("after refresh cache tables = %v, want [orders]", tableNames(cf.Tables))
	}

	// 内存表应反映新数据。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != 1 || got[0].Name != "orders" {
		t.Errorf("after refresh GetAllTables = %v, want [orders]", tableNames(got))
	}
}

// TestGetManifest 验证 manifest 头信息包含表名、注释、列数与列关键词。
func TestGetManifest(t *testing.T) {
	dir := t.TempDir()
	provider := &fakeMetaProvider{tables: sampleTables()}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}

	manifests, err := cache.GetManifest(context.Background())
	if err != nil {
		t.Fatalf("GetManifest: %v", err)
	}
	if len(manifests) != 2 {
		t.Fatalf("manifest count = %d, want 2", len(manifests))
	}

	// 按表名排序便于断言（products < sales 字典序）。
	sort.Slice(manifests, func(i, j int) bool { return manifests[i].Name < manifests[j].Name })

	products := manifests[0]
	if products.Name != "products" {
		t.Errorf("products manifest name = %q, want %q", products.Name, "products")
	}
	if products.Schema != "shop" {
		t.Errorf("products manifest schema = %q, want %q", products.Schema, "shop")
	}
	if products.Comment != "商品信息" {
		t.Errorf("products manifest comment = %q, want %q", products.Comment, "商品信息")
	}
	if products.ColumnCount != 2 {
		t.Errorf("products manifest column_count = %d, want 2", products.ColumnCount)
	}
	if len(products.ColumnKeywords) == 0 {
		t.Error("products manifest column_keywords should not be empty (columns have comments)")
	}

	sales := manifests[1]
	if sales.Name != "sales" {
		t.Errorf("sales manifest name = %q, want %q", sales.Name, "sales")
	}
	if sales.Comment != "销售记录表" {
		t.Errorf("sales manifest comment = %q, want %q", sales.Comment, "销售记录表")
	}
	if sales.ColumnCount != 3 {
		t.Errorf("sales manifest column_count = %d, want 3", sales.ColumnCount)
	}
	if len(sales.ColumnKeywords) == 0 {
		t.Error("sales manifest column_keywords should not be empty (columns have comments)")
	}

	// manifest 序列化后不应包含 "columns" 键（仅头信息，无完整列结构）。
	data, _ := json.Marshal(manifests)
	if strings.Contains(string(data), `"columns"`) {
		t.Error("manifest should not expose column structures (only header info)")
	}
}

// TestGetTablesByNames 验证按名加载完整列结构，不存在的表名被跳过。
func TestGetTablesByNames(t *testing.T) {
	dir := t.TempDir()
	provider := &fakeMetaProvider{tables: sampleTables()}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}

	got, err := cache.GetTablesByNames(context.Background(), []string{"sales", "nonexistent"})
	if err != nil {
		t.Fatalf("GetTablesByNames: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d tables, want 1 (nonexistent should be skipped)", len(got))
	}
	if got[0].Name != "sales" {
		t.Errorf("table name = %q, want %q", got[0].Name, "sales")
	}
	// 应包含完整列结构。
	if len(got[0].Columns) != 3 {
		t.Errorf("sales columns count = %d, want 3", len(got[0].Columns))
	}
}

// TestGetTablesByNamesCaseInsensitive 验证表名匹配大小写不敏感。
func TestGetTablesByNamesCaseInsensitive(t *testing.T) {
	dir := t.TempDir()
	provider := &fakeMetaProvider{tables: sampleTables()}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}

	got, err := cache.GetTablesByNames(context.Background(), []string{"SALES", "Products"})
	if err != nil {
		t.Fatalf("GetTablesByNames: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d tables, want 2 (case-insensitive match)", len(got))
	}
	names := map[string]bool{}
	for _, t := range got {
		names[t.Name] = true
	}
	if !names["sales"] || !names["products"] {
		t.Errorf("matched names = %v, want sales and products", names)
	}
}

// TestGetTablesByNamesEmpty 验证空名列表返回空结果。
func TestGetTablesByNamesEmpty(t *testing.T) {
	dir := t.TempDir()
	provider := &fakeMetaProvider{tables: sampleTables()}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	got, err := cache.GetTablesByNames(context.Background(), nil)
	if err != nil {
		t.Fatalf("GetTablesByNames: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %d tables, want 0 for empty names", len(got))
	}
}

// TestGetAllTables 验证返回全量表（兜底用），且返回切片为副本不影响内部状态。
func TestGetAllTables(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	provider := &fakeMetaProvider{tables: tables}
	cache, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}

	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != len(tables) {
		t.Fatalf("got %d tables, want %d", len(got), len(tables))
	}
	// 验证返回的是新的切片，修改不影响内部状态。
	got[0] = nil
	got2, _ := cache.GetAllTables(context.Background())
	if got2[0] == nil {
		t.Error("GetAllTables should return a copy slice, internal state was mutated")
	}
}

// TestComputeHash 验证 hash 计算对表顺序不敏感，但对列变更敏感。
func TestComputeHash(t *testing.T) {
	tables := sampleTables()

	// 改变表顺序应得到相同 hash。
	shuffled := []*TableMeta{tables[1], tables[0]}
	if computeHash(shuffled) != computeHash(tables) {
		t.Error("hash should be order-independent")
	}

	// 增加列应改变 hash。
	modified := make([]*TableMeta, len(tables))
	for i, tb := range tables {
		clone := *tb
		clone.Columns = append([]*ColumnMeta{}, tb.Columns...)
		modified[i] = &clone
	}
	modified[0].Columns = append(modified[0].Columns, &ColumnMeta{Name: "extra"})
	if computeHash(modified) == computeHash(tables) {
		t.Error("hash should change when a column is added")
	}

	// 删除表应改变 hash。
	if computeHash(tables[:1]) == computeHash(tables) {
		t.Error("hash should change when a table is removed")
	}
}

// TestAggregateColumnKeywords 验证关键词提取、去重。
func TestAggregateColumnKeywords(t *testing.T) {
	columns := []*ColumnMeta{
		{Name: "id", Comment: "主键 ID"},
		{Name: "amount", Comment: "销售 金额,金额"},
		{Name: "sale_date", Comment: "销售日期；时间"},
		{Name: "region", Comment: "地区"},
	}
	keywords := aggregateColumnKeywords(columns)
	if len(keywords) == 0 {
		t.Fatal("keywords should not be empty")
	}
	// "金额" 出现两次但应去重。
	dup := map[string]int{}
	for _, k := range keywords {
		dup[k]++
	}
	for k, n := range dup {
		if n > 1 {
			t.Errorf("keyword %q appears %d times, should be deduplicated", k, n)
		}
	}
	// 应包含 "id"（"ID" 不区分大小写去重后保留首次出现的原文）。
	lower := map[string]bool{}
	for _, k := range keywords {
		lower[strings.ToLower(k)] = true
	}
	if !lower["id"] {
		t.Errorf("keywords should contain 'id' (case-insensitive), got %v", keywords)
	}
}

// TestAggregateColumnKeywordsLimit 验证关键词数量上限为 10。
func TestAggregateColumnKeywordsLimit(t *testing.T) {
	// 构造 15 个不同关键词。
	var columns []*ColumnMeta
	for i := 0; i < 15; i++ {
		columns = append(columns, &ColumnMeta{
			Name:    "c" + string(rune('a'+i)),
			Comment: "kw" + string(rune('a'+i)),
		})
	}
	keywords := aggregateColumnKeywords(columns)
	if len(keywords) != 10 {
		t.Errorf("keywords count = %d, want exactly 10", len(keywords))
	}
}

// TestAggregateColumnKeywordsEmpty 验证所有列无注释时返回空 slice。
func TestAggregateColumnKeywordsEmpty(t *testing.T) {
	columns := []*ColumnMeta{
		{Name: "id", Comment: ""},
		{Name: "name", Comment: ""},
	}
	keywords := aggregateColumnKeywords(columns)
	if len(keywords) != 0 {
		t.Errorf("keywords = %v, want empty slice", keywords)
	}
}

// TestAggregateColumnKeywordsNilColumns 验证空列切片返回空 slice。
func TestAggregateColumnKeywordsNilColumns(t *testing.T) {
	keywords := aggregateColumnKeywords(nil)
	if len(keywords) != 0 {
		t.Errorf("keywords = %v, want empty for nil columns", keywords)
	}
}

// TestAggregateColumnKeywordsStopWords 验证中英文停用词被过滤。
func TestAggregateColumnKeywordsStopWords(t *testing.T) {
	columns := []*ColumnMeta{
		{Name: "a", Comment: "the of and 的 销售"},
	}
	keywords := aggregateColumnKeywords(columns)
	for _, k := range keywords {
		lk := strings.ToLower(k)
		if lk == "the" || lk == "of" || lk == "and" || k == "的" {
			t.Errorf("stopword %q should be filtered, got keywords %v", k, keywords)
		}
	}
	if len(keywords) != 1 || keywords[0] != "销售" {
		t.Errorf("keywords = %v, want [销售]", keywords)
	}
}

// TestNewMetaCacheNilProvider 验证 nil MetaProvider 返回错误。
func TestNewMetaCacheNilProvider(t *testing.T) {
	_, err := NewMetaCache(nil, t.TempDir(), "demo", "shop")
	if err == nil {
		t.Fatal("NewMetaCache with nil provider should fail")
	}
}

// TestNewMetaCacheEmptySource 验证空 source 返回错误（schema 可为空，回退 "default"）。
func TestNewMetaCacheEmptySource(t *testing.T) {
	provider := &fakeMetaProvider{tables: sampleTables()}
	_, err := NewMetaCache(provider, t.TempDir(), "", "shop")
	if err == nil {
		t.Fatal("NewMetaCache with empty source should fail")
	}
}

// TestNewMetaCacheProviderError 验证 MetaProvider 返回错误时构造失败。
func TestNewMetaCacheProviderError(t *testing.T) {
	provider := &errorMetaProvider{}
	_, err := NewMetaCache(provider, t.TempDir(), "demo", "shop")
	if err == nil {
		t.Fatal("NewMetaCache should fail when MetaProvider returns error")
	}
}

// fakeCategorySampler 包装 fakeMetaProvider 并实现 CategorySampler 接口，用于测试采样集成。
type fakeCategorySampler struct {
	*fakeMetaProvider
	sampleCalls int
}

func (f *fakeCategorySampler) SampleCategoryValues(_ context.Context, tables []*TableMeta, maxValues int) error {
	f.sampleCalls++
	// 模拟对候选列设置采样值。
	for _, t := range tables {
		for _, c := range t.Columns {
			if c.ColumnType == ColumnTypeString && len(c.EnumValues) == 0 {
				c.SampleValues = []string{"sample1", "sample2"}
			}
		}
	}
	return nil
}

// fakeTableEnricher 实现 TableEnricher 接口，记录调用次数并为每张表设置固定描述。
type fakeTableEnricher struct {
	calls        int
	err          error
	skipExisting bool
}

func (f *fakeTableEnricher) EnrichTables(_ context.Context, tables []*TableMeta) error {
	f.calls++
	if f.err != nil {
		return f.err
	}
	for _, t := range tables {
		if f.skipExisting && t.Description != "" {
			continue
		}
		t.Description = "LLM generated description for " + t.Name
	}
	return nil
}

// TestComputeHashIncludesEnumValues 验证 hash 计算包含 EnumValues：
// 相同列名/类型但不同 EnumValues 的表集合应产生不同的 hash。
func TestComputeHashIncludesEnumValues(t *testing.T) {
	base := []*TableMeta{
		{
			Schema: "shop",
			Name:   "items",
			Columns: []*ColumnMeta{
				{Name: "id", DataType: "bigint", ColumnType: ColumnTypeNumber},
				{Name: "status", DataType: "enum", ColumnType: ColumnTypeString, EnumValues: []string{"active", "inactive"}},
			},
		},
	}
	// 修改 EnumValues（模拟 COLUMN_TYPE 变更），hash 应不同。
	modified := []*TableMeta{
		{
			Schema: "shop",
			Name:   "items",
			Columns: []*ColumnMeta{
				{Name: "id", DataType: "bigint", ColumnType: ColumnTypeNumber},
				{Name: "status", DataType: "enum", ColumnType: ColumnTypeString, EnumValues: []string{"active", "inactive", "pending"}},
			},
		},
	}
	if computeHash(base) == computeHash(modified) {
		t.Error("hash should differ when EnumValues change")
	}

	// 相同 EnumValues 应产生相同 hash。
	same := []*TableMeta{
		{
			Schema: "shop",
			Name:   "items",
			Columns: []*ColumnMeta{
				{Name: "id", DataType: "bigint", ColumnType: ColumnTypeNumber},
				{Name: "status", DataType: "enum", ColumnType: ColumnTypeString, EnumValues: []string{"active", "inactive"}},
			},
		},
	}
	if computeHash(base) != computeHash(same) {
		t.Error("hash should be equal when EnumValues are identical")
	}

	// 空 EnumValues 与非空 EnumValues 应产生不同 hash。
	noEnum := []*TableMeta{
		{
			Schema: "shop",
			Name:   "items",
			Columns: []*ColumnMeta{
				{Name: "id", DataType: "bigint", ColumnType: ColumnTypeNumber},
				{Name: "status", DataType: "enum", ColumnType: ColumnTypeString},
			},
		},
	}
	if computeHash(base) == computeHash(noEnum) {
		t.Error("hash should differ when EnumValues is empty vs non-empty")
	}
}

// TestNewMetaCacheWithSampling 验证启用采样时 CategorySampler.SampleCategoryValues 被调用，
// 且采样值被持久化到缓存文件中。
func TestNewMetaCacheWithSampling(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	provider := &fakeCategorySampler{
		fakeMetaProvider: &fakeMetaProvider{tables: tables},
	}

	cache, err := NewMetaCache(provider, dir, "demo", "shop", WithCategorySampling(true, 20))
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	// 首次运行：应调用一次采样。
	if provider.sampleCalls != 1 {
		t.Errorf("sampleCalls = %d, want 1 (sampling enabled on first run)", provider.sampleCalls)
	}

	// 采样值应被写入缓存文件。
	cf := readCacheFileForTest(t, dir, "demo", "shop")
	var foundSample bool
	for _, tbl := range cf.Tables {
		for _, c := range tbl.Columns {
			if c.ColumnType == ColumnTypeString && len(c.SampleValues) > 0 {
				foundSample = true
			}
		}
	}
	if !foundSample {
		t.Error("cache file should contain SampleValues for string columns")
	}

	// 内存中的表也应包含采样值。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	var foundInMemory bool
	for _, tbl := range got {
		for _, c := range tbl.Columns {
			if c.ColumnType == ColumnTypeString && len(c.SampleValues) > 0 {
				foundInMemory = true
			}
		}
	}
	if !foundInMemory {
		t.Error("in-memory tables should contain SampleValues")
	}
}

// TestNewMetaCacheSamplingDisabled 验证未启用采样时不调用 CategorySampler。
func TestNewMetaCacheSamplingDisabled(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	provider := &fakeCategorySampler{
		fakeMetaProvider: &fakeMetaProvider{tables: tables},
	}

	_, err := NewMetaCache(provider, dir, "demo", "shop")
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	// 未启用采样：不应调用 SampleCategoryValues。
	if provider.sampleCalls != 0 {
		t.Errorf("sampleCalls = %d, want 0 (sampling disabled by default)", provider.sampleCalls)
	}

	// 缓存文件中不应包含 SampleValues。
	cf := readCacheFileForTest(t, dir, "demo", "shop")
	for _, tbl := range cf.Tables {
		for _, c := range tbl.Columns {
			if len(c.SampleValues) > 0 {
				t.Errorf("column %q should not have SampleValues when sampling disabled", c.Name)
			}
		}
	}
}

// TestNewMetaCacheWithEnricher 验证注入 enricher 后为每张表生成 LLM 描述并持久化到缓存文件。
func TestNewMetaCacheWithEnricher(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	provider := &fakeMetaProvider{tables: tables}
	enricher := &fakeTableEnricher{}

	cache, err := NewMetaCache(provider, dir, "demo", "shop", WithTableEnricher(enricher))
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	// 首次运行：应调用一次 enricher。
	if enricher.calls != 1 {
		t.Errorf("enricher calls = %d, want 1 (enricher enabled on first run)", enricher.calls)
	}

	// 内存中的表应包含描述。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	for _, tbl := range got {
		if tbl.Description == "" {
			t.Errorf("table %q description should not be empty after enrich", tbl.Name)
		}
	}

	// 缓存文件中应包含描述。
	cf := readCacheFileForTest(t, dir, "demo", "shop")
	for _, tbl := range cf.Tables {
		if tbl.Description == "" {
			t.Errorf("cache file table %q description should not be empty", tbl.Name)
		}
	}
}

// TestNewMetaCacheEnricherCacheHit 验证缓存命中时不调用 enricher，描述从缓存文件加载。
func TestNewMetaCacheEnricherCacheHit(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	provider := &fakeMetaProvider{tables: tables}

	// 第一次运行：生成描述并写入缓存文件。
	enricher1 := &fakeTableEnricher{}
	if _, err := NewMetaCache(provider, dir, "demo", "shop", WithTableEnricher(enricher1)); err != nil {
		t.Fatalf("first NewMetaCache: %v", err)
	}
	if enricher1.calls != 1 {
		t.Fatalf("first run enricher calls = %d, want 1", enricher1.calls)
	}

	// 第二次运行：缓存命中，使用新的 enricher 验证未被调用。
	enricher2 := &fakeTableEnricher{}
	provider2 := &fakeMetaProvider{tables: tables}
	cache, err := NewMetaCache(provider2, dir, "demo", "shop", WithTableEnricher(enricher2))
	if err != nil {
		t.Fatalf("second NewMetaCache: %v", err)
	}
	// 缓存命中：loadAndPersist 未执行，enricher 不应被调用。
	if enricher2.calls != 0 {
		t.Errorf("second run enricher calls = %d, want 0 (cache hit should not call enricher)", enricher2.calls)
	}
	// MetaProvider 也不应被调用（缓存命中直接复用文件）。
	if provider2.calls != 0 {
		t.Errorf("second run provider calls = %d, want 0 (cache hit)", provider2.calls)
	}

	// 表仍应包含描述（从缓存文件加载）。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	for _, tbl := range got {
		if tbl.Description == "" {
			t.Errorf("table %q description should be loaded from cache file", tbl.Name)
		}
	}
}

// TestNewMetaCacheEnricherFailure 验证 enricher 返回错误时不阻塞 MetaCache 创建，表仍可加载但缺少描述。
func TestNewMetaCacheEnricherFailure(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	provider := &fakeMetaProvider{tables: tables}
	enricher := &fakeTableEnricher{err: errors.New("LLM unavailable")}

	cache, err := NewMetaCache(provider, dir, "demo", "shop", WithTableEnricher(enricher))
	if err != nil {
		t.Fatalf("NewMetaCache should succeed even when enricher fails: %v", err)
	}
	// enricher 应被调用一次（即使返回错误）。
	if enricher.calls != 1 {
		t.Errorf("enricher calls = %d, want 1", enricher.calls)
	}

	// 表应正常加载，但描述为空。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	if len(got) != len(tables) {
		t.Fatalf("GetAllTables count = %d, want %d", len(got), len(tables))
	}
	for _, tbl := range got {
		if tbl.Description != "" {
			t.Errorf("table %q description = %q, want empty (enricher failed)", tbl.Name, tbl.Description)
		}
	}
}

// TestNewMetaCacheEnricherOnCacheHit补全描述 验证缓存命中但表缺少描述时，
// 自动调用 enricher 补充描述并写回缓存文件。
func TestNewMetaCacheEnricher补全描述OnCacheHit(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	// 预写一份不带描述的缓存文件（模拟旧缓存或 enricher 首次失败的场景）。
	writeCacheFileForTest(t, dir, "demo", "shop", tables, computeHash(tables))
	// 确认写入时 description 为空。
	cfBefore := readCacheFileForTest(t, dir, "demo", "shop")
	for _, tbl := range cfBefore.Tables {
		if tbl.Description != "" {
			t.Fatalf("precondition: table %q should have empty description before test, got %q", tbl.Name, tbl.Description)
		}
	}

	provider := &fakeMetaProvider{tables: tables}
	enricher := &fakeTableEnricher{skipExisting: true}
	cache, err := NewMetaCache(provider, dir, "demo", "shop", WithTableEnricher(enricher))
	if err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	// 缓存命中但缺少描述：应调用 enricher 补充。
	if enricher.calls != 1 {
		t.Errorf("enricher calls = %d, want 1 (cache hit but missing descriptions)", enricher.calls)
	}
	// MetaProvider 不应被调用（缓存命中，只是补充描述）。
	if provider.calls != 0 {
		t.Errorf("provider calls = %d, want 0 (cache hit)", provider.calls)
	}

	// 内存中的表应包含描述。
	got, err := cache.GetAllTables(context.Background())
	if err != nil {
		t.Fatalf("GetAllTables: %v", err)
	}
	for _, tbl := range got {
		if tbl.Description == "" {
			t.Errorf("table %q description should not be empty after enriched on cache hit", tbl.Name)
		}
	}

	// 缓存文件也应被更新为包含描述。
	cfAfter := readCacheFileForTest(t, dir, "demo", "shop")
	for _, tbl := range cfAfter.Tables {
		if tbl.Description == "" {
			t.Errorf("cache file table %q description should be written back after enrich", tbl.Name)
		}
	}
	// Hash 应保持不变（description 不参与 hash 计算）。
	if cfAfter.Hash != cfBefore.Hash {
		t.Errorf("cache hash should not change after enriching descriptions, before=%q after=%q", cfBefore.Hash, cfAfter.Hash)
	}
}

// TestNewMetaCacheEnricher全部已有描述时跳过 验证缓存命中且所有表已有描述时，不调用 enricher。
func TestNewMetaCacheEnricher全部已有描述时跳过(t *testing.T) {
	dir := t.TempDir()
	tables := sampleTables()
	// 预置已有描述的表到缓存文件。
	for _, tbl := range tables {
		tbl.Description = "existing description for " + tbl.Name
	}
	writeCacheFileForTest(t, dir, "demo", "shop", tables, computeHash(tables))

	provider := &fakeMetaProvider{tables: tables}
	enricher := &fakeTableEnricher{skipExisting: true}
	if _, err := NewMetaCache(provider, dir, "demo", "shop", WithTableEnricher(enricher)); err != nil {
		t.Fatalf("NewMetaCache: %v", err)
	}
	// 缓存命中且全部有描述：不应调用 enricher。
	if enricher.calls != 0 {
		t.Errorf("enricher calls = %d, want 0 (all tables already have descriptions on cache hit)", enricher.calls)
	}
	if provider.calls != 0 {
		t.Errorf("provider calls = %d, want 0 (cache hit)", provider.calls)
	}
}
