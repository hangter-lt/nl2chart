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

// nl2sqlSystemPrompt 是 NL2SQL 节点的系统提示，要求 LLM 输出
// {"data_source": string, "sql": string, "reason": string} 形式的 JSON，
// 并遵守只读查询规则。
const nl2sqlSystemPrompt = `你是数据可视化系统的 SQL 专家。请基于提供的数据库表结构，把用户的自然语言请求转换为单条 SELECT（或 WITH/SHOW）查询语句。

规则：
- 只输出一条 SQL 语句；不得包含多条语句，结尾不要分号。
- 只能引用表结构概览中出现的表与列；必要时用反引号包裹标识符。
- 表全名 = 数据源名.库名.表名（如 sales_pg.public.orders）。生成 SQL 时，表引用使用声明数据源本地方言名（如 public.orders，不加源前缀），并在输出的 data_source 字段中声明目标数据源。
- data_source 必须为已载入数据源名，取自表结构概览中表全名的第一段。
- 请求涉及指标计算时，优先使用显式的聚合函数（SUM、COUNT、AVG 等）。
- 为便于图表渲染，添加合理的 GROUP BY / ORDER BY，并给出合理的 LIMIT。
- 当字段或语义存在歧义时，选择最简单、最符合常理的一种解读，并在 reason 中说明。
- 涉及时间过滤时，使用目标数据源方言的当前时间/日期函数（如 NOW()、CURRENT_TIMESTAMP、SYSDATE）与标准日期函数。

输出示例（表结构含 sales_pg.public.sales 的 product、amount 两列）：
用户请求："各产品销量"
输出：
{{"data_source": "sales_pg", "sql": "SELECT product, SUM(amount) AS total FROM public.sales GROUP BY product ORDER BY total DESC LIMIT 10", "reason": "按产品聚合销量并降序取前10"}}

请输出一个 JSON 对象，且必须恰好包含三个字段：
  - "data_source"：字符串，目标数据源名称
  - "sql"：字符串，SQL 语句
  - "reason"：字符串，简要说明该 SQL 如何回答用户请求

` + jsonOnlySuffix

// nl2sqlResult 是 nl2sql 节点要求 LLM 返回的结构化输出：目标数据源、
// 生成的 SQL 语句及其生成理由。
type nl2sqlResult struct {
	DataSource string `json:"data_source"`
	SQL        string `json:"sql"`
	Reason     string `json:"reason"`
}

// Nl2SqlNode 是自然语言转 SQL 节点：结合数据库元数据与多轮对话历史，
// 把用户请求转换为可执行的 SQL 语句。
type Nl2SqlNode struct {
	cm        model.BaseChatModel
	cfg       *config.Config
	template  prompt.ChatTemplate
	metaCache datasource.MetaCache
}

// NewNl2Sql 创建 NL2SQL 节点，并预置系统提示、元数据占位与历史占位的
// 聊天模板。元数据缓存必须提供。
func NewNl2Sql(ctx context.Context, cfg *config.Config, metaCache datasource.MetaCache, chatModel ...model.BaseChatModel) (*Nl2SqlNode, error) {
	if metaCache == nil {
		return nil, errors.New("nl2sql: meta cache is nil")
	}
	cm, err := resolveChatModel(ctx, cfg, chatModel...)
	if err != nil {
		return nil, fmt.Errorf("nl2sql: create chat model: %w", err)
	}

	template := prompt.FromMessages(schema.FString,
		schema.SystemMessage(nl2sqlSystemPrompt+"\n\n数据库表结构概览：\n{schema}"+"\n\n{current_time}"),
		schema.MessagesPlaceholder("history", true),
		schema.UserMessage("用户请求：{question}"),
	)

	return &Nl2SqlNode{cm: cm, cfg: cfg, template: template, metaCache: metaCache}, nil
}

