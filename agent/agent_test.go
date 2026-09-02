package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/pipeline"
)

// pipelineFakeModel 模拟 pipeline 内部的各 LLM 节点：按系统提示词关键字返回
// 固定 JSON（与 pipeline/graph_test.go 的 branchModel 模式一致），并记录命中的分支。
type pipelineFakeModel struct {
	mu            sync.Mutex
	hits          map[string]bool
	clarifyJSON   string   // 意图澄清分支的返回内容；为空时默认 clear=true
	clearKeywords []string // 输入包含全部关键字时视为意图清晰，直接 clear
	allInputs     []string // 每次 Generate 收到的所有非系统消息文本，按调用顺序记录
}

func (m *pipelineFakeModel) record(in []*schema.Message) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var sb strings.Builder
	for _, msg := range in {
		if msg.Role != schema.System {
			sb.WriteString(msg.Content)
			sb.WriteString("\n")
		}
	}
	m.allInputs = append(m.allInputs, sb.String())
}

// inputsContain 返回是否存在某次调用（记录序号 idx，0 起）的消息文本中包含全部关键字。
func (m *pipelineFakeModel) inputsContain(idx int, keywords ...string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if idx >= len(m.allInputs) {
		return false
	}
	for _, kw := range keywords {
		if !strings.Contains(m.allInputs[idx], kw) {
			return false
		}
	}
	return true
}

// inputsLack 返回是否存在某次调用（记录序号 idx，0 起）的消息文本不含任何给定关键字。
func (m *pipelineFakeModel) inputsLack(idx int, keywords ...string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if idx >= len(m.allInputs) {
		return false
	}
	for _, kw := range keywords {
		if strings.Contains(m.allInputs[idx], kw) {
			return false
		}
	}
	return true
}

// mark 记录一次命中的流水线分支。
func (m *pipelineFakeModel) mark(branch string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hits == nil {
		m.hits = make(map[string]bool)
	}
	m.hits[branch] = true
}

// hit 返回某个分支是否曾被命中。
func (m *pipelineFakeModel) hit(branch string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hits[branch]
}

// inputContainsQuestion 判断模型输入中是否已包含澄清 JSON 里的问题文本：
// 若包含，说明本次请求携带了上一轮的澄清问答历史（历史被渲染为
// assistant(问题)/user(回答) 对），用于模拟真实模型第二轮判定意图清晰的收敛行为。
func inputContainsQuestion(in []*schema.Message, clarifyJSON string) bool {
	var prev struct {
		Questions []string `json:"questions"`
	}
	if err := json.Unmarshal([]byte(clarifyJSON), &prev); err != nil {
		return false
	}
	var sb strings.Builder
	for _, msg := range in {
		if msg.Role != schema.System {
			sb.WriteString(msg.Content)
			sb.WriteString("\n")
		}
	}
	all := sb.String()
	for _, q := range prev.Questions {
		if q != "" && strings.Contains(all, q) {
			return true
		}
	}
	return false
}

// inputContainsKeywords 判断模型输入中是否已包含全部给定关键字：
// 用于模拟信息完备的新请求直接判定意图清晰（无历史澄清问答也能收敛）。
func inputContainsKeywords(in []*schema.Message, kws []string) bool {
	if len(kws) == 0 {
		return false
	}
	var sb strings.Builder
	for _, msg := range in {
		if msg.Role != schema.System {
			sb.WriteString(msg.Content)
			sb.WriteString("\n")
		}
	}
	all := sb.String()
	for _, kw := range kws {
		if kw != "" && !strings.Contains(all, kw) {
			return false
		}
	}
	return true
}

