package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "github.com/sijms/go-ora/v2"

	"nl2chart/config"
)

// Oracle 是基于 Oracle 的数据源实现，同时提供查询执行（Executor）与元数据
// 获取（MetaProvider）能力。Oracle 中的 schema 即 owner（用户）：元数据从
// ALL_TABLES / ALL_TAB_COLUMNS 读取，查询与采样使用双引号包裹的标识符，
// 采样用 ROWNUM 子查询替代 LIMIT。
type Oracle struct {
	// name 数据源名称（SourceConfig.Name），用于填充 TableMeta.Source。
	name string
	// queryDB 执行只读查询的连接池。
	queryDB *sql.DB
	// metaDB 读取元数据（ALL_* 数据字典）的连接池。
	metaDB *sql.DB
	// schema 主 schema（当前登录用户名大写），用于白名单裸表名回填与缓存命名。
	schema string
	// schemas 限定元数据扫描的 schema 列表；为空时扫描当前用户。
	schemas []string
	// maxRows 单次查询返回的最大行数。
	maxRows int
	// timeout 单次查询的超时时间。
	timeout time.Duration
	// maxConcurrency 查询最大并发度，用于限制采样等并行操作的并发数。
	maxConcurrency int
}

// NewOracle 根据配置创建 Oracle 数据源实例。
func NewOracle(cfg *config.SourceConfig) (*Oracle, error) {
	if cfg == nil {
		return nil, fmt.Errorf("oracle: datasource config is nil")
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("oracle: datasource.dsn is empty")
	}

	queryDSN, err := oracleDSN(cfg.DSN, resolveConnectTimeout(cfg))
	if err != nil {
		return nil, fmt.Errorf("oracle: parse datasource.dsn: %w", err)
	}

	queryDB, err := sql.Open("oracle", queryDSN)
	if err != nil {
		return nil, fmt.Errorf("oracle: open query database: %w", err)
	}

	metaDSN := queryDSN
	if cfg.MetaDSN != "" && cfg.MetaDSN != cfg.DSN {
		metaDSN, err = oracleDSN(cfg.MetaDSN, resolveConnectTimeout(cfg))
		if err != nil {
			queryDB.Close()
			return nil, fmt.Errorf("oracle: parse datasource.meta_dsn: %w", err)
		}
	}
	metaDB, err := sql.Open("oracle", metaDSN)
	if err != nil {
		queryDB.Close()
		return nil, fmt.Errorf("oracle: open meta database: %w", err)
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

	// 主 schema：Oracle 的 schema 即 owner（用户名）。从 DSN 取用户名并大写，
	// 未解析到时留空，由 resolveSchemas 回退到 SELECT USER FROM DUAL。
	schema := ""
	if strings.HasPrefix(cfg.DSN, "oracle://") {
		if u, perr := url.Parse(cfg.DSN); perr == nil && u.User != nil {
			schema = strings.ToUpper(u.User.Username())
		}
	}

	return &Oracle{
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

// oracleDSN 将建立连接超时注入到 go-ora 的 URL 连接串中。
func oracleDSN(dsn string, connectTimeout time.Duration) (string, error) {
	if connectTimeout <= 0 {
		return dsn, nil
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	q := u.Query()
	setQueryParamFold(q, "CONNECT TIMEOUT", strconv.Itoa(int(connectTimeout.Seconds())))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// newOracleSource 构建 Oracle 数据源 Source 实例（含白名单包装）。
func newOracleSource(cfg *config.SourceConfig) (*Source, error) {
	o, err := NewOracle(cfg)
	if err != nil {
		return nil, err
	}
	return buildSource(cfg, o, o, o.schema)
}

// resolveSchemas 确定需要扫描元数据的 schema 列表：配置了 schemas 时直接使用
// （统一大写、去空），否则取主 schema，再不行回退到当前登录用户（SELECT USER）。
func (o *Oracle) resolveSchemas(ctx context.Context) ([]string, error) {
	if len(o.schemas) > 0 {
		result := make([]string, 0, len(o.schemas))
		for _, s := range o.schemas {
			if s = strings.ToUpper(strings.TrimSpace(s)); s != "" {
				result = append(result, s)
			}
		}
		return result, nil
	}
	if o.schema != "" {
		return []string{o.schema}, nil
	}
	var user string
	if err := o.metaDB.QueryRowContext(ctx, "SELECT USER FROM DUAL").Scan(&user); err != nil {
		return nil, fmt.Errorf("oracle: get current user: %w", err)
	}
	user = strings.ToUpper(strings.TrimSpace(user))
	o.schema = user
	return []string{user}, nil
}

// GetTables 获取指定 schema 下所有表（含列元数据），结果按 schema、表名排序。
func (o *Oracle) GetTables(ctx context.Context) ([]*TableMeta, error) {
	if o == nil || o.metaDB == nil {
		return nil, fmt.Errorf("oracle: meta database is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	schemas, err := o.resolveSchemas(ctx)
	if err != nil {
		return nil, err
	}
	if len(schemas) == 0 {
		return []*TableMeta{}, nil
	}

	tables, err := o.loadTables(ctx, schemas)
	if err != nil {
		return nil, err
	}
	columns, err := o.loadColumns(ctx, schemas)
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

// oraclePlaceholders 生成 n 个 Oracle 原生占位符（:1,:2,...）。
// Oracle 不支持 "?"，参数按位置绑定（:1, :2, ...）。
func oraclePlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf(":%d", i+1)
	}
	return strings.Join(parts, ",")
}

// loadTables 从 ALL_TABLES 加载各 schema 的基础表信息（不含列），
// 行数取 NUM_ROWS（NUMBER 类型，用 any 扫描后经 toRowCount 归一），
// 表注释取自 ALL_TAB_COMMENTS。
func (o *Oracle) loadTables(ctx context.Context, schemas []string) ([]*TableMeta, error) {
	query := "SELECT t.OWNER, t.TABLE_NAME, COALESCE(c.COMMENTS, ''), COALESCE(t.NUM_ROWS, 0) " +
		"FROM ALL_TABLES t " +
		"LEFT JOIN ALL_TAB_COMMENTS c " +
		"ON c.OWNER = t.OWNER AND c.TABLE_NAME = t.TABLE_NAME AND c.TABLE_TYPE = 'TABLE' " +
		"WHERE t.OWNER IN (" + oraclePlaceholders(len(schemas)) + ") " +
		"ORDER BY t.OWNER, t.TABLE_NAME"
	rows, err := o.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("oracle: query ALL_TABLES: %w", err)
	}
	defer rows.Close()

	var tables []*TableMeta
	for rows.Next() {
		var schema, name, comment string
		var numRows any
		if err := rows.Scan(&schema, &name, &comment, &numRows); err != nil {
			return nil, fmt.Errorf("oracle: scan table meta: %w", err)
		}
		tables = append(tables, &TableMeta{
			Source:   o.name,
			Schema:   schema,
			Name:     name,
			Comment:  comment,
			RowCount: toRowCount(numRows),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("oracle: iterate table meta: %w", err)
	}
	return tables, nil
}

// loadColumns 从 ALL_TAB_COLUMNS 加载各 schema 下所有表的列信息，返回以
// "schema.table" 为键的映射，列序保持 COLUMN_ID 顺序。列注释取自 ALL_COL_COMMENTS，
// 主键通过 ALL_CONSTRAINTS(P)/ALL_CONS_COLUMNS 关联标记为 PRI。
func (o *Oracle) loadColumns(ctx context.Context, schemas []string) (map[string][]*ColumnMeta, error) {
	query := "SELECT c.OWNER, c.TABLE_NAME, c.COLUMN_NAME, c.DATA_TYPE, " +
		"COALESCE(cc.COMMENTS, ''), c.NULLABLE, " +
		"CASE WHEN pk.CONSTRAINT_NAME IS NOT NULL THEN 'PRI' ELSE '' END " +
		"FROM ALL_TAB_COLUMNS c " +
		"LEFT JOIN ALL_COL_COMMENTS cc " +
		"ON cc.OWNER = c.OWNER AND cc.TABLE_NAME = c.TABLE_NAME AND cc.COLUMN_NAME = c.COLUMN_NAME " +
		"LEFT JOIN ( " +
		"  SELECT cons.OWNER, cols.TABLE_NAME, cols.COLUMN_NAME, cons.CONSTRAINT_NAME " +
		"  FROM ALL_CONSTRAINTS cons " +
		"  JOIN ALL_CONS_COLUMNS cols " +
		"    ON cols.OWNER = cons.OWNER AND cols.CONSTRAINT_NAME = cons.CONSTRAINT_NAME " +
		"  WHERE cons.CONSTRAINT_TYPE = 'P' " +
		") pk " +
		"ON pk.OWNER = c.OWNER AND pk.TABLE_NAME = c.TABLE_NAME AND pk.COLUMN_NAME = c.COLUMN_NAME " +
		"WHERE c.OWNER IN (" + oraclePlaceholders(len(schemas)) + ") " +
		"ORDER BY c.OWNER, c.TABLE_NAME, c.COLUMN_ID"
	rows, err := o.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("oracle: query ALL_TAB_COLUMNS: %w", err)
	}
	defer rows.Close()

	columns := make(map[string][]*ColumnMeta)
	for rows.Next() {
		var schema, table, name, dataType, comment, nullable, columnKey string
		if err := rows.Scan(&schema, &table, &name, &dataType, &comment, &nullable, &columnKey); err != nil {
			return nil, fmt.Errorf("oracle: scan column meta: %w", err)
		}
		key := schema + "." + table
		columns[key] = append(columns[key], &ColumnMeta{
			Name:         name,
			DataType:     dataType,
			ColumnType:   classifyOracleDataType(dataType),
			Nullable:     nullable == "Y",
			Comment:      comment,
			IsPrimaryKey: columnKey == "PRI",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("oracle: iterate column meta: %w", err)
	}
	return columns, nil
}

// classifyOracleDataType 将 Oracle 数据类型字符串归一化为通用 ColumnType 分类。
// Oracle 无原生 BOOLEAN；NUMBER(1) 仍归为 number。时间类型按完整串前缀判断
// （TIMESTAMP(6) WITH TIME ZONE / INTERVAL DAY TO SECOND / DATE）。
func classifyOracleDataType(raw string) ColumnType {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if strings.HasPrefix(upper, "TIMESTAMP") || strings.HasPrefix(upper, "INTERVAL") || upper == "DATE" {
		return ColumnTypeTime
	}
	base := upper
	if i := strings.Index(base, "("); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	switch base {
	case "NUMBER", "BINARY_FLOAT", "BINARY_DOUBLE", "FLOAT", "INTEGER", "INT", "SMALLINT",
		"DECIMAL", "NUMERIC", "DEC", "REAL", "DOUBLE PRECISION", "PLS_INTEGER":
		return ColumnTypeNumber
	case "VARCHAR2", "NVARCHAR2", "VARCHAR", "CHAR", "NCHAR", "CHARACTER", "CHARACTER VARYING",
		"CLOB", "NCLOB", "LONG", "RAW", "LONG RAW", "BLOB", "BFILE", "ROWID", "UROWID",
		"XMLTYPE", "JSON":
		return ColumnTypeString
	default:
		return ColumnTypeUnknown
	}
}

// oracleIdent 将 schema/table/column 渲染为 Oracle 标识符（双引号包裹），
// 用于采样等动态 SQL 的标识符安全引用。
func oracleIdent(schema, table, column string) string {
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

// toRowCount 将 Oracle NUM_ROWS 的扫描值（NUMBER，驱动可能返回 int64/float64/string/[]byte）
// 归一为 int64，无法转换时回 0。
func toRowCount(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
			return n
		}
		return 0
	case []byte:
		if n, err := strconv.ParseInt(strings.TrimSpace(string(n)), 10, 64); err == nil {
			return n
		}
		return 0
	default:
		return 0
	}
}

// Query 执行一条只读 SQL 查询并返回结果，执行前先做只读 SQL 校验。
func (o *Oracle) Query(ctx context.Context, sqlStr string) (*QueryResult, error) {
	if o == nil || o.queryDB == nil {
		return nil, fmt.Errorf("oracle: query database is not initialized")
	}
	if err := ValidateSQL(sqlStr); err != nil {
		return nil, err
	}
	return execQuery(ctx, o.queryDB, sqlStr, o.maxRows, o.timeout, classifyOracleDataType)
}

// VerifyReadOnly 探测当前查询账号是否只读：持有任一 ANY TABLE 写权限或对象级
// 写权限即返回错误（精确匹配，避免误报 CREATE SESSION 等正常登录权限）。
func (o *Oracle) VerifyReadOnly(ctx context.Context) error {
	if err := verifyReadOnlyViaQuery(ctx, o.queryDB,
		"SELECT PRIVILEGE FROM SESSION_PRIVS WHERE PRIVILEGE IN ('INSERT ANY TABLE','UPDATE ANY TABLE','DELETE ANY TABLE','CREATE ANY TABLE','ALTER ANY TABLE','DROP ANY TABLE')",
		[]string{"INSERT ANY TABLE", "UPDATE ANY TABLE", "DELETE ANY TABLE", "CREATE ANY TABLE", "ALTER ANY TABLE", "DROP ANY TABLE"}); err != nil {
		return err
	}
	return verifyReadOnlyViaQuery(ctx, o.queryDB,
		"SELECT PRIVILEGE FROM USER_TAB_PRIVS WHERE PRIVILEGE IN ('INSERT','UPDATE','DELETE','ALTER')",
		[]string{"INSERT", "UPDATE", "DELETE", "ALTER"})
}

// oracleSampleQuery 生成 Oracle 的 DISTINCT 采样 SQL：外层用 ROWNUM 截断，
// 内层先 DISTINCT 去重以保证截断的是去重后的行数。
func oracleSampleQuery(schema, table, column string, maxValues int) string {
	return fmt.Sprintf("SELECT %s FROM (SELECT DISTINCT %s FROM %s) WHERE ROWNUM <= %d",
		oracleIdent("", "", column), oracleIdent("", "", column), oracleIdent(schema, table, ""), maxValues+1)
}

// SampleCategoryValues 实现对疑似分类的字符串列做 SELECT DISTINCT 采样。
func (o *Oracle) SampleCategoryValues(ctx context.Context, tables []*TableMeta, maxValues int) error {
	return sampleCategoryValues(ctx, o.queryDB, tables, maxValues, o.timeout, o.maxConcurrency, oracleSampleQuery)
}

// Schema 返回主 schema 名，用于元数据缓存文件命名与白名单裸表名回填。
func (o *Oracle) Schema() string {
	if o == nil {
		return ""
	}
	return o.schema
}

// Close 关闭查询与元数据两个连接池，返回第一个遇到的关闭错误。
func (o *Oracle) Close() error {
	if o == nil {
		return nil
	}
	var firstErr error
	if o.queryDB != nil {
		if err := o.queryDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if o.metaDB != nil {
		if err := o.metaDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
