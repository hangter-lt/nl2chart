package nodes

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"nl2chart/datasource"
)

// TestResultJSON 验证查询结果被完整序列化为 JSON
func TestResultJSON(t *testing.T) {
	r := &datasource.QueryResult{
		Columns:    []string{"region", "total_sales"},
		Rows:       [][]any{{"华东", float64(488608.70)}},
		Types:      []datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
		TotalCount: 1,
		Truncated:  true,
	}
	got := resultJSON(r)
	var out datasource.QueryResult
	if err := json.Unmarshal([]byte(got), &out); err != nil {
		t.Fatalf("resultJSON output is not valid JSON: %v\n%s", err, got)
	}
	if len(out.Columns) != 2 || out.Rows[0][0] != "华东" || out.TotalCount != 1 {
		t.Errorf("resultJSON lost data: %s", got)
	}
	if !out.Truncated {
		t.Error("resultJSON should preserve truncated flag")
	}
}

// TestMessagesJSON 验证消息列表被完整序列化为 JSON 数组
func TestMessagesJSON(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := messagesJSON(nil); got != "[]" {
			t.Errorf("messagesJSON(nil) = %s, want []", got)
		}
	})

	t.Run("mixed roles", func(t *testing.T) {
		msgs := []*schema.Message{
			schema.SystemMessage("系统提示词"),
			schema.UserMessage("统计各区域销售额"),
			schema.AssistantMessage("请提供时间范围", nil),
		}
		got := messagesJSON(msgs)
		var out []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal([]byte(got), &out); err != nil {
			t.Fatalf("messagesJSON output is not valid JSON: %v\n%s", err, got)
		}
		if len(out) != 3 {
			t.Fatalf("message count = %d, want 3", len(out))
		}
		want := []struct{ role, content string }{
			{string(schema.System), "系统提示词"},
			{string(schema.User), "统计各区域销售额"},
			{string(schema.Assistant), "请提供时间范围"},
		}
		for i, w := range want {
			if out[i].Role != w.role || out[i].Content != w.content {
				t.Errorf("msgs[%d] = %q %q, want %q %q", i, out[i].Role, out[i].Content, w.role, w.content)
			}
		}
	})
}

// TestTruncate 验证长文本按字符截断并追加省略号，中文按 rune 正确处理
func TestTruncate(t *testing.T) {
	cases := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{name: "short text", in: "abc", max: 5, want: "abc"},
		{name: "exact length", in: "abcde", max: 5, want: "abcde"},
		{name: "long ascii", in: "abcdef", max: 3, want: "abc…"},
		{name: "chinese by rune", in: "近6个月销售额", max: 4, want: "近6个月…"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := truncate(c.in, c.max); got != c.want {
				t.Errorf("truncate(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
			}
		})
	}
}

// TestMessagesJSONEscapes 验证内容中的引号等特殊字符被 JSON 正确转义
func TestMessagesJSONEscapes(t *testing.T) {
	msgs := []*schema.Message{schema.UserMessage(`包含"引号"和\n换行`)}
	got := messagesJSON(msgs)
	if !strings.Contains(got, `\"引号\"`) {
		t.Errorf("messagesJSON should escape quotes, got: %s", got)
	}
}
