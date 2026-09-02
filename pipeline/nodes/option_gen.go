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
	"nl2chart/guard"
)

// optionGenSystemPrompt 是图表生成节点的系统提示，要求 LLM 判断数据是否
// 适合可视化并输出 {"display", "option"} 形式的 JSON：display=chart 时携带
// 完整 ECharts option，display=table/raw 时无需 option。
const optionGenSystemPrompt = `你是数据可视化专家。请根据给定的查询结果与用户请求，判断数据是否适合可视化，并输出相应的呈现内容。

输出一个 JSON 对象，包含两个字段：
- "display"：取值为 "chart"、"table" 或 "raw" 之一
- "option"：仅当 display="chart" 时必须提供，为 ECharts option JSON 对象

` + presentClassificationRules + `

当 display="chart" 时，option 必须包含以下必填字段：
- "type"：取值为 "bar"、"line"、"pie"、"scatter"、"funnel"、"radar"、"area"、"gauge"、"candlestick"、"boxplot" 之一
- "title"：对象，形如 {"text": "图表标题"}；请根据用户请求提炼简洁的标题
- "series"：非空的序列对象数组，每个对象需包含 "name"、"type" 与 "data"；每个 series 的 data 必须与 xAxis 类目（或对应维度）在数量与顺序上一一对齐
- "legend"：图例对象，建议始终提供；多系列图表（多个 series 或 pie/funnel 等）必须配置，其 "data" 应列出各序列的 "name"（饼图列出各扇区名称），并放在合理位置（坐标轴图顶部、饼图底部），便于识别各数据项

bar/line/scatter/area/candlestick/boxplot 还需包含：
- "xAxis"：非空的对象或数组，描述 X 轴
- "yAxis"：非空的对象或数组，描述 Y 轴

pie/funnel/radar/gauge 无需坐标轴，可省略 xAxis/yAxis。

新增类型的 series.data 形态：
- gauge：[{"name": "指标名", "value": 数值}]，单值仪表盘
- candlestick：[[开盘, 收盘, 最低, 最高]]，按 X 轴顺序排列的 OHLC 数组
- boxplot：[[最小, 下四分位, 中位数, 上四分位, 最大]]，按 X 轴顺序排列的五数数组

输出示例（查询结果列为 region、amount，两行：华东 128000、华北 96000）：
{"display": "chart", "option": {"type": "bar", "title": {"text": "各地区销售额"}, "xAxis": {"type": "category", "data": ["华东", "华北"]}, "yAxis": {"type": "value"}, "series": [{"name": "销售额", "type": "bar", "data": [128000, 96000]}], "legend": {"data": ["销售额"]}}}

请根据数据形态与用户请求选择合适的图表类型。` + jsonOnlySuffix

// OptionGenResult 是图表生成节点的联合输出：Display 标明呈现形式
// （chart/table/raw），Option 仅当 Display=chart 时非空。
type OptionGenResult struct {
	// Display 呈现形式：chart/table/raw。
	Display string
	// Option ECharts 图表配置，仅 Display=chart 时非空。
	Option *chart.EChartsOption
}

// optionGenResult 是 OptionGen 节点要求 LLM 返回的结构化输出。
type optionGenResult struct {
	Display string               `json:"display"`
	Option  *chart.EChartsOption `json:"option,omitempty"`
}

// OptionGenNode 是图表配置生成节点：根据用户请求与查询结果，让 LLM
// 判断数据是否适合可视化；适合时生成可直接渲染的 ECharts option，
// 不适合时降级为表格或直接结果呈现形式。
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

// Invoke 判断数据是否适合可视化并生成呈现内容：让 LLM 基于用户请求与查询
// 结果输出结构化 JSON（display + 可选 option），并用 withRetry 包住整个过程，
// 失败时把上一次错误追加进消息引导模型重新生成；display=chart 时 option
// 会经过 Validate 校验，用户显式要求图表时禁止降级为 table/raw。
func (n *OptionGenNode) Invoke(ctx context.Context, st *State) (*OptionGenResult, error) {
	if st == nil || strings.TrimSpace(st.NL) == "" {
		return nil, errors.New("option_gen: query.nl is empty")
	}

	messages := buildOptionGenMessages(st)

	res, _, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, time.Duration(n.cfg.Retry.InitialBackoff), func(ctx context.Context, lastErr error) (*OptionGenResult, error) {
		msgs := messages
		// 重试时把上次被拒的原因作为补充消息告知模型，引导其修正输出。
		if lastErr != nil {
			msgs = append(append([]*schema.Message{}, messages...), schema.UserMessage(fmt.Sprintf(
				"上一次的输出被拒绝：%v。请只输出一个合法的 JSON 对象 {\"display\": \"chart\" 或 \"table\" 或 \"raw\", \"option\": {...}}。display=chart 时 option 必须包含 type/title/series 字段，bar/line/scatter/area/candlestick/boxplot 需包含 xAxis/yAxis，pie/funnel/radar/gauge 可省略坐标轴。", lastErr)))
		}

		logLLM(ctx, "option_gen", "request",
			slog.Int("message_count", len(msgs)),
			slog.String("user_request", st.NL),
			slog.Int("history", len(st.History)),
			slog.Bool("retry", lastErr != nil),
			slog.String("messages", messagesJSON(msgs)),
		)

		msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(temperatureFor("option_gen", n.cfg.Model.Temperature)))
		if err != nil {
			logLLM(ctx, "option_gen", "error", slog.String("error", err.Error()))
			return nil, fmt.Errorf("option_gen: generate: %w", err)
		}

		// 解析模型输出为 display + option 结构。display 缺失时兼容旧版纯
		// option JSON：把整体解析为 ECharts option，呈现形式回退默认 chart。
		var out optionGenResult
		if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &out); err != nil {
			logLLM(ctx, "option_gen", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("option_gen: parse model output as JSON: %w", err)
		}
		out.Display = strings.ToLower(strings.TrimSpace(out.Display))
		switch {
		case out.Display == PresentChart || out.Display == PresentTable || out.Display == PresentRaw:
			// 模型显式给出 display，按该形式处理。
		case out.Option != nil:
			// display 缺失但已给出 option 字段：按 chart 处理。
			out.Display = PresentChart
		default:
			// display 缺失且无 option 字段：兼容旧版纯 option JSON 输出。
			var opt chart.EChartsOption
			if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &opt); err != nil {
				logLLM(ctx, "option_gen", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
				return nil, fmt.Errorf("option_gen: parse model output as ECharts option: %w", err)
			}
			out.Display = PresentChart
			out.Option = &opt
		}

		// 用户显式要求图表时禁止降级为 table/raw（硬约束），本次尝试视为失败
		// 触发重试，引导模型重新生成图表。
		if explicitPresent(st.NL) == PresentChart && out.Display != PresentChart {
			logLLM(ctx, "option_gen", "response_invalid",
				slog.String("raw", msg.Content),
				slog.String("error", "user explicitly requires a chart but display is "+out.Display),
			)
			return nil, fmt.Errorf("option_gen: user explicitly requires a chart, display must be chart, got %q", out.Display)
		}

		// display=chart 时要求 option 存在且通过合法性校验。
		if out.Display == PresentChart {
			if out.Option == nil {
				logLLM(ctx, "option_gen", "response_invalid", slog.String("raw", msg.Content), slog.String("error", "display=chart but option missing"))
				return nil, fmt.Errorf("option_gen: display=chart but option is missing")
			}
			if err := out.Option.Validate(); err != nil {
				logLLM(ctx, "option_gen", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
				return nil, fmt.Errorf("option_gen: generated option is invalid: %w", err)
			}
			// 校验通过后把图例固定到底部，避免模型生成在顶部遮挡图表主体。
			out.Option.NormalizeLegend()
		}

		logLLM(ctx, "option_gen", "response",
			slog.String("raw", msg.Content),
			slog.String("display", out.Display),
		)
		return &OptionGenResult{Display: out.Display, Option: out.Option}, nil
	})
	if err != nil {
		return nil, err
	}

	return res, nil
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
			schema.UserMessage(guard.WrapUntrusted("user_answer", qa.Answer)),
		)
	}

	messages = append(messages,
		schema.UserMessage("用户请求："+guard.WrapUntrusted("user_input", st.NL)),
		schema.UserMessage("查询结果：\n"+guard.WrapUntrusted("query_result", formatQueryResult(st.Result))),
	)
	return messages
}
