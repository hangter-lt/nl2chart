# 项目 TODO（人与 Agent 共同维护）

> 本文件由人与 Agent 共同维护：Agent 完成任务后同步勾选状态并在 PR 说明中引用条目编号；人可随时新增条目。
> 状态：⬜ 待办 / 🔄 进行中 / ✅ 已完成 / 🚫 已废弃（被其他决策取代）
> 优先级沿用项目约定：P0（阻断/安全） > P1（近期交付） > P2（增强） > P3（远期/低优先）
> 新增条目请注明来源（.trae 下文档路径），方便后续追溯。

---

## 零、灵机一现（人工维护）

- [ ] 1. 根据已知表给统计建议
- [ ] 2. 支持输出表格
- [ ] 3. SQL防超时，防内容过多


## 一、近期遗留优化（已实施方案的收尾项，改动小、收益明确）

### A. Agent 请求分段方案遗留 — 来源：[documents/AB-agent-request-segmentation.md](.trae/documents/AB-agent-request-segmentation.md#L208-L217)
> 主方案（段边界重建 + 指令约束）已实现；以下为文档明确记录"后续处理，已记录不实现"的项。

- [x] **A-1 中间件 Contains 启发式会丢弃模型写得更好的 nl（P1）**
  - 澄清后续轮中，模型若把段内请求改写合并成新 nl（如 `统计2025年全年的销售类别` 不包含原文子串 `统计今年的销售类别`），`strings.Contains` 判定失败会把 nl 覆盖回段内 firstUser，好改写被丢弃（`logs/llm_2026-08-13.log` 第 8-9 行实证）。
  - 已实现：`agent/history.go` 以重叠率启发式替换 Contains——仅当模型 nl 为空或与段内原始请求去重字符重叠率 < 0.3 时才回退为 firstUser；改写合并出的完整请求予以保留；配套单测 + 集成测试。

- [x] **A-2 饼图等无轴图表的坐标轴校验过严（P1）**
  - `chart/option.go` 强制要求 `xAxis`/`yAxis` 非空（`requiredFields` 第 41 行、`validateAxis` 第 67 行），饼图语义上无需坐标轴，模型首次生成"无轴饼图"被拒，只能靠 `xAxis:{show:false}` 规避。
  - 已实现：对 pie/funnel/radar 放宽校验（xAxis/yAxis 可省略，显式提供时仍校验取值），配套测试与 option_gen 提示词同步更新。

- [ ] **A-3 原地修改上一张图（图表编辑/替换）（P2）**
  - "换成饼图"这类指令目前一律按"新段新图"处理（旧图保留、新增一张），不做原地修改。
  - 需先设计图表身份标识与修改语义，再实现；与 Backlog B2-3 同主题。

- [x] **A-4 用户忽略澄清问题直接换话题的判定（P2）**
  - 用户如"算了，统计华南区销售额"，该消息会被当作对 pending 问题的回答记录进 QA，确定性解析无法区分"回答"与"放弃"。
  - 已实现：`agent/history.go` 新增前缀启发式（`abandonMarkers`：算了/换一个/换个/不用了/不要了/不问了），`buildConversation` 对放弃消息不记入 QA，清除 pendingQ 并以去语气词后的内容重置为新请求；配套单测 + 集成测试。

## 二、已规划未实现（有现成设计文档，可直接开工）

### C. B15 Few-shot 示例增强（P2）— 来源：[documents/B15-few-shot-优化.md](.trae/documents/B15-few-shot-优化.md)
> 全仓库 `few-shot|few_shot|fewshot` 零匹配，未实现；计划含完整设计与测试方案。B15-4 评估依赖 eval runner（另起任务）。

- [ ] C-1 新建 `docs/sample/fewshot_nl2sql.json`（~9 条 curated 示例，覆盖单表聚合+时间过滤、多表 JOIN、NULL 过滤对症 TC-010、跨域关联对症 TC-024 等）
- [ ] C-2 新建 `docs/sample/fewshot_option.json`（bar/line/pie/scatter 各 1 条）
- [ ] C-3 新建 `pipeline/nodes/fewshot.go`：加载器 + `SelectNl2sqlExamples`（按候选表交集打分）+ 消息构建
- [ ] C-4 `config/config.go` 新增 `FewshotConfig`（enable 默认 false、路径、max_nl2sql=3）+ `config.yaml` 示例
- [ ] C-5 `pipeline/nodes/nl2sql.go` 注入 few-shot（template 增 `fewshot` placeholder，失败仅 warn 不阻断）
- [ ] C-6 `pipeline/nodes/option_gen.go` 固定注入 4 条 option 示例
- [ ] C-7 单测 `pipeline/nodes/fewshot_test.go` + 回归（enable=false 时消息序列不变）


