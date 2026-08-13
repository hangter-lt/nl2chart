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

	"nl2chart/chart"
	"nl2chart/config"
)

// optionGenSystemPrompt 是图表生成节点的系统提示，要求 LLM 输出包含
// type/title/xAxis/yAxis/series 的 ECharts option JSON。
const optionGenSystemPrompt = `你是数据可视化专家。请根据给定的查询结果，针对用户请求生成最能体现数据特征的 ECharts option JSON。

JSON 对象必须包含以下必填字段：
- "type"：取值为 "bar"、"line"、"pie"、"scatter"、"funnel"、"radar"、"area" 之一
- "title"：对象，形如 {"text": "图表标题"}；请根据用户请求提炼简洁的标题
- "series"：非空的序列对象数组，每个对象需包含 "name"、"type" 与 "data"

bar/line/scatter/area 还需包含：
- "xAxis"：非空的对象或数组，描述 X 轴
- "yAxis"：非空的对象或数组，描述 Y 轴

pie/funnel/radar 无需坐标轴，可省略 xAxis/yAxis。请根据数据形态与用户请求选择合适的图表类型。只输出 JSON 对象本身，不要使用 markdown 代码块，不要附带任何解释。`

// OptionGenNode 是图表配置生成节点：根据用户请求与查询结果，让 LLM
// 生成可直接渲染的 ECharts option。
type OptionGenNode struct {
	cm  model.BaseChatModel
	cfg *config.Config
}

// NewOptionGen 创建图表配置生成节点；聊天模型可注入或按配置创建。
func NewOptionGen(ctx context.Context, cfg *config.Config, chatModel ...model.BaseChatModel) (*OptionGenNode, error) {
	cm, err := resolveChatModel(ctx, cfg, chatModel...)
	if err != nil {
		return nil, fmt.Errorf("option_gen: create chat model: %w", err)
	}
	return &OptionGenNode{cm: cm, cfg: cfg}, nil
}

// Invoke 生成图表配置：让 LLM 基于用户请求与查询结果输出结构化 JSON
// （ECharts option），并用 withRetry 包住整个过程，失败时把上一次错误
// 追加进消息引导模型重新生成；生成的 option 会经过 Validate 校验。
func (n *OptionGenNode) Invoke(ctx context.Context, st *State) (*chart.EChartsOption, error) {
	if st == nil || strings.TrimSpace(st.NL) == "" {
		return nil, errors.New("option_gen: query.nl is empty")
	}

	messages := buildOptionGenMessages(st)

	opt, _, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, time.Duration(n.cfg.Retry.InitialBackoff), func(ctx context.Context, lastErr error) (*chart.EChartsOption, error) {
		msgs := messages
		// 重试时把上次被拒的原因作为补充消息告知模型，引导其修正输出。
		if lastErr != nil {
			msgs = append(append([]*schema.Message{}, messages...), schema.UserMessage(fmt.Sprintf(
				"上一次生成的 option 被拒绝：%v。请只输出一个合法的 ECharts option JSON；必须包含 type/title/series 字段，bar/line/scatter/area 需包含 xAxis/yAxis，pie/funnel/radar 可省略坐标轴。", lastErr)))
		}

		logLLM("option_gen", "request",
			slog.Int("message_count", len(msgs)),
			slog.String("user_request", st.NL),
			slog.Int("history", len(st.History)),
			slog.Bool("retry", lastErr != nil),
			slog.String("messages", messagesJSON(msgs)),
		)

		msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(float32(n.cfg.Model.Temperature)))
		if err != nil {
			logLLM("option_gen", "error", slog.String("error", err.Error()))
			return nil, fmt.Errorf("option_gen: generate: %w", err)
		}

		// 解析模型输出为 option，并要求包含 type/title/xAxis/yAxis/series
		// 等必填字段；不满足则作为本次尝试失败触发重试。
		var opt chart.EChartsOption
		if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &opt); err != nil {
			logLLM("option_gen", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("option_gen: parse model output as JSON: %w", err)
		}
		if err := opt.Validate(); err != nil {
			logLLM("option_gen", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("option_gen: generated option is invalid: %w", err)
		}

		logLLM("option_gen", "response",
			slog.String("raw", msg.Content),
			slog.String("type", fmt.Sprintf("%v", opt["type"])),
		)
		return &opt, nil
	})
	if err != nil {
		return nil, err
	}

	return opt, nil
}

// buildOptionGenMessages 组装图表生成节点发送给 LLM 的消息：系统提示、
// 多轮对话历史、用户请求与查询结果（含列名、列类型与抽样行）。
func buildOptionGenMessages(st *State) []*schema.Message {
	messages := []*schema.Message{
		schema.SystemMessage(optionGenSystemPrompt),
	}

	for _, qa := range st.History {
		messages = append(messages,
			schema.AssistantMessage(qa.Question, nil),
			schema.UserMessage(qa.Answer),
		)
	}

	messages = append(messages,
		schema.UserMessage("用户请求："+st.NL),
		schema.UserMessage("查询结果：\n"+formatQueryResult(st.Result)),
	)
	return messages
}
