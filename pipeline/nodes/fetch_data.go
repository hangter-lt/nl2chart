package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"nl2chart/datasource"
)

// FetchDataNode 负责执行 gen_queries 生成的多条只读 SELECT SQL，按每条查询
// 声明的 data_source 路由到对应数据源执行，将结果聚合为 JSON 后写入
// State.ScriptInputData，供沙箱脚本做纯数据分析。
type FetchDataNode struct {
	registry *datasource.Registry
}

// NewFetchData 创建取数节点；registry 必须非 nil。
func NewFetchData(registry *datasource.Registry) (*FetchDataNode, error) {
	if registry == nil {
		return nil, errors.New("fetch_data: registry is nil")
	}
	return &FetchDataNode{registry: registry}, nil
}

// Invoke 逐条校验并执行 State.ScriptQueries 中的 SQL，按声明源路由执行，
// 将多结果集序列化为 JSON 后写入 State.ScriptInputData。
func (n *FetchDataNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil {
		return nil, errors.New("fetch_data: state is nil")
	}
	if len(st.ScriptQueries) == 0 {
		return nil, errors.New("fetch_data: script_queries is empty")
	}

	queries := make([]queryData, 0, len(st.ScriptQueries))
	for i, q := range st.ScriptQueries {
		if q.DataSource == "" {
			return nil, fmt.Errorf("fetch_data: query at index %d: data_source 缺失，请声明目标数据源", i)
		}
		source := n.registry.Get(q.DataSource)
		if source == nil {
			return nil, fmt.Errorf("fetch_data: datasource not found: %s", q.DataSource)
		}
		if err := datasource.ValidateSQL(q.SQL); err != nil {
			logSQL(ctx, "fetch_data", "validate_rejected", slog.LevelWarn,
				slog.Int("index", i),
				slog.String("data_source", q.DataSource),
				slog.String("sql", q.SQL),
				slog.String("error", err.Error()),
			)
			return nil, fmt.Errorf("fetch_data: validate query at index %d: %w", i, err)
		}

		start := time.Now()
		result, err := source.Exec.Query(ctx, q.SQL)
		if err != nil {
			logSQL(ctx, "fetch_data", "error", slog.LevelError,
				slog.Int("index", i),
				slog.String("data_source", q.DataSource),
				slog.String("sql", q.SQL),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
				slog.String("error", err.Error()),
			)
			return nil, fmt.Errorf("fetch_data: query at index %d: %w", i, err)
		}

		logSQL(ctx, "fetch_data", "done", slog.LevelInfo,
			slog.Int("index", i),
			slog.String("data_source", q.DataSource),
			slog.String("sql", q.SQL),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.Int("rows", len(result.Rows)),
			slog.Int64("total_count", result.TotalCount),
			slog.Bool("truncated", result.Truncated),
		)

		types := make([]string, len(result.Types))
		for j, t := range result.Types {
			types[j] = string(t)
		}
		queries = append(queries, queryData{
			Name:       fmt.Sprintf("q%d", i),
			Source:     q.DataSource,
			Columns:    result.Columns,
			Rows:       result.Rows,
			Types:      types,
			TotalCount: result.TotalCount,
		})
	}

	payload := map[string]any{"queries": queries}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("fetch_data: marshal input data: %w", err)
	}
	st.ScriptInputData = data
	return st, nil
}

// queryData 是注入沙箱的单个查询结果结构。
type queryData struct {
	Name       string   `json:"name"`
	Source     string   `json:"source,omitempty"`
	Columns    []string `json:"columns"`
	Rows       [][]any  `json:"rows"`
	Types      []string `json:"types"`
	TotalCount int64    `json:"total_count,omitempty"`
}