## 三、Backlog 未完成项（来源：[.trae/specs/tasks.md](.trae/specs/tasks.md#L46-L142)）

### D. B4 HTTP API 服务（P1）
- [ ] D-1 薄 HTTP 层（Gin）：POST /api/query
- [ ] D-2 错误码与异常响应规范（含澄清交互退化为两步 API 交互）

### E. B18 多数据源与白名单表过滤（P1）— tasks.md 有 9 个子任务明细
- [ ] E-1 配置层改造：多数据源结构 `datasources: []SourceConfig`，保留旧 `datasource` 字段向后兼容
- [ ] E-2 `include_tables` 白名单约定（`db.table` / `*` 通配 / 空=全量）
- [ ] E-3 配置校验（name 唯一、type 支持集合、白名单格式、默认数据源标记）
- [ ] E-4 datasource 注册表：按名称路由，`NewMySQL` 多实例、统一 Close、按名取 MetaProvider/Executor
- [ ] E-5 `datasource/meta.go` 白名单过滤（schemas 限定 + include_tables 交集）
- [ ] E-6 `pipeline/types.go` `Query.DataSource` 字段 + 节点按数据源选用
- [ ] E-7 MetaCache 多数据源适配（缓存文件按 `数据源名-schema` 隔离）
- [ ] E-8 配置示例与 TUTORIAL 文档更新
- [ ] E-9 测试覆盖（旧配置兼容、多源多 schema、通配解析、校验失败用例）

### F. B2 对话式多轮修改（P1，部分）
- [ ] F-1 B2-2 上下文管理：历史问题/结果/图表浓缩注入提示词
- [ ] F-2 B2-3 变更指令识别（"换成柱状图"、"只看华东区"）——与 A-3（改旧图）联动设计

### G. B16 默认 chart 规格与按数据结构选图（P2）
- [ ] G-1 "查询结果结构→图表类型"映射规则（时间+单指标→line，类别+单指标→bar，占比→pie，多指标→grouped bar/line，两数值列→scatter）
- [ ] G-2 默认规格兜底接入 option_gen 校验与重试链路
- [ ] G-3 默认规格定义（类型/配色/标题/必填项填充）——可与 A-2 坐标轴校验一并设计

### H. B17 非图表类需求直接输出结果（P2）
- [ ] H-1 clarify 输出扩展 need_chart 标记，识别纯数值问答/列表查询
- [ ] H-2 PipelineOutput 新增 result kind（直接携带查询结果，跳过 option_gen）
- [ ] H-3 图拓扑：execute 后按 need_chart 分支
- [ ] H-4 边界策略（默认图表化可配置、混合需求处理）

### I. B10 评测体系（P2）
- [ ] I-1 测试集（问题→期望 SQL/option）建设（现 `docs/sample/test_cases.json` 25 TC，pass_rate=92%，TC-010/TC-024 失败）
- [ ] I-2 效果评估与回归机制（eval runner，B15-4 依赖此项）

### J. B13 业务语义与字段别名增强（P2）
- [ ] J-1 语义层 / 数据字典 / 向量检索机制设计
- [ ] J-2 字段别名与口径映射能力实现

### K. B6 PostgreSQL 数据源（P2）
- [ ] K-1 datasource 新增 pg 实现（pgx）
- [ ] K-2 information_schema 适配 + EXPLAIN 预检

### L. B8 图表类型与主题扩展（P2）
- [ ] L-1 更多图表类型与自定义配色/主题/模板

### M. B5 大数据量处理（P2）
- [ ] M-1 服务端预聚合（均值/分布摘要）策略设计
- [ ] M-2 采样与 SQL 强制聚合引导

### N. B11 缓存（P3）
- [ ] N-1 SQL 结果 / option 结果缓存（按问题 hash）
