// Package datasource 实现元数据按需加载缓存。
// fileMetaCache 在启动时将全量元数据落盘到 <dir>/<源名>-<schema>.json，附带表/列集合 hash
// 用于文件一致性校验；运行时提供 manifest 头信息、按表名加载明细与全量兜底能力。
package datasource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// metaCacheFile 是缓存文件的 JSON 序列化结构，包含库名、表集合摘要 hash 与全量表元数据。
type metaCacheFile struct {
	// Source 缓存所属的数据源名。
	Source string `json:"source"`
	// Schema 缓存所属的库名。
	Schema string `json:"schema"`
	// Hash 表集合摘要的 sha256 值，用于校验缓存文件一致性。
	Hash string `json:"hash"`
	// Whitelist 构建该缓存时的白名单签名（Whitelist.Signature）。
	// 缓存命中时与当前白名单比对，不一致则判定失效重建，保证白名单变更后元数据收敛同步生效。
	Whitelist string `json:"whitelist,omitempty"`
	// Tables 全量表元数据（含列结构）。
	Tables []*TableMeta `json:"tables"`
}

// fileMetaCache 是 MetaCache 的文件缓存实现：启动时加载或重建缓存文件，
// 运行时从内存提供 manifest/按名加载/全量加载，Refresh 强制重建。
type fileMetaCache struct {
	// meta 底层元数据提供者，用于在缓存未命中或刷新时拉取全量元数据。
	meta MetaProvider
	// dir 缓存文件目录。
	dir string
	// source 缓存所属的数据源名，决定缓存文件名 <dir>/<源名>-<schema>.json。
	source string
	// schema 缓存所属库名，为空时文件名中的 schema 部分使用 "default"。
	schema string
	// whitelist 可选白名单：加载元数据后先收敛到白名单内表再落盘。
	whitelist *Whitelist
	// mu 保护 tables 字段的并发读写。
	mu sync.RWMutex
	// tables 内存中缓存的全量表元数据，供 GetManifest/GetTablesByNames/GetAllTables 快速访问。
	tables []*TableMeta
	// sampleEnabled 是否启用低基数列采样。
	sampleEnabled bool
	// maxSampleValues 采样的最大去重值数量。
	maxSampleValues int
	// enricher 可选的表描述生成器，在 loadAndPersist 时为表生成 LLM 描述。
	enricher TableEnricher
}

// MetaCacheOption 配置 MetaCache 的可选行为。
type MetaCacheOption func(*fileMetaCache)

// WithCategorySampling 启用或禁用低基数列采样。
// enabled=true 时，如果 MetaProvider 实现了 CategorySampler 接口，
// 将在加载元数据后对候选列执行 SELECT DISTINCT 采样。
// maxValues 限制采样的最大去重值数量（<=0 时默认 20）。
func WithCategorySampling(enabled bool, maxValues int) MetaCacheOption {
	return func(c *fileMetaCache) {
		c.sampleEnabled = enabled
		c.maxSampleValues = maxValues
	}
}

// WithTableEnricher 注入表描述生成器，启用后在加载元数据时为每张表
// 生成 LLM 描述文本。
func WithTableEnricher(enricher TableEnricher) MetaCacheOption {
	return func(c *fileMetaCache) {
		c.enricher = enricher
	}
}

// WithWhitelist 注入白名单匹配器：加载元数据时先收敛到白名单内表，
// 白名单外的表不落盘、不出现在 prompt 中，也无法被查询命中（双保险第一道防线）。
func WithWhitelist(w *Whitelist) MetaCacheOption {
	return func(c *fileMetaCache) {
		c.whitelist = w
	}
}

