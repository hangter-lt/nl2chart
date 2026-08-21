package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"

	"nl2chart/config"
)

// Postgres 是基于 PostgreSQL 的数据源实现，同时提供查询执行（Executor）与元数据
// 获取（MetaProvider）能力。PG 中的 schema 即 MySQL 中的"库"：元数据按 schema 命名空间
// 组织，查询与采样使用双引号包裹的标识符。
type Postgres struct {
	// name 数据源名称（SourceConfig.Name），用于填充 TableMeta.Source。
	name string
	// queryDB 执行只读查询的连接池。
	queryDB *sql.DB
	// metaDB 读取元数据（information_schema）的连接池。
	metaDB *sql.DB
	// schema 主 schema（search_path 首个，默认 public），用于白名单裸表名回填与缓存命名。
	schema string
	// schemas 限定元数据扫描的 schema 列表；为空时枚举所有非系统 schema。
	schemas []string
	// maxRows 单次查询返回的最大行数。
	maxRows int
	// timeout 单次查询的超时时间。
	timeout time.Duration
	// maxConcurrency 查询最大并发度，用于限制采样等并行操作的并发数。
	maxConcurrency int
}

// NewPostgres 根据配置创建 PostgreSQL 数据源实例。
func NewPostgres(cfg *config.SourceConfig) (*Postgres, error) {
	if cfg == nil {
		return nil, fmt.Errorf("postgres: datasource config is nil")
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("postgres: datasource.dsn is empty")
	}

	queryDSN, err := postgresDSN(cfg.DSN, resolveConnectTimeout(cfg))
	if err != nil {
		return nil, fmt.Errorf("postgres: parse datasource.dsn: %w", err)
	}

	queryDB, err := sql.Open("pgx", queryDSN)
	if err != nil {
		return nil, fmt.Errorf("postgres: open query database: %w", err)
	}

	metaDSN := queryDSN
	if cfg.MetaDSN != "" && cfg.MetaDSN != cfg.DSN {
		metaDSN, err = postgresDSN(cfg.MetaDSN, resolveConnectTimeout(cfg))
		if err != nil {
			queryDB.Close()
			return nil, fmt.Errorf("postgres: parse datasource.meta_dsn: %w", err)
		}
	}
	metaDB, err := sql.Open("pgx", metaDSN)
	if err != nil {
		queryDB.Close()
		return nil, fmt.Errorf("postgres: open meta database: %w", err)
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

	// 主 schema：显式配置时取第一个，否则默认 public。
	schema := "public"
	if len(cfg.Schemas) > 0 && cfg.Schemas[0] != "" {
		schema = cfg.Schemas[0]
	}

	return &Postgres{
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

// postgresDSN 将建立连接超时注入到 pgx DSN 中，返回可被 pgx 重新解析的连接串。
func postgresDSN(dsn string, connectTimeout time.Duration) (string, error) {
	if connectTimeout <= 0 {
		return dsn, nil
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return "", err
	}
	cfg.ConnectTimeout = connectTimeout
	return cfg.ConnString(), nil
}

// newPostgresSource 构建 PostgreSQL 数据源 Source 实例（含白名单包装）。
func newPostgresSource(cfg *config.SourceConfig) (*Source, error) {
	p, err := NewPostgres(cfg)
	if err != nil {
		return nil, err
	}
	return buildSource(cfg, p, p, p.schema)
}

// pgDefaultSchemas 是 PG 内置系统 schema，枚举非限定 schema 时排除。
var pgDefaultSchemas = []string{"pg_catalog", "information_schema", "pg_toast"}

// resolveSchemas 确定需要扫描元数据的 schema 列表：配置了 schemas 时直接使用，
// 否则枚举所有非系统 schema。
func (p *Postgres) resolveSchemas(ctx context.Context) ([]string, error) {
	if len(p.schemas) > 0 {
		return p.schemas, nil
	}
	rows, err := p.metaDB.QueryContext(ctx,
		"SELECT schema_name FROM information_schema.schemata "+
			"WHERE schema_name NOT IN ('pg_catalog','information_schema','pg_toast') "+
			"AND schema_name NOT LIKE 'pg\\_temp\\_%' ESCAPE '\\' "+
			"AND schema_name NOT LIKE 'pg\\_toast\\_temp\\_%' ESCAPE '\\' "+
			"ORDER BY schema_name")
	if err != nil {
		return nil, fmt.Errorf("postgres: list schemas: %w", err)
	}
	defer rows.Close()

	var schemas []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("postgres: scan schema name: %w", err)
		}
		schemas = append(schemas, s)
	}
	return schemas, rows.Err()
}

// GetTables 获取指定 schema 下所有表（含列元数据），结果按 schema、表名排序。
func (p *Postgres) GetTables(ctx context.Context) ([]*TableMeta, error) {
	if p == nil || p.metaDB == nil {
		return nil, fmt.Errorf("postgres: meta database is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	schemas, err := p.resolveSchemas(ctx)
	if err != nil {
		return nil, err
	}
	if len(schemas) == 0 {
		return []*TableMeta{}, nil
	}

	tables, err := p.loadTables(ctx, schemas)
	if err != nil {
		return nil, err
	}
	columns, err := p.loadColumns(ctx, schemas)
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

// pgPlaceholders 生成 n 个 PostgreSQL 原生占位符（$1,$2,...）。
// 注意不能复用 MySQL 风格的 "?,?"：pgx 会把 SQL 原样发送给 PostgreSQL，
// 其中 "?" 是 JSONB 的 exists 运算符，会导致 "syntax error at or near ')'"。
func pgPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("$%d", i+1)
	}
	return strings.Join(parts, ",")
}

// loadTables 从 information_schema.tables 加载各 schema 的基础表信息（不含列），
// 行数估算取 pg_class.reltuples，表注释取 obj_description。
func (p *Postgres) loadTables(ctx context.Context, schemas []string) ([]*TableMeta, error) {
	query := "SELECT t.table_schema, t.table_name, " +
		"COALESCE(obj_description(c.oid), ''), " +
		"COALESCE(c.reltuples::bigint, 0) " +
		"FROM information_schema.tables t " +
		"LEFT JOIN pg_catalog.pg_class c " +
		"ON c.relname = t.table_name AND c.relnamespace = (SELECT oid FROM pg_namespace WHERE nspname = t.table_schema) " +
		"WHERE t.table_type = 'BASE TABLE' AND t.table_schema IN (" + pgPlaceholders(len(schemas)) + ") " +
		"ORDER BY t.table_schema, t.table_name"
	rows, err := p.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("postgres: query information_schema.tables: %w", err)
	}
	defer rows.Close()

	var tables []*TableMeta
	for rows.Next() {
		var schema, name, comment string
		var tableRows int64
		if err := rows.Scan(&schema, &name, &comment, &tableRows); err != nil {
			return nil, fmt.Errorf("postgres: scan table meta: %w", err)
		}
		tables = append(tables, &TableMeta{
			Source:   p.name,
			Schema:   schema,
			Name:     name,
			Comment:  comment,
			RowCount: tableRows,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate table meta: %w", err)
	}
	return tables, nil
}

// loadColumns 加载各 schema 下所有表的列信息，返回以 "schema.table" 为键的映射，
// 列序保持 ordinal_position 顺序。列注释取自 pg_attribute，主键通过约束关联标记为 PRI。
func (p *Postgres) loadColumns(ctx context.Context, schemas []string) (map[string][]*ColumnMeta, error) {
	query := "SELECT c.table_schema, c.table_name, c.column_name, c.data_type, " +
		"COALESCE(format_type(a.atttypid, a.atttypmod), c.udt_name), " +
		"c.is_nullable, COALESCE(pg_catalog.col_description(cl.oid, a.attnum), ''), " +
		"CASE WHEN pk.column_name IS NOT NULL THEN 'PRI' ELSE '' END " +
		"FROM information_schema.columns c " +
		"JOIN pg_catalog.pg_namespace n ON n.nspname = c.table_schema " +
		"JOIN pg_catalog.pg_class cl ON cl.relname = c.table_name AND cl.relnamespace = n.oid " +
		"JOIN pg_catalog.pg_attribute a ON a.attrelid = cl.oid AND a.attname = c.column_name AND NOT a.attisdropped " +
		"LEFT JOIN ( " +
		"  SELECT kcu.table_schema, kcu.table_name, kcu.column_name " +
		"  FROM information_schema.table_constraints tc " +
		"  JOIN information_schema.key_column_usage kcu " +
		"    ON tc.constraint_name = kcu.constraint_name " +
		"   AND tc.table_schema = kcu.table_schema AND tc.table_name = kcu.table_name " +
		"  WHERE tc.constraint_type = 'PRIMARY KEY' " +
		") pk " +
		"ON pk.table_schema = c.table_schema AND pk.table_name = c.table_name AND pk.column_name = c.column_name " +
		"WHERE c.table_schema IN (" + pgPlaceholders(len(schemas)) + ") " +
		"ORDER BY c.table_schema, c.table_name, c.ordinal_position"
	rows, err := p.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("postgres: query information_schema.columns: %w", err)
	}
	defer rows.Close()

	columns := make(map[string][]*ColumnMeta)
	for rows.Next() {
		var schema, table, name, dataType, columnType, nullable, comment, columnKey string
		if err := rows.Scan(&schema, &table, &name, &dataType, &columnType, &nullable, &comment, &columnKey); err != nil {
			return nil, fmt.Errorf("postgres: scan column meta: %w", err)
		}
		key := schema + "." + table
		columns[key] = append(columns[key], &ColumnMeta{
			Name:         name,
			DataType:     dataType,
			ColumnType:   classifyPGDataType(dataType),
			Nullable:     nullable == "YES",
			Comment:      comment,
			IsPrimaryKey: columnKey == "PRI",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate column meta: %w", err)
	}
	return columns, nil
}

// classifyPGDataType 将 PostgreSQL 数据类型字符串归一化为通用 ColumnType 分类。
func classifyPGDataType(raw string) ColumnType {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	base := upper
	if i := strings.Index(base, "("); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "BOOL", "BOOLEAN":
		return ColumnTypeBoolean
	case "SMALLINT", "INT2", "INTEGER", "INT", "INT4", "BIGINT", "INT8",
		"REAL", "FLOAT8", "DOUBLE PRECISION", "FLOAT", "NUMERIC", "DECIMAL",
		"MONEY", "OID", "SMALLSERIAL", "SERIAL", "BIGSERIAL", "SERIAL2", "SERIAL4", "SERIAL8":
		return ColumnTypeNumber
	case "DATE", "TIME", "TIMESTAMP", "TIMESTAMPTZ", "TIMETZ", "INTERVAL":
		return ColumnTypeTime
	case "CHAR", "CHARACTER", "VARCHAR", "CHARACTER VARYING", "BPCHAR", "TEXT",
		"NAME", "UUID", "JSON", "JSONB", "BYTEA", "INET", "CIDR", "MACADDR",
		"XML", "BIT", "VARBIT", "ARRAY", "ENUM", "HSTORE", "TSVECTOR", "TSQUERY":
		return ColumnTypeString
	default:
		// PG 时间类型带时区限定词（如 "timestamp without time zone"），按前缀归类。
		if strings.HasPrefix(base, "TIMESTAMP") || strings.HasPrefix(base, "TIME ") {
			return ColumnTypeTime
		}
		if strings.HasPrefix(base, "CHARACTER") || strings.HasPrefix(base, "CHAR ") {
			return ColumnTypeString
		}
		return ColumnTypeUnknown
	}
}

// pgIdent 将 schema/table/column 渲染为 PostgreSQL 标识符（双引号包裹），
// 用于采样等动态 SQL 的标识符安全引用。
func pgIdent(schema, table, column string) string {
	q := func(s string) string { return `"` + s + `"` }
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
func (p *Postgres) Query(ctx context.Context, sqlStr string) (*QueryResult, error) {
	if p == nil || p.queryDB == nil {
		return nil, fmt.Errorf("postgres: query database is not initialized")
	}
	if err := ValidateSQL(sqlStr); err != nil {
		return nil, err
	}
	return execQuery(ctx, p.queryDB, sqlStr, p.maxRows, p.timeout, classifyPGDataType)
}

// VerifyReadOnly 探测当前查询账号是否只读：超级用户或持有表/列级写权限即返回错误。
func (p *Postgres) VerifyReadOnly(ctx context.Context) error {
	if err := verifyReadOnlyViaQuery(ctx, p.queryDB,
		"SELECT rolsuper FROM pg_roles WHERE rolname = current_user",
		[]string{"TRUE"}); err != nil {
		return err
	}
	if err := verifyReadOnlyViaQuery(ctx, p.queryDB,
		"SELECT EXISTS (SELECT 1 FROM information_schema.role_table_grants "+
			"WHERE grantee = current_user AND privilege_type IN ('INSERT','UPDATE','DELETE','TRUNCATE','REFERENCES','TRIGGER'))",
		[]string{"TRUE"}); err != nil {
		return err
	}
	return verifyReadOnlyViaQuery(ctx, p.queryDB,
		"SELECT EXISTS (SELECT 1 FROM information_schema.role_column_grants "+
			"WHERE grantee = current_user AND privilege_type IN ('INSERT','UPDATE','REFERENCES'))",
		[]string{"TRUE"})
}

// SampleCategoryValues 实现对疑似分类的字符串列做 SELECT DISTINCT 采样。
func (p *Postgres) SampleCategoryValues(ctx context.Context, tables []*TableMeta, maxValues int) error {
	return sampleCategoryValues(ctx, p.queryDB, tables, maxValues, p.timeout, p.maxConcurrency, limitSampleQuery(pgIdent))
}

// Schema 返回主 schema 名，用于元数据缓存文件命名与白名单裸表名回填。
func (p *Postgres) Schema() string {
	if p == nil {
		return ""
	}
	return p.schema
}

// Close 关闭查询与元数据两个连接池，返回第一个遇到的关闭错误。
func (p *Postgres) Close() error {
	if p == nil {
		return nil
	}
	var firstErr error
	if p.queryDB != nil {
		if err := p.queryDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if p.metaDB != nil {
		if err := p.metaDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}