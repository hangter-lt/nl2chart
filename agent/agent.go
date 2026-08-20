package agent

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"

	"nl2chart/config"
	nlmodel "nl2chart/model"
	"nl2chart/pipeline"
)

// agentName 是智能体名称，用于 ADK 会话标识与运行路径追踪。
const agentName = "nl2chart_agent"

// toolName 是暴露给对话模型的数据分析工具名。
const toolName = "nl2chart"

// toolDesc 描述工具的用途与参数格式，供模型判断何时调用以及如何构造参数。
const toolDesc = `将自然语言的数据分析请求转换为图表配置、表格或直接结果。输入参数：nl（必填，用户的自然语言请求）；history（可选，此前澄清问答记录）。返回 JSON：kind=option 时含可直接渲染的 ECharts 配置（type/title/xAxis/yAxis/series）；kind=table 时含 columns（列名）与 rows（行数据）；kind=raw 时含直接结果值；kind=clarification 时含 questions（需要用户补充的问题列表）。kind=option 与 kind=table 时还可能含 insight（数据洞察：summary 摘要句 + points 结构化要点），请在转述时优先引用。history 仅用于当前请求的澄清问答；跨请求的图表引用请解析后合并进 nl。`

// agentDesc 是智能体的能力描述，供多智能体路由等场景判断任务归属。
const agentDesc = `NL2Chart 助手：将用户的自然语言数据分析请求转换为可视化图表（ECharts），支持澄清问答与多轮对话。`

// unrelatedReply 是用户输入与数据分析/图表生成无关时返回的固定话术。
const unrelatedReply = "我是 NL2Chart 数据分析助手，仅支持数据分析和图表生成。请描述你想分析的数据场景，例如：统计各地区销售额。"

// agentInstruction 是智能体的系统提示词，约束工具调用时机与对话交互方式。
const agentInstruction = `你是 NL2Chart 数据分析助手，请遵循以下规则：
1. 当用户提出数据分析、统计、图表绘制等请求时，直接调用工具 nl2chart 完成转换，不要自行向用户提问（是否需要澄清由工具返回的 kind 决定）。
2. 若工具返回 kind=option，优先引用 insight.summary 与 insight.points 向用户总结图表要点（数值须与返回一致，禁止杜撰）；insight 缺失时再自行简要总结。
3. 若工具返回 kind=table，将数据转述为 Markdown 表格（表头用 | 列名 | 分隔，行数据一一对应）。数据以工具返回为准：数值必须与返回完全一致，禁止改写、四舍五入或省略行；数据量较大或存在截断时，在表格后说明总行数并提示数据是否被截断。若返回含 insight，在表格后另附洞察摘要与要点（数值同样以返回为准）。
4. 若工具返回 kind=raw，直接转述结果值（单个数值或键值对），不要编造工具返回之外的数据。
5. 若工具返回 kind=clarification，逐条向用户提问；收集到全部答案后，携带完整上下文（可将答案合并进 nl，或通过 history 字段传给工具）再次调用工具，直至产出图表、表格、结果或用户主动放弃。
6. 当用户提出与之前不同的新分析需求（新的主题或新的图表）时，视为新请求：nl 只填新需求本身；若用户引用了历史图表（如"和上次一样"），把引用解析出的约束条件合并进 nl，不要通过 history 字段携带旧请求的澄清问答。
7. 若用户输入与数据分析、图表生成无关（如闲聊、问候、其他领域问题），不要调用工具，只原样回复固定话术：「` + unrelatedReply + `」。`

// Dependencies 是智能体的可选注入依赖。
// AgentModel 可选注入：nil 时按配置自动创建（ModeText，不设置 response_format，
// 避免与工具调用冲突）；PipelineDeps 透传给 pipeline.NewGraphWithDeps。
type Dependencies struct {
	AgentModel   nlmodel.ChatModel
	PipelineDeps pipeline.Dependencies
}

// New 基于配置构建 ChatModelAgent，全部依赖按配置自动创建。
func New(ctx context.Context, cfg *config.Config) (*adk.ChatModelAgent, error) {
	return NewWithDeps(ctx, cfg, Dependencies{})
}

// NewWithDeps 构建 ChatModelAgent：AgentModel 与流水线依赖均可注入覆盖，
// 未注入的字段由配置自动补齐。
func NewWithDeps(ctx context.Context, cfg *config.Config, deps Dependencies) (*adk.ChatModelAgent, error) {
	agentModel := deps.AgentModel
	if agentModel == nil {
		var err error
		agentModel, err = nlmodel.NewWithMode(ctx, &cfg.Model, nlmodel.ModeText)
		if err != nil {
			return nil, fmt.Errorf("agent: create agent model: %w", err)
		}
	}

	graph, err := pipeline.NewGraphWithDeps(ctx, cfg, deps.PipelineDeps)
	if err != nil {
		return nil, err
	}

	gt, err := NewInvokableGraphTool[*pipeline.Query, *pipeline.PipelineOutput](
		graph, toolName, toolDesc, compose.WithGraphName("nl2chart"))
	if err != nil {
		return nil, fmt.Errorf("agent: create graph tool: %w", err)
	}

	return adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:        agentName,
		Description: agentDesc,
		Instruction: agentInstruction,
		Model:       agentModel,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: compose.ToolsNodeConfig{
				Tools: []tool.BaseTool{gt},
			},
		},
		Handlers: []adk.ChatModelAgentMiddleware{newAgentLogHandler(), newHistoryEnrichHandler()},
	})
}
