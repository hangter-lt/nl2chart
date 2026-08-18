package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cloudwego/eino/compose"

	"nl2chart/pipeline"
)

type testInput struct {
	Query string `json:"query"`
}

type testOutput struct {
	Result string `json:"result"`
}

// newTestChain 构建一个由单个 lambda 节点组成的 Chain（满足 Compilable 接口）；
// err 非 nil 时 lambda 直接返回该错误，用于模拟图执行失败。
func newTestChain(err error) *compose.Chain[*testInput, *testOutput] {
	chain := compose.NewChain[*testInput, *testOutput]()
	chain.AppendLambda(compose.InvokableLambda(func(_ context.Context, in *testInput) (*testOutput, error) {
		if err != nil {
			return nil, err
		}
		return &testOutput{Result: "processed:" + in.Query}, nil
	}))
	return chain
}

func TestNewInvokableGraphTool_Info(t *testing.T) {
	const (
		wantName = "test_tool"
		wantDesc = "测试工具：将 query 处理后返回"
	)
	gt, err := NewInvokableGraphTool(newTestChain(nil), wantName, wantDesc)
	if err != nil {
		t.Fatalf("NewInvokableGraphTool() error = %v", err)
	}

	info, err := gt.Info(context.Background())
	if err != nil {
		t.Fatalf("Info() error = %v", err)
	}
	if info.Name != wantName {
		t.Errorf("Info() Name = %q, want %q", info.Name, wantName)
	}
	if info.Desc != wantDesc {
		t.Errorf("Info() Desc = %q, want %q", info.Desc, wantDesc)
	}
	if info.ParamsOneOf == nil {
		t.Error("Info() ParamsOneOf = nil, want non-nil")
	}
}

func TestInvokableGraphTool_InvokableRun_Success(t *testing.T) {
	gt, err := NewInvokableGraphTool(newTestChain(nil), "test_tool", "test desc")
	if err != nil {
		t.Fatalf("NewInvokableGraphTool() error = %v", err)
	}

	out, err := gt.InvokableRun(context.Background(), `{"query":"hello"}`)
	if err != nil {
		t.Fatalf("InvokableRun() error = %v", err)
	}

	var got testOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal output %q error = %v", out, err)
	}
	if got.Result != "processed:hello" {
		t.Errorf("InvokableRun() Result = %q, want %q", got.Result, "processed:hello")
	}
}

func TestInvokableGraphTool_InvokableRun_InvalidJSON(t *testing.T) {
	gt, err := NewInvokableGraphTool(newTestChain(nil), "test_tool", "test desc")
	if err != nil {
		t.Fatalf("NewInvokableGraphTool() error = %v", err)
	}

	if _, err := gt.InvokableRun(context.Background(), `{bad`); err == nil {
		t.Error("InvokableRun() error = nil, want unmarshal error")
	}
}

func TestInvokableGraphTool_InvokableRun_GraphError(t *testing.T) {
	sentinel := errors.New("graph inner failure")
	gt, err := NewInvokableGraphTool(newTestChain(sentinel), "test_tool", "test desc")
	if err != nil {
		t.Fatalf("NewInvokableGraphTool() error = %v", err)
	}

	if _, err := gt.InvokableRun(context.Background(), `{"query":"hello"}`); !errors.Is(err, sentinel) {
		t.Errorf("InvokableRun() error = %v, want sentinel error %v", err, sentinel)
	}
}

func TestInvokableGraphTool_PointerInput(t *testing.T) {
	gt, err := NewInvokableGraphTool[*testInput, *testOutput](newTestChain(nil), "ptr_tool", "test desc")
	if err != nil {
		t.Fatalf("NewInvokableGraphTool() error = %v", err)
	}

	out, err := gt.InvokableRun(context.Background(), `{"query":"world"}`)
	if err != nil {
		t.Fatalf("InvokableRun() error = %v", err)
	}

	var got testOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal output %q error = %v", out, err)
	}
	if got.Result != "processed:world" {
		t.Errorf("InvokableRun() Result = %q, want %q", got.Result, "processed:world")
	}
}

// progressRecorder 记录通过 sink 收到的 pipeline 节点过程事件，用于断言转发。
type progressRecorder struct {
	events []pipeline.ProgressEvent
}

func (s *progressRecorder) Emit(ev pipeline.ProgressEvent) { s.events = append(s.events, ev) }

// TestGraphToolEmitsProgress 验证 InvokableRun 执行图时通过注入的 ProgressSink
// 转发观察节点（nl2sql）的过程事件。
func TestGraphToolEmitsProgress(t *testing.T) {
	g := compose.NewGraph[*testInput, string]()
	if err := g.AddLambdaNode("nl2sql", compose.InvokableLambda(func(_ context.Context, in *testInput) (string, error) {
		return "ok:" + in.Query, nil
	}), compose.WithNodeName("nl2sql")); err != nil {
		t.Fatalf("AddLambdaNode() error = %v", err)
	}
	if err := g.AddEdge(compose.START, "nl2sql"); err != nil {
		t.Fatalf("AddEdge(START, nl2sql) error = %v", err)
	}
	if err := g.AddEdge("nl2sql", compose.END); err != nil {
		t.Fatalf("AddEdge(nl2sql, END) error = %v", err)
	}

	gt, err := NewInvokableGraphTool(g, "test_tool", "test desc")
	if err != nil {
		t.Fatalf("NewInvokableGraphTool() error = %v", err)
	}

	sink := &progressRecorder{}
	ctx := pipeline.WithProgressSink(context.Background(), sink)
	if _, err := gt.InvokableRun(ctx, `{"query":"hello"}`); err != nil {
		t.Fatalf("InvokableRun() error = %v", err)
	}

	found := false
	for _, ev := range sink.events {
		if ev.Node == "nl2sql" && ev.Phase == "start" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("events = %+v, want at least one start event of node nl2sql", sink.events)
	}
}
