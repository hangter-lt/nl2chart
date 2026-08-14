package datasource

import (
	"context"
	"fmt"
)

// WhitelistExecutor 包装 Executor 并施加白名单执行期校验：
// 查询执行前先通过 ValidateSQLTables 提取 SQL 中的表引用，
// 任一引用不在白名单内即拒绝执行（双保险的第二道防线）。
type WhitelistExecutor struct {
	// inner 被包装的底层执行器。
	inner Executor
	// whitelist 白名单匹配器。
	whitelist *Whitelist
	// defaultSchema 裸表名引用回填的默认 schema（数据源默认库）。
	defaultSchema string
}

// Query 校验 SQL 表引用后转发到底层执行器。
func (w *WhitelistExecutor) Query(ctx context.Context, sql string) (*QueryResult, error) {
	if w == nil || w.inner == nil {
		return nil, fmt.Errorf("sql whitelist executor: inner executor is nil")
	}
	// 先做只读 SQL 校验（拦截危险语句/多语句），再执行白名单表引用校验。
	if err := ValidateSQL(sql); err != nil {
		return nil, err
	}
	if err := ValidateSQLTables(sql, w.allow); err != nil {
		return nil, err
	}
	return w.inner.Query(ctx, sql)
}

// allow 构造白名单匹配谓词：裸表名引用回填默认 schema 后匹配，
// 使精确条目（如 public.orders）也能命中未限定写法（FROM orders）。
func (w *WhitelistExecutor) allow(schema, table string) bool {
	if schema == "" {
		schema = w.defaultSchema
	}
	return w.whitelist.Allow(schema, table)
}
