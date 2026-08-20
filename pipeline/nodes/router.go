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
	"github.com/cloudwego/eino/components/prompt"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
)

// 路由模式常量：请求复杂度分类结果，决定走 SQL 查询链路还是 Python 沙箱链路。
const (
	ModeSQL    = "sql"    // ModeSQL 简单需求，走 nl2sql → execute 现有链路。
	ModePython = "python" // ModePython 复杂需求，走 gen_queries → fetch_data → gen_analysis → sandbox_exec 沙箱链路。
)

// 呈现形式常量：无用户显式意图时，由 LLM 按数据形态与请求语义判定输出形态。
const (
	PresentChart = "chart" // PresentChart 图表输出（ECharts option）。
	PresentTable = "table" // PresentTable 表格输出（结构化列名 + 行数据）。
	PresentRaw   = "raw"   // PresentRaw 直接结果输出（单值 / 键值对 / 数组）。
)

// routerSystemPrompt 是 Router 节点的系统提示，要求 LLM 判断请求复杂度与
// 呈现形式，输出 {"mode", "present", "reason"} 形式的 JSON 路由结果。
const routerSystemPrompt = `你是数据可视化系统的需求路由专家。请基于用户请求与可用的表结构，判断该请求适合用 SQL 查询完成，还是必须由 Python 脚本做复杂分析，并决定结果的呈现形式。

以下情形应判定为 "mode: python"：
- 涉及统计或机器学习算法：相关性分析、聚类（如 KMeans）、回归分析、主成分分析、异常检测等
- 需要滑动窗口统计（滚动平均/移动平均）、透视表、分组后二次计算等 SQL 难以表达的分析
- 需要多步数据转换、标准化或复杂算法实现

其余常见的聚合、筛选与分组统计（SUM/COUNT/AVG、GROUP BY、时间范围筛选等）应判定为 "mode: sql"。

呈现形式 "present" 取值只能是 "chart"、"table" 或 "raw"，按以下规则判断：
- 用户明确要求画图/图表（如"画图""图表""柱状图""趋势图"）→ "chart"，即使数据是明细也要以用户要求为准
- 用户明确要求列表/表格/明细/清单 → "table"
- 用户询问单个数值（如"总额""总数""平均值""最大值""最小值""中位数"）→ "raw"
- 无明确要求时，按数据形态判断：
  - 聚合结果有趋势、对比、占比、分布等可视化价值 → "chart"
  - 明细、枚举类数据列表（如订单明细、配置项）无可视化价值 → "table"
  - 结果本身是单个数值或极简键值对 → "raw"

请输出一个 JSON 对象，且必须恰好包含三个字段：
- "mode"：字符串，取值只能是 "sql" 或 "python"
- "present"：字符串，取值只能是 "chart"、"table" 或 "raw"
- "reason"：字符串，简要说明该请求为何走 sql/python 路线以及选择该呈现形式的原因

只输出 JSON 对象本身，不要使用 markdown 代码块，不要附带任何解释。`

// routerResult 是 Router 节点要求 LLM 返回的结构化输出：路由模式、呈现形式与其判定理由。
type routerResult struct {
	Mode    string `json:"mode"`
	Present string `json:"present"`
	Reason  string `json:"reason"`
}

// complexityKeywords 是需要走 Python 沙箱的复杂度关键词列表（中英文混用），
// 在 LLM 输出非法时作为关键词规则兜底的判定依据。
var complexityKeywords = []string{
	"相关性", "correlation",
	"聚类", "cluster", "kmeans", "k-means",
	"回归", "regression",
	"滚动平均", "移动平均", "moving average", "rolling",
	"透视", "pivot",
	"主成分", "pca",
	"异常检测", "anomaly",
}

// chartExplicitKeywords 图表强意图词：请求命中时强制呈现为图表，优先于 LLM
// 判定与数据形态（用户显式要求必须被满足）。
var chartExplicitKeywords = []string{
	"画图", "图表", "可视化", "柱状图", "折线图", "饼图", "趋势图",
	"散点图", "分布图", "面积图", "雷达图", "漏斗图",
}

// tableExplicitKeywords 表格强意图词：请求命中时强制呈现为表格。
var tableExplicitKeywords = []string{
	"列表", "表格", "明细", "清单", "一览表",
}

// RouterNode 是需求复杂度路由节点：结合用户请求、澄清历史与候选表 manifest，
// 由 LLM 判断需求适合走 SQL 查询链路还是 Python 沙箱链路，输出写入 State。
type RouterNode struct {
	cm        model.BaseChatModel
	cfg       *config.Config
	template  prompt.ChatTemplate
	metaCache datasource.MetaCache
}

