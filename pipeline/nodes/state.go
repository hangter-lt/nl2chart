// Package nodes 实现 NL2Chart 流水线中的各处理节点，以及节点间流转的
// 内部状态（State）。节点包括：意图澄清（Clarify）、自然语言转 SQL
// （Nl2Sql）、SQL 执行（Execute）与图表配置生成（OptionGen）。
package nodes

import (
	"context"
	"fmt"
	"time"

	"github.com/cloudwego/eino/components/model"

	"nl2chart/config"
	"nl2chart/datasource"
	modelpkg "nl2chart/model"
)

// ScriptQuery 携带目标数据源与 SQL 语句：查询必须显式声明 data_source，
// 执行节点按该字段路由到对应数据源执行。
type ScriptQuery struct {
	// DataSource 目标数据源名称（对应已注册数据源，禁止为空）。
	DataSource string `json:"data_source"`
	// SQL 该数据源本地方言的只读 SELECT 语句。
	SQL string `json:"sql"`
}

// State 是整张流水线各节点间流转的共享状态：从用户请求出发，依次携带
// 候选表名、生成的 SQL、查询结果等中间产物。
type State struct {
	NL              string                  `json:"nl"`                         // NL 用户的自然语言请求。
	History         []QA                    `json:"history,omitempty"`          // History 多轮对话历史。
	Clear           bool                    `json:"clear"`                      // Clear 意图是否足够清晰，由 clarify 节点判定。
	Questions       []string                `json:"questions,omitempty"`        // Questions 意图不清晰时向用户提出的澄清问题。
	CandidateTables []string                `json:"candidate_tables,omitempty"` // CandidateTables 候选表名列表（clarify 输出，nl2sql 按需加载明细）。
	SQL             ScriptQuery             `json:"sql,omitempty"`              // SQL nl2sql 节点生成的查询（携带目标数据源）。
	Reason          string                  `json:"reason,omitempty"`           // Reason 生成 SQL 时的理由说明。
	SqlAttempts     int                     `json:"sql_attempts,omitempty"`     // SqlAttempts 生成 SQL 实际尝试次数（含首次）。
	Mode            string                  `json:"mode,omitempty"`             // Mode 请求复杂度路由结果：sql（简单，走 nl2sql 链路）或 python（复杂，走沙箱脚本）。
	Present         string                  `json:"present,omitempty"`          // Present 呈现形式路由结果：chart/table/raw，由 router 判定，option_gen 可降级覆盖。
	Script          string                  `json:"script,omitempty"`           // Script gen_analysis 节点生成的 Python 脚本源码。
	ScriptReason    string                  `json:"script_reason,omitempty"`    // ScriptReason 生成脚本或查询时的理由说明。
	ScriptAttempts  int                     `json:"script_attempts,omitempty"`  // ScriptAttempts 生成脚本或查询实际尝试次数（含首次）。
	ScriptFile      string                  `json:"script_file,omitempty"`      // ScriptFile 宿主留痕脚本文件名（沙箱执行后留存，审计用）。
	ScriptQueries   []ScriptQuery           `json:"script_queries,omitempty"`   // ScriptQueries gen_queries 节点生成的只读 SELECT SQL 列表（各条携带目标数据源），供 fetch_data 节点取数。
	ScriptInputData []byte                  `json:"-"`                          // ScriptInputData fetch_data 节点聚合的输入数据，不序列化持久化。
	Result          *datasource.QueryResult `json:"result,omitempty"`           // Result SQL 执行得到的查询结果。
	CurrentTime     string                  `json:"-"`                          // CurrentTime 请求级当前时间快照标签，首个用到时间的节点惰性写入，全流水线复用，避免各节点时间戳漂移。
}

// resolveChatModel 解析要使用的聊天模型：显式传入的模型优先，否则按配置
// 新建一个模型实例。
func resolveChatModel(ctx context.Context, cfg *config.Config, provided ...model.BaseChatModel) (model.BaseChatModel, error) {
	if len(provided) > 0 && provided[0] != nil {
		return provided[0], nil
	}
	return modelpkg.New(ctx, &cfg.Model)
}

// nowTimeLabel 返回服务器本地当前时间的可读标签，形如
// "2006-08-20 14:30:00 (Asia/Shanghai)"。时区优先取 time.Local 的 IANA
// 名；无法解析为可读名（如容器未设 TZ、Windows 默认）时退化为数字偏移
// （如 +08:00），保证始终可读且无歧义。
func nowTimeLabel(now time.Time) string {
	return now.Format("2006-01-02 15:04:05") + " (" + localTimezoneLabel(now) + ")"
}

// localTimezoneLabel 返回当前时间的可读时区标签：优先 IANA 名（如
// Asia/Shanghai），不可得时退化为数字偏移（如 +08:00）。
func localTimezoneLabel(now time.Time) string {
	if loc := now.Location(); loc != nil {
		if name := loc.String(); name != "" && name != "Local" && name != "UTC" {
			return name
		}
	}
	_, offset := now.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	return fmt.Sprintf("%s%02d:%02d", sign, offset/3600, (offset%3600)/60)
}

// requestCurrentTime 返回请求级当前时间提示行（含 "当前时间：" 前缀）。
// 首次调用时基于 time.Now() 计算并写入 st.CurrentTime，同一请求内后续
// 节点复用该快照，保证整条流水线注入一致的时间，避免各节点时间戳漂移。
// 当 st 为 nil（不应发生）时退化为即时计算，保证不 panic。
func requestCurrentTime(st *State) string {
	if st == nil {
		return "当前时间：" + nowTimeLabel(time.Now())
	}
	if st.CurrentTime == "" {
		st.CurrentTime = nowTimeLabel(time.Now())
	}
	return "当前时间：" + st.CurrentTime
}
