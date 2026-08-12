package nodes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"nl2chart/datasource"
)

// mockSandboxExecutor 是 sandbox_exec 单测用的沙箱执行器：记录执行的脚本并
// 返回固定结果；last 非空时模拟实现了 LastScriptPath 的 DockerSandbox。
type mockSandboxExecutor struct {
	result *datasource.QueryResult
	err    error
	script string
	data   []byte
	last   string
}

func (m *mockSandboxExecutor) Execute(_ context.Context, script string, data []byte) (*datasource.QueryResult, error) {
	m.script = script
	m.data = data
	return m.result, m.err
}

func (m *mockSandboxExecutor) LastScriptPath() string { return m.last }

// TestSandboxExecInvokeWritesResult 验证正常执行：结果写入 st.Result，且执行器
// 实现 LastScriptPath 时把宿主脚本文件名（basename）回填 st.ScriptFile 供审计。
func TestSandboxExecInvokeWritesResult(t *testing.T) {
	exec := &mockSandboxExecutor{
		result: &datasource.QueryResult{
			Columns:    []string{"cluster", "count"},
			Types:      []datasource.ColumnType{datasource.ColumnTypeNumber, datasource.ColumnTypeNumber},
			Rows:       [][]any{{int64(0), int64(100)}},
			TotalCount: 1,
		},
		last: `C:\tmp\script_1750000000_a1b2c3d4.py`,
	}
	node, err := NewSandboxExec(exec)
	if err != nil {
		t.Fatalf("NewSandboxExec: %v", err)
	}
	script := "import json\nprint(json.dumps({\"columns\": [\"a\"], \"rows\": [[1]]}))"
	st := &State{Script: script}
	if _, err := node.Invoke(context.Background(), st); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Result == nil || st.Result.TotalCount != 1 {
		t.Fatalf("expected result written to state, got %+v", st.Result)
	}
	if exec.script != script {
		t.Fatalf("executor should receive the generated script, got %q", exec.script)
	}
	if st.ScriptFile != "script_1750000000_a1b2c3d4.py" {
		t.Fatalf("expected script basename in state, got %q", st.ScriptFile)
	}
}

// TestSandboxExecInvokeForwardsInputData 验证 State.ScriptInputData 被原样
// 转发给沙箱执行器（包括 nil/空）。
func TestSandboxExecInvokeForwardsInputData(t *testing.T) {
	exec := &mockSandboxExecutor{result: sampleResult()}
	node, err := NewSandboxExec(exec)
	if err != nil {
		t.Fatalf("NewSandboxExec: %v", err)
	}
	inputData := []byte(`{"queries":[{"name":"q0","columns":["a"],"rows":[[1]],"types":["number"]}]}`)
	st := &State{Script: "print(1)", ScriptInputData: inputData}
	if _, err := node.Invoke(context.Background(), st); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if string(exec.data) != string(inputData) {
		t.Fatalf("executor should receive ScriptInputData, want %q, got %q", inputData, exec.data)
	}
}

// TestSandboxExecInvokeWithoutScriptFile 验证执行器未实现 LastScriptPath 时
// st.ScriptFile 保持为空，不影响结果写入。
func TestSandboxExecInvokeWithoutScriptFile(t *testing.T) {
	exec := &mockSandboxExecutor{result: sampleResult()}
	node, err := NewSandboxExec(exec)
	if err != nil {
		t.Fatalf("NewSandboxExec: %v", err)
	}
	st := &State{Script: "print(1)"}
	if _, err := node.Invoke(context.Background(), st); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Result == nil {
		t.Fatal("expected result written to state")
	}
	if st.ScriptFile != "" {
		t.Fatalf("expected empty script file, got %q", st.ScriptFile)
	}
}

// TestSandboxExecInvokeEmptyScript 验证空脚本返回明确错误。
func TestSandboxExecInvokeEmptyScript(t *testing.T) {
	node, err := NewSandboxExec(&mockSandboxExecutor{})
	if err != nil {
		t.Fatalf("NewSandboxExec: %v", err)
	}
	if _, err := node.Invoke(context.Background(), &State{}); err == nil || !strings.Contains(err.Error(), "script is empty") {
		t.Fatalf("expected empty script error, got %v", err)
	}
}

// TestSandboxExecInvokeExecutorError 验证执行器错误被包装返回。
func TestSandboxExecInvokeExecutorError(t *testing.T) {
	node, err := NewSandboxExec(&mockSandboxExecutor{err: errors.New("sandbox boom")})
	if err != nil {
		t.Fatalf("NewSandboxExec: %v", err)
	}
	st := &State{Script: "print(1)"}
	if _, err := node.Invoke(context.Background(), st); err == nil || !strings.Contains(err.Error(), "sandbox boom") {
		t.Fatalf("expected wrapped executor error, got %v", err)
	}
}

// TestSandboxExecNewNilExecutor 验证 nil 执行器在构造时报错。
func TestSandboxExecNewNilExecutor(t *testing.T) {
	if _, err := NewSandboxExec(nil); err == nil {
		t.Fatal("expected error for nil executor")
	}
}