// NewRouter 创建 Router 节点，并预置系统提示、manifest 占位与历史占位的
// 聊天模板。元数据缓存必须提供，聊天模型可注入或按配置创建。
func NewRouter(ctx context.Context, cfg *config.Config, metaCache datasource.MetaCache, chatModel ...model.BaseChatModel) (*RouterNode, error) {
	if metaCache == nil {
		return nil, errors.New("router: meta cache is nil")
	}
	cm, err := resolveChatModel(ctx, cfg, chatModel...)
	if err != nil {
		return nil, fmt.Errorf("router: create chat model: %w", err)
	}

	template := prompt.FromMessages(schema.FString,
		schema.SystemMessage(routerSystemPrompt+"\n\n数据库表概览（仅表头信息）：\n{manifest}"),
		schema.MessagesPlaceholder("history", true),
		schema.UserMessage("用户请求：{question}"),
	)

	return &RouterNode{cm: cm, cfg: cfg, template: template, metaCache: metaCache}, nil
}

// Invoke 判断请求复杂度：先按需加载候选表 manifest，再让 LLM 以结构化 JSON
// 输出路由结论（mode + reason），最后写入 State.Mode 与 State.Reason。
//
// LLM 分类失败（JSON 解析失败 / mode 越界 / 模型调用出错，且重试耗尽）时，
// 以关键词规则兜底；元数据加载等致命错误直接回退 sql 分支，不阻断主链路。
func (n *RouterNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.NL) == "" {
		return nil, errors.New("router: query.nl is empty")
	}

	manifests, err := n.loadManifests(ctx, st)
	if err != nil {
		// 元数据加载失败属致命错误，无法给出可靠分类：保守回退 sql 不阻断主链路。
		logLLM(ctx, "router", "fallback",
			slog.String("reason", "manifest load failed"),
			slog.String("error", err.Error()),
		)
		st.Mode = ModeSQL
		st.Present = classifyPresentByKeywords(st.NL)
		if p := explicitPresent(st.NL); p != "" {
			st.Present = p
		}
		st.Reason = fmt.Sprintf("router: load manifest failed, fallback to sql: %v", err)
		return st, nil
	}

	messages, err := n.template.Format(ctx, map[string]any{
		"manifest": formatManifest(manifests),
		"history":  buildQAMessages(st.History),
		"question": st.NL,
	})
	if err != nil {
		// 模板渲染失败同样视为致命错误：回退 sql 不阻断主链路。
		logLLM(ctx, "router", "fallback",
			slog.String("reason", "format template failed"),
			slog.String("error", err.Error()),
		)
		st.Mode = ModeSQL
		st.Present = classifyPresentByKeywords(st.NL)
		if p := explicitPresent(st.NL); p != "" {
			st.Present = p
		}
		st.Reason = fmt.Sprintf("router: format template failed, fallback to sql: %v", err)
		return st, nil
	}

	// generateOnce 执行一次分类尝试：日志、调用模型、解析与校验结构化输出。
	// retryHint 非空时作为补充消息告知模型上次被拒原因，引导其重新输出合法 JSON。
	generateOnce := func(ctx context.Context, baseMessages []*schema.Message, retryHint string) (*routerResult, error) {
		msgs := baseMessages
		if retryHint != "" {
			msgs = append(append([]*schema.Message{}, baseMessages...), schema.UserMessage(retryHint))
		}

		logLLM(ctx, "router", "request",
			slog.Int("message_count", len(msgs)),
			slog.String("user_request", st.NL),
			slog.Int("history", len(st.History)),
			slog.Bool("retry", retryHint != ""),
			slog.String("messages", messagesJSON(msgs)),
		)

		msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(float32(n.cfg.Model.Temperature)))
		if err != nil {
			logLLM(ctx, "router", "error", slog.String("error", err.Error()))
			return nil, fmt.Errorf("router: generate: %w", err)
		}

		// 模型输出可能包裹 markdown 代码块，先用 extractJSON 提取后再解析。
		var out routerResult
		if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &out); err != nil {
			logLLM(ctx, "router", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("router: parse model output as JSON: %w", err)
		}

		// mode 做小写归一化后校验，越界视为本次尝试失败触发重试。
		out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
		if out.Mode != ModeSQL && out.Mode != ModePython {
			logLLM(ctx, "router", "response_invalid", slog.String("raw", msg.Content), slog.String("mode", out.Mode))
			return nil, fmt.Errorf("router: invalid mode %q, want sql or python", out.Mode)
		}

		// present 做小写归一化后校验：缺失或越界时回退默认 chart（保持既有
		// 图表输出行为，不视为失败触发重试）。
		out.Present = strings.ToLower(strings.TrimSpace(out.Present))
		if out.Present != PresentChart && out.Present != PresentTable && out.Present != PresentRaw {
			out.Present = PresentChart
		}

		logLLM(ctx, "router", "response",
			slog.String("raw", msg.Content),
			slog.String("mode", out.Mode),
			slog.String("present", out.Present),
			slog.String("reason", truncate(out.Reason, 300)),
		)
		return &out, nil
	}

	out, attempts, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, time.Duration(n.cfg.Retry.InitialBackoff), func(ctx context.Context, lastErr error) (*routerResult, error) {
		retryHint := ""
		if lastErr != nil {
			retryHint = fmt.Sprintf("上一次的输出被拒绝：%v。请只输出一个合法的 JSON 对象 {\"mode\": \"sql\" 或 \"python\", \"present\": \"chart\" 或 \"table\" 或 \"raw\", \"reason\": string}。", lastErr)
		}
		return generateOnce(ctx, messages, retryHint)
	})
	if err != nil {
		// 重试耗尽仍失败：按关键词规则兜底（命中复杂度关键词 → python，否则 → sql），
		// 保证 Router 自身失败时主链路依然可用。
		logLLM(ctx, "router", "fallback",
			slog.String("reason", "classification failed"),
			slog.Int("attempts", attempts),
			slog.String("error", err.Error()),
		)
		st.Mode = classifyByKeywords(st.NL)
		st.Present = classifyPresentByKeywords(st.NL)
		// 兜底后同样应用用户显式意图硬覆盖，保证一致性。
		if p := explicitPresent(st.NL); p != "" {
			st.Present = p
		}
		st.Reason = fmt.Sprintf("router: llm classification failed (%v), fallback by keywords", err)
		return st, nil
	}

	logLLM(ctx, "router", "done", slog.Int("attempts", attempts))
	st.Mode = out.Mode
	st.Present = out.Present
	st.Reason = out.Reason
	// 用户显式意图硬覆盖：请求命中强意图词时以用户为准，覆盖 LLM 判定
	// （如用户强制出图但 LLM 判定 table/raw，仍输出图）。
	if p := explicitPresent(st.NL); p != "" {
		st.Present = p
	}
	return st, nil
}

