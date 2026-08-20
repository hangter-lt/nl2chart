package pipeline

import (
	"nl2chart/chart"
	"nl2chart/pipeline/nodes"
)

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
	// OutputTable 表示输出结构化表格数据（列名 + 行数据）。
	OutputTable OutputKind = "table"
	// OutputRaw 表示直接输出查询结果（单值 / 键值对 / 数组）。
	OutputRaw OutputKind = "raw"
)

// TableData 表格输出负载：从 QueryResult 确定性映射，独立于 datasource 内部结构。
type TableData struct {
	// Columns 结果集的列名列表。
	Columns []string `json:"columns"`
	// Types 每列对应的数据类型分类，与 Columns 一一对应。
	Types []string `json:"types,omitempty"`
	// Rows 结果集的数据行，每行是与列一一对应的值切片。
	Rows [][]any `json:"rows"`
	// TotalCount 查询返回的行数（超过上限时等于上限值）。
	TotalCount int64 `json:"total_count,omitempty"`
	// Truncated 表示结果是否因超过最大行数而被截断。
	Truncated bool `json:"truncated,omitempty"`
}

// PipelineOutput 是流水线的统一出口：携带图表配置（Kind 为 option）、
// 结构化表格（Kind 为 table）、直接结果（Kind 为 raw），或澄清问题列表
// （Kind 为 clarification）。
type PipelineOutput struct {
	Kind      OutputKind           `json:"kind"`                // Kind 输出类型。
	Option    *chart.EChartsOption `json:"option,omitempty"`    // Option 图表配置，仅 option 类型时非空。
	Table     *TableData           `json:"table,omitempty"`     // Table 表格数据，仅 table 类型时非空。
	Raw       any                  `json:"raw,omitempty"`       // Raw 直接结果，仅 raw 类型时非空。
	Insight   *nodes.Insight       `json:"insight,omitempty"`   // Insight 数据洞察（摘要+要点），仅 option/table 类型时可能非空。
	Questions []string             `json:"questions,omitempty"` // Questions 澄清问题，仅 clarification 类型时非空。
}
