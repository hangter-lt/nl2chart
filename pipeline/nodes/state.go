// Package nodes 实现 NL2Chart 流水线中的各处理节点，以及节点间流转的
// 内部状态（State）。节点包括：意图澄清（Clarify）、自然语言转 SQL
// （Nl2Sql）、SQL 执行（Execute）与图表配置生成（OptionGen）。
package nodes

import (
	"context"

	"github.com/cloudwego/eino/components/model"

	"nl2chart/config"
	"nl2chart/datasource"
	modelpkg "nl2chart/model"
)

// State 是整张流水线各节点间流转的共享状态：从用户请求出发，依次携带
// 候选表名、生成的 SQL、查询结果等中间产物。
type State struct {
	NL              string                  `json:"nl"`                         // NL 用户的自然语言请求。
	History         []QA                    `json:"history,omitempty"`          // History 多轮对话历史。
	Clear           bool                    `json:"clear"`                      // Clear 意图是否足够清晰，由 clarify 节点判定。
	Questions       []string                `json:"questions,omitempty"`        // Questions 意图不清晰时向用户提出的澄清问题。
	CandidateTables []string                `json:"candidate_tables,omitempty"` // CandidateTables 候选表名列表（clarify 输出，nl2sql 按需加载明细）。
	SQL             string                  `json:"sql,omitempty"`              // SQL nl2sql 节点生成的 SQL 语句。
	Reason          string                  `json:"reason,omitempty"`           // Reason 生成 SQL 时的理由说明。
	SqlAttempts     int                     `json:"sql_attempts,omitempty"`     // SqlAttempts 生成 SQL 实际尝试次数（含首次）。
	Result          *datasource.QueryResult `json:"result,omitempty"`           // Result SQL 执行得到的查询结果。
}

// resolveChatModel 解析要使用的聊天模型：显式传入的模型优先，否则按配置
// 新建一个模型实例。
func resolveChatModel(ctx context.Context, cfg *config.Config, provided ...model.BaseChatModel) (model.BaseChatModel, error) {
	if len(provided) > 0 && provided[0] != nil {
		return provided[0], nil
	}
	return modelpkg.New(ctx, &cfg.Model)
}
