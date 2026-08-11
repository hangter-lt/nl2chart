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

// ExecuteNode 负责执行 nl2sql 生成的 SQL，并把查询结果回填到 State.Result。
type ExecuteNode struct {
	exec datasource.Executor
}

// NewExecute 创建执行节点；exec 必须非 nil。
func NewExecute(exec datasource.Executor) (*ExecuteNode, error) {
	if exec == nil {
		return nil, errors.New("execute: executor is nil")
	}
	return &ExecuteNode{exec: exec}, nil
}

// Invoke 执行 SQL：执行前再次校验 SQL 合法性，查询结果写入 st.Result。
func (n *ExecuteNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.SQL) == "" {
		return nil, errors.New("execute: sql is empty")
	}

	// 执行前二次校验，防止非查询类 SQL（如 DDL/DML）被下发到数据源。
	if err := datasource.ValidateSQL(st.SQL); err != nil {
		logSQL("execute", "validate_rejected", slog.LevelWarn,
			slog.String("sql", st.SQL),
			slog.String("error", err.Error()),
		)
		return nil, fmt.Errorf("execute: validate sql: %w", err)
	}

	start := time.Now()

	result, err := n.exec.Query(ctx, st.SQL)
	if err != nil {
		logSQL("execute", "error", slog.LevelError,
			slog.String("sql", st.SQL),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("error", err.Error()),
		)
		return nil, fmt.Errorf("execute: query: %w", err)
	}

	logSQL("execute", "done", slog.LevelInfo,
		slog.String("sql", st.SQL),
		slog.Int64("duration_ms", time.Since(start).Milliseconds()),
		slog.Int("rows", len(result.Rows)),
		slog.Int64("total_count", result.TotalCount),
		slog.Bool("truncated", result.Truncated),
		slog.String("data", resultJSON(result)),
	)

	st.Result = result
	return st, nil
}
