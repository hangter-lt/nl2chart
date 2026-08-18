// Package agent 提供将 Eino 组合（compose.Graph/Chain/Workflow）包装为 ChatModel 可直接调用的工具的能力。
package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"nl2chart/pipeline"
)

// Compilable 是可被编译为 Eino Runnable 的组合类型（compose.Graph/Chain/Workflow 均满足）。
type Compilable[I, O any] interface {
	Compile(ctx context.Context, opts ...compose.GraphCompileOption) (compose.Runnable[I, O], error)
}

// InvokableGraphTool 将 Compilable 组合包装为 tool.InvokableTool，
// 使 Eino 图可以作为工具被模型调用，入参 JSON 反序列化为输入类型 I，输出类型 O 序列化为 JSON 字符串。
type InvokableGraphTool[I, O any] struct {
	compilable  Compilable[I, O]
	name        string
	desc        string
	compileOpts []compose.GraphCompileOption
	info        *schema.ToolInfo
}

// NewInvokableGraphTool 创建 InvokableGraphTool：参数 JSON Schema 由输入类型 I 推断。
func NewInvokableGraphTool[I, O any](c Compilable[I, O], name, desc string, opts ...compose.GraphCompileOption) (*InvokableGraphTool[I, O], error) {
	params, err := toolutils.GoStruct2ParamsOneOf[I]()
	if err != nil {
		return nil, fmt.Errorf("graphtool: infer params schema: %w", err)
	}
	return &InvokableGraphTool[I, O]{
		compilable:  c,
		name:        name,
		desc:        desc,
		compileOpts: opts,
		info: &schema.ToolInfo{
			Name:        name,
			Desc:        desc,
			ParamsOneOf: params,
		},
	}, nil
}

// Info 返回工具元信息（名称、描述、参数 Schema），供模型了解何时以及如何使用该工具。
func (g *InvokableGraphTool[I, O]) Info(_ context.Context) (*schema.ToolInfo, error) {
	return g.info, nil
}

// InvokableRun 将模型传入的 JSON 参数反序列化为输入类型 I，编译并执行内部图，
// 最后将输出类型 O 序列化为 JSON 字符串返回给模型。
func (g *InvokableGraphTool[I, O]) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	var input I
	if err := json.Unmarshal([]byte(argumentsInJSON), &input); err != nil {
		return "", fmt.Errorf("graphtool: unmarshal arguments: %w", err)
	}
	r, err := g.compilable.Compile(ctx, g.compileOpts...)
	if err != nil {
		return "", fmt.Errorf("graphtool: compile graph: %w", err)
	}
	out, err := r.Invoke(ctx, input, compose.WithCallbacks(pipeline.NewProgressHandler()))
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("graphtool: marshal output: %w", err)
	}
	return string(b), nil
}
