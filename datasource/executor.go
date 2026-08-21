package datasource

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"nl2chart/config"
)

var (
	// dangerousWords 包含禁止出现在只读查询中的关键字（写操作、管理类语句等）。
	dangerousWords = []string{
		"ALTER", "CALL", "CREATE", "DELETE", "DO", "DROP", "DUMPFILE",
		"EXEC", "EXECUTE", "FLUSH", "GRANT", "HANDLER", "INSERT", "INSTALL",
		"KILL", "LOAD", "LOCK", "OUTFILE", "PROCEDURE", "PURGE", "RENAME",
		"REPLACE", "RESET", "REVOKE", "SET", "SHUTDOWN", "TRUNCATE",
		"UNINSTALL", "UNLOCK", "UPDATE",
	}
	// leadingAllowed 允许作为语句首个关键字的集合（仅限只读语句）。
	leadingAllowed = map[string]bool{
		"SELECT": true,
		"WITH":   true,
		"SHOW":   true,
	}
	// dangerousRe 按词边界匹配危险关键字的正则（忽略大小写）。
	dangerousRe = regexp.MustCompile(`(?i)\b(?:` + strings.Join(dangerousWords, "|") + `)\b`)
	// leadingWordRe 匹配语句开头的首个英文单词。
	leadingWordRe = regexp.MustCompile(`^[A-Za-z_]+`)
)

// resolveQueryTimeout 返回数据源的单次查询超时，未配置时回退默认值。
func resolveQueryTimeout(cfg *config.SourceConfig) time.Duration {
	if t := time.Duration(cfg.QueryTimeout); t > 0 {
		return t
	}
	return config.DefaultQueryTimeout
}

// resolveConnectTimeout 返回建立连接的超时，未配置时回退默认值。
func resolveConnectTimeout(cfg *config.SourceConfig) time.Duration {
	if t := time.Duration(cfg.ConnectTimeout); t > 0 {
		return t
	}
	return config.DefaultConnectTimeout
}

// resolveReadTimeout 返回网络读写兜底超时，未配置时取查询超时加缓冲。
func resolveReadTimeout(cfg *config.SourceConfig) time.Duration {
	if t := time.Duration(cfg.ReadTimeout); t > 0 {
		return t
	}
	return resolveQueryTimeout(cfg) + config.DefaultReadTimeoutBuffer
}

// ValidateSQL 校验 SQL 是否为合法的只读查询：仅允许以 SELECT/WITH/SHOW 开头，
// 不允许包含危险关键字，也不允许多条语句。
func ValidateSQL(raw string) error {
	// 先剥离字符串字面量、注释与反引号标识符，防止危险关键字藏在字面量中绕过校验。
	stmt, err := sanitizeSQL(raw)
	if err != nil {
		return err
	}

	// 剥离后若仍残留分号，说明存在多条语句，予以拒绝。
	if strings.Contains(stmt, ";") {
		return errors.New("sql validation: multiple statements are not allowed")
	}

	first := strings.ToUpper(leadingWordRe.FindString(stmt))
	if !leadingAllowed[first] {
		return fmt.Errorf("sql validation: statement must start with SELECT, WITH or SHOW, got %q", first)
	}

	if m := dangerousRe.FindString(stmt); m != "" {
		return fmt.Errorf("sql validation: forbidden keyword %q", strings.ToUpper(m))
	}

	return nil
}

// sanitizeSQL 预处理 SQL：去除首尾空白与末尾分号，并将引号内容、反引号标识符
// 与注释整体替换为中性占位符，避免危险关键字藏在字面量中被误报或绕过校验。
func sanitizeSQL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("sql validation: query is empty")
	}

	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		switch {
		// 单引号/双引号字符串：整体跳过，统一替换为 ''。
		case c == '\'' || c == '"':
			end, err := scanQuoted(raw, i, c)
			if err != nil {
				return "", err
			}
			b.WriteString("''")
			i = end
		// 反引号标识符同理整体跳过，替换为 ``。
		case c == '`':
			end, err := scanQuoted(raw, i, c)
			if err != nil {
				return "", err
			}
			b.WriteString("``")
			i = end
		// 行注释（# 或 --）：跳过直至行尾。
		case c == '#' || (c == '-' && i+1 < len(raw) && raw[i+1] == '-'):
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
		// 块注释（/* ... */）：跳过直至注释结束。
		case c == '/' && i+1 < len(raw) && raw[i+1] == '*':
			end := strings.Index(raw[i+2:], "*/")
			if end < 0 {
				return "", errors.New("sql validation: unterminated block comment")
			}
			i = i + 2 + end + 2
		default:
			b.WriteByte(c)
			i++
		}
	}

	// 去除尾部残留的分号与空白。
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(b.String()), ";")), nil
}