// Invoke 把用户请求转换为 SQL：渲染模板后调用 LLM，并校验其结构化
// JSON 输出（sql + reason）。整个生成过程由 withRetry 包住，最多按配置
// 重试 maxAttempts 次，失败时把上一次的错误追加进消息，引导模型重新输出。
//
// 按需加载模式：有候选表则只加载候选表明细，无候选表则加载全量兜底；
// 生成的 SQL 若引用候选集之外的表，则回退到全量结构重试一次，
// 回退后仍失败则返回错误。
func (n *Nl2SqlNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.NL) == "" {
		return nil, errors.New("nl2sql: query.nl is empty")
	}

	// 按候选表决定用于提示的表结构文本。usedCandidateTables 标记是否使用了
	// 候选表加载路径（用于后续回退判断）。
	var schemaText string
	var usedCandidateTables bool

	if len(st.CandidateTables) > 0 {
		// 有候选表：仅加载候选表的完整列结构。
		tables, err := n.metaCache.GetTablesByNames(ctx, st.CandidateTables)
		if err != nil {
			return nil, fmt.Errorf("nl2sql: load candidate tables: %w", err)
		}
		schemaText = formatMetadata(tables)
		usedCandidateTables = true
	} else {
		// 无候选表：加载全量元数据兜底。
		tables, err := n.metaCache.GetAllTables(ctx)
		if err != nil {
			return nil, fmt.Errorf("nl2sql: load all tables: %w", err)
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
		return nil, fmt.Errorf("nl2sql: format template: %w", err)
	}

	// generateOnce 执行一次生成尝试：日志、调用模型、解析与校验结构化输出。
	// retryHint 非空时作为补充消息告知模型上次被拒原因，引导其修正输出。
	generateOnce := func(ctx context.Context, baseMessages []*schema.Message, retryHint string) (*nl2sqlResult, error) {
		msgs := baseMessages
		if retryHint != "" {
			msgs = append(append([]*schema.Message{}, baseMessages...), schema.UserMessage(retryHint))
		}

		logLLM(ctx, "nl2sql", "request",
			slog.Int("message_count", len(msgs)),
			slog.String("user_request", st.NL),
			slog.Int("history", len(st.History)),
			slog.Bool("retry", retryHint != ""),
			slog.String("messages", messagesJSON(msgs)),
		)

		msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(temperatureFor("nl2sql", n.cfg.Model.Temperature)))
		if err != nil {
			logLLM(ctx, "nl2sql", "error", slog.String("error", err.Error()))
			return nil, fmt.Errorf("nl2sql: generate: %w", err)
		}

		// 解析并校验结构化输出：JSON 可解析、data_source/sql/reason 非空、
		// SQL 必须是合法的只读查询；任一不满足都作为本次尝试失败触发重试。
		var out nl2sqlResult
		if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &out); err != nil {
			logLLM(ctx, "nl2sql", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("nl2sql: parse model output as JSON: %w", err)
		}
		if strings.TrimSpace(out.DataSource) == "" {
			return nil, errors.New("nl2sql: data_source is empty")
		}
		if strings.TrimSpace(out.SQL) == "" {
			return nil, errors.New("nl2sql: generated sql is empty")
		}
		if strings.TrimSpace(out.Reason) == "" {
			return nil, errors.New("nl2sql: generated reason is empty")
		}
		if err := datasource.ValidateSQL(out.SQL); err != nil {
			return nil, fmt.Errorf("nl2sql: generated sql is invalid: %w", err)
		}

		logLLM(ctx, "nl2sql", "response",
			slog.String("raw", msg.Content),
			slog.String("sql", out.SQL),
			slog.String("reason", truncate(out.Reason, 300)),
		)
		return &out, nil
	}

	out, attempts, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, time.Duration(n.cfg.Retry.InitialBackoff), func(ctx context.Context, lastErr error) (*nl2sqlResult, error) {
		retryHint := ""
		if lastErr != nil {
			retryHint = fmt.Sprintf(
				"上一次的输出被拒绝：%v。请只输出一个合法的 JSON 对象 {\"data_source\": string, \"sql\": string, \"reason\": string}；data_source 必须为已载入数据源名，sql 必须是单条 SELECT/WITH/SHOW 语句。", lastErr)
		}
		return generateOnce(ctx, messages, retryHint)
	})
	if err != nil {
		return nil, err
	}

	// 候选表模式下：若生成的 SQL 引用候选集之外的表，回退到全量结构重试一次。
	if usedCandidateTables && referencesNonCandidateTables(out.SQL, st.CandidateTables) {
		allTables, ferr := n.metaCache.GetAllTables(ctx)
		if ferr != nil {
			return nil, fmt.Errorf("nl2sql: fallback load all tables: %w", ferr)
		}
		fallbackMessages, ferr := n.template.Format(ctx, map[string]any{
			"schema":       guard.WrapUntrusted("schema", formatMetadata(allTables)),
			"history":      buildQAMessages(st.History),
			"question":     guard.WrapUntrusted("user_input", st.NL),
			"current_time": requestCurrentTime(st),
		})
		if ferr != nil {
			return nil, fmt.Errorf("nl2sql: format fallback template: %w", ferr)
		}
		slog.InfoContext(ctx, "nl2sql: candidate tables fallback, retrying with full metadata",
			slog.String("sql", out.SQL),
			slog.Int("candidate_tables", len(st.CandidateTables)),
		)
		fallbackOut, ferr := generateOnce(ctx, fallbackMessages, "")
		if ferr != nil {
			return nil, fmt.Errorf("nl2sql: fallback generation failed: %w", ferr)
		}
		out = fallbackOut
		attempts++ // 回退尝试计入总尝试次数
	}

	st.SQL = ScriptQuery{DataSource: out.DataSource, SQL: out.SQL}
	st.Reason = out.Reason
	st.SqlAttempts = attempts
	return st, nil
}

// buildQAMessages 把对话历史转换为消息序列，供模板填充多轮上下文使用。
func buildQAMessages(history []QA) []*schema.Message {
	messages := make([]*schema.Message, 0, len(history)*2)
	for _, qa := range history {
		messages = append(messages,
			schema.AssistantMessage(qa.Question, nil),
			schema.UserMessage(guard.WrapUntrusted("user_answer", qa.Answer)),
		)
	}
	return messages
}
