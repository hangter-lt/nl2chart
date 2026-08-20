package nodes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"nl2chart/logging"
	"nl2chart/sandbox"
)

// SandboxExecNode 是沙箱脚本执行节点：把 gen_analysis 生成的 Python 脚本交给
// 注入的 SandboxExecutor 在隔离沙箱中执行，并把归一化后的 QueryResult
// 写入 State.Result，供 option_gen 节点消费（option_gen 不感知数据来源）。
type SandboxExecNode struct {
	exec sandbox.SandboxExecutor
}

// NewSandboxExec 创建沙箱执行节点；exec 必须非 nil。
func NewSandboxExec(exec sandbox.SandboxExecutor) (*SandboxExecNode, error) {
	if exec == nil {
		return nil, errors.New("sandbox_exec: executor is nil")
	}
	return &SandboxExecNode{exec: exec}, nil
}

// Invoke 执行脚本：将 st.Script 与 fetch_data 预取并写入 State.ScriptInputData
// 的输入数据字节一起交给沙箱执行器；数据为空/未就绪时传 nil。返回的
// QueryResult 写入 st.Result；st.Script 为空时返回明确错误。若执行器实现了
// LastScriptPath()（如 DockerSandbox），把宿主留痕脚本文件名（取路径 basename）
// 写入 st.ScriptFile 供审计。
func (n *SandboxExecNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.Script) == "" {
		return nil, errors.New("sandbox_exec: script is empty")
	}

	start := time.Now()
	result, err := n.exec.Execute(ctx, st.Script, st.ScriptInputData)
	if err != nil {
		slog.InfoContext(ctx, "sandbox exec",
			slog.String("category", logging.CategorySession),
			slog.String("node", "sandbox_exec"),
			slog.String("phase", "error"),
			slog.String("error", err.Error()),
		)
		return nil, fmt.Errorf("sandbox_exec: execute script: %w", err)
	}

	slog.InfoContext(ctx, "sandbox exec",
		slog.String("category", logging.CategorySession),
		slog.String("node", "sandbox_exec"),
		slog.Int64("duration_ms", time.Since(start).Milliseconds()),
		slog.Int("rows", len(result.Rows)),
		slog.Int64("total_count", result.TotalCount),
		slog.Bool("truncated", result.Truncated),
	)

	st.Result = result
	// 执行器若暴露宿主留痕脚本路径（DockerSandbox 特有能力），则把文件名
	// （basename）写入 State.ScriptFile，供审计追踪脚本来源。
	if lsp, ok := n.exec.(interface{ LastScriptPath() string }); ok {
		if p := lsp.LastScriptPath(); p != "" {
			st.ScriptFile = filepath.Base(p)
		}
	}
	return st, nil
}
