package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "github.com/microsoft/go-mssqldb"

	"nl2chart/config"
)

// SQLServer 是基于 SQL Server 的数据源实现，同时提供查询执行（Executor）与元数据
// 获取（MetaProvider）能力。SQL Server 使用 database.schema.table 三段命名，此处按
// PostgreSQL 的既有处理方式把 schema（默认 dbo）映射为 TableMeta.Schema，database
// 由 DSN 的 database 参数决定、不进入命名空间。元数据从 sys.tables / sys.columns
// 读取，查询与采样使用方括号包裹的标识符，采样用 TOP 子查询替代 LIMIT。
type SQLServer struct {
	// name 数据源名称（SourceConfig.Name），用于填充 TableMeta.Source。
	name string
	// queryDB 执行只读查询的连接池。
	queryDB *sql.DB
	// metaDB 读取元数据（sys 目录视图）的连接池。
	metaDB *sql.DB
	// schema 主 schema（默认 dbo），用于白名单裸表名回填与缓存命名。
	schema string
	// schemas 限定元数据扫描的 schema 列表；为空时枚举当前库所有非系统 schema。
	schemas []string
	// maxRows 单次查询返回的最大行数。
	maxRows int
	// timeout 单次查询的超时时间。
	timeout time.Duration
	// maxConcurrency 查询最大并发度，用于限制采样等并行操作的并发数。
	maxConcurrency int
}