func (m *pipelineFakeModel) Generate(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.record(in)
	var sys strings.Builder
	for _, msg := range in {
		if msg.Role == schema.System {
			sys.WriteString(msg.Content)
		}
	}
	switch s := sys.String(); {
	case strings.Contains(s, "意图澄清"):
		m.mark("clarify")
		if m.clarifyJSON != "" {
			if inputContainsQuestion(in, m.clarifyJSON) || inputContainsKeywords(in, m.clearKeywords) {
				return &schema.Message{Role: schema.Assistant, Content: `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`}, nil
			}
			return &schema.Message{Role: schema.Assistant, Content: m.clarifyJSON}, nil
		}
		return &schema.Message{Role: schema.Assistant, Content: `{"clear": true, "questions": [], "candidate_tables": ["sales"]}`}, nil
	case strings.Contains(s, "需求路由专家"):
		m.mark("router")
		return &schema.Message{Role: schema.Assistant, Content: `{"mode": "sql", "reason": "test routed"}`}, nil
	case strings.Contains(s, "SQL 专家"):
		m.mark("nl2sql")
		return &schema.Message{Role: schema.Assistant, Content: `{"data_source": "injected", "sql": "SELECT region, SUM(amount) AS amount FROM sales GROUP BY region ORDER BY amount DESC", "reason": "test sql"}`}, nil
	case strings.Contains(s, "数据可视化专家"):
		m.mark("option_gen")
		return &schema.Message{Role: schema.Assistant, Content: `{"type": "bar", "title": {"text": "华东区销售额"}, "xAxis": {"type": "category", "data": ["华东"]}, "yAxis": {"type": "value"}, "series": [{"name": "销售额", "type": "bar", "data": [128000]}]}`}, nil
	case strings.Contains(s, "数据分析洞察专家"):
		m.mark("insight")
		return &schema.Message{Role: schema.Assistant, Content: `{"summary":"华东区销售额最高，达 128000","points":[{"label":"最高值","value":"华东 128000"}]}`}, nil
	}
	return &schema.Message{Role: schema.Assistant, Content: ""}, nil
}

func (m *pipelineFakeModel) Stream(_ context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	msg, err := m.Generate(context.Background(), in, opts...)
	sw.Send(msg, err)
	sw.Close()
	return sr, nil
}

func (m *pipelineFakeModel) GetType() string { return "pipelineFakeModel" }

// agentFakeModel 模拟 agent 层对话模型：默认第 1 次调用返回 nl2chart 工具调用、
// 之后返回 finalContent 总结文本；也可通过 script 按调用顺序预设多轮响应
// （例如澄清后第二轮仍声明工具调用，验证中间件补全上下文）。
type agentFakeModel struct {
	mu           sync.Mutex
	callCount    int
	script       []*schema.Message // 按调用顺序返回的预设响应；耗尽后回退默认行为
	finalContent string            // 默认行为下的总结文本
}

func (m *agentFakeModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.mu.Lock()
	idx := m.callCount
	m.callCount++
	var resp *schema.Message
	if idx < len(m.script) {
		resp = m.script[idx]
	}
	m.mu.Unlock()
	if resp != nil {
		return resp, nil
	}
	if idx == 0 {
		return &schema.Message{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   "call_nl2chart",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      "nl2chart",
					Arguments: `{"nl":"统计华东区销售额"}`,
				},
			}},
		}, nil
	}
	return &schema.Message{Role: schema.Assistant, Content: m.finalContent}, nil
}

func (m *agentFakeModel) Stream(_ context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	msg, err := m.Generate(context.Background(), in, opts...)
	sw.Send(msg, err)
	sw.Close()
	return sr, nil
}

func (m *agentFakeModel) GetType() string { return "agentFakeModel" }

func (m *agentFakeModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callCount
}

// fakeExecutor 返回固定查询结果，实现 datasource.Executor。
type fakeExecutor struct {
	result *datasource.QueryResult
}

func (f *fakeExecutor) Query(_ context.Context, _ string) (*datasource.QueryResult, error) {
	return f.result, nil
}

// fakeMetaProvider 返回固定的表元数据，实现 datasource.MetaProvider。
type fakeMetaProvider struct {
	tables []*datasource.TableMeta
}

func (f *fakeMetaProvider) GetTables(_ context.Context) ([]*datasource.TableMeta, error) {
	return f.tables, nil
}

// fakeMetaCache 返回固定的 manifest 与表元数据，实现 datasource.MetaCache。
type fakeMetaCache struct {
	manifests []*datasource.TableManifest
	tables    []*datasource.TableMeta
}

func (f *fakeMetaCache) GetManifest(_ context.Context) ([]*datasource.TableManifest, error) {
	return f.manifests, nil
}

func (f *fakeMetaCache) GetTablesByNames(_ context.Context, names []string) ([]*datasource.TableMeta, error) {
	want := make(map[string]bool)
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}
	var result []*datasource.TableMeta
	for _, t := range f.tables {
		if want[strings.ToLower(t.Name)] {
			result = append(result, t)
		}
	}
	return result, nil
}

func (f *fakeMetaCache) GetAllTables(_ context.Context) ([]*datasource.TableMeta, error) {
	return f.tables, nil
}

func (f *fakeMetaCache) Refresh(_ context.Context) error {
	return nil
}

// agentTestConfig 构造 agent 测试使用的极简配置：BaseURL 指向本机空端口，
// 因模型与数据源均注入 fake，不会发起真实网络请求。
func agentTestConfig() *config.Config {
	return &config.Config{
		Model: config.ModelConfig{
			Provider:    "openai-compatible",
			BaseURL:     "http://127.0.0.1:0",
			APIKey:      "fake",
			Name:        "fake",
			Temperature: 0.1,
		},
		Retry: config.RetryConfig{MaxAttempts: 0},
	}
}

// newAgentFakes 构造 sales 表的元数据、固定查询结果与对应缓存。
func newAgentFakes() (*fakeMetaProvider, *fakeExecutor, *fakeMetaCache) {
	tables := []*datasource.TableMeta{
		{
			Schema:  "nl2chart_demo",
			Name:    "sales",
			Comment: "销售明细表",
			Columns: []*datasource.ColumnMeta{
				{Name: "region", DataType: "varchar", ColumnType: datasource.ColumnTypeString, Comment: "区域"},
				{Name: "amount", DataType: "decimal", ColumnType: datasource.ColumnTypeNumber, Comment: "销售额"},
			},
		},
	}
	manifests := []*datasource.TableManifest{
		{Schema: "nl2chart_demo", Name: "sales", Comment: "销售明细表", ColumnCount: 2, ColumnKeywords: []string{"区域", "销售额"}},
	}
	exec := &fakeExecutor{
		result: &datasource.QueryResult{
			Columns:    []string{"region", "amount"},
			Types:      []datasource.ColumnType{datasource.ColumnTypeString, datasource.ColumnTypeNumber},
			Rows:       [][]any{{"华东", float64(128000)}},
			TotalCount: 1,
		},
	}
	return &fakeMetaProvider{tables: tables}, exec, &fakeMetaCache{manifests: manifests, tables: tables}
}

// buildAgent 构建注入全部 fake 依赖的 ChatModelAgent，构建失败即终止测试。
func buildAgent(t *testing.T, agentModel *agentFakeModel, pipelineModel *pipelineFakeModel) *adk.ChatModelAgent {
	t.Helper()
	meta, exec, mc := newAgentFakes()
	ag, err := NewWithDeps(context.Background(), agentTestConfig(), Dependencies{
		AgentModel: agentModel,
		PipelineDeps: pipeline.Dependencies{
			ChatModel:    pipelineModel,
			MetaProvider: meta,
			Executor:     exec,
			MetaCache:    mc,
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return ag
}

// assistantContents 收集事件流中所有助手角色的消息文本，遇到错误事件即终止测试。
func assistantContents(t *testing.T, iter *adk.AsyncIterator[*adk.AgentEvent]) []string {
	t.Helper()
	var contents []string
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			t.Fatalf("agent event error: %v", ev.Err)
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil {
			continue
		}
		mo := ev.Output.MessageOutput
		if mo.Role == schema.Assistant && mo.Message != nil {
			contents = append(contents, mo.Message.Content)
		}
	}
	return contents
}

// TestNewWithDeps 验证注入依赖后 NewWithDeps 构建成功，且智能体的
// 名称与描述符合配置。
func TestNewWithDeps(t *testing.T) {
	ag := buildAgent(t, &agentFakeModel{finalContent: "ok"}, &pipelineFakeModel{})
	if got := ag.Name(context.Background()); got != "nl2chart_agent" {
		t.Errorf("Name() = %q, want %q", got, "nl2chart_agent")
	}
	if got := ag.Description(context.Background()); got == "" {
		t.Error("Description() = empty, want non-empty")
	}
}

// TestUnrelatedReply 验证无关输入的固定话术常量与系统提示词要求一致：
// 常量非空，且指令中包含"无关输入只回复固定话术"的约束。
func TestUnrelatedReply(t *testing.T) {
	if strings.TrimSpace(unrelatedReply) == "" {
		t.Fatal("unrelatedReply should not be empty")
	}
	if !strings.Contains(agentInstruction, unrelatedReply) {
		t.Error("agentInstruction should embed unrelatedReply for unrelated input")
	}
	if !strings.Contains(agentInstruction, "无关") || !strings.Contains(agentInstruction, "不要调用工具") {
		t.Error("agentInstruction should instruct not to call tools for unrelated input")
	}
}

// TestAgentInstructionClarifyTerminate 验证澄清指令中明确「用户拒绝提供必要
// 信息（如时间范围）即终止、不得继续追问或再次调用工具」的规则。
func TestAgentInstructionClarifyTerminate(t *testing.T) {
	if !strings.Contains(agentInstruction, "拒绝提供必要信息") {
		t.Error("agentInstruction should mention refusal of required information")
	}
	if !strings.Contains(agentInstruction, "不得继续追问") {
		t.Error("agentInstruction should forbid further questioning on refusal")
	}
	if !strings.Contains(agentInstruction, "不得再次调用工具") {
		t.Error("agentInstruction should forbid another tool call on refusal")
	}
}

// TestAgentConversation 验证完整会话链路：模型首轮 tool_call → pipeline 执行
// 产出 option → 模型第二轮生成总结文本；同时确认 pipeline 的图表生成分支被调用。
func TestAgentConversation(t *testing.T) {
	const finalText = "已为你生成华东区销售额统计图表（柱状图）"
	agentModel := &agentFakeModel{finalContent: finalText}
	pipelineModel := &pipelineFakeModel{}
	ag := buildAgent(t, agentModel, pipelineModel)

	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag})
	iter := runner.Query(context.Background(), "统计华东区销售额")

	contents := assistantContents(t, iter)
	found := false
	for _, c := range contents {
		if c == finalText {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected assistant event with content %q, got %v", finalText, contents)
	}
	if !pipelineModel.hit("option_gen") {
		t.Error("expected option_gen (数据可视化专家) branch invoked in pipeline")
	}
}

// TestAgentClarification 验证澄清流转：pipeline 返回 clarification 问题后，
// agent 第二轮总结文本携带澄清问题内容，证明澄清问题经 Agent 对话流传递。
func TestAgentClarification(t *testing.T) {
	agentModel := &agentFakeModel{finalContent: "需要你补充：请选择时间范围、请选择分组维度"}
	pipelineModel := &pipelineFakeModel{
		clarifyJSON: `{"clear": false, "questions": ["请选择时间范围：近6个月或近1年？", "请选择分组维度：区域或产品？"], "candidate_tables": ["sales"]}`,
	}
	ag := buildAgent(t, agentModel, pipelineModel)

	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag})
	iter := runner.Query(context.Background(), "统计华东区销售额")

	contents := assistantContents(t, iter)
	found := false
	for _, c := range contents {
		if strings.Contains(c, "请选择时间范围") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected assistant event to carry clarification question text, got %v", contents)
	}
	if agentModel.calls() < 2 {
		t.Errorf("agent model calls = %d, want >= 2 (tool_call round then final round)", agentModel.calls())
	}
}

