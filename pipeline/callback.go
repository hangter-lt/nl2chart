package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/cloudwego/eino/callbacks"

	"nl2chart/pipeline/nodes"
)

// callbackObservedNodes 记录需要被回调日志观察的图节点名，其余节点的
// 启动/结束事件将被直接忽略。
var callbackObservedNodes = map[string]bool{
	"clarify":    true,
	"nl2sql":     true,
	"execute":    true,
	"option_gen": true,
}

// nodeTimingKey 是 context 中存放节点开始时间的键类型，用于统计节点耗时。
type nodeTimingKey struct{}

// NewCallbackLogger 构建一个全局回调处理器，通过 log/slog 记录
// clarify / nl2sql / execute / option_gen 各图节点的中间输出。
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
				"total_count": st.Result.TotalCount,
				"truncated":   st.Result.Truncated,
			}
		}
	case "option_gen":
		if out, ok := output.(*PipelineOutput); ok && out != nil {
			return map[string]any{"kind": string(out.Kind), "option": out.Option}
		}
	}
	return fmt.Sprintf("%T", output)
}
