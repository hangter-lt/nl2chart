package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"

	"nl2chart/config"
)

// ClickHouse 是基于 ClickHouse 的数据源实现，同时提供查询执行（Executor）与元数据
// 获取（MetaProvider）能力。CH 中的 database 即 MySQL 中的"库"：元数据从
// system.tables / system.columns 读取，查询与采样使用反引号包裹的标识符。
type ClickHouse struct {
	// name 数据源名称（SourceConfig.Name），用于填充 TableMeta.Source。
	name string
	// queryDB 执行只读查询的连接池。
	queryDB *sql.DB
	// metaDB 读取元数据（system 库）的连接池。
	metaDB *sql.DB
	// schema 默认库名（从 DSN 解析），用于白名单裸表名回填与缓存命名。
	schema string
	// schemas 限定元数据扫描的库列表；为空时枚举所有非系统库。
	schemas []string
	// maxRows 单次查询返回的最大行数。
	maxRows int
	// timeout 单次查询的超时时间。
	timeout time.Duration
	// maxConcurrency 查询最大并发度，用于限制采样等并行操作的并发数。
	maxConcurrency int
}

// NewClickHouse 根据配置创建 ClickHouse 数据源实例。
func NewClickHouse(cfg *config.SourceConfig) (*ClickHouse, error) {
	if cfg == nil {
		return nil, fmt.Errorf("clickhouse: datasource config is nil")
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("clickhouse: datasource.dsn is empty")
	}

	connectTimeout := resolveConnectTimeout(cfg)
	readTimeout := resolveReadTimeout(cfg)

	queryDB, err := clickhouseDB(cfg.DSN, connectTimeout, readTimeout)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: open query database: %w", err)
	}

	metaDSN := cfg.DSN
	if cfg.MetaDSN != "" && cfg.MetaDSN != cfg.DSN {
		metaDSN = cfg.MetaDSN
	}
	metaDB, err := clickhouseDB(metaDSN, connectTimeout, readTimeout)
	if err != nil {
		queryDB.Close()
		return nil, fmt.Errorf("clickhouse: open meta database: %w", err)
	}

	maxRows := cfg.MaxRows
	if maxRows <= 0 {
		maxRows = config.DefaultMaxRows
	}
	timeout := resolveQueryTimeout(cfg)
	maxConcurrency := cfg.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = config.DefaultMaxConcurrency
	}

	applyPool(queryDB, cfg)
	applyPool(metaDB, cfg)

	// 默认库：优先取 DSN 中指定的数据库，否则 default。
	schema := "default"
	if opts, perr := clickhouse.ParseDSN(cfg.DSN); perr == nil && opts.Auth.Database != "" {
		schema = opts.Auth.Database
	}

	return &ClickHouse{
		name:           cfg.Name,
		queryDB:        queryDB,
		metaDB:         metaDB,
		schema:         schema,
		schemas:        cfg.Schemas,
		maxRows:        maxRows,
		timeout:        timeout,
		maxConcurrency: maxConcurrency,
	}, nil
}

// clickhouseDB 解析 DSN 并注入建立连接与网络读写超时，返回连接池。
func clickhouseDB(dsn string, connectTimeout, readTimeout time.Duration) (*sql.DB, error) {
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	if connectTimeout > 0 {
		opts.DialTimeout = connectTimeout
	}
	if readTimeout > 0 {
		opts.ReadTimeout = readTimeout
	}
	return clickhouse.OpenDB(opts), nil
}

// newClickHouseSource 构建 ClickHouse 数据源 Source 实例（含白名单包装）。
func newClickHouseSource(cfg *config.SourceConfig) (*Source, error) {
	c, err := NewClickHouse(cfg)
	if err != nil {
		return nil, err
	}
	return buildSource(cfg, c, c, c.schema)
}

// resolveSchemas 确定需要扫描元数据的库列表：配置了 schemas 时直接使用，
// 否则枚举所有非系统库。
func (c *ClickHouse) resolveSchemas(ctx context.Context) ([]string, error) {
	if len(c.schemas) > 0 {
		return c.schemas, nil
	}
	rows, err := c.metaDB.QueryContext(ctx,
		"SELECT name FROM system.databases WHERE name NOT IN ('system','information_schema','INFORMATION_SCHEMA') ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("clickhouse: list databases: %w", err)
	}
	defer rows.Close()

	var schemas []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("clickhouse: scan database name: %w", err)
		}
		schemas = append(schemas, s)
	}
	return schemas, rows.Err()
}