// TestAgentMultiTurnAbandonClarification 集成验证用户忽略澄清问题直接换话题：
// "算了，统计华南区销售额"不会被当作对旧问题的回答，中间件按新请求透传，
// pipeline 收到的是华南区新请求而非被污染的旧请求上下文。
func TestAgentMultiTurnAbandonClarification(t *testing.T) {
	agentModel := &agentFakeModel{
		script: []*schema.Message{
			// 第 1 次调用：第一段发起华东区请求
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_1",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"统计华东区销售额"}`,
					},
				}},
			},
			// 第 2 次调用：把工具返回的澄清问题转发给用户
			schema.AssistantMessage("需要你补充：请选择时间范围、请选择分组维度", nil),
			// 第 3 次调用：用户放弃澄清换话题，模型按新请求构造工具参数
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_2",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"统计华南区销售额"}`,
					},
				}},
			},
			// 第 4 次调用：总结新请求图表要点
			schema.AssistantMessage("已为你生成华南区销售额图表", nil),
		},
	}
	pipelineModel := &pipelineFakeModel{
		clarifyJSON:   `{"clear": false, "questions": ["请选择时间范围：近6个月或近1年？", "请选择分组维度：区域或产品？"], "candidate_tables": ["sales"]}`,
		clearKeywords: []string{"华南区"},
	}
	ag := buildAgent(t, agentModel, pipelineModel)
	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag})

	// 第一轮：华东区请求，pipeline 返回澄清问题
	var allMessages []*schema.Message
	allMessages = append(allMessages, schema.UserMessage("统计华东区销售额"))
	allMessages = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第二轮：用户放弃澄清直接换话题；中间件不得把该消息记为澄清回答
	allMessages = append(allMessages, schema.UserMessage("算了，统计华南区销售额"))
	_ = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第二轮 pipeline 澄清节点输入（调用序号 1）应只含华南区新请求
	if !pipelineModel.inputsContain(1, "统计华南区销售额") {
		t.Errorf("round-2 clarify input should carry the new request NL")
	}
	if !pipelineModel.inputsLack(1, "华东区") {
		t.Errorf("round-2 clarify input should not carry the abandoned request context")
	}
	// 新请求直接收敛并走到图表生成链路
	if !pipelineModel.hit("option_gen") {
		t.Error("expected option_gen (数据可视化专家) branch invoked after abandoning clarification")
	}
}

// TestAgentMultiTurnKeepsRewrittenNL 集成验证模型在澄清后续轮把段内请求改写
// 合并成新 nl（"统计2025年全年的销售类别"不含原始请求"统计今年的销售类别"
// 子串）时，好改写不被回退覆盖：pipeline 收到的用户请求是改写后的完整请求。
func TestAgentMultiTurnKeepsRewrittenNL(t *testing.T) {
	agentModel := &agentFakeModel{
		script: []*schema.Message{
			// 第 1 次调用：发起原始请求（含"今年"的歧义表述）
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_1",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"统计今年的销售类别"}`,
					},
				}},
			},
			// 第 2 次调用：把澄清问题转发给用户
			schema.AssistantMessage("需要你补充：请明确需要统计的指标；请确认'今年'的时间范围", nil),
			// 第 3 次调用：用户回答后，模型把答案合并进 nl 改写为完整请求
			{
				Role: schema.Assistant,
				ToolCalls: []schema.ToolCall{{
					ID:   "call_2",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "nl2chart",
						Arguments: `{"nl":"统计2025年全年的销售类别"}`,
					},
				}},
			},
			// 第 4 次调用：总结图表要点
			schema.AssistantMessage("已为你生成销售类别统计图", nil),
		},
	}
	pipelineModel := &pipelineFakeModel{
		clarifyJSON: `{"clear": false, "questions": ["请明确需要统计的指标，例如按销售类别统计销售额还是销售数量？", "请确认'今年'是指当前自然年（2025年）吗？"], "candidate_tables": ["sales"]}`,
		// 改写后的请求包含"2025年"，即认为澄清已完成；原始请求不含，需要澄清
		clearKeywords: []string{"2025年"},
	}
	ag := buildAgent(t, agentModel, pipelineModel)
	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: ag})

	// 第一轮：原始请求未消歧，pipeline 返回澄清问题
	var allMessages []*schema.Message
	allMessages = append(allMessages, schema.UserMessage("统计今年的销售类别"))
	allMessages = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第二轮：用户补充澄清信息，模型调用工具时携带改写合并后的 nl
	allMessages = append(allMessages, schema.UserMessage("按销售类别统计，2025年全年"))
	_ = roundMessages(t, runner.Run(context.Background(), allMessages), allMessages)

	// 第二轮 pipeline 澄清节点输入（调用序号 1）应为改写后的完整请求
	if !pipelineModel.inputsContain(1, "统计2025年全年的销售类别") {
		t.Errorf("round-2 clarify input should carry the rewritten merged NL")
	}
	if !pipelineModel.inputsLack(1, "统计今年的销售类别") {
		t.Errorf("round-2 clarify input should not be overwritten back to the original request")
	}
	// 改写后的请求直接收敛并走到图表生成链路
	if !pipelineModel.hit("option_gen") {
		t.Error("expected option_gen (数据可视化专家) branch invoked after merging clarifications into NL")
	}
}
