package nodes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"nl2chart/datasource"
)

// ExecuteNode 负责执行 nl2sql 生成的 SQL，并按声明的 data_source 路由到
// 对应数据源执行，把查询结果回填到 State.Result。
type ExecuteNode struct {
	registry *datasource.Registry
}

// NewExecute 创建执行节点；registry 必须非 nil。
func NewExecute(registry *datasource.Registry) (*ExecuteNode, error) {
	if registry == nil {
		return nil, errors.New("execute: registry is nil")
	}
	return &ExecuteNode{registry: registry}, nil
}

// Invoke 执行 SQL：先校验 data_source 与 SQL 合法性，再按声明源路由执行，
// 查询结果写入 st.Result。
func (n *ExecuteNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.SQL.SQL) == "" {
		return nil, errors.New("execute: sql is empty")
	}
	if st.SQL.DataSource == "" {
		return nil, errors.New("execute: data_source 缺失，请声明目标数据源")
	}
	source := n.registry.Get(st.SQL.DataSource)
	if source == nil {
		return nil, fmt.Errorf("execute: datasource not found: %s", st.SQL.DataSource)
	}

	// 执行前二次校验，防止非查询类 SQL（如 DDL/DML）被下发到数据源。
	if err := datasource.ValidateSQL(st.SQL.SQL); err != nil {
		logSQL(ctx, "execute", "validate_rejected", slog.LevelWarn,
			slog.String("data_source", st.SQL.DataSource),
			slog.String("sql", st.SQL.SQL),
			slog.String("error", err.Error()),
		)
		return nil, fmt.Errorf("execute: validate sql: %w", err)
	}

	start := time.Now()

	result, err := source.Exec.Query(ctx, st.SQL.SQL)
	if err != nil {
		logSQL(ctx, "execute", "error", slog.LevelError,
			slog.String("data_source", st.SQL.DataSource),
			slog.String("sql", st.SQL.SQL),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("error", err.Error()),
		)
		return nil, fmt.Errorf("execute: query: %w", err)
	}

	logSQL(ctx, "execute", "done", slog.LevelInfo,
		slog.String("data_source", st.SQL.DataSource),
		slog.String("sql", st.SQL.SQL),
		slog.Int64("duration_ms", time.Since(start).Milliseconds()),
		slog.Int("rows", len(result.Rows)),
		slog.Int64("total_count", result.TotalCount),
		slog.Bool("truncated", result.Truncated),
		slog.String("data", resultJSON(result)),
	)

	st.Result = result
	return st, nil
}
