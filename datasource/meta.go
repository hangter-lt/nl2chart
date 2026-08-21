package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// GetTables 获取数据源下所有表（含列元数据）的列表，结果按库名、表名排序。
func (m *MySQL) GetTables(ctx context.Context) ([]*TableMeta, error) {
	if m == nil || m.metaDB == nil {
		return nil, fmt.Errorf("mysql: meta database is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	// 先解析需要扫描的库列表，再分别加载表与列信息。
	schemas, err := m.resolveSchemas(ctx)
	if err != nil {
		return nil, err
	}
	if len(schemas) == 0 {
		return []*TableMeta{}, nil
	}

	tables, err := m.loadTables(ctx, schemas)
	if err != nil {
		return nil, err
	}
	columns, err := m.loadColumns(ctx, schemas)
	if err != nil {
		return nil, err
	}

	// 以 "库.表" 为键将列元数据挂载到对应的表上。
	index := make(map[string]*TableMeta, len(tables))
	for _, t := range tables {
		index[t.Schema+"."+t.Name] = t
	}
	for key, cols := range columns {
		if t, ok := index[key]; ok {
			t.Columns = cols
		}
	}

	// 按库名、表名排序，保证输出顺序稳定。
	sortTables(tables)
	return tables, nil
}

// sortTables 按 schema、表名排序表元数据，保证输出顺序稳定。
func sortTables(tables []*TableMeta) {
	sort.Slice(tables, func(i, j int) bool {
		if tables[i].Schema != tables[j].Schema {
			return tables[i].Schema < tables[j].Schema
		}
		return tables[i].Name < tables[j].Name
	})
}

// resolveSchemas 确定需要扫描元数据的库列表：配置了默认库时只扫描该库，
// 否则枚举所有非系统库。
func (m *MySQL) resolveSchemas(ctx context.Context) ([]string, error) {
	if m.schema != "" {
		return []string{m.schema}, nil
	}
	// 排除 MySQL 内置系统库，避免返回无用元数据。
	rows, err := m.metaDB.QueryContext(ctx,
		"SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME NOT IN ('mysql','information_schema','performance_schema','sys') ORDER BY SCHEMA_NAME")
	if err != nil {
		return nil, fmt.Errorf("mysql: list schemas: %w", err)
	}
	defer rows.Close()

	var schemas []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("mysql: scan schema name: %w", err)
		}
		schemas = append(schemas, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("mysql: iterate schemas: %w", err)
	}
	return schemas, nil
}

// loadTables 从 information_schema.TABLES 加载各库的基础表信息（不含列）。
func (m *MySQL) loadTables(ctx context.Context, schemas []string) ([]*TableMeta, error) {
	query := "SELECT TABLE_SCHEMA, TABLE_NAME, TABLE_COMMENT, TABLE_ROWS FROM information_schema.TABLES WHERE TABLE_TYPE = 'BASE TABLE' AND TABLE_SCHEMA IN (" + inPlaceholders(len(schemas)) + ") ORDER BY TABLE_SCHEMA, TABLE_NAME"
	rows, err := m.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("mysql: query information_schema.TABLES: %w", err)
	}
	defer rows.Close()

	var tables []*TableMeta
	for rows.Next() {
		var schema, name, comment string
		var tableRows sql.NullInt64
		if err := rows.Scan(&schema, &name, &comment, &tableRows); err != nil {
			return nil, fmt.Errorf("mysql: scan table meta: %w", err)
		}
		tables = append(tables, &TableMeta{
			Source:   m.name,
			Schema:   schema,
			Name:     name,
			Comment:  comment,
			RowCount: tableRows.Int64,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("mysql: iterate table meta: %w", err)
	}
	return tables, nil
}

// loadColumns 从 information_schema.COLUMNS 按库加载所有表的列信息，
// 返回以 "库.表" 为键的列元数据映射，列序保持表内 ORDINAL_POSITION 顺序。
func (m *MySQL) loadColumns(ctx context.Context, schemas []string) (map[string][]*ColumnMeta, error) {
	query := "SELECT TABLE_SCHEMA, TABLE_NAME, COLUMN_NAME, DATA_TYPE, COLUMN_TYPE, IS_NULLABLE, COLUMN_COMMENT, COLUMN_KEY FROM information_schema.COLUMNS WHERE TABLE_SCHEMA IN (" + inPlaceholders(len(schemas)) + ") ORDER BY TABLE_SCHEMA, TABLE_NAME, ORDINAL_POSITION"
	rows, err := m.metaDB.QueryContext(ctx, query, toArgs(schemas)...)
	if err != nil {
		return nil, fmt.Errorf("mysql: query information_schema.COLUMNS: %w", err)
	}
	defer rows.Close()

	columns := make(map[string][]*ColumnMeta)
	for rows.Next() {
		var schema, table, name, dataType, columnType, nullable, comment, columnKey string
		if err := rows.Scan(&schema, &table, &name, &dataType, &columnType, &nullable, &comment, &columnKey); err != nil {
			return nil, fmt.Errorf("mysql: scan column meta: %w", err)
		}
		key := schema + "." + table
		columns[key] = append(columns[key], &ColumnMeta{
			Name:         name,
			DataType:     dataType,
			ColumnType:   classifyDataType(columnType),
			Nullable:     nullable == "YES",
			Comment:      comment,
			EnumValues:   parseEnumValues(columnType),
			IsPrimaryKey: columnKey == "PRI",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("mysql: iterate column meta: %w", err)
	}
	return columns, nil
}

// classifyDataType 将 MySQL 原始类型字符串归一化为通用 ColumnType 分类。
// 其中 BIT(1)/TINYINT(1) 等单比特列被归为布尔类型。
func classifyDataType(raw string) ColumnType {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	base := upper
	// 去掉类型后面的长度/精度括号，例如 varchar(255) -> VARCHAR。
	if i := strings.Index(base, "("); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "BOOL", "BOOLEAN":
		return ColumnTypeBoolean
	case "BIT":
		if strings.HasPrefix(upper, "BIT(1)") {
			return ColumnTypeBoolean
		}
		return ColumnTypeNumber
	case "TINYINT":
		if strings.HasPrefix(upper, "TINYINT(1)") {
			return ColumnTypeBoolean
		}
		return ColumnTypeNumber
	case "SMALLINT", "MEDIUMINT", "INT", "INTEGER", "BIGINT", "FLOAT",
		"DOUBLE", "REAL", "DECIMAL", "NUMERIC", "YEAR":
		return ColumnTypeNumber
	case "DATE", "DATETIME", "TIMESTAMP", "TIME":
		return ColumnTypeTime
	case "CHAR", "VARCHAR", "TINYTEXT", "TEXT", "MEDIUMTEXT", "LONGTEXT",
		"ENUM", "SET", "JSON", "BINARY", "VARBINARY", "TINYBLOB", "BLOB",
		"MEDIUMBLOB", "LONGBLOB", "GEOMETRY", "POINT", "LINESTRING",
		"POLYGON", "MULTIPOINT", "MULTILINESTRING", "MULTIPOLYGON",
		"GEOMETRYCOLLECTION", "UUID":
		return ColumnTypeString
	default:
		return ColumnTypeUnknown
	}
}

// inPlaceholders 生成 n 个以逗号分隔的 SQL 占位符（如 "?,?,?"），用于构造 IN 子句。
func inPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// toArgs 将字符串切片转换为与占位符一一对应的参数切片。
func toArgs(values []string) []any {
	args := make([]any, len(values))
	for i, v := range values {
		args[i] = v
	}
	return args
}

// enumTypeRe 匹配 ENUM/SET 类型的 COLUMN_TYPE 字符串，如 enum('a','b') 或 set('x','y')。
var enumTypeRe = regexp.MustCompile(`(?i)^(enum|set)\((.*)\)$`)

// parseEnumValues 从 COLUMN_TYPE 字符串中解析 ENUM/SET 的定义值。
// 输入如 "enum('active','inactive')"，返回 ["active","inactive"]。
// 非 ENUM/SET 类型返回 nil。最多返回 50 个值以防止超大枚举膨胀 prompt。
func parseEnumValues(columnType string) []string {
	if columnType == "" {
		return nil
	}
	matches := enumTypeRe.FindStringSubmatch(columnType)
	if matches == nil {
		return nil
	}
	inner := matches[2]
	if inner == "" {
		return nil
	}
	// 各枚举值以单引号包裹、以逗号分隔，按 "','" 分割可保留值内逗号。
	rawParts := strings.Split(inner, "','")
	var values []string
	for _, p := range rawParts {
		v := strings.Trim(p, "'")
		if v == "" {
			continue
		}
		values = append(values, v)
		if len(values) >= 50 {
			break
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

// categoryColumnNameKeywords 是候选分类列的列名关键词（小写匹配）。
var categoryColumnNameKeywords = []string{
	"status", "type", "level", "state", "category", "kind", "grade", "rank", "channel", "source", "gender",
}

// categoryColumnCommentKeywords 是候选分类列的列注释关键词（中文匹配）。
var categoryColumnCommentKeywords = []string{
	"状态", "类型", "级别", "分类", "等级", "渠道", "来源", "性别",
}

// isCategoryCandidate 判断一个列是否为分类列采样的候选：
// 字符串类型、无 ENUM/SET 定义值、且列名或注释包含分类关键词。
func isCategoryCandidate(c *ColumnMeta) bool {
	if c == nil {
		return false
	}
	if c.ColumnType != ColumnTypeString {
		return false
	}
	if len(c.EnumValues) > 0 {
		return false
	}
	nameLower := strings.ToLower(c.Name)
	for _, kw := range categoryColumnNameKeywords {
		if strings.Contains(nameLower, kw) {
			return true
		}
	}
	for _, kw := range categoryColumnCommentKeywords {
		if strings.Contains(c.Comment, kw) {
			return true
		}
	}
	return false
}

// SampleCategoryValues 实现 CategorySampler 接口：对疑似分类的字符串列
// 执行 SELECT DISTINCT 采样实际去重值，结果写入 SampleValues 字段。
// 采样失败的单个列只记录警告不中断整体流程。
func (m *MySQL) SampleCategoryValues(ctx context.Context, tables []*TableMeta, maxValues int) error {
	return sampleCategoryValues(ctx, m.queryDB, tables, maxValues, m.timeout, m.maxConcurrency, limitSampleQuery(mysqlIdent))
}

// sampleCategoryValues 对候选列执行 SELECT DISTINCT 采样的共享骨架，
// 各方言提供 buildQuery 将 schema/table/column 与 maxValues 渲染为对应的采样 SQL
// （MySQL/PG/CH 用 LIMIT，Oracle 用 ROWNUM 子查询）。
func sampleCategoryValues(ctx context.Context, db *sql.DB, tables []*TableMeta, maxValues int, timeout time.Duration, maxConcurrency int, buildQuery func(schema, table, column string, maxValues int) string) error {
	if db == nil {
		return nil
	}
	if maxValues <= 0 {
		maxValues = 20
	}

	// 收集所有候选列及其所属表，便于并行采样。
	type candidate struct {
		schema string
		table  string
		column *ColumnMeta
	}
	var candidates []candidate
	for _, t := range tables {
		if t == nil {
			continue
		}
		for _, c := range t.Columns {
			if isCategoryCandidate(c) {
				candidates = append(candidates, candidate{schema: t.Schema, table: t.Name, column: c})
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	// 并发控制：信号量限制同时执行的采样查询数。
	concurrency := maxConcurrency
	if concurrency <= 0 {
		concurrency = 5
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for _, cand := range candidates {
		wg.Add(1)
		go func(cand candidate) {
			defer wg.Done()
			// 获取信号量，限制并发度。
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			query := buildQuery(cand.schema, cand.table, cand.column.Name, maxValues)
			qctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			rows, err := db.QueryContext(qctx, query)
			if err != nil {
				slog.Warn("metacache: sample category values query failed",
					slog.String("schema", cand.schema),
					slog.String("table", cand.table),
					slog.String("column", cand.column.Name),
					slog.Any("err", err))
				return
			}
			defer rows.Close()

			var values []string
			for rows.Next() {
				var ns sql.NullString
				if err := rows.Scan(&ns); err != nil {
					slog.Warn("metacache: sample category values scan failed",
						slog.String("schema", cand.schema),
						slog.String("table", cand.table),
						slog.String("column", cand.column.Name),
						slog.Any("err", err))
					return
				}
				if ns.Valid {
					values = append(values, ns.String)
				}
			}
			if err := rows.Err(); err != nil {
				slog.Warn("metacache: sample category values iterate failed",
					slog.String("schema", cand.schema),
					slog.String("table", cand.table),
					slog.String("column", cand.column.Name),
					slog.Any("err", err))
				return
			}

			// 去重值数超过上限则认为不是低基数分类列，跳过。
			if len(values) <= maxValues {
				cand.column.SampleValues = values
			}
		}(cand)
	}
	wg.Wait()

	// 仅在上下文被取消时返回错误（视为灾难性中断）。
	return ctx.Err()
}

// limitSampleQuery 生成带 LIMIT 的 DISTINCT 采样 SQL（MySQL/PG/CH 通用）。
// quote 将 schema/table/column 渲染为对应方言的标识符。
func limitSampleQuery(quote func(schema, table, column string) string) func(schema, table, column string, maxValues int) string {
	return func(schema, table, column string, maxValues int) string {
		return fmt.Sprintf("SELECT DISTINCT %s FROM %s LIMIT %d",
			quote("", "", column), quote(schema, table, ""), maxValues+1)
	}
}
