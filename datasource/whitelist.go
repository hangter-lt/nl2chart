package datasource

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// TableRef 表示 SQL 中引用的一个表（schema 为空表示未限定）。
type TableRef struct {
	Schema string
	Name   string
}

// Whitelist 数据表白名单匹配器，由 include_tables 条目解析构造。
// 条目格式（大小写敏感，匹配前剥离标识符引号）：
//   - schema.table — 精确匹配
//   - schema.*     — 匹配该 schema 下所有表
//   - *            — 匹配所有表
//   - 裸 table     — 匹配任意 schema 下同名的表
type Whitelist struct {
	entries []wlEntry
}

// wlEntry 白名单中的单条匹配规则。
type wlEntry struct {
	schema string // "*" 表示任意 schema
	table  string // "*" 表示该 schema 下所有表
	bare   bool   // 裸表名，匹配任意 schema 下同名表
}

// NewWhitelist 从 include_tables 条目构造白名单；非法条目返回错误。
func NewWhitelist(entries []string) (*Whitelist, error) {
	w := &Whitelist{}
	for _, raw := range entries {
		entry, err := parseWhitelistEntry(raw)
		if err != nil {
			return nil, err
		}
		w.entries = append(w.entries, entry)
	}
	return w, nil
}

// parseWhitelistEntry 解析单条白名单条目，剥离标识符引号（` 与 "）。
func parseWhitelistEntry(raw string) (wlEntry, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return wlEntry{}, errors.New("whitelist entry is empty")
	}
	parts := strings.Split(raw, ".")
	if len(parts) > 2 {
		return wlEntry{}, fmt.Errorf("invalid whitelist entry %q (expected schema.table, schema.*, * or table)", raw)
	}
	for i := range parts {
		parts[i] = stripIdentQuotes(parts[i])
		if parts[i] == "" {
			return wlEntry{}, fmt.Errorf("invalid whitelist entry %q (expected schema.table, schema.*, * or table)", raw)
		}
	}
	if len(parts) == 1 {
		if parts[0] == "*" {
			return wlEntry{schema: "*", table: "*"}, nil
		}
		return wlEntry{table: parts[0], bare: true}, nil
	}
	return wlEntry{schema: parts[0], table: parts[1]}, nil
}