// scanQuoted 从 start 处扫描一个由 quote 包裹的引号字面量并返回其结束位置，
// 支持反斜杠转义与引号自转义（如 ”、"")。
func scanQuoted(raw string, start int, quote byte) (int, error) {
	i := start + 1
	for i < len(raw) {
		switch raw[i] {
		case '\\':
			i += 2
		case quote:
			if i+1 < len(raw) && raw[i+1] == quote {
				i += 2
				continue
			}
			return i + 1, nil
		default:
			i++
		}
	}
	return 0, fmt.Errorf("sql validation: unterminated %q literal", string(quote))
}

// execQuery 执行查询并组装 QueryResult：读取列信息、逐行扫描并归一化值类型，
// 超出 maxRows 的部分截断，并通过 Truncated 标记结果是否被截断。
// classify 由方言提供，将驱动报告的原生类型归一化为 ColumnType。
func execQuery(ctx context.Context, db *sql.DB, query string, maxRows int, timeout time.Duration, classify func(raw string) ColumnType) (*QueryResult, error) {
	if db == nil {
		return nil, errors.New("sql executor: database handle is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if maxRows <= 0 {
		maxRows = config.DefaultMaxRows
	}
	if timeout <= 0 {
		timeout = config.DefaultQueryTimeout
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("sql executor: execute query: %w", err)
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("sql executor: read columns: %w", err)
	}

	colTypes, err := rows.ColumnTypes()
	if err != nil {
		return nil, fmt.Errorf("sql executor: read column types: %w", err)
	}

	types := make([]ColumnType, len(columns))
	for i, ct := range colTypes {
		types[i] = runtimeColumnType(ct, classify)
	}

	// 多取一行用于判断结果是否超限被截断。
	limit := maxRows + 1
	results := make([][]any, 0, maxRows)
	values := make([]any, len(columns))
	targets := make([]any, len(columns))
	for i := range values {
		targets[i] = &values[i]
	}

	count := 0
	for count < limit && rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("sql executor: scan row: %w", err)
		}
		row := make([]any, len(columns))
		for i, v := range values {
			row[i] = normalizeValue(v)
		}
		results = append(results, row)
		count++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sql executor: iterate rows: %w", err)
	}

	truncated := false
	if count > maxRows {
		results = results[:maxRows]
		count = maxRows
		truncated = true
	}

	return &QueryResult{
		Columns:    columns,
		Rows:       results,
		Types:      types,
		TotalCount: int64(count),
		Truncated:  truncated,
	}, nil
}

// runtimeColumnType 根据驱动报告的原生类型推导列的分类。对不含精度信息的
// TINYINT/BIT，补充其长度以便区分布尔（长度 1）与数值。
// classify 由方言提供（如 MySQL 的 classifyDataType）。
func runtimeColumnType(ct *sql.ColumnType, classify func(raw string) ColumnType) ColumnType {
	raw := strings.ToUpper(ct.DatabaseTypeName())
	if (raw == "TINYINT" || raw == "BIT") && !strings.Contains(raw, "(") {
		if length, ok := ct.Length(); ok {
			raw = fmt.Sprintf("%s(%d)", raw, length)
		}
	}
	return classify(raw)
}

// normalizeValue 将扫描得到的原始值归一化为稳定的 Go 类型：字节切片转字符串、
// 32 位整型提升为 int64，便于 JSON 序列化与后续处理。
func normalizeValue(v any) any {
	switch val := v.(type) {
	case []byte:
		return string(val)
	case int:
		return int64(val)
	case int32:
		return int64(val)
	case float32:
		return float64(val)
	default:
		return val
	}
}
