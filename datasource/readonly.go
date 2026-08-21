// Package datasource 中的 read-only 权限探测公共辅助：
// 生产环境初始化数据源时，按各方言查询授权信息，并判定账号是否具备写/编辑权限。
package datasource

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// verifyTimeout 初始化阶段只读探测的统一超时（探活 + 授权查询）。
const verifyTimeout = 10 * time.Second

// detectWritePrivileges 在 raw（忽略大小写）中按词边界匹配 words，返回命中的写权限词。
// 纯逻辑函数：便于脱离真实数据库单元测试。无命中返回 nil。
func detectWritePrivileges(raw string, words []string) []string {
	if len(words) == 0 {
		return nil
	}
	return writePrivilegeRE(words).FindAllString(strings.ToUpper(raw), -1)
}

// writePrivilegeRE 基于 words 构造忽略大小写、按词边界匹配的正则。
// 每个词先 QuoteMeta 转义再转大写，与转大写后的输入配合实现大小写不敏感匹配。
func writePrivilegeRE(words []string) *regexp.Regexp {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(strings.ToUpper(w))
	}
	return regexp.MustCompile(`\b(?:` + strings.Join(quoted, "|") + `)\b`)
}

// verifyReadOnlyViaQuery 探活连接后执行授权查询，把结果全部拼接为一个字符串，
// 按 words 检测写权限：命中即返回错误。未命中返回 nil。
func verifyReadOnlyViaQuery(ctx context.Context, db *sql.DB, query string, words []string) error {
	if db == nil {
		return errors.New("readonly verify: database handle is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("readonly verify: ping database: %w", err)
	}

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("readonly verify: query privileges: %w", err)
	}
	defer rows.Close()

	var b strings.Builder
	for rows.Next() {
		cols, err := rows.Columns()
		if err != nil {
			return fmt.Errorf("readonly verify: read columns: %w", err)
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("readonly verify: scan privileges: %w", err)
		}
		for _, v := range vals {
			b.WriteString(fmt.Sprint(v))
			b.WriteByte(' ')
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("readonly verify: iterate privileges: %w", err)
	}

	raw := b.String()
	if hits := detectWritePrivileges(raw, words); len(hits) > 0 {
		seen := make(map[string]bool, len(hits))
		uniq := make([]string, 0, len(hits))
		for _, h := range hits {
			if !seen[h] {
				seen[h] = true
				uniq = append(uniq, h)
			}
		}
		return fmt.Errorf("readonly verify: write permission detected: %s", strings.Join(uniq, ", "))
	}
	return nil
}