package nodes

import (
	"context"
	"strings"
	"testing"
)

// TestNewExecuteNil 验证 executor 为 nil 时创建失败
func TestNewExecuteNil(t *testing.T) {
	if _, err := NewExecute(nil); err == nil {
		t.Error("NewExecute(nil) should fail, got nil error")
	}
}

// TestExecuteNodeSuccess 验证正常路径：查询结果写入 State.Result
func TestExecuteNodeSuccess(t *testing.T) {
	exec := &fakeExecutor{result: sampleResult()}
	n, err := NewExecute(testRegistry("demo", exec))
	if err != nil {
		t.Fatalf("NewExecute: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{NL: "查一下", SQL: sq("demo", "SELECT region, amount FROM sales")})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if st.Result == nil {
		t.Fatal("Result should not be nil")
	}
	if st.Result.TotalCount != 2 {
		t.Errorf("TotalCount = %d, want 2", st.Result.TotalCount)
	}
	if len(exec.sqls) != 1 || exec.sqls[0] != "SELECT region, amount FROM sales" {
		t.Errorf("executed SQLs = %v", exec.sqls)
	}
}

// TestExecuteNodeRejectsNonSelect 验证非只读 SQL 被拒绝且不会下发执行
func TestExecuteNodeRejectsNonSelect(t *testing.T) {
	exec := &fakeExecutor{result: sampleResult()}
	n, err := NewExecute(testRegistry("demo", exec))
	if err != nil {
		t.Fatalf("NewExecute: %v", err)
	}

	_, err = n.Invoke(context.Background(), &State{NL: "查一下", SQL: sq("demo", "UPDATE sales SET amount = 0")})
	if err == nil {
		t.Fatal("Invoke should reject non-SELECT SQL, got nil error")
	}
	if len(exec.sqls) != 0 {
		t.Errorf("executor should not be called for rejected SQL, got %v", exec.sqls)
	}
}

// TestExecuteNodeExecutorError 验证执行器错误被包装透传
func TestExecuteNodeExecutorError(t *testing.T) {
	n, err := NewExecute(testRegistry("demo", &fakeExecutor{err: context.DeadlineExceeded}))
	if err != nil {
		t.Fatalf("NewExecute: %v", err)
	}

	_, err = n.Invoke(context.Background(), &State{NL: "查一下", SQL: sq("demo", "SELECT 1")})
	if err == nil {
		t.Fatal("Invoke should fail on executor error, got nil error")
	}
	if !strings.Contains(err.Error(), "execute: query") {
		t.Errorf("error should be wrapped with node context, got %v", err)
	}
}

// TestExecuteNodeInvalidInput 验证空 SQL 与 nil 状态被拒绝
func TestExecuteNodeInvalidInput(t *testing.T) {
	exec := &fakeExecutor{result: sampleResult()}
	n, err := NewExecute(testRegistry("demo", exec))
	if err != nil {
		t.Fatalf("NewExecute: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "查一下"}); err == nil {
		t.Error("Invoke with empty SQL should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
}
