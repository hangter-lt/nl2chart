package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/cloudwego/eino/callbacks"

	"nl2chart/pipeline/nodes"
)

// callbackObservedNodes 记录需要被回调日志观察的图节点名，其余节点的
// 启动/结束事件将被直接忽略。同时覆盖 sql 分支（nl2sql/execute）与
// python 分支（gen_queries/fetch_data/gen_analysis/sandbox_exec）的
// 全部处理节点，保证脚本分支的过程也能实时下发到前端。
var callbackObservedNodes = map[string]bool{
	"clarify":      true,
	"nl2sql":       true,
	"execute":      true,
	"option_gen":   true,
	"gen_queries":  true,
	"fetch_data":   true,
	"gen_analysis": true,
	"sandbox_exec": true,
}

// nodeTimingKey 是 context 中存放节点开始时间的键类型，用于统计节点耗时。
type nodeTimingKey struct{}

// NewCallbackLogger 构建一个全局回调处理器，通过 log/slog 记录
// 全部处理节点（sql 分支与 python 分支）的中间输出。
// 传入 nil 时使用 slog.Default()。
//
// 通过 compose.WithCallbacks 接入图调用，例如：
//
//	runnable.Invoke(ctx, query, compose.WithCallbacks(pipeline.NewCallbackLogger(nil)))
//
// 该处理器由 CLI 在 debug.enable_callback 为 true 时启用。
func NewCallbackLogger(logger *slog.Logger) callbacks.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
			if !callbackObservedNodes[info.Name] {
				return ctx
			}
			logger.Info("pipeline: node start", "node", info.Name)
			return context.WithValue(ctx, nodeTimingKey{}, time.Now())
		}).
		OnEndFn(func(ctx context.Context, info *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			if !callbackObservedNodes[info.Name] {
				return ctx
			}
			logger.Info("pipeline: node end",
				"node", info.Name,
				"duration_ms", nodeDurationMilliseconds(ctx),
				"output", summarizeNodeOutput(info.Name, output),
			)
			return ctx
		}).
		OnErrorFn(func(ctx context.Context, info *callbacks.RunInfo, err error) context.Context {
			if !callbackObservedNodes[info.Name] {
				return ctx
			}
			logger.Error("pipeline: node error",
				"node", info.Name,
				"duration_ms", nodeDurationMilliseconds(ctx),
				"error", err,
			)
			return ctx
		}).
		Build()
}

// nodeDurationMilliseconds 返回当前节点从开始到现在的耗时（毫秒）；
// 若 context 中没有记录开始时间则返回 0。
func nodeDurationMilliseconds(ctx context.Context) int64 {
	if started, ok := ctx.Value(nodeTimingKey{}).(time.Time); ok {
		return time.Since(started).Milliseconds()
	}
	return 0
}

// summarizeNodeOutput 提取各节点输出中的核心字段，用于日志摘要：
//   - clarify：澄清结论（clear）与澄清问题列表（questions）
//   - nl2sql：生成的 SQL、解释（reason）与重试次数（attempts）
//   - execute：结果列（columns）、行数（total_count）与是否截断（truncated）
//   - option_gen：输出类型（kind）与生成的图表配置（option）
//   - gen_queries：生成的取数 SQL 列表（data_source + sql）与理由
//   - fetch_data：每条预取查询的数据源/列/行数概要
//   - gen_analysis：脚本生成理由与脚本摘要（截断）
//   - sandbox_exec：留痕脚本文件、结果列/行数/截断标记
//
// 无法识别时回退为输出类型的字符串表示。
func summarizeNodeOutput(node string, output callbacks.CallbackOutput) any {
	switch node {
	case "clarify":
		if st, ok := output.(*nodes.State); ok && st != nil {
			return map[string]any{"clear": st.Clear, "questions": st.Questions}
		}
	case "nl2sql":
		if st, ok := output.(*nodes.State); ok && st != nil {
			return map[string]any{"sql": st.SQL, "reason": st.Reason, "attempts": st.SqlAttempts}
		}
	case "execute":
		if st, ok := output.(*nodes.State); ok && st != nil {
			if st.Result == nil {
				return map[string]any{"result": nil}
			}
			return map[string]any{
				"columns":     st.Result.Columns,
				"rows":        previewRows(st.Result.Rows),
				"total_count": st.Result.TotalCount,
				"truncated":   st.Result.Truncated,
			}
		}
	case "option_gen":
		if out, ok := output.(*PipelineOutput); ok && out != nil {
			return map[string]any{"kind": string(out.Kind), "option": out.Option}
		}
	case "gen_queries":
		if st, ok := output.(*nodes.State); ok && st != nil {
			queries := make([]map[string]any, 0, len(st.ScriptQueries))
			for _, q := range st.ScriptQueries {
				queries = append(queries, map[string]any{
					"data_source": q.DataSource,
					"sql":         truncateStr(q.SQL, 200),
				})
			}
			return map[string]any{"reason": truncateStr(st.ScriptReason, 200), "queries": queries}
		}
	case "fetch_data":
		if st, ok := output.(*nodes.State); ok && st != nil {
			return map[string]any{"queries": summarizeFetchedData(st.ScriptInputData)}
		}
	case "gen_analysis":
		if st, ok := output.(*nodes.State); ok && st != nil {
			return map[string]any{
				"reason": truncateStr(st.ScriptReason, 200),
				"script": truncateStr(st.Script, 600),
			}
		}
	case "sandbox_exec":
		if st, ok := output.(*nodes.State); ok && st != nil {
			s := map[string]any{}
			if st.ScriptFile != "" {
				s["script_file"] = st.ScriptFile
			}
			if st.Result != nil {
				s["columns"] = st.Result.Columns
				s["rows"] = previewRows(st.Result.Rows)
				s["total_count"] = st.Result.TotalCount
				s["truncated"] = st.Result.Truncated
			}
			return s
		}
	}
	return fmt.Sprintf("%T", output)
}

