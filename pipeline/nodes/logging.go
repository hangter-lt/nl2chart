package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/cloudwego/eino/schema"

	"nl2chart/datasource"
	"nl2chart/logging"
)

// logLLM 记录一次与 LLM 的交互日志（写入 llm 类别文件）。
// attrs 追加在公共字段之后，公共字段包含类别、节点与阶段。
// ctx 携带会话 ID 时日志自动附带 conversation_id。
func logLLM(ctx context.Context, node, phase string, attrs ...any) {
	base := []any{
		slog.String("category", logging.CategoryLLM),
		slog.String("node", node),
		slog.String("phase", phase),
	}
	slog.Log(ctx, slog.LevelInfo, "llm interaction", append(base, attrs...)...)
}

// logSQL 记录一次 SQL 相关日志（写入 sql 类别文件），阶段包括校验、执行与结果。
// ctx 携带会话 ID 时日志自动附带 conversation_id。
func logSQL(ctx context.Context, node, phase string, level slog.Level, attrs ...any) {
	base := []any{
		slog.String("category", logging.CategorySQL),
		slog.String("node", node),
		slog.String("phase", phase),
	}
	slog.Log(ctx, level, "sql", append(base, attrs...)...)
}

// messagesJSON 把待发送的消息列表序列化为 JSON 数组（role + content），
// 供日志完整记录一次与 LLM 交互的输入内容，便于排查问题。
func messagesJSON(msgs []*schema.Message) string {
	type item struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	out := make([]item, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, item{Role: string(m.Role), Content: m.Content})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return fmt.Sprintf("(failed to marshal messages: %v)", err)
	}
	return string(b)
}

// resultJSON 把一次 SQL 查询的结果序列化为 JSON（列名、行数据、列类型、
// 总行数与截断标记），供 sql 类日志完整记录执行得到的数据。
func resultJSON(r *datasource.QueryResult) string {
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Sprintf("(failed to marshal query result: %v)", err)
	}
	return string(b)
}

// truncate 把长文本截断到 maxLen 字符，超出部分以 … 结尾。
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "…"
}
