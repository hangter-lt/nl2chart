package datasource

import "testing"

func TestRedactSensitiveNil(t *testing.T) {
	if got := RedactSensitive(nil); got != nil {
		t.Fatalf("RedactSensitive(nil) = %v, want nil", got)
	}
}

func TestRedactSensitiveMasksOnlySensitiveColumns(t *testing.T) {
	r := &QueryResult{
		Columns: []string{"id", "name", "password", "access_token", "product_key"},
		Rows: [][]any{
			{1, "alice", "p@ss", "tok1", "pk1"},
			{2, "bob", "secret", "tok2", "pk2"},
		},
	}
	RedactSensitive(r)
	wantRows := [][]any{
		{1, "alice", "***", "***", "pk1"},
		{2, "bob", "***", "***", "pk2"},
	}
	for i, row := range r.Rows {
		for j, v := range row {
			if v != wantRows[i][j] {
				t.Fatalf("row %d col %d = %v, want %v", i, j, v, wantRows[i][j])
			}
		}
	}
	if r.Columns[2] != "password" || r.Columns[3] != "access_token" {
		t.Fatalf("column names must be preserved, got %v", r.Columns)
	}
}

func TestIsSensitiveColumn(t *testing.T) {
	sensitive := []string{"password", "PASSWORD", "access_token", "API_KEY", "connection-string", "user_pwd"}
	for _, name := range sensitive {
		if !isSensitiveColumn(name) {
			t.Fatalf("isSensitiveColumn(%q) = false, want true", name)
		}
	}
	notSensitive := []string{"id", "name", "product_key", "secretary", "keyword"}
	for _, name := range notSensitive {
		if isSensitiveColumn(name) {
			t.Fatalf("isSensitiveColumn(%q) = true, want false", name)
		}
	}
}