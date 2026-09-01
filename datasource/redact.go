package datasource

import "strings"

// sensitiveColumnTokens 敏感列名关键词（大小写不敏感），用于结果脱敏。
// 仅匹配列名中的敏感词，裸 "key" 不纳入，避免误伤 product_key 等业务列。
var sensitiveColumnTokens = []string{
	"password", "passwd", "pwd", "token", "secret",
	"api key", "access key", "secret key", "private key",
	"credential", "credentials", "dsn", "connection string",
	"authorization", "auth token", "access token", "refresh token",
}

// RedactSensitive 对查询结果中的敏感列值做掩码（就地修改并返回 r）。
// 只替换值，不改列名，保持渲染结构。r 为 nil 时直接返回 nil。
func RedactSensitive(r *QueryResult) *QueryResult {
	if r == nil {
		return nil
	}
	idxs := sensitiveColumnIndexes(r.Columns)
	if len(idxs) == 0 {
		return r
	}
	for _, i := range idxs {
		for _, row := range r.Rows {
			if i < len(row) {
				row[i] = "***"
			}
		}
	}
	return r
}

// sensitiveColumnIndexes 返回所有命中敏感词的列下标（升序）。
func sensitiveColumnIndexes(columns []string) []int {
	var idxs []int
	for i, name := range columns {
		if isSensitiveColumn(name) {
			idxs = append(idxs, i)
		}
	}
	return idxs
}

// isSensitiveColumn 判断列名是否命中敏感词。列名先归一化：转小写并把
// '_'、'-'、空格统一为空格，两侧补空格后用词边界匹配，避免 "secretary"
// 误命中 "secret"。
func isSensitiveColumn(name string) bool {
	norm := normalizeColumnName(name)
	for _, token := range sensitiveColumnTokens {
		if strings.Contains(norm, " "+token+" ") {
			return true
		}
	}
	return false
}

// normalizeColumnName 归一化列名用于敏感词匹配。
func normalizeColumnName(name string) string {
	lower := strings.ToLower(name)
	var b strings.Builder
	b.WriteByte(' ')
	for _, r := range lower {
		if r == '_' || r == '-' || r == ' ' {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	b.WriteByte(' ')
	return b.String()
}