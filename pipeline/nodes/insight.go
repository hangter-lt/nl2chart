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
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/guard"
)

// insightSystemPrompt 是数据洞察节点的系统提示，要求 LLM 基于查询结果
// 做描述性统计，输出 {"summary", "points"} 形式的 JSON：一句摘要 +
// 若干结构化要点（最大/最小/排名/占比/趋势方向），不得编造结果之外的数据。
const insightSystemPrompt = `你是数据分析洞察专家。请基于给定的查询结果与用户请求，提炼数据洞察。

输出一个 JSON 对象，包含两个字段：
- "summary"：一句话摘要，概括最关键的发现（如"华东区销售额最高，达 128000，占总量的 57%"）
- "points"：结构化要点数组，每个对象包含 label（要点名）、value（具体描述）、direction（趋势方向，仅趋势类要点填写）

要点类型与规则：
- 最大值 / 最小值：label 形如"最高值"/"最低值"，value 形如"华东 128000"，即维度成员与度量值成对出现
- 排名：label 形如"排名"，value 形如"1.华东 128000 2.华北 96000"，最多列前 5 名
- 占比：label 形如"占比"，value 形如"华东 57%"，列主要成员的份额；占比/份额允许基于给定结果做简单除法计算
- 趋势：仅当数据含时间维度时给出，label 形如"趋势"，direction 取 "up"/"down"/"flat"，value 形如"逐月上升"；direction 必须与 value 描述方向一致
- 仅基于给定查询结果做描述性统计，不得编造结果之外的数据；不得做同比/环比等需要额外取数或跨期比对才能得出的推算
- 数值必须与查询结果完全一致，禁止四舍五入、改写或杜撰
- 若结果被截断，仅就已展示数据做洞察，并在 summary 末尾注明「（基于截断数据）」
- 若结果为空或无统计价值，summary 填"当前查询无可用数据"，points 留空数组

` + jsonOnlySuffix

// Insight 是对查询结果的数据洞察：一句摘要 + 若干结构化要点。
// 由 InsightNode 生成，挂载到 PipelineOutput.Insight，供 agent 转述给用户。
type Insight struct {
	// Summary 一句话摘要，概括最关键的发现。
	Summary string `json:"summary,omitempty"`
	// Points 结构化要点列表（最大/最小/排名/占比/趋势等）。
	Points []InsightPoint `json:"points,omitempty"`
}

// InsightPoint 是一条结构化洞察要点。
type InsightPoint struct {
	// Label 要点名称，如"最高值"/"排名"/"趋势"。
	Label string `json:"label"`
	// Value 要点描述值，如"华东 128000"。
	Value string `json:"value"`
	// Direction 趋势方向：up/down/flat，仅趋势类要点填写。
	Direction string `json:"direction,omitempty"`
}

// insightResult 是 InsightNode 要求 LLM 返回的结构化输出。
type insightResult struct {
	Summary string         `json:"summary"`
	Points  []InsightPoint `json:"points"`
}

// InsightNode 是数据洞察节点：基于用户请求与查询结果，让 LLM 输出一句
// 摘要与若干结构化要点，仅做描述性统计（最大/最小/排名/占比/趋势），
// 不额外取数。生成失败时由调用方降级（Insight 留空），不阻断主链路。
type InsightNode struct {
	cm  model.BaseChatModel
	cfg *config.Config
}

// NewInsight 创建数据洞察节点；聊天模型可注入或按配置创建。
func NewInsight(ctx context.Context, cfg *config.Config, chatModel ...model.BaseChatModel) (*InsightNode, error) {
	cm, err := resolveChatModel(ctx, cfg, chatModel...)
	if err != nil {
		return nil, fmt.Errorf("insight: create chat model: %w", err)
	}
	return &InsightNode{cm: cm, cfg: cfg}, nil
}

// Invoke 基于用户请求与查询结果生成数据洞察：让 LLM 输出结构化 JSON
// （summary + points），并用 withRetry 包住整个过程，失败时把上一次
// 错误追加进消息引导模型重新生成。无可用数据时返回占位洞察而非错误，
// 便于调用方在不阻断主链路的前提下透出"无数据"语义。
func (n *InsightNode) Invoke(ctx context.Context, st *State) (*Insight, error) {
	if st == nil || st.Result == nil || len(st.Result.Columns) == 0 || len(st.Result.Rows) == 0 {
		return &Insight{Summary: "当前查询无可用数据"}, nil
	}

	messages := buildInsightMessages(st)

	res, _, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, time.Duration(n.cfg.Retry.InitialBackoff), func(ctx context.Context, lastErr error) (*Insight, error) {
		msgs := messages
		// 重试时把上次被拒的原因作为补充消息告知模型，引导其修正输出。
		if lastErr != nil {
			msgs = append(append([]*schema.Message{}, messages...), schema.UserMessage(fmt.Sprintf(
				"上一次的输出被拒绝：%v。请只输出一个合法的 JSON 对象 {\"summary\": \"...\", \"points\": [{\"label\":\"...\",\"value\":\"...\",\"direction\":\"up|down|flat\"}]}。summary 不得为空（无数据时填\"当前查询无可用数据\"）。", lastErr)))
		}

		logLLM(ctx, "insight", "request",
			slog.Int("message_count", len(msgs)),
			slog.String("user_request", st.NL),
			slog.Int("history", len(st.History)),
			slog.Bool("retry", lastErr != nil),
			slog.String("messages", messagesJSON(msgs)),
		)

		msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(temperatureFor("insight", n.cfg.Model.Temperature)))
		if err != nil {
			logLLM(ctx, "insight", "error", slog.String("error", err.Error()))
			return nil, fmt.Errorf("insight: generate: %w", err)
		}

		var out insightResult
		if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &out); err != nil {
			logLLM(ctx, "insight", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("insight: parse model output as JSON: %w", err)
		}
		out.Summary = strings.TrimSpace(out.Summary)
		if out.Summary == "" && len(out.Points) == 0 {
			logLLM(ctx, "insight", "response_invalid", slog.String("raw", msg.Content), slog.String("error", "both summary and points are empty"))
			return nil, errors.New("insight: both summary and points are empty")
		}

		logLLM(ctx, "insight", "response",
			slog.String("raw", msg.Content),
			slog.Int("points", len(out.Points)),
		)
		return &Insight{Summary: out.Summary, Points: out.Points}, nil
	})
	if err != nil {
		return nil, err
	}

	return res, nil
}

// buildInsightMessages 组装数据洞察节点发送给 LLM 的消息：系统提示、
// 多轮对话历史、用户请求与查询结果（含列名、列类型与抽样行）。结果被
// 截断时额外提示模型仅基于已展示数据做洞察并在摘要中注明。
func buildInsightMessages(st *State) []*schema.Message {
	messages := []*schema.Message{
		schema.SystemMessage(insightSystemPrompt + "\n\n" + requestCurrentTime(st)),
	}

	for _, qa := range st.History {
		messages = append(messages,
			schema.AssistantMessage(qa.Question, nil),
			schema.UserMessage(guard.WrapUntrusted("user_answer", qa.Answer)),
		)
	}

	content := "用户请求：" + guard.WrapUntrusted("user_input", st.NL) + "\n查询结果：\n" + guard.WrapUntrusted("query_result", formatQueryResult(st.Result))
	if st.Result != nil && st.Result.Truncated {
		content += "\n注意：以上查询结果已被截断，请仅基于已展示数据做洞察，并在 summary 末尾注明「（基于截断数据）」。"
	}
	messages = append(messages, schema.UserMessage(content))
	return messages
}