// summarizeFetchedData 从 fetch_data 注入沙箱的 JSON 数据中提取每条查询的
// 概要（查询名/数据源/列/行数），避免把全量数据带进 progress 事件与持久化。
func summarizeFetchedData(data []byte) any {
	if len(data) == 0 {
		return "无预取数据"
	}
	var payload struct {
		Queries []struct {
			Name       string   `json:"name"`
			Source     string   `json:"source,omitempty"`
			Columns    []string `json:"columns"`
			TotalCount int64    `json:"total_count,omitempty"`
		} `json:"queries"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Sprintf("解析失败: %v", err)
	}
	out := make([]map[string]any, 0, len(payload.Queries))
	for _, q := range payload.Queries {
		out = append(out, map[string]any{
			"name":        q.Name,
			"source":      q.Source,
			"columns":     q.Columns,
			"total_count": q.TotalCount,
		})
	}
	return out
}

// previewRows 返回结果行的预览（最多 20 行），避免把全量数据带进
// progress 事件与持久化；行数不足或为空时原样返回。
func previewRows(rows [][]any) [][]any {
	if len(rows) == 0 {
		return rows
	}
	limit := 20
	if len(rows) < limit {
		return rows
	}
	return rows[:limit]
}

// truncateStr 截断字符串到最大长度（按 rune 计数，避免截断多字节字符）。
func truncateStr(s string, max int) string {
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// ProgressSink 接收 pipeline 节点过程事件；handler 从调用 context 读取。
type ProgressSink interface {
	Emit(ev ProgressEvent)
}

// ProgressEvent 是一次节点过程事件（start/end/error）。
type ProgressEvent struct {
	Node       string // 节点名，如 "nl2sql"
	Phase      string // "start" / "end" / "error"
	DurationMS int64  // 节点耗时（毫秒）；start 阶段为 0
	Summary    any    // end/error 阶段的中间产物摘要（error 阶段为错误信息字符串）
}

type progressSinkKey struct{}

// WithProgressSink 将 sink 注入 context。
func WithProgressSink(ctx context.Context, sink ProgressSink) context.Context {
	return context.WithValue(ctx, progressSinkKey{}, sink)
}

// ProgressSinkFrom 从 context 读取 sink；无 sink 返回 nil。
func ProgressSinkFrom(ctx context.Context) ProgressSink {
	if s, ok := ctx.Value(progressSinkKey{}).(ProgressSink); ok {
		return s
	}
	return nil
}

// NewProgressHandler 构建一个仅做过程事件转发的回调处理器：从调用 context 读取
// ProgressSink，有 sink 时对观察节点（callbackObservedNodes）发送 start/end/error
// 事件；无 sink 时完全静默（不写日志、不产生事件，保持 CLI 行为不变）。
func NewProgressHandler() callbacks.Handler {
	return callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
			if sink := ProgressSinkFrom(ctx); sink != nil && callbackObservedNodes[info.Name] {
				sink.Emit(ProgressEvent{Node: info.Name, Phase: "start", DurationMS: 0})
				return context.WithValue(ctx, nodeTimingKey{}, time.Now())
			}
			return ctx
		}).
		OnEndFn(func(ctx context.Context, info *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			if sink := ProgressSinkFrom(ctx); sink != nil && callbackObservedNodes[info.Name] {
				sink.Emit(ProgressEvent{Node: info.Name, Phase: "end", DurationMS: nodeDurationMilliseconds(ctx), Summary: summarizeNodeOutput(info.Name, output)})
			}
			return ctx
		}).
		OnErrorFn(func(ctx context.Context, info *callbacks.RunInfo, err error) context.Context {
			if sink := ProgressSinkFrom(ctx); sink != nil && callbackObservedNodes[info.Name] {
				sink.Emit(ProgressEvent{Node: info.Name, Phase: "error", DurationMS: nodeDurationMilliseconds(ctx), Summary: err.Error()})
			}
			return ctx
		}).
		Build()
}