// loadManifests 按需加载表 manifest 头信息：有候选表时仅保留候选表的
// manifest（缩小提示上下文），无候选表时返回全量 manifest 兜底。
func (n *RouterNode) loadManifests(ctx context.Context, st *State) ([]*datasource.TableManifest, error) {
	manifests, err := n.metaCache.GetManifest(ctx)
	if err != nil {
		return nil, fmt.Errorf("router: load manifest: %w", err)
	}
	if len(st.CandidateTables) == 0 {
		return manifests, nil
	}

	want := make(map[string]bool, len(st.CandidateTables))
	for _, name := range st.CandidateTables {
		want[strings.ToLower(name)] = true
	}
	filtered := make([]*datasource.TableManifest, 0, len(st.CandidateTables))
	for _, m := range manifests {
		if want[strings.ToLower(m.Name)] {
			filtered = append(filtered, m)
		}
	}
	return filtered, nil
}

// classifyByKeywords 是关键词规则兜底函数：请求命中复杂度关键词时判定为
// python（复杂分析），否则判定为 sql（简单查询）。匹配大小写不敏感。
func classifyByKeywords(nl string) string {
	lower := strings.ToLower(nl)
	for _, kw := range complexityKeywords {
		if strings.Contains(lower, kw) {
			return ModePython
		}
	}
	return ModeSQL
}

// classifyPresentByKeywords 是呈现形式关键词兜底函数：命中图表词→chart、
// 表格词→table、单值强词→raw，否则默认 chart（保持既有图表输出行为）。
// 匹配大小写不敏感。
func classifyPresentByKeywords(nl string) string {
	lower := strings.ToLower(nl)
	for _, kw := range chartExplicitKeywords {
		if strings.Contains(lower, kw) {
			return PresentChart
		}
	}
	for _, kw := range tableExplicitKeywords {
		if strings.Contains(lower, kw) {
			return PresentTable
		}
	}
	for _, kw := range []string{"总额", "总数", "总计", "合计", "总和", "平均值", "平均", "最大值", "最小值", "中位数"} {
		if strings.Contains(lower, kw) {
			return PresentRaw
		}
	}
	// "总销售额""总销量"等以"总"开头的单值问询同样判 raw；"统计"等以其他
	// 字开头不受影响，兜底场景下可接受的极少数误判（如"总部"）由
	// option_gen 的数据驱动降级兜底。
	if strings.HasPrefix(lower, "总") {
		return PresentRaw
	}
	return PresentChart
}

// explicitPresent 检测用户请求中的显式强意图词，返回强制呈现形式；未命中
// 返回空串。图表强词优先于表格强词（如"表格里画图"→chart），单值类意图
// 交由 LLM prompt 判断，不在此强覆盖以避免"平均"等词误伤。匹配大小写不敏感。
func explicitPresent(nl string) string {
	lower := strings.ToLower(nl)
	for _, kw := range chartExplicitKeywords {
		if strings.Contains(lower, kw) {
			return PresentChart
		}
	}
	for _, kw := range tableExplicitKeywords {
		if strings.Contains(lower, kw) {
			return PresentTable
		}
	}
	return ""
}