// NewMetaCache 创建文件缓存型 MetaCache 实例，并在构造时完成初始化：
// 缓存文件存在且 hash 一致时直接复用，否则从 MetaProvider 拉取并落盘。
// source 为数据源名称（缓存文件名 <dir>/<源名>-<schema>.json 的组成部分），
// schema 为库名，可为空（文件名中的 schema 部分使用 "default"）。
func NewMetaCache(meta MetaProvider, dir string, source string, schema string, opts ...MetaCacheOption) (MetaCache, error) {
	if meta == nil {
		return nil, fmt.Errorf("metacache: meta provider is nil")
	}
	if source == "" {
		return nil, fmt.Errorf("metacache: source name is empty")
	}
	c := &fileMetaCache{
		meta:   meta,
		dir:    dir,
		source: source,
		schema: schema,
	}
	for _, opt := range opts {
		opt(c)
	}
	if err := c.init(context.Background()); err != nil {
		return nil, err
	}
	return c, nil
}

// init 执行启动期初始化：缓存文件不存在则从 MetaProvider 拉取并落盘；
// 文件存在则校验内部 hash 一致性，一致则复用文件内容，不一致则重新拉取覆盖。
// 缓存命中时仍会检查是否有表缺少 LLM 描述，如有则补充生成并写回缓存。
func (c *fileMetaCache) init(ctx context.Context) error {
	path := c.cachePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// 首次启动：缓存文件不存在，从 MetaProvider 拉取全量元数据并落盘。
			slog.Info("metacache: cache file not found, dumping from database",
				slog.String("schema", c.schema), slog.String("path", path))
			return c.loadAndPersist(ctx)
		}
		return fmt.Errorf("metacache: read cache file %s: %w", path, err)
	}

	// 缓存文件存在：解析并校验内部 hash 一致性。
	var cf metaCacheFile
	if err := json.Unmarshal(data, &cf); err != nil {
		// 文件损坏（非法 JSON）：重新从数据库拉取覆盖。
		slog.Warn("metacache: cache file corrupted, re-dumping from database",
			slog.String("schema", c.schema), slog.String("path", path), slog.Any("err", err))
		return c.loadAndPersist(ctx)
	}
	computed := computeHash(cf.Tables)
	wlSig := c.whitelist.Signature()
	if computed == cf.Hash && cf.Whitelist == wlSig {
		// 缓存命中：文件 hash 与表集合摘要一致，且白名单签名与当前一致，复用文件内容。
		// 白名单签名不匹配时视为失效（见下方分支），保证白名单变更后元数据收敛同步生效。
		slog.Info("metacache: cache hit, loading from file",
			slog.String("schema", c.schema), slog.Int("tables", len(cf.Tables)))
		tables := cf.Tables
		// 检查是否有表缺少 LLM 描述：如有则调用 enricher 补充，并写回缓存。
		if c.enricher != nil && hasMissingDescriptions(tables) {
			slog.Info("metacache: some tables missing descriptions, enriching",
				slog.String("schema", c.schema))
			if err := c.enricher.EnrichTables(ctx, tables); err != nil {
				slog.Warn("metacache: enrich table descriptions failed on cache hit, continuing without",
					slog.Any("err", err))
			} else {
				// 补充成功：写回缓存文件（hash 不变，因为 description 不参与 hash 计算）。
				updated := &metaCacheFile{
					Source:    c.source,
					Schema:    cf.Schema,
					Hash:      cf.Hash,
					Whitelist: cf.Whitelist,
					Tables:    tables,
				}
				if werr := c.writeCacheFile(updated); werr != nil {
					slog.Warn("metacache: failed to write enriched cache file",
						slog.Any("err", werr))
				}
			}
		}
		c.mu.Lock()
		c.tables = tables
		c.mu.Unlock()
		return nil
	}
	// 缓存失效：文件 hash 与表集合摘要不一致，重新拉取覆盖。
	slog.Info("metacache: cache stale (hash mismatch), re-dumping from database",
		slog.String("schema", c.schema), slog.String("path", path))
	return c.loadAndPersist(ctx)
}

