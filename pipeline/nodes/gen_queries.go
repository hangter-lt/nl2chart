package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/prompt"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/guard"
)

// genQueriesSystemPrompt 是查询生成节点的系统提示，要求 LLM 输出
// {"queries": [{"data_source": string, "sql": string}], "reason": string}
// 形式的 JSON。queries 为在主链路沙箱外执行的 1~N 条只读 SELECT SQL，
// 每条显式声明目标数据源，用于按源路由预取分析所需数据。
const genQueriesSystemPrompt = `你是数据可视化系统的 SQL 专家。请把用户的自然语言请求转换为：
一到多条只读 SELECT SQL（queries），用于在沙箱外预先取回分析所需数据。

【queries 要求】
- queries 必须包含至少一条 SELECT SQL，可为多条；所有 SQL 必须是只读查询，仅用于取数；
- 不允许出现 DELETE、UPDATE、INSERT、DROP、ALTER、CREATE、TRUNCATE 等写入/定义类语句；
- SQL 中严禁出现任何密码、连接串等敏感信息；
- 每条查询必须声明目标数据源：data_source 为已载入数据源名（取自表结构概览中表全名 <源名>.<库名>.<表名> 的第一段），sql 使用该数据源本地方言名（不加源前缀）；
- 这些结果集将注入 Python 沙箱做分析，请为计算列取语义清晰的 AS 别名（如 total_amount、avg_price），便于后续脚本识别。

【输出格式】
输出示例（用户请求："各地区销售额及订单数"）：
{{"queries": [{{"data_source": "sales_pg", "sql": "SELECT region, SUM(amount) AS total_amount, COUNT(*) AS order_count FROM public.sales GROUP BY region ORDER BY total_amount DESC"}}], "reason": "按地区聚合销售额与订单数供后续分析"}}

输出一个 JSON 对象，且必须恰好包含两个字段：
  - queries 字段：对象数组，每个元素含两个字段：
    - "data_source"：字符串，目标数据源名称
    - "sql"：字符串，只读 SELECT SQL
  - reason 字段：字符串，简要说明这些查询如何回答用户请求

` + jsonOnlySuffix

// genQueriesResult 是 gen_queries 节点要求 LLM 返回的结构化输出：生成的
// 只读 SELECT SQL 列表（各条携带目标数据源）及其生成理由。
type genQueriesResult struct {
	Queries []ScriptQuery `json:"queries"`
	Reason  string        `json:"reason"`
}

// GenQueriesNode 是查询生成节点：结合候选表完整结构，把用户请求转换为
// 沙箱外只读 SQL 查询列表。
type GenQueriesNode struct {
	cm        model.BaseChatModel
	cfg       *config.Config
	template  prompt.ChatTemplate
	metaCache datasource.MetaCache
}

// NewGenQueries 创建查询生成节点，并预置系统提示、元数据占位与历史占位
// 的聊天模板。元数据缓存必须可用。
func NewGenQueries(ctx context.Context, cfg *config.Config, metaCache datasource.MetaCache, chatModel ...model.BaseChatModel) (*GenQueriesNode, error) {
	if metaCache == nil {
		return nil, errors.New("gen_queries: meta cache is nil")
	}
	cm, err := resolveChatModel(ctx, cfg, chatModel...)
	if err != nil {
		return nil, fmt.Errorf("gen_queries: create chat model: %w", err)
	}

	template := prompt.FromMessages(schema.FString,
		schema.SystemMessage(genQueriesSystemPrompt+"\n\n可用数据库表结构：\n{schema}"+"\n\n{current_time}"),
		schema.MessagesPlaceholder("history", true),
		schema.UserMessage("用户请求：{question}"),
	)

	return &GenQueriesNode{cm: cm, cfg: cfg, template: template, metaCache: metaCache}, nil
}