// GetTables 获取指定库下所有表（含列元数据），结果按库名、表名排序。
func (c *ClickHouse) GetTables(ctx context.Context) ([]*TableMeta, error) {
	if c == nil || c.metaDB == nil {
		return nil, fmt.Errorf("clickhouse: meta database is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	schemas, err := c.resolveSchemas(ctx)
	if err != nil {
		return nil, err
	}
	if len(schemas) == 0 {
		return []*TableMeta{}, nil
	}

	tables, err := c.loadTables(ctx, schemas)
	if err != nil {
		return nil, err
	}
	columns, err := c.loadColumns(ctx, schemas)
	if err != nil {
		return nil, err
	}

	index := make(map[string]*TableMeta, len(tables))
	for _, t := range tables {
		index[t.Schema+"."+t.Name] = t
	}
	for key, cols := range columns {
		if t, ok := index[key]; ok {
			t.Columns = cols
		}
	}

	sortTables(tables)
	return tables, nil
}

// loadTables 从 system.tables 加载各库的基础表信息（不含列），忽略视图，
// 行数估算取 total_rows。
func (c *ClickHouse) loadTables(ctx context.Context, schemas []string) ([]*TableMeta, error) {
	query := "SELECT database, name, comment, total_rows FROM system.tables " +
		"WHERE engine != 'View' AND engine != 'MaterializedView' AND database IN (" + inPlaceholders(len(schemas)) + ") " +
		"ORDER BY database, name"
	rows, err := c.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: query system.tables: %w", err)
	}
	defer rows.Close()

	var tables []*TableMeta
	for rows.Next() {
		var schema, name, comment string
		var tableRows uint64
		if err := rows.Scan(&schema, &name, &comment, &tableRows); err != nil {
			return nil, fmt.Errorf("clickhouse: scan table meta: %w", err)
		}
		tables = append(tables, &TableMeta{
			Source:   c.name,
			Schema:   schema,
			Name:     name,
			Comment:  comment,
			RowCount: int64(tableRows),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("clickhouse: iterate table meta: %w", err)
	}
	return tables, nil
}

// loadColumns 从 system.columns 加载各库所有表的列信息，返回以 "database.table" 为键的映射，
// 列序保持 position 顺序。
func (c *ClickHouse) loadColumns(ctx context.Context, schemas []string) (map[string][]*ColumnMeta, error) {
	query := "SELECT database, table, name, type, comment, is_in_primary_key FROM system.columns " +
		"WHERE database IN (" + inPlaceholders(len(schemas)) + ") " +
		"ORDER BY database, table, position"
	rows, err := c.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: query system.columns: %w", err)
	}
	defer rows.Close()

	columns := make(map[string][]*ColumnMeta)
	for rows.Next() {
		var schema, table, name, dataType, comment string
		var pk bool
		if err := rows.Scan(&schema, &table, &name, &dataType, &comment, &pk); err != nil {
			return nil, fmt.Errorf("clickhouse: scan column meta: %w", err)
		}
		key := schema + "." + table
		columns[key] = append(columns[key], &ColumnMeta{
			Name:         name,
			DataType:     dataType,
			ColumnType:   classifyCHDataType(dataType),
			Nullable:     strings.HasPrefix(dataType, "Nullable("),
			Comment:      comment,
			IsPrimaryKey: pk,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("clickhouse: iterate column meta: %w", err)
	}
	return columns, nil
}

// classifyCHDataType 将 ClickHouse 数据类型归一化为通用 ColumnType 分类。
// Nullable/Array/LowCardinality 等包装类型先剥离外层再按内部类型分类。
func classifyCHDataType(raw string) ColumnType {
	t := strings.TrimSpace(raw)
	// 递归剥离外层包装类型。
	for {
		up := strings.ToUpper(t)
		switch {
		case strings.HasPrefix(up, "NULLABLE("):
			t = unwrapParen(t)
		case strings.HasPrefix(up, "LOWCARDINALITY("):
			t = unwrapParen(t)
		case strings.HasPrefix(up, "ARRAY("):
			t = unwrapParen(t)
		default:
			return classifyCHBase(t)
		}
	}
}

// unwrapParen 剥离最外层括号，返回内部内容（如 "Nullable(UInt64)" -> "UInt64"）。
func unwrapParen(t string) string {
	i := strings.Index(t, "(")
	if i < 0 || !strings.HasSuffix(t, ")") {
		return t
	}
	return strings.TrimSpace(t[i+1 : len(t)-1])
}

// classifyCHBase 对剥离包装后的基础类型分类。
func classifyCHBase(raw string) ColumnType {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	base := upper
	if i := strings.Index(base, "("); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "BOOL", "BOOLEAN":
		return ColumnTypeBoolean
	case "INT8", "INT16", "INT32", "INT64", "INT128", "INT256",
		"UINT8", "UINT16", "UINT32", "UINT64", "UINT128", "UINT256",
		"FLOAT32", "FLOAT64", "DECIMAL", "DECIMAL32", "DECIMAL64", "DECIMAL128", "DECIMAL256":
		return ColumnTypeNumber
	case "DATE", "DATE32", "DATETIME", "DATETIME64", "INTERVAL":
		return ColumnTypeTime
	case "STRING", "FIXEDSTRING", "ENUM", "ENUM8", "ENUM16", "UUID",
		"JSON", "IPV4", "IPV6", "MAP", "TUPLE", "AGGREGATEFUNCTION", "NESTED",
		"OBJECT", "DYNAMIC", "VARIANT":
		return ColumnTypeString
	default:
		return ColumnTypeUnknown
	}
}

// chIdent 将库/表/列渲染为 ClickHouse 标识符（反引号包裹），
// 用于采样等动态 SQL 的标识符安全引用。
func chIdent(schema, table, column string) string {
	q := func(s string) string { return "`" + s + "`" }
	var parts []string
	if schema != "" {
		parts = append(parts, q(schema))
	}
	if table != "" {
		parts = append(parts, q(table))
	}
	if column != "" {
		parts = append(parts, q(column))
	}
	return strings.Join(parts, ".")
}

// Query 执行一条只读 SQL 查询并返回结果，执行前先做只读 SQL 校验。
func (c *ClickHouse) Query(ctx context.Context, sqlStr string) (*QueryResult, error) {
	if c == nil || c.queryDB == nil {
		return nil, fmt.Errorf("clickhouse: query database is not initialized")
	}
	if err := ValidateSQL(sqlStr); err != nil {
		return nil, err
	}
	return execQuery(ctx, c.queryDB, sqlStr, c.maxRows, c.timeout, classifyCHDataType)
}

// VerifyReadOnly 探测当前查询账号是否只读：SHOW GRANTS 中若含写权限关键字则返回错误。
func (c *ClickHouse) VerifyReadOnly(ctx context.Context) error {
	return verifyReadOnlyViaQuery(ctx, c.queryDB, "SHOW GRANTS",
		[]string{"INSERT", "ALTER", "CREATE", "DROP", "OPTIMIZE", "TRUNCATE", "ALL"})
}

// SampleCategoryValues 实现对疑似分类的字符串列做 SELECT DISTINCT 采样。
func (c *ClickHouse) SampleCategoryValues(ctx context.Context, tables []*TableMeta, maxValues int) error {
	return sampleCategoryValues(ctx, c.queryDB, tables, maxValues, c.timeout, c.maxConcurrency, limitSampleQuery(chIdent))
}

// Schema 返回默认库名，用于元数据缓存文件命名与白名单裸表名回填。
func (c *ClickHouse) Schema() string {
	if c == nil {
		return ""
	}
	return c.schema
}

// Close 关闭查询与元数据两个连接池，返回第一个遇到的关闭错误。
func (c *ClickHouse) Close() error {
	if c == nil {
		return nil
	}
	var firstErr error
	if c.queryDB != nil {
		if err := c.queryDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if c.metaDB != nil {
		if err := c.metaDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}