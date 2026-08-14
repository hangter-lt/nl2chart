package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"nl2chart/datasource"
)

// fakeMultiExecutor 按顺序返回不同结果，并记录执行过的 SQL；err 非 nil 时返回错误。
type fakeMultiExecutor struct {
	results []*datasource.QueryResult
	err     error
	calls   int
	sqls    []string
}

func (f *fakeMultiExecutor) Query(_ context.Context, sql string) (*datasource.QueryResult, error) {
	f.sqls = append(f.sqls, sql)
	if f.err != nil {
		return nil, f.err
	}
	if f.calls >= len(f.results) {
		return nil, errors.New("fakeMultiExecutor: no more results")
	}
	res := f.results[f.calls]
	f.calls++
	return res, nil
}

// TestNewFetchDataNil 验证 executor 为 nil 时创建失败。
func TestNewFetchDataNil(t *testing.T) {
	if _, err := NewFetchData(nil); err == nil {
		t.Error("NewFetchData(nil) should fail, got nil error")
	}
}

// TestFetchDataNodeSuccess 验证多 SQL 结果正确聚合到 ScriptInputData。
func TestFetchDataNodeSuccess(t *testing.T) {
	exec := &fakeMultiExecutor{
		results: []*datasource.QueryResult{
			{
				Columns: []string{"region", "amount"},
				Types:   []datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
				Rows: [][]any{
					{"华东", float64(128000)},
					{"华北", float64(96000)},
				},
				TotalCount: 2,
			},
			{
				Columns: []string{"category"},
				Types:   []datasource.ColumnType{datasource.ColumnTypeString},
				Rows: [][]any{
					{"电子产品"},
				},
				TotalCount: 1,
			},
		},
	}
	n, err := NewFetchData(testRegistry("demo", exec))
	if err != nil {
		t.Fatalf("NewFetchData: %v", err)
	}

	st, err := n.Invoke(context.Background(), &State{
		NL:            "统计各品类销量并聚类",
		ScriptQueries: []ScriptQuery{sq("demo", "SELECT region, amount FROM sales"), sq("demo", "SELECT category FROM categories")},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if len(st.ScriptInputData) == 0 {
		t.Fatal("ScriptInputData should not be empty")
	}

	var payload struct {
		Queries []struct {
			Name    string    `json:"name"`
			Columns []string  `json:"columns"`
			Rows    [][]any   `json:"rows"`
			Types   []string  `json:"types"`
		} `json:"queries"`
	}
	if err := json.Unmarshal(st.ScriptInputData, &payload); err != nil {
		t.Fatalf("unmarshal ScriptInputData: %v", err)
	}
	if len(payload.Queries) != 2 {
		t.Fatalf("queries count = %d, want 2", len(payload.Queries))
	}

	q0 := payload.Queries[0]
	if q0.Name != "q0" {
		t.Errorf("q0.Name = %q, want q0", q0.Name)
	}
	if !stringsEqual(q0.Columns, []string{"region", "amount"}) {
		t.Errorf("q0.Columns = %v", q0.Columns)
	}
	if !stringsEqual(q0.Types, []string{"string", "number"}) {
		t.Errorf("q0.Types = %v", q0.Types)
	}
	if len(q0.Rows) != 2 {
		t.Errorf("q0.Rows length = %d, want 2", len(q0.Rows))
	}

	q1 := payload.Queries[1]
	if q1.Name != "q1" {
		t.Errorf("q1.Name = %q, want q1", q1.Name)
	}
	if !stringsEqual(q1.Columns, []string{"category"}) {
		t.Errorf("q1.Columns = %v", q1.Columns)
	}
	if len(exec.sqls) != 2 {
		t.Errorf("executed SQLs = %v", exec.sqls)
	}
}

// TestFetchDataNodeRejectsNonSelect 验证非 SELECT SQL 在校验阶段被拒绝，不调用执行器。
func TestFetchDataNodeRejectsNonSelect(t *testing.T) {
	exec := &fakeMultiExecutor{
		results: []*datasource.QueryResult{sampleResult()},
	}
	n, err := NewFetchData(testRegistry("demo", exec))
	if err != nil {
		t.Fatalf("NewFetchData: %v", err)
	}

	_, err = n.Invoke(context.Background(), &State{
		NL:            "恶意请求",
		ScriptQueries: []ScriptQuery{sq("demo", "DELETE FROM orders")},
	})
	if err == nil {
		t.Fatal("Invoke should reject non-SELECT SQL, got nil error")
	}
	if len(exec.sqls) != 0 {
		t.Errorf("executor should not be called for rejected SQL, got %v", exec.sqls)
	}
	if !strings.Contains(err.Error(), "index 0") {
		t.Errorf("error should contain query index, got %v", err)
	}
}

// TestFetchDataNodeExecutorError 验证执行器错误被透传并携带 query 索引。
func TestFetchDataNodeExecutorError(t *testing.T) {
	wantErr := errors.New("connection refused")
	exec := &fakeMultiExecutor{err: wantErr}
	n, err := NewFetchData(testRegistry("demo", exec))
	if err != nil {
		t.Fatalf("NewFetchData: %v", err)
	}

	_, err = n.Invoke(context.Background(), &State{
		NL:            "查询失败",
		ScriptQueries: []ScriptQuery{sq("demo", "SELECT 1"), sq("demo", "SELECT 2")},
	})
	if err == nil {
		t.Fatal("Invoke should fail on executor error, got nil error")
	}
	if !strings.Contains(err.Error(), "index 0") {
		t.Errorf("error should contain query index, got %v", err)
	}
	if !strings.Contains(err.Error(), wantErr.Error()) {
		t.Errorf("error should contain original error, got %v", err)
	}
}

// TestFetchDataNodeEmptyQueries 验证空 ScriptQueries 返回错误。
func TestFetchDataNodeEmptyQueries(t *testing.T) {
	n, err := NewFetchData(testRegistry("demo", &fakeMultiExecutor{}))
	if err != nil {
		t.Fatalf("NewFetchData: %v", err)
	}

	if _, err := n.Invoke(context.Background(), &State{NL: "无 SQL"}); err == nil {
		t.Error("Invoke with empty ScriptQueries should fail, got nil error")
	}
	if _, err := n.Invoke(context.Background(), nil); err == nil {
		t.Error("Invoke with nil state should fail, got nil error")
	}
}

func stringsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