// NewSQLServer 根据配置创建 SQL Server 数据源实例。
func NewSQLServer(cfg *config.SourceConfig) (*SQLServer, error) {
	if cfg == nil {
		return nil, fmt.Errorf("sqlserver: datasource config is nil")
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("sqlserver: datasource.dsn is empty")
	}

	queryDSN, err := sqlserverDSN(cfg.DSN, resolveConnectTimeout(cfg))
	if err != nil {
		return nil, fmt.Errorf("sqlserver: parse datasource.dsn: %w", err)
	}

	queryDB, err := sql.Open("sqlserver", queryDSN)
	if err != nil {
		return nil, fmt.Errorf("sqlserver: open query database: %w", err)
	}

	metaDSN := queryDSN
	if cfg.MetaDSN != "" && cfg.MetaDSN != cfg.DSN {
		metaDSN, err = sqlserverDSN(cfg.MetaDSN, resolveConnectTimeout(cfg))
		if err != nil {
			queryDB.Close()
			return nil, fmt.Errorf("sqlserver: parse datasource.meta_dsn: %w", err)
		}
	}
	metaDB, err := sql.Open("sqlserver", metaDSN)
	if err != nil {
		queryDB.Close()
		return nil, fmt.Errorf("sqlserver: open meta database: %w", err)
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

	// 主 schema：默认 dbo；显式配置时取第一个。
	schema := "dbo"
	if len(cfg.Schemas) > 0 && cfg.Schemas[0] != "" {
		schema = cfg.Schemas[0]
	}

	return &SQLServer{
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

// sqlserverDSN 将建立连接超时注入到 go-mssqldb 的连接串中。
func sqlserverDSN(dsn string, connectTimeout time.Duration) (string, error) {
	if connectTimeout <= 0 {
		return dsn, nil
	}
	seconds := strconv.Itoa(int(connectTimeout.Seconds()))
	if strings.HasPrefix(strings.ToLower(dsn), "sqlserver://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "", err
		}
		q := u.Query()
		setQueryParamFold(q, "connection timeout", seconds)
		u.RawQuery = q.Encode()
		return u.String(), nil
	}
	if strings.Contains(strings.ToLower(dsn), "connection timeout") {
		return dsn, nil
	}
	trimmed := strings.TrimSpace(dsn)
	if !strings.HasSuffix(trimmed, ";") {
		trimmed += ";"
	}
	return trimmed + "connection timeout=" + seconds, nil
}

// newSQLServerSource 构建 SQL Server 数据源 Source 实例（含白名单包装）。
func newSQLServerSource(cfg *config.SourceConfig) (*Source, error) {
	s, err := NewSQLServer(cfg)
	if err != nil {
		return nil, err
	}
	return buildSource(cfg, s, s, s.schema)
}

// resolveSchemas 确定需要扫描元数据的 schema 列表：配置了 schemas 时直接使用
// （去空白、去空），否则枚举当前库所有非系统 schema。
func (s *SQLServer) resolveSchemas(ctx context.Context) ([]string, error) {
	if len(s.schemas) > 0 {
		result := make([]string, 0, len(s.schemas))
		for _, sc := range s.schemas {
			if sc = strings.TrimSpace(sc); sc != "" {
				result = append(result, sc)
			}
		}
		return result, nil
	}
	rows, err := s.metaDB.QueryContext(ctx,
		"SELECT name FROM sys.schemas WHERE name NOT IN ('sys','INFORMATION_SCHEMA','guest') ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("sqlserver: list schemas: %w", err)
	}
	defer rows.Close()

	var schemas []string
	for rows.Next() {
		var sc string
		if err := rows.Scan(&sc); err != nil {
			return nil, fmt.Errorf("sqlserver: scan schema name: %w", err)
		}
		schemas = append(schemas, sc)
	}
	return schemas, rows.Err()
}

// GetTables 获取指定 schema 下所有表（含列元数据），结果按 schema、表名排序。
func (s *SQLServer) GetTables(ctx context.Context) ([]*TableMeta, error) {
	if s == nil || s.metaDB == nil {
		return nil, fmt.Errorf("sqlserver: meta database is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	schemas, err := s.resolveSchemas(ctx)
	if err != nil {
		return nil, err
	}
	if len(schemas) == 0 {
		return []*TableMeta{}, nil
	}

	tables, err := s.loadTables(ctx, schemas)
	if err != nil {
		return nil, err
	}
	columns, err := s.loadColumns(ctx, schemas)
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

// sqlserverPlaceholders 生成 n 个 SQL Server 原生占位符（@p1,@p2,...）。
// sqlserver 驱动不支持 "?"，参数按位置绑定到 @p1/@p2/...。
func sqlserverPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("@p%d", i+1)
	}
	return strings.Join(parts, ",")
}

// loadTables 从 sys.tables 加载各 schema 的基础表信息（不含列），
// 行数取 sys.partitions 的 SUM(rows) 估算（index_id IN (0,1)），
// 表注释取自扩展属性 MS_Description。
func (s *SQLServer) loadTables(ctx context.Context, schemas []string) ([]*TableMeta, error) {
	query := "SELECT s.name, t.name, " +
		"COALESCE(c.comment, ''), " +
		"COALESCE(ps.rows, 0) " +
		"FROM sys.tables t " +
		"JOIN sys.schemas s ON t.schema_id = s.schema_id " +
		"OUTER APPLY ( " +
		"  SELECT CAST(ep.value AS nvarchar(4000)) AS comment " +
		"  FROM sys.extended_properties ep " +
		"  WHERE ep.class = 1 AND ep.major_id = t.object_id AND ep.minor_id = 0 AND ep.name = 'MS_Description' " +
		") c " +
		"OUTER APPLY ( " +
		"  SELECT SUM(p.rows) AS rows " +
		"  FROM sys.partitions p " +
		"  WHERE p.object_id = t.object_id AND p.index_id IN (0, 1) " +
		") ps " +
		"WHERE s.name IN (" + sqlserverPlaceholders(len(schemas)) + ") " +
		"ORDER BY s.name, t.name"
	rows, err := s.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("sqlserver: query sys.tables: %w", err)
	}
	defer rows.Close()

	var tables []*TableMeta
	for rows.Next() {
		var schema, name, comment string
		var tableRows int64
		if err := rows.Scan(&schema, &name, &comment, &tableRows); err != nil {
			return nil, fmt.Errorf("sqlserver: scan table meta: %w", err)
		}
		tables = append(tables, &TableMeta{
			Source:   s.name,
			Schema:   schema,
			Name:     name,
			Comment:  comment,
			RowCount: tableRows,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlserver: iterate table meta: %w", err)
	}
	return tables, nil
}

// loadColumns 从 sys.columns 加载各 schema 下所有表的列信息，返回以
// "schema.table" 为键的映射，列序保持 column_id 顺序。类型取 TYPE_NAME(system_type_id)，
// 列注释取自 MS_Description，主键通过 sys.indexes(is_primary_key)/sys.index_columns 标记为 PRI。
func (s *SQLServer) loadColumns(ctx context.Context, schemas []string) (map[string][]*ColumnMeta, error) {
	query := "SELECT s.name, t.name, c.name, TYPE_NAME(c.system_type_id), " +
		"COALESCE(cCol.comment, ''), " +
		"c.is_nullable, " +
		"CASE WHEN pk.column_id IS NOT NULL THEN 'PRI' ELSE '' END " +
		"FROM sys.columns c " +
		"JOIN sys.tables t ON c.object_id = t.object_id " +
		"JOIN sys.schemas s ON t.schema_id = s.schema_id " +
		"OUTER APPLY ( " +
		"  SELECT CAST(ep.value AS nvarchar(4000)) AS comment " +
		"  FROM sys.extended_properties ep " +
		"  WHERE ep.class = 1 AND ep.major_id = c.object_id AND ep.minor_id = c.column_id AND ep.name = 'MS_Description' " +
		") cCol " +
		"LEFT JOIN ( " +
		"  SELECT ic.object_id, ic.column_id " +
		"  FROM sys.indexes i " +
		"  JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id " +
		"  WHERE i.is_primary_key = 1 " +
		") pk " +
		"ON pk.object_id = c.object_id AND pk.column_id = c.column_id " +
		"WHERE s.name IN (" + sqlserverPlaceholders(len(schemas)) + ") " +
		"ORDER BY s.name, t.name, c.column_id"
	rows, err := s.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("sqlserver: query sys.columns: %w", err)
	}
	defer rows.Close()

	columns := make(map[string][]*ColumnMeta)
	for rows.Next() {
		var schema, table, name, dataType, comment, columnKey string
		var nullable bool
		if err := rows.Scan(&schema, &table, &name, &dataType, &comment, &nullable, &columnKey); err != nil {
			return nil, fmt.Errorf("sqlserver: scan column meta: %w", err)
		}
		key := schema + "." + table
		columns[key] = append(columns[key], &ColumnMeta{
			Name:         name,
			DataType:     dataType,
			ColumnType:   classifySQLServerDataType(dataType),
			Nullable:     nullable,
			Comment:      comment,
			IsPrimaryKey: columnKey == "PRI",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlserver: iterate column meta: %w", err)
	}
	return columns, nil
}

// classifySQLServerDataType 将 SQL Server 数据类型字符串归一化为通用 ColumnType 分类。
// bit → boolean，数值/时间/字符串按系统类型名分类。
func classifySQLServerDataType(raw string) ColumnType {
	base := strings.ToUpper(strings.TrimSpace(raw))
	if i := strings.Index(base, "("); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	switch base {
	case "BIT":
		return ColumnTypeBoolean
	case "TINYINT", "SMALLINT", "INT", "BIGINT", "DECIMAL", "NUMERIC",
		"FLOAT", "REAL", "MONEY", "SMALLMONEY":
		return ColumnTypeNumber
	case "DATE", "DATETIME", "DATETIME2", "SMALLDATETIME", "DATETIMEOFFSET", "TIME":
		return ColumnTypeTime
	case "CHAR", "VARCHAR", "NCHAR", "NVARCHAR", "TEXT", "NTEXT",
		"UNIQUEIDENTIFIER", "XML", "BINARY", "VARBINARY", "IMAGE",
		"SQL_VARIANT", "HIERARCHYID", "GEOMETRY", "GEOGRAPHY", "JSON":
		return ColumnTypeString
	default:
		return ColumnTypeUnknown
	}
}

// sqlserverIdent 将 schema/table/column 渲染为 SQL Server 标识符（方括号包裹），
// 用于采样等动态 SQL 的标识符安全引用。
func sqlserverIdent(schema, table, column string) string {
	q := func(s string) string { return "[" + s + "]" }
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
func (s *SQLServer) Query(ctx context.Context, sqlStr string) (*QueryResult, error) {
	if s == nil || s.queryDB == nil {
		return nil, fmt.Errorf("sqlserver: query database is not initialized")
	}
	if err := ValidateSQL(sqlStr); err != nil {
		return nil, err
	}
	return execQuery(ctx, s.queryDB, sqlStr, s.maxRows, s.timeout, classifySQLServerDataType)
}

// VerifyReadOnly 探测当前查询账号是否只读：sysadmin 角色或服务器/库级写权限即返回错误。
func (s *SQLServer) VerifyReadOnly(ctx context.Context) error {
	if err := verifyReadOnlyViaQuery(ctx, s.queryDB,
		"SELECT IS_SRVROLEMEMBER('sysadmin')",
		[]string{"1"}); err != nil {
		return err
	}
	if err := verifyReadOnlyViaQuery(ctx, s.queryDB,
		"SELECT permission_name FROM sys.fn_my_permissions(NULL, 'SERVER')",
		[]string{"INSERT", "UPDATE", "DELETE", "ALTER", "CREATE", "CONTROL", "REFERENCES"}); err != nil {
		return err
	}
	return verifyReadOnlyViaQuery(ctx, s.queryDB,
		"SELECT permission_name FROM sys.fn_my_permissions(DB_NAME(), 'DATABASE')",
		[]string{"INSERT", "UPDATE", "DELETE", "ALTER", "CREATE", "CONTROL", "REFERENCES"})
}

// sqlserverSampleQuery 生成 SQL Server 的 DISTINCT 采样 SQL：外层用 TOP 截断，
// 内层先 DISTINCT 去重以保证截断的是去重后的行数。
func sqlserverSampleQuery(schema, table, column string, maxValues int) string {
	col := sqlserverIdent("", "", column)
	tbl := sqlserverIdent(schema, table, "")
	return fmt.Sprintf("SELECT TOP (%d) %s FROM (SELECT DISTINCT %s FROM %s) t",
		maxValues+1, col, col, tbl)
}

// SampleCategoryValues 实现对疑似分类的字符串列做 SELECT DISTINCT 采样。
func (s *SQLServer) SampleCategoryValues(ctx context.Context, tables []*TableMeta, maxValues int) error {
	return sampleCategoryValues(ctx, s.queryDB, tables, maxValues, s.timeout, s.maxConcurrency, sqlserverSampleQuery)
}

// Schema 返回主 schema 名，用于元数据缓存文件命名与白名单裸表名回填。
func (s *SQLServer) Schema() string {
	if s == nil {
		return ""
	}
	return s.schema
}

// Close 关闭查询与元数据两个连接池，返回第一个遇到的关闭错误。
func (s *SQLServer) Close() error {
	if s == nil {
		return nil
	}
	var firstErr error
	if s.queryDB != nil {
		if err := s.queryDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.metaDB != nil {
		if err := s.metaDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}