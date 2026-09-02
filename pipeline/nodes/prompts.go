package nodes

// 本文件集中存放跨节点复用的提示词片段与模型参数辅助函数，
// 保证各节点提示词口径一致、避免文案漂移。

// jsonOnlySuffix 是所有要求结构化 JSON 输出的系统提示的公共尾缀。
// 保留小写 "json" 字面量，以满足 DeepSeek 在 response_format=json_object
// 模式下对 prompt 必须包含 "json" 关键字的要求。
const jsonOnlySuffix = "只输出 JSON（json）对象本身，不要使用 markdown 代码块，不要附带任何解释。"

// presentClassificationRules 是呈现形式（chart/table/raw）的统一判定规则文本。
// 同时被 Router 与 OptionGen 的系统提示引用，保证两处规则口径一致、不漂移。
const presentClassificationRules = `呈现形式取值只能是 "chart"、"table" 或 "raw"，按以下规则判断：
- 用户明确要求画图/图表（如"画图""图表""柱状图""趋势图"）→ "chart"，即使数据是明细也要以用户要求为准（用户显式意图为最高优先级）
- 用户明确要求列表/表格/明细/清单 → "table"
- 用户询问单个数值（如"总额""总数""平均值""最大值""最小值""中位数"）→ "raw"
- 无明确要求时按数据形态判断：
  - 聚合结果有趋势、对比、占比、分布等可视化价值 → "chart"
  - 明细、枚举类数据列表（如订单明细、配置项）无可视化价值 → "table"
  - 结果本身是单个数值或极简键值对 → "raw"`

// temperatureFor 返回指定节点的采样温度。确定性要求高的节点（路由分类、意图
// 澄清、SQL 生成、图表配置）固定用 0 温度以最大化输出一致性与可复现性；洞察、
// 分析脚本与表描述等允许一定随机性的节点沿用配置温度。
func temperatureFor(kind string, cfgTemperature float64) float32 {
	switch kind {
	case "router", "clarify", "nl2sql", "gen_queries", "option_gen":
		return 0
	default:
		return float32(cfgTemperature)
	}
}