// Package sandbox 定义在隔离沙箱中执行 Python 数据处理脚本的抽象接口。
package sandbox

import (
	"context"

	"nl2chart/datasource"
)

// SandboxExecutor 在隔离的沙箱中对给定的查询结果执行 Python 数据处理脚本，
// 并将输出归一化回 QueryResult，使下游节点（图表 option 生成）无需感知数据源类型。
//
// 基于 Docker 的实现属于 M6 待办项 B1（Python Docker 沙箱执行），本版本
// 有意未实现；该接口先行定义，以便 M6 执行器接入时无需改动流水线拓扑或
// 数据契约。
type SandboxExecutor interface {
	Execute(ctx context.Context, script string, data *datasource.QueryResult) (*datasource.QueryResult, error)
}
