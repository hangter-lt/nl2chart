package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"nl2chart/config"
)

// MySQL 是基于 MySQL 的数据源实现，同时提供查询执行（Executor）与元数据
// 获取（MetaProvider）能力。它维护两个连接池：queryDB 用于执行查询，
// metaDB 用于读取 information_schema 元数据。
type MySQL struct {
	// name 数据源名称（SourceConfig.Name），用于填充 TableMeta.Source。
	name string
	// queryDB 执行只读查询的连接池。
	queryDB *sql.DB
	// metaDB 读取表结构元数据的连接池。
	metaDB *sql.DB
	// schema 查询 DSN 中指定的默认库名，为空表示不限定单个库。
	schema string
	// maxRows 单次查询返回的最大行数。
	maxRows int
	// timeout 单次查询的超时时间。
	timeout time.Duration
	// maxConcurrency 查询最大并发度，用于限制采样等并行操作的并发数。
	maxConcurrency int
}

// newMySQLSource 构建 MySQL 数据源 Source 实例（含白名单包装）。
func newMySQLSource(cfg *config.SourceConfig) (*Source, error) {
	m, err := NewMySQL(cfg)
	if err != nil {
		return nil, err
	}
	return buildSource(cfg, m, m, m.schema)
}

// NewMySQL 根据配置创建 MySQL 数据源实例。
func NewMySQL(cfg *config.SourceConfig) (*MySQL, error) {
	if cfg == nil {
		return nil, fmt.Errorf("mysql: datasource config is nil")
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("mysql: datasource.dsn is empty")
	}

	// 归一化查询 DSN：强制开启 ParseTime，使 DATETIME/TIMESTAMP 列能被扫描为 time.Time，
	// 并注入建立连接与网络读写的兜底超时。
	queryDSN, err := normalizeDSN(cfg.DSN, resolveConnectTimeout(cfg), resolveReadTimeout(cfg))
	if err != nil {
		return nil, fmt.Errorf("mysql: parse datasource.dsn: %w", err)
	}

	queryDB, err := sql.Open("mysql", queryDSN)
	if err != nil {
		return nil, fmt.Errorf("mysql: open query database: %w", err)
	}

	// 元数据 DSN 默认复用查询 DSN，仅当显式配置且与查询 DSN 不同时才建立独立连接。
	metaDSN := queryDSN
	if cfg.MetaDSN != "" && cfg.MetaDSN != cfg.DSN {
		metaDSN, err = normalizeDSN(cfg.MetaDSN, resolveConnectTimeout(cfg), resolveReadTimeout(cfg))
		if err != nil {
			queryDB.Close()
			return nil, fmt.Errorf("mysql: parse datasource.meta_dsn: %w", err)
		}
	}

	metaDB, err := sql.Open("mysql", metaDSN)
	if err != nil {
		queryDB.Close()
		return nil, fmt.Errorf("mysql: open meta database: %w", err)
	}

	// 解析查询 DSN 以取出库名，用于限定元数据查询范围。
	parsed, err := mysql.ParseDSN(queryDSN)
	if err != nil {
		queryDB.Close()
		metaDB.Close()
		return nil, fmt.Errorf("mysql: parse dsn for schema: %w", err)
	}

	// 未显式配置行数上限与查询超时时间时，回退到默认值。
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

	return &MySQL{
		name:           cfg.Name,
		queryDB:        queryDB,
		metaDB:         metaDB,
		schema:         parsed.DBName,
		maxRows:        maxRows,
		timeout:        timeout,
		maxConcurrency: maxConcurrency,
	}, nil
}

// normalizeDSN 解析 DSN 并强制开启 ParseTime，同时注入建立连接与网络读写超时，
// 保证时间列能被扫描为 time.Time 而非原始字节。
func normalizeDSN(dsn string, connectTimeout, readTimeout time.Duration) (string, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return "", err
	}
	if !cfg.ParseTime {
		cfg.ParseTime = true
	}
	if connectTimeout > 0 {
		cfg.Timeout = connectTimeout
	}
	if readTimeout > 0 {
		cfg.ReadTimeout = readTimeout
		cfg.WriteTimeout = readTimeout
	}
	return cfg.FormatDSN(), nil
}

// setQueryParamFold 以大小写不敏感的方式写入 URL 查询参数，覆盖同名键。
func setQueryParamFold(q url.Values, key, value string) {
	upper := strings.ToUpper(key)
	for k := range q {
		if strings.ToUpper(k) == upper {
			delete(q, k)
		}
	}
	q.Set(key, value)
}

// applyPool 为连接池设置并发上限与连接生命周期。
func applyPool(db *sql.DB, cfg *config.SourceConfig) {
	maxConcurrency := cfg.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = config.DefaultMaxConcurrency
	}
	// 最大打开/空闲连接数受并发度约束，连接最长存活 30 分钟以防长期占用。
	db.SetMaxOpenConns(maxConcurrency)
	db.SetMaxIdleConns(maxConcurrency)
	db.SetConnMaxLifetime(30 * time.Minute)
}

// Schema 返回数据源默认库名（从 DSN 解析得到），用于元数据缓存文件命名。
func (m *MySQL) Schema() string {
	if m == nil {
		return ""
	}
	return m.schema
}

// Query 执行一条只读 SQL 查询并返回结果。
func (m *MySQL) Query(ctx context.Context, sqlStr string) (*QueryResult, error) {
	if m == nil || m.queryDB == nil {
		return nil, fmt.Errorf("mysql: query database is not initialized")
	}
	// 执行前先做只读 SQL 校验，拦截危险语句与多语句注入。
	if err := ValidateSQL(sqlStr); err != nil {
		return nil, err
	}
	return execQuery(ctx, m.queryDB, sqlStr, m.maxRows, m.timeout, classifyDataType)
}

// VerifyReadOnly 探测当前查询账号是否只读：SHOW GRANTS 中若含写权限关键字则返回错误。
func (m *MySQL) VerifyReadOnly(ctx context.Context) error {
	return verifyReadOnlyViaQuery(ctx, m.queryDB, "SHOW GRANTS FOR CURRENT_USER()",
		[]string{"INSERT", "UPDATE", "DELETE", "CREATE", "ALTER", "DROP", "REFERENCES", "INDEX", "ALL"})
}

// mysqlIdent 将 schema/table/column 渲染为 MySQL 标识符（反引号包裹），
// 用于采样等动态 SQL 的标识符安全引用。
func mysqlIdent(schema, table, column string) string {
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

// Close 关闭查询与元数据两个连接池，返回第一个遇到的关闭错误。
func (m *MySQL) Close() error {
	if m == nil {
		return nil
	}
	var firstErr error
	if m.queryDB != nil {
		if err := m.queryDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if m.metaDB != nil {
		if err := m.metaDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
