package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/guard"
)

// clarifySystemPrompt 是意图澄清节点的系统提示，要求 LLM 输出
// {"clear": bool, "questions": []string, "candidate_tables": []string} 形式的 JSON 判定结果。
const clarifySystemPrompt = `你是数据可视化系统的意图澄清助手。请判断用户的请求是否足够清晰，足以转换为 SQL 查询并渲染成图表。

以下要素齐备时请求视为清晰：
- 需要计算或展示的指标（如销售额、订单量、平均价格）
- 筛选或分组维度（如区域、产品、部门）

时间范围按以下规则严格处理：
- 请求是否涉及时间，需先判断其语义（如时间趋势、时间对比、时间周期或汇总、时间筛选等）。
- 涉及时间且用户已给出明确时间范围（如"本月""去年""近6个月""2024年全年""1月到6月"等）时，视为已提供时间，直接判定该要素清晰，不要为此追问。
- 涉及时间但用户未提供时间范围或范围含糊（如"趋势""最近""同比"等未说明具体时段）时，必须输出 clear=false，并针对时间范围给出一个澄清问题；严禁自行假设或填充任何默认时间范围（如"近30天""今年"等）。
- 请求不涉及时间（如静态占比、计数、当前存量快照等，如"各品类占比""客户总数"）时，不要追问时间，也不要引入任何时间范围。

以下指标或维度缺失、含糊时请求视为不清晰，此时应输出 clear=false，并针对每个缺失要素给出一个澄清问题。

表结构仅用于判断数据可支持性。语义清晰且存在合理候选字段时即判定 clear=true，不要因为找不到精确字段名而过度严格。无法确认数据可支持性时，也应优先输出候选表供后续复用。

请输出一个 JSON 对象，且必须恰好包含三个字段：
- "clear"：布尔值，意图足够清晰可直接执行时为 true，否则为 false
- "questions"：字符串数组，每个缺失要素对应一个澄清问题；"clear" 为 true 时该数组必须为空；最多只追问最关键的 2~3 个问题，不要连环追问
- "candidate_tables"：字符串数组，从提供的表概览中选出与用户请求相关的表名（不含库名前缀）；即使 clear 为 false 也应输出候选表供下轮复用

` + jsonOnlySuffix

// QA 表示一轮对话（一个问题及其回答），用于组装模型对话历史。
type QA struct {
	Question string `json:"question"` // Question 用户提问。
	Answer   string `json:"answer"`   // Answer 对上一问的回答。
}

// clarifyResult 是澄清节点要求 LLM 返回的结构化输出：意图是否清晰，
// 不清晰时需要追问的问题列表，以及候选表名列表。
type clarifyResult struct {
	Clear           bool     `json:"clear"`
	Questions       []string `json:"questions"`
	CandidateTables []string `json:"candidate_tables"`
}

// ClarifyNode 是意图澄清节点：基于数据库元数据判断用户请求是否足以
// 生成 SQL 与图表，必要时产出追问问题。
type ClarifyNode struct {
	cm        model.BaseChatModel
	metaCache datasource.MetaCache
	cfg       *config.Config
}

// NewClarify 创建澄清节点；元数据缓存必须提供，聊天模型可注入或按配置创建。
func NewClarify(ctx context.Context, cfg *config.Config, metaCache datasource.MetaCache, chatModel ...model.BaseChatModel) (*ClarifyNode, error) {
	if metaCache == nil {
		return nil, errors.New("clarify: meta cache is nil")
	}
	cm, err := resolveChatModel(ctx, cfg, chatModel...)
	if err != nil {
		return nil, fmt.Errorf("clarify: create chat model: %w", err)
	}
	return &ClarifyNode{cm: cm, metaCache: metaCache, cfg: cfg}, nil
}

// Invoke 判断意图清晰度：先加载 manifest 头信息，再让 LLM 以结构化
// JSON 输出结论（清晰与否 + 澄清问题 + 候选表），最后把结果写入 State。
func (n *ClarifyNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.NL) == "" {
		return nil, errors.New("clarify: query.nl is empty")
	}

	manifests, err := n.metaCache.GetManifest(ctx)
	if err != nil {
		return nil, fmt.Errorf("clarify: load manifest: %w", err)
	}
	msgs := buildClarifyMessages(st, manifests)

	logLLM(ctx, "clarify", "request",
		slog.Int("message_count", len(msgs)),
		slog.String("user_request", st.NL),
		slog.Int("history", len(st.History)),
		slog.Bool("manifest_mode", true),
		slog.String("messages", messagesJSON(msgs)),
	)

	msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(temperatureFor("clarify", n.cfg.Model.Temperature)))
	if err != nil {
		logLLM(ctx, "clarify", "error", slog.String("error", err.Error()))
		return nil, fmt.Errorf("clarify: generate: %w", err)
	}

	// 模型输出可能包裹 markdown 代码块，先用 extractJSON 提取后再解析。
	var out clarifyResult
	if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &out); err != nil {
		return nil, fmt.Errorf("clarify: parse model output as JSON: %w", err)
	}

	// 若判定不清晰却未给出任何追问问题，视为模型输出不合规。
	if !out.Clear && len(out.Questions) == 0 {
		return nil, errors.New("clarify: model returned clear=false without any questions")
	}

	logLLM(ctx, "clarify", "response",
		slog.String("raw", msg.Content),
		slog.Bool("clear", out.Clear),
		slog.Int("questions", len(out.Questions)),
		slog.Int("candidate_tables", len(out.CandidateTables)),
	)

	st.Clear = out.Clear
	st.Questions = out.Questions
	st.CandidateTables = out.CandidateTables
	return st, nil
}

// buildClarifyMessages 组装澄清节点发送给 LLM 的消息：系统提示与 manifest
// 头信息概要、多轮对话历史、当前用户请求。使用 formatManifest（仅表头信息）
// 而非 formatMetadata（完整列结构），以减少 token 消耗。
func buildClarifyMessages(st *State, manifests []*datasource.TableManifest) []*schema.Message {
	messages := []*schema.Message{
		schema.SystemMessage(clarifySystemPrompt + "\n\n数据库表概览（仅表头信息）：\n" + guard.WrapUntrusted("manifest", formatManifest(manifests)) + "\n\n" + requestCurrentTime(st)),
	}

	for _, qa := range st.History {
		messages = append(messages,
			schema.AssistantMessage(qa.Question, nil),
			schema.UserMessage(guard.WrapUntrusted("user_answer", qa.Answer)),
		)
	}

	messages = append(messages, schema.UserMessage(guard.WrapUntrusted("user_input", st.NL)))
	return messages
}

// extractJSON 从 LLM 原始输出中提取 JSON：先剥离 markdown 代码块围栏，
// 再截取首个 '{' 与最后一个 '}' 之间的内容。
func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "```"); i >= 0 {
		rest := s[i+3:]
		if j := strings.Index(rest, "\n"); j >= 0 {
			rest = rest[j+1:]
		}
		if j := strings.LastIndex(rest, "```"); j >= 0 {
			rest = rest[:j]
		}
		s = strings.TrimSpace(rest)
	}

	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}