// Invoke 把用户请求转换为只读 SQL 查询列表：按候选表（无候选表时全量兜底）
// 加载表结构，渲染模板后调用 LLM，并校验其结构化 JSON 输出（queries）。
// 整个生成过程由 withRetry 包住，校验失败时把错误追加进消息，引导模型重
// 输出；重试仍失败返回错误。
func (n *GenQueriesNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.NL) == "" {
		return nil, errors.New("gen_queries: query.nl is empty")
	}

	// 按候选表决定用于提示的表结构文本：有候选表只加载候选表明细，
	// 无候选表加载全量元数据兜底。
	var schemaText string
	if len(st.CandidateTables) > 0 {
		tables, err := n.metaCache.GetTablesByNames(ctx, st.CandidateTables)
		if err != nil {
			return nil, fmt.Errorf("gen_queries: load candidate tables: %w", err)
		}
		schemaText = formatMetadata(tables)
	} else {
		tables, err := n.metaCache.GetAllTables(ctx)
		if err != nil {
			return nil, fmt.Errorf("gen_queries: load all tables: %w", err)
		}
		schemaText = formatMetadata(tables)
	}

	messages, err := n.template.Format(ctx, map[string]any{
		"schema":       guard.WrapUntrusted("schema", schemaText),
		"history":      buildQAMessages(st.History),
		"question":     guard.WrapUntrusted("user_input", st.NL),
		"current_time": requestCurrentTime(st),
	})
	if err != nil {
		return nil, fmt.Errorf("gen_queries: format template: %w", err)
	}

	// generateOnce 执行一次生成尝试：日志、调用模型、解析与校验结构化输出。
	// retryHint 非空时作为补充消息告知模型上次被拒原因。
	generateOnce := func(ctx context.Context, baseMessages []*schema.Message, retryHint string) (*genQueriesResult, error) {
		msgs := baseMessages
		if retryHint != "" {
			msgs = append(append([]*schema.Message{}, baseMessages...), schema.UserMessage(retryHint))
		}

		logLLM(ctx, "gen_queries", "request",
			slog.Int("message_count", len(msgs)),
			slog.String("user_request", st.NL),
			slog.Int("history", len(st.History)),
			slog.Bool("retry", retryHint != ""),
			slog.String("messages", messagesJSON(msgs)),
		)

		msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(temperatureFor("gen_queries", n.cfg.Model.Temperature)))
		if err != nil {
			logLLM(ctx, "gen_queries", "error", slog.String("error", err.Error()))
			return nil, fmt.Errorf("gen_queries: generate: %w", err)
		}

		// 解析并校验结构化输出：JSON 可解析、queries 非空且均为 SELECT。
		var out genQueriesResult
		if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &out); err != nil {
			logLLM(ctx, "gen_queries", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("gen_queries: parse model output as JSON: %w", err)
		}
		if strings.TrimSpace(out.Reason) == "" {
			return nil, errors.New("gen_queries: generated reason is empty")
		}
		if err := validateQueries(out.Queries); err != nil {
			return nil, fmt.Errorf("gen_queries: query validation failed: %w", err)
		}

		logLLM(ctx, "gen_queries", "response",
			slog.String("raw", msg.Content),
			slog.String("reason", truncate(out.Reason, 300)),
			slog.Int("queries", len(out.Queries)),
		)
		return &out, nil
	}

	out, attempts, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, time.Duration(n.cfg.Retry.InitialBackoff), func(ctx context.Context, lastErr error) (*genQueriesResult, error) {
		retryHint := ""
		if lastErr != nil {
			retryHint = fmt.Sprintf(
				"上一次生成的查询被拒绝：%v。请只输出一个合法的 JSON 对象 {\"queries\": [{\"data_source\": string, \"sql\": string}], \"reason\": string}；queries 必须包含至少一条 SELECT SQL，且每条 sql 合法、data_source 必须为已载入数据源名。", lastErr)
		}
		return generateOnce(ctx, messages, retryHint)
	})
	if err != nil {
		return nil, err
	}

	st.ScriptQueries = out.Queries
	st.ScriptReason = out.Reason
	st.ScriptAttempts = attempts
	return st, nil
}

// validateQueries 校验 LLM 生成的 queries 至少包含一条 SQL，且每条 SQL
// 携带非空 data_source 并以 SELECT 开头（忽略前导空白，大小写不敏感）。
func validateQueries(queries []ScriptQuery) error {
	if len(queries) == 0 {
		return errors.New("queries 为空，必须至少包含一条 SELECT SQL")
	}
	for i, q := range queries {
		if strings.TrimSpace(q.DataSource) == "" {
			return fmt.Errorf("queries[%d] 缺少 data_source", i)
		}
		trimmed := strings.TrimSpace(q.SQL)
		if trimmed == "" {
			return fmt.Errorf("queries[%d] 的 sql 为空字符串", i)
		}
		if !strings.HasPrefix(strings.ToUpper(trimmed), "SELECT") {
			return fmt.Errorf("queries[%d] 不是 SELECT 查询: %q", i, q.SQL)
		}
	}
	return nil
}