// stripIdentQuotes 剥离标识符首尾引号（` 或 "）。
func stripIdentQuotes(s string) string {
	if len(s) >= 2 {
		if (s[0] == '`' && s[len(s)-1] == '`') || (s[0] == '"' && s[len(s)-1] == '"') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// Empty 报告白名单是否为空（无任何条目）。
func (w *Whitelist) Empty() bool {
	return w == nil || len(w.entries) == 0
}

// Signature 返回白名单的规范化摘要（条目排序后以竖线连接，nil/空返回空串）。
// 用于元数据缓存失效判断：白名单变化时摘要必然变化，触发缓存重建。
func (w *Whitelist) Signature() string {
	if w.Empty() {
		return ""
	}
	parts := make([]string, 0, len(w.entries))
	for _, e := range w.entries {
		if e.bare {
			parts = append(parts, e.table)
			continue
		}
		parts = append(parts, e.schema+"."+e.table)
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

// Allow 判断 schema/table 是否在白名单内。schema 为空时仅能匹配裸表名条目。
func (w *Whitelist) Allow(schema, table string) bool {
	if w == nil {
		return false
	}
	for _, e := range w.entries {
		switch {
		case e.schema == "*" && e.table == "*":
			return true
		case e.bare:
			if table == e.table {
				return true
			}
		case e.table == "*":
			if schema == e.schema {
				return true
			}
		default:
			if schema == e.schema && table == e.table {
				return true
			}
		}
	}
	return false
}

// ValidateSQLTables 校验 SQL 引用的所有表均通过 allow 谓词。
// 表引用提取覆盖 FROM（单表/逗号多表）、各类 JOIN、子查询嵌套 FROM 与
// schema.table 限定形式；WITH 定义的 CTE 名不参与校验。
func ValidateSQLTables(sql string, allow func(schema, table string) bool) error {
	refs, err := extractTableRefs(sql)
	if err != nil {
		return fmt.Errorf("sql whitelist validation: %w", err)
	}
	for _, ref := range refs {
		if allow(ref.Schema, ref.Name) {
			continue
		}
		if ref.Schema != "" {
			return fmt.Errorf("sql whitelist validation: table %s.%s is not in whitelist", ref.Schema, ref.Name)
		}
		return fmt.Errorf("sql whitelist validation: table %s is not in whitelist", ref.Name)
	}
	return nil
}

// extractTableRefs 从 SQL 中提取 FROM/JOIN 引用的表名（支持 schema.table 限定）。
// 字符串字面量、注释与引号标识符由 tokenizer 预处理：字面量与注释被跳过，
// 引号标识符（` 与 "）保留内容参与提取。
func extractTableRefs(sql string) ([]TableRef, error) {
	toks, err := tokenizeSQL(sql)
	if err != nil {
		return nil, err
	}
	cteNames := collectCTENames(toks)

	var refs []TableRef
	for i := 0; i < len(toks); {
		t := toks[i]
		if t.kind != tokenWord {
			i++
			continue
		}
		switch strings.ToUpper(t.value) {
		case "FROM":
			i++
			for i < len(toks) {
				if toks[i].kind != tokenWord {
					break
				}
				ref, next := parseTableRef(toks, i)
				if ref.Name != "" && !cteNames[ref.Name] {
					refs = append(refs, ref)
				}
				i = skipAliasIfPresent(toks, next)
				if i < len(toks) && toks[i].kind == tokenComma {
					i++
					continue
				}
				break
			}
		case "JOIN", "STRAIGHT_JOIN":
			i++
			if i < len(toks) && toks[i].kind == tokenWord {
				ref, next := parseTableRef(toks, i)
				if ref.Name != "" && !cteNames[ref.Name] {
					refs = append(refs, ref)
				}
				i = skipAliasIfPresent(toks, next)
			}
		default:
			i++
		}
	}
	return refs, nil
}

// parseTableRef 从 pos 解析表名，支持 schema.table 限定形式。
func parseTableRef(toks []sqlToken, pos int) (TableRef, int) {
	if pos >= len(toks) || toks[pos].kind != tokenWord {
		return TableRef{}, pos
	}
	ref := TableRef{Name: toks[pos].value}
	next := pos + 1
	if next+1 < len(toks) && toks[next].kind == tokenDot && toks[next+1].kind == tokenWord {
		ref.Schema = ref.Name
		ref.Name = toks[next+1].value
		next += 2
	}
	return ref, next
}

// skipAliasIfPresent 跳过表别名（AS 别名 或 裸别名），遇到关键字边界则原地返回。
func skipAliasIfPresent(toks []sqlToken, i int) int {
	if i >= len(toks) || toks[i].kind != tokenWord {
		return i
	}
	up := strings.ToUpper(toks[i].value)
	if up == "AS" {
		if i+1 < len(toks) && toks[i+1].kind == tokenWord {
			return i + 2
		}
		return i + 1
	}
	if afterTableKeywords[up] {
		return i
	}
	return i + 1
}

// collectCTENames 收集 WITH 子句中定义的 CTE 名称，用于排除误判。
// 支持 WITH 后的整个 CTE 列表：name [ (cols) ] AS (body) [, ...]。
func collectCTENames(toks []sqlToken) map[string]bool {
	names := make(map[string]bool)
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].kind != tokenWord || !strings.EqualFold(toks[i].value, "WITH") {
			continue
		}
		j := i + 1
		for j < len(toks) {
			if toks[j].kind != tokenWord {
				break
			}
			name := toks[j].value
			k := j + 1
			// 可选的 CTE 列清单 (col1, col2)
			if k < len(toks) && toks[k].kind == tokenLParen {
				k = skipBalanced(toks, k)
			}
			if k >= len(toks) || toks[k].kind != tokenWord || !strings.EqualFold(toks[k].value, "AS") {
				break
			}
			names[name] = true
			// AS 后的子查询体（括号对）
			body := k + 1
			if body < len(toks) && toks[body].kind == tokenLParen {
				body = skipBalanced(toks, body)
			}
			// 逗号分隔的下一个 CTE，否则 CTE 列表结束
			if body < len(toks) && toks[body].kind == tokenComma {
				j = body + 1
				continue
			}
			break
		}
	}
	return names
}

// skipBalanced 从 LPAREN 位置跳过括号对，返回右括号后的位置。
func skipBalanced(toks []sqlToken, pos int) int {
	depth := 0
	for i := pos; i < len(toks); i++ {
		switch toks[i].kind {
		case tokenLParen:
			depth++
		case tokenRParen:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(toks)
}

// afterTableKeywords 表名之后出现的关键字集合：遇到这些词不当作别名跳过。
var afterTableKeywords = map[string]bool{
	"AS": true, "ON": true, "WHERE": true, "GROUP": true, "ORDER": true,
	"HAVING": true, "LIMIT": true, "OFFSET": true, "UNION": true,
	"EXCEPT": true, "INTERSECT": true, "RETURNING": true, "SET": true,
	"VALUES": true, "USING": true, "NATURAL": true, "JOIN": true,
	"STRAIGHT_JOIN": true, "LEFT": true, "RIGHT": true, "INNER": true,
	"OUTER": true, "CROSS": true, "FULL": true,
}

// tokenKind 词法单元类别。
type tokenKind int

const (
	tokenWord tokenKind = iota // 关键字或标识符
	tokenDot
	tokenComma
	tokenLParen
	tokenRParen
)

// sqlToken 预处理后的 SQL 词法单元。
type sqlToken struct {
	kind  tokenKind
	value string
}

// tokenizeSQL 将 SQL 转为词法单元：跳过字符串字面量与注释，保留标识符
// （含 ` 与 " 引号标识符的内容），"." 与 "," 与括号单独成单元。
func tokenizeSQL(raw string) ([]sqlToken, error) {
	var toks []sqlToken
	i, n := 0, len(raw)
	for i < n {
		c := raw[i]
		switch {
		case c == '\'':
			end, err := scanQuoted(raw, i, c)
			if err != nil {
				return nil, err
			}
			i = end
		case c == '`' || c == '"':
			end, err := scanQuoted(raw, i, c)
			if err != nil {
				return nil, err
			}
			val := strings.ReplaceAll(raw[i+1:end-1], string(c)+string(c), string(c))
			toks = append(toks, sqlToken{kind: tokenWord, value: val})
			i = end
		case c == '#' || (c == '-' && i+1 < n && raw[i+1] == '-'):
			for i < n && raw[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && raw[i+1] == '*':
			end := strings.Index(raw[i+2:], "*/")
			if end < 0 {
				return nil, errors.New("sql whitelist validation: unterminated block comment")
			}
			i = i + 2 + end + 2
		case c == '.':
			toks = append(toks, sqlToken{kind: tokenDot})
			i++
		case c == ',':
			toks = append(toks, sqlToken{kind: tokenComma})
			i++
		case c == '(':
			toks = append(toks, sqlToken{kind: tokenLParen})
			i++
		case c == ')':
			toks = append(toks, sqlToken{kind: tokenRParen})
			i++
		case isWordChar(c):
			start := i
			for i < n && isWordChar(raw[i]) {
				i++
			}
			toks = append(toks, sqlToken{kind: tokenWord, value: raw[start:i]})
		default:
			i++
		}
	}
	return toks, nil
}

// isWordChar 判断字符是否属于标识符字符集。
func isWordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}