// loadAndPersist 从 MetaProvider 拉取全量元数据，先按白名单收敛（如开启），
// 再计算 hash，原子写入缓存文件，并更新内存中的 tables 字段。
func (c *fileMetaCache) loadAndPersist(ctx context.Context) error {
	tables, err := c.meta.GetTables(ctx)
	if err != nil {
		return fmt.Errorf("metacache: get tables from provider: %w", err)
	}
	if c.whitelist != nil && !c.whitelist.Empty() {
		before := len(tables)
		tables = filterTablesByWhitelist(tables, c.whitelist)
		slog.Info("metacache: whitelist filter applied",
			slog.String("source", c.source),
			slog.Int("before", before),
			slog.Int("after", len(tables)))
	}
	hash := computeHash(tables)

	// 如果启用了采样且 MetaProvider 实现了 CategorySampler，执行采样。
	// 采样值写入 SampleValues 字段，会随缓存文件落盘，但不参与 hash 计算。
	if c.sampleEnabled {
		if sampler, ok := c.meta.(CategorySampler); ok {
			if err := sampler.SampleCategoryValues(ctx, tables, c.maxSampleValues); err != nil {
				slog.Warn("metacache: sample category values failed, continuing without samples",
					slog.Any("err", err))
			}
		}
	}

	// 如果注入了 enricher，为缺少描述的表生成 LLM 描述。
	// 生成失败不阻塞——表元数据仍可用，只是缺少描述字段。
	if c.enricher != nil {
		if err := c.enricher.EnrichTables(ctx, tables); err != nil {
			slog.Warn("metacache: enrich table descriptions failed, continuing without descriptions",
				slog.Any("err", err))
		}
	}

	cf := &metaCacheFile{
		Source:    c.source,
		Schema:    c.schema,
		Hash:      hash,
		Whitelist: c.whitelist.Signature(),
		Tables:    tables,
	}
	if err := c.writeCacheFile(cf); err != nil {
		return err
	}
	c.mu.Lock()
	c.tables = tables
	c.mu.Unlock()
	return nil
}

// writeCacheFile 以原子方式写入缓存文件：先写临时文件再 rename，避免半写入导致损坏。
func (c *fileMetaCache) writeCacheFile(cf *metaCacheFile) error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return fmt.Errorf("metacache: create cache dir %s: %w", c.dir, err)
	}
	data, err := json.MarshalIndent(cf, "", "  ")
	if err != nil {
		return fmt.Errorf("metacache: marshal cache file: %w", err)
	}
	path := c.cachePath()
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return fmt.Errorf("metacache: write temp cache file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("metacache: rename %s to %s: %w", tmpPath, path, err)
	}
	return nil
}

// cachePath 返回缓存文件的完整路径 <dir>/<源名>-<schema>.json（schema 为空时用 "default"）。
func (c *fileMetaCache) cachePath() string {
	schemaName := c.schema
	if schemaName == "" {
		schemaName = "default"
	}
	return filepath.Join(c.dir, c.source+"-"+schemaName+".json")
}

// GetManifest 返回所有表的 manifest 头信息（不含完整列结构）。
func (c *fileMetaCache) GetManifest(_ context.Context) ([]*TableManifest, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	manifests := make([]*TableManifest, 0, len(c.tables))
	for _, t := range c.tables {
		manifests = append(manifests, &TableManifest{
			Source:         t.Source,
			Schema:         t.Schema,
			Name:           t.Name,
			Comment:        t.Comment,
			ColumnCount:    len(t.Columns),
			ColumnKeywords: aggregateColumnKeywords(t.Columns),
			Description:    t.Description,
		})
	}
	return manifests, nil
}

// GetTablesByNames 按表名加载完整列结构；表名匹配大小写不敏感，
// 支持裸表名（t.Name）与 schema 限定名（schema.table）两种写法，
// 不存在的表名被跳过，不报错。
func (c *fileMetaCache) GetTablesByNames(_ context.Context, names []string) ([]*TableMeta, error) {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	var result []*TableMeta
	for _, t := range c.tables {
		if want[strings.ToLower(t.Name)] || want[strings.ToLower(t.Schema+"."+t.Name)] {
			result = append(result, t)
		}
	}
	return result, nil
}

// GetAllTables 返回全量元数据（兜底用）。
func (c *fileMetaCache) GetAllTables(_ context.Context) ([]*TableMeta, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*TableMeta, len(c.tables))
	copy(out, c.tables)
	return out, nil
}

