package pipeline

import "nl2chart/chart"

// Query 是流水线的输入：一句自然语言请求，以及可选的多轮对话历史。
type Query struct {
	NL      string `json:"nl"`                // NL 用户的自然语言请求。
	History []QA   `json:"history,omitempty"` // History 多轮对话历史，供 LLM 参考上下文。
}

// QA 表示一轮对话（一个问题及其回答），用于组装模型对话历史。
type QA struct {
	Question string `json:"question"` // Question 用户提问。
	Answer   string `json:"answer"`   // Answer 对上一问的回答。
}

// OutputKind 标识流水线输出结果的类型。
type OutputKind string

const (
	// OutputOption 表示输出可直接用于前端渲染的图表配置。
	OutputOption OutputKind = "option"
	// OutputClarification 表示意图不清晰，需要向用户澄清后才能继续。
	OutputClarification OutputKind = "clarification"
)

// PipelineOutput 是流水线的统一出口：要么携带图表配置（Kind 为 option），
// 要么携带澄清问题列表（Kind 为 clarification）。
type PipelineOutput struct {
	Kind      OutputKind           `json:"kind"`                // Kind 输出类型。
	Option    *chart.EChartsOption `json:"option,omitempty"`    // Option 图表配置，仅 option 类型时非空。
	Questions []string             `json:"questions,omitempty"` // Questions 澄清问题，仅 clarification 类型时非空。
}