// Refresh 无条件从 MetaProvider 重新拉取全量元数据并覆盖缓存文件，同时更新内存表。
func (c *fileMetaCache) Refresh(ctx context.Context) error {
	slog.Info("metacache: refreshing from database",
		slog.String("source", c.source), slog.String("schema", c.schema))
	return c.loadAndPersist(ctx)
}

// filterTablesByWhitelist 过滤出白名单内的表；白名单为空或 nil 时原样返回。
func filterTablesByWhitelist(tables []*TableMeta, w *Whitelist) []*TableMeta {
	if w == nil || w.Empty() {
		return tables
	}
	out := make([]*TableMeta, 0, len(tables))
	for _, t := range tables {
		if w.Allow(t.Schema, t.Name) {
			out = append(out, t)
		}
	}
	return out
}

// hasMissingDescriptions 检查表列表中是否存在描述为空的表。
// 用于缓存命中路径判断是否需要调用 enricher 补充描述。
func hasMissingDescriptions(tables []*TableMeta) bool {
	for _, t := range tables {
		if t.Description == "" {
			return true
		}
	}
	return false
}

// computeHash 计算表集合摘要的 sha256：先按
// "schema.table:colCount:col1Name:col1Type:col1EnumHash:col2Name:col2Type:col2EnumHash:..."
// 构造每张表的摘要字符串，再按字典序排序后拼接，最终取 sha256 十六进制。
// 该摘要能检测表的增删、列名/列数变更以及 ENUM/SET 定义值变更（COLUMN_TYPE 变化）。
// 采样值（SampleValues）不参与 hash，因为它们是数据快照而非 schema 信息。
func computeHash(tables []*TableMeta) string {
	summaries := make([]string, 0, len(tables))
	for _, t := range tables {
		parts := make([]string, 0, len(t.Columns)*3+2)
		parts = append(parts, t.Schema+"."+t.Name)
		parts = append(parts, fmt.Sprintf("%d", len(t.Columns)))
		for _, col := range t.Columns {
			parts = append(parts, col.Name)
			parts = append(parts, col.DataType)
			if len(col.EnumValues) > 0 {
				parts = append(parts, strings.Join(col.EnumValues, ","))
			}
		}
		summaries = append(summaries, strings.Join(parts, ":"))
	}
	sort.Strings(summaries)
	joined := strings.Join(summaries, "\n")
	h := sha256.Sum256([]byte(joined))
	return hex.EncodeToString(h[:])
}

// keywordStopWords 是关键词聚合时需过滤的停用词（中文虚词与英文常见虚词），
// 保持精简以避免误删业务关键词。
var keywordStopWords = map[string]bool{
	"的": true, "了": true, "是": true, "在": true, "和": true, "与": true,
	"及": true, "或": true, "等": true, "为": true,
	"a": true, "an": true, "the": true, "of": true, "and": true, "or": true,
	"to": true, "in": true, "on": true, "for": true, "is": true, "are": true,
}

// aggregateColumnKeywords 从列注释中聚合关键词：按常见分隔符分词，过滤空串与停用词，
// 大小写不敏感去重，最多保留 10 个关键词。所有列无注释时返回空 slice。
func aggregateColumnKeywords(columns []*ColumnMeta) []string {
	seen := make(map[string]bool)
	var keywords []string
	for _, col := range columns {
		if col == nil || col.Comment == "" {
			continue
		}
		fields := strings.FieldsFunc(col.Comment, func(r rune) bool {
			// 分隔符：空格、逗号、分号、中文逗号/顿号/分号。
			return r == ' ' || r == ',' || r == ';' || r == '，' || r == '、' || r == '；'
		})
		for _, f := range fields {
			lower := strings.ToLower(strings.TrimSpace(f))
			if lower == "" || keywordStopWords[lower] {
				continue
			}
			if !seen[lower] {
				seen[lower] = true
				keywords = append(keywords, f)
				if len(keywords) >= 10 {
					return keywords
				}
			}
		}
	}
	return keywords
}
