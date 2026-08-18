# 项目 TODO（人与 Agent 共同维护）

> 本文件由人与 Agent 共同维护：Agent 完成任务后同步勾选状态并在 PR 说明中引用条目编号；人可随时新增条目。
> 状态：⬜ 待办 / 🔄 进行中 / ✅ 已完成 / 🚫 已废弃（被其他决策取代）
> 优先级沿用项目约定：P0（阻断/安全） > P1（近期交付） > P2（增强） > P3（远期/低优先）
> 新增条目请注明来源（.trae 下文档路径），方便后续追溯。

---

## 零、灵机一现（人工维护）

- [ ] 1. 根据已知表给统计建议,等前端完成后
- [x] 2. 支持输出表格（已由"数据直接展示"方案实现，见下方 H 项）
- [ ] 3. SQL防超时，防内容过多
- [ ] 4. 防注入
- [ ] 5. 单条sql走sql模式，多条时及跨库查询走脚本
- [ ] 6. SQL EXPLAIN 预检
- [ ] 7. 配置文件增加模式，默认严格模式，数据库仅支持查询权限，带编辑权限禁止使用，测试时可使用宽松模式
- [ ] 8. 结果解析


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
- [x] **D-3 Web 后端 HTTP API 服务（net/http + SSE，2026-08-14 已实施）**
  - 会话 JSON 文件持久化（`server/conversation.go`，临时文件 + os.Rename 原子替换）、Chat Runner（`server/chat.go`，助手文本增量差分 + tool result 事件）、REST/SSE Handler（`server/handler.go`、`server/sse.go`）、服务入口 `cmd/server/main.go`（优雅退出 + SPA fallback）；config 新增 `server:` 配置节（host/port/static_dir/data_dir）；build/vet/test 全绿。
  - 说明：与原 D-1 的 Gin 方案不同——按任务 spec 采用标准库 net/http 方法路由（Go 1.22+），未引入 Gin；接口形态为 REST 会话管理 + `POST /api/conversations/{id}/chat` SSE 流式对话。

### E. B18 多数据源与白名单表过滤（P1）— 🚫 已废弃（被下述 O 项 spec 取代）
> 原 B18 仅规划「MySQL 多实例 + include_tables 元数据收敛」；需求扩展为「多数据库类型（mysql/pg/ck）+ 多源同时载入 + 白名单强制模式」，整体由 [multi-datasource-whitelist](.trae/specs/multi-datasource-whitelist/spec.md) spec 取代，以下 E-1~E-9 不再单独实现。
- [x] E-1 配置层改造：多数据源结构 `datasources: []SourceConfig`（纳入 O 项；O 项按用户决策采用仅新结构，不做旧 `datasource` 向后兼容）
- [x] E-2 `include_tables` 白名单约定（`db.table` / `*` 通配 / 空=全量）（纳入 O 项）
- [x] E-3 配置校验（name 唯一、type 支持集合、白名单格式、默认数据源标记）（纳入 O 项）
- [x] E-4 datasource 注册表：按名称路由，`NewMySQL` 多实例、统一 Close、按名取 MetaProvider/Executor（纳入 O 项）
- [x] E-5 `datasource/meta.go` 白名单过滤（schemas 限定 + include_tables 交集）（纳入 O 项）
- [x] E-6 `pipeline/types.go` `Query.DataSource` 字段 + 节点按数据源选用（纳入 O 项）
- [x] E-7 MetaCache 多数据源适配（缓存文件按 `数据源名-schema` 隔离）（纳入 O 项）
- [x] E-8 配置示例与 TUTORIAL 文档更新（纳入 O 项）
- [x] E-9 测试覆盖（旧配置兼容、多源多 schema、通配解析、校验失败用例）（纳入 O 项）

### O. 多数据库类型 + 多数据源 + 白名单模式（P1）— 来源：[.trae/specs/multi-datasource-whitelist/spec.md](.trae/specs/multi-datasource-whitelist/spec.md)
> 支持 mysql/pg/ck 多数据库类型；系统同时载入多个数据源，**无默认数据源，所有数据源都参与运算**，查询显式声明 `data_source` 并按声明路由执行；数据源可开启白名单模式，仅白名单表可被系统查询（元数据收敛 + 查询期强制校验双保险）。配置采用**仅新结构**（`datasources` 列表，旧 `datasource` 单源块废弃，有意的 BREAKING 变更）。任务明细见 [tasks.md](.trae/specs/multi-datasource-whitelist/tasks.md)（9 个 Task），待用户批准 spec 后开工。
- [x] O-1 Task 1 配置层改造（SourceConfig + 校验 + 旧块迁移提示）
- [x] O-2 Task 2 白名单工具（Whitelist 匹配 + ValidateSQLTables 表引用校验）
- [x] O-3 Task 3 数据源共享层与注册表（Registry + MetaCacheSet 合并视图 + WhitelistExecutor）
- [x] O-4 Task 4 PostgreSQL 数据源（pgx stdlib）
- [x] O-5 Task 5 ClickHouse 数据源（clickhouse-go/v2）
- [x] O-6 Task 6 查询契约与执行路由（ScriptQuery{DataSource,SQL} + 按源路由）
- [x] O-7 Task 7 图装配与入口（Registry 注入 + 沙箱签名调整）
- [x] O-8 Task 8 文档与示例（config.example.yaml / README / TUTORIAL + 迁移指引）
- [x] O-9 Task 9 Backlog 同步与全量回归（build/vet/test 全绿，已通过）
- [x] O-10 PG 测试数据扩充：schema_pg.sql 新增内容媒体域（articles / article_daily_views）与气象观测域（weather_stations / weather_observations）4 张表，与 MySQL 内容完全无关，已导入本地 PG 库；config.yaml 中 pg 白名单同步放行新表（验证多源下按 data_source 区分选源）
- [x] O-11 修复：MetaCache 缓存命中判断未纳入白名单，include_tables 变更后元数据不重建；已为 Whitelist 增加 Signature() 并写入缓存文件（whitelist 字段），命中条件改为 hash 一致 && 白名单签名一致（config.Validate 补上旧 datasource 块 deprecated 检测，回归全绿）

### F. B2 对话式多轮修改（P1，部分）
- [ ] F-1 B2-2 上下文管理：历史问题/结果/图表浓缩注入提示词
- [ ] F-2 B2-3 变更指令识别（"换成柱状图"、"只看华东区"）——与 A-3（改旧图）联动设计

### G. B16 默认 chart 规格与按数据结构选图（P2）
- [ ] G-1 "查询结果结构→图表类型"映射规则（时间+单指标→line，类别+单指标→bar，占比→pie，多指标→grouped bar/line，两数值列→scatter）
- [ ] G-2 默认规格兜底接入 option_gen 校验与重试链路
- [ ] G-3 默认规格定义（类型/配色/标题/必填项填充）——可与 A-2 坐标轴校验一并设计

### H. B17 非图表类需求直接输出结果（P2）— 🚫 已废弃（被"数据直接展示"方案取代）
> 原 B17 规划 clarify 的 need_chart 标记 + result kind 单一路线；需求扩展为**三态输出**（chart/table/raw）+ 用户显式意图最高优先级 + agent 层 Markdown 转述，整体由 [data-display-presentation.md](.trae/documents/data-display-presentation.md) 方案取代（2026-08-14 已实施，build/vet/test 全绿）。以下 H-1~H-4 不再单独实现。
- [x] H-1 clarify 输出扩展 need_chart 标记，识别纯数值问答/列表查询（纳入新方案：Router 新增 present 维度，LLM 判定 + 强意图词硬覆盖 + 关键词兜底）
- [x] H-2 PipelineOutput 新增 result kind（直接携带查询结果，跳过 option_gen）（纳入新方案：OutputTable/OutputRaw + TableData/Raw 字段）
- [x] H-3 图拓扑：execute 后按 need_chart 分支（纳入新方案：execute/sandbox_exec 后按 present 分流到 option_gen/to_table/to_raw）
- [x] H-4 边界策略（默认图表化可配置、混合需求处理）（纳入新方案：present 缺失/越界默认 chart、显式要图禁止降级、option_gen 数据驱动降级）

### I. B10 评测体系（P2）
- [ ] I-1 测试集（问题→期望 SQL/option）建设（现 `docs/sample/test_cases.json` 25 TC，pass_rate=92%，TC-010/TC-024 失败）
- [ ] I-2 效果评估与回归机制（eval runner，B15-4 依赖此项）

### J. B13 业务语义与字段别名增强（P2）
- [ ] J-1 语义层 / 数据字典 / 向量检索机制设计
- [ ] J-2 字段别名与口径映射能力实现

### L. B8 图表类型与主题扩展（P2）
- [ ] L-1 更多图表类型与自定义配色/主题/模板

### M. B5 大数据量处理（P2）
- [ ] M-1 服务端预聚合（均值/分布摘要）策略设计
- [ ] M-2 采样与 SQL 强制聚合引导

### N. B11 缓存（P3）
- [ ] N-1 SQL 结果 / option 结果缓存（按问题 hash）

### P. 跨源同名表选源增强（P2）— 来源：多数据源上线后场景分析（2026-08-13 chat）
> 场景：不同数据源存在同名表（如两边都有 `public.orders`）且内容各自独立。系统已用限定名 `<源名>.<库名>.<表名>` 区分，不会冲突；残留风险是 LLM 选错源时为**静默语义错误**（`data_source` 合法、SQL 正常执行、返回另一库真实数据，无感知）。短期可先用白名单收敛 + 表描述引导（零成本，已支持）；以下为候选增强。
- [ ] P-1 提示词强化（低）：nl2sql/gen_queries 组装 schema 时检测跨源同名表，附加「同名表注意区分」提示；clarify 候选表输出强制限定名
- [ ] P-2 主源优先级（中）：config 表级 `priority`/`alias` 标记，prompt 高亮主源表；涉及配置结构 + prompt 渲染 + 缓存 hash
- [ ] P-3 同名表查询审计日志（低）：命中同名表的查询记录其声明源，便于事后审计静默选错源

## 四、Web 前端工程（P1）— 来源：任务「为项目实现 Web 前端 React + Vite + TypeScript 工程」/web（视觉依据 web/design/mockup.html）
> 与 D 项 B4 HTTP API 服务（后端并行实现中）对接：POST/GET/DELETE /api/conversations、GET messages、POST chat（SSE：text/result/done/error 四类事件）。
- [x] Q-1 工程脚手架：package.json（dev/build/preview）、vite.config.ts（/api 代理 → :8080、outDir dist）、tsconfig.json、index.html（zh-CN）
- [x] Q-2 设计令牌与全局样式：src/styles/tokens.css（OKLCH 冷调蓝灰系、品牌蓝、4pt 间距、焦点环、prefers-reduced-motion）+ app.css（暗侧栏/亮聊区/气泡/卡片/流式光标/澄清编号块/空态）
- [x] Q-3 API 层与 SSE 流式解析：src/api.ts chatStream——fetch POST + ReadableStream + TextDecoder，buffer 按 `\n\n` 切分 `data: ` 事件，onText/onResult/onDone/onError 分发，返回 AbortController 供停止生成
- [x] Q-4 组件：TaskList（新建/列表/相对时间/删除）、ChatWindow（头部/消息流/输入区/Enter 发送/停止生成）、ChatMessage（分组渲染/内嵌结果）、ChartView（echarts init/setOption/resize）、TableView（截断提示）、ClarifyView（编号块）
- [x] Q-5 App 状态编排：会话列表/当前会话/消息/流式状态；新建自动切换空窗口、删除后回退最近会话、SSE result 转 kind+payload 消息
- [x] Q-6 构建验证：npm install（React 19 / Vite 8 / TS 7 / ECharts 6，0 漏洞）+ npm run build 成功产出 web/dist
- [x] Q-7 SSE progress 事件分发与状态收集：src/api.ts 新增 Step 类型 + ChatStreamHandlers.onProgress 回调 + progress 事件分发；src/App.tsx 流式占位消息初始化 steps:[]，onProgress 以不可变更新按 node 合并 start/end/error 步骤（start 重置/追加、end/error 更新/追加），onDone 后步骤保留在消息上供渲染（npm run build 通过）
- [x] Q-8 实时处理过程展示（来源：spec expose-agent-progress）：后端 pipeline 新增 ProgressSink/WithProgressSink/NewProgressHandler（pipeline/callback.go，无 sink 时静默保持 CLI 行为）、InvokableGraphTool 注入 compose.WithCallbacks（agent/graphtool.go）、AgentRunner 以 mutex 串行化 onEvent 并转发 SSE 平铺 progress 事件（server/chat.go，type=progress + node/phase/duration_ms/summary）；前端 ChatMessage.tsx StepsList 渲染处理步骤（中文节点名/进行中/成功/失败/耗时/可折叠摘要）+ app.css 步骤样式；端到端冒烟验证 clarify→nl2sql→execute→option_gen 顺序下发（go build/vet/test 与 npm run build 均通过）
- [x] Q-9 处理步骤体验三项修复（2026-08-14 用户反馈）：
  - **跨轮次 steps 覆盖**：占位消息 id 由固定 `STREAM_ID` 改为每轮唯一 `stream-${Date.now()}`（App.tsx 新增 streamId state），ChatWindow/ChatMessage 的光标与空消息跳过判定同步改按当前 streamId 匹配，旧轮 steps 不再被覆盖
  - **摘要布局对齐**：StepsList 由单行 flex 改为两行布局——首行 图标+节点名+状态（节点名固定 min-width 对齐），次行缩进 22px（对齐节点名）放可展开摘要/错误信息（ChatMessage.tsx + app.css）
  - **步骤持久化**：conversation.go 新增 `Message.Steps []ProgressStep`（node/phase/duration_ms/summary），handleChat 收集 SSE progress 事件挂到最后一条 assistant 消息持久化；前端 groupMessages 保留带 steps 的空内容历史消息，切换会话后回显运行记录（API 冒烟确认：最后一条 assistant 消息 steps=2）
- [x] Q-10 处理步骤历史回显“进行中”重复行修复（2026-08-14 用户反馈“切换会话后会重复存在一个进行中的节点状态”）：
  - **根因**：流式期间 onProgress 按节点去重（start 被 end 替换，每节点一条），但后端持久化保留了 start+end 全部事件，历史回显把 start（进行中）和 end（✓）都渲染成行，导致每个节点出现“进行中 + 已完成”重复
  - **修复**：① 后端 filterDanglingSteps（server/handler.go）持久化前压缩为每节点一条最终记录（只保留 end/error，丢弃 start 瞬态及中断残留的裸 start）；② 前端 StepsList（ChatMessage.tsx）渲染时按节点合并取最后一条，兼容旧会话文件（含 start+end 双条）与实时流式；③ 前端 stopStreaming/onError 清理占位消息上中断残留的“进行中”节点（App.tsx trimDanglingSteps + streamIdRef）
  - 验证：go build/vet/test 与 npm run build 全绿；API 冒烟全流程轮次持久化 steps=clarify:end,nl2sql:end,execute:end,option_gen:end（每节点单条、无 start）
- [x] Q-11 切换会话后一轮消息上下顺序互换修复（2026-08-14 用户反馈）：
  - **根因**：流式展示顺序为「占位消息(文本+steps) → 结果卡片」（先建占位再追加 result）；持久化保存 ADK 语义顺序「tool 结果 → assistant 最终文本」（供对话重放，不可改动），历史回显变成「卡片在上、文本在下」
  - **修复**：前端 App.tsx 新增 reorderHistoryForDisplay，加载历史后按轮次（user 消息为界）稳定分区——assistant 文本消息移到 tool 结果之前，与流式展示顺序一致；持久化顺序不动（handleSelect / handleDelete 回退加载两处应用）
  - 验证：npm run build 全绿，服务已重启（纯前端改动）
- [x] Q-12 摘要展开交互精简（2026-08-14 用户反馈“可展开摘要五个字去掉，只保留前面的展开按钮，按钮放到节点后面，展开的内容还是在节点下面”）：
  - `<details>` 无法实现「按钮在行内（节点后）+ 内容在行外（节点下方）」，改为受控展开：StepsList（ChatMessage.tsx）用 useState 维护展开节点集合，`.step-line` 内状态后渲染纯图标按钮（▸ 旋转为 ▾，aria-label/title 提示），无文字标签；展开内容 `<pre class="step-summary">` 条件渲染，仍在节点下方（缩进 22px 不变）
  - 样式（app.css）：删除 `.step-summary summary` 的“可展开摘要”文字样式，新增 `.step-toggle`（16px 无边框图标按钮 + hover/focus 环 + ::before 三角 + open 旋转），`.step-summary` 合并原 pre 的块样式
  - 验证：npm run build 全绿（tsc + vite）
- [x] Q-13 脚本分支节点过程不展示修复（2026-08-14 用户反馈“测试脚本分支，只有意图澄清节点和生成图表节点展示在前端”）：
  - **根因**：callbackObservedNodes（pipeline/callback.go）只观察 clarify/nl2sql/execute/option_gen 四个节点，python 分支的 gen_queries/fetch_data/gen_analysis/sandbox_exec 不在名单内，NewProgressHandler 对它们直接忽略，不发 progress 事件 → 前端只看到首尾两节点
  - **修复**：① callbackObservedNodes 补入 4 个 python 分支节点（progress 事件实时下发 + CLI debug 日志同步覆盖）；② summarizeNodeOutput 新增对应摘要——gen_queries（取数 SQL 列表 + reason）、fetch_data（解析 ScriptInputData 提取每条查询的源/列/行数，避免全量数据进事件）、gen_analysis（reason + 脚本摘要截断 600）、sandbox_exec（留痕 script_file + 结果列/行数）；③ 前端 NODE_LABELS（ChatMessage.tsx）补中文名：预取查询/预取数据/生成脚本/执行脚本
  - 验证：go build/vet/test 全绿、npm run build 全绿、服务已重启（8080 监听正常）；待用户在脚本分支请求上复测节点展示
- [x] Q-14 脚本分支节点显示英文名修复（2026-08-14 用户反馈节点名 gen_queries/fetch_data/gen_analysis/sandbox_exec 为英文）：
  - **根因**：前端 NODE_LABELS 中文映射已在上轮（Q-13）添加且 dist 产物已包含（grep 确认），但用户浏览器加载的仍是旧 index.html——SPA fallback（cmd/server/main.go wrapStatic）用 http.ServeFile 提供 index.html，未设 Cache-Control，浏览器启发式缓存旧 HTML（引用旧 hash 资源），页面不刷新永远用旧 JS
  - **修复**：SPA fallback 响应头加 `Cache-Control: no-cache`（保留 ETag/Last-Modified 条件请求），保证每次加载引用最新 hash 的构建产物；静态资源（带 hash 文件名）仍可被缓存
  - 验证：go build/vet/test 全绿、服务已重启（8080 监听正常）；用户刷新页面（建议硬刷新一次）后即见中文节点名
- [x] Q-15 意图澄清重复消息精简（2026-08-14 用户反馈"意图澄清时程序方发送了两条内容基本一致的消息"，先选"去掉文本只留蓝色卡片"，后改主意"蓝色框风格不统一，改回单一文本"）：
  - **根因**：澄清场景下模型生成一段把澄清问题复述成自然语言的文本消息（role=assistant、有 content、无 kind），同时 clarify 节点产出 kind=clarification 的结构化问题卡片，两者内容基本一致，展示重复
  - **最终方案**：只保留复述文本（markdown + 处理步骤），隐藏蓝色澄清卡片，改回单一文本
  - **实现**：① ChatWindow.tsx 的 refineClarification 改为"按 user 消息为界分轮，同轮内跳过 kind=clarification 的消息"，保留复述文本（原始消息自带 steps）；② ChatMessage.tsx 移除澄清卡片渲染分支及 ClarifyView/Fragment 引用，澄清不再出现蓝色框
  - 验证：npm run build 全绿（tsc + vite，产物 hash 更新）；纯前端改动，刷新页面生效
- [x] Q-17 表格独立气泡集成到消息（2026-08-14 用户反馈"现在表格又是独立的气泡了，我需要的是表格集成在 markdown 中"）：
  - **根因**：①回显（切换会话）时结果消息 role=tool（kind=table），doGroupMessages 只合并同角色（tool 单独成组），表格渲染成独立带头像的气泡；而流式时 result 事件 role=assistant 天然与文本同组，两边表现不一致。②用户确认分组修复后表格仍是"消息内独立卡片"（带"查询结果/表格"标题栏的 .result-card）
  - **修复**：① doGroupMessages 增加 mergeToolIntoAssistant——kind 非空的 tool 消息并入相邻 assistant 组（共享头像），回显与流式对齐；② 纯表格轮（collapseTable=false）不再渲染 TableView 卡片，改为 InlineTable——把结构化表格转成 GFM markdown 表格字符串用 ReactMarkdown 渲染（无卡片外壳，与 markdown 融为一体），行数截断时附提示；有 markdown 文本的轮次保持"原始数据（表格）"折叠。③ 用户反馈表格样式变了但仍"分开、位于节点流程下面"（在气泡外）→ 重构 ChatMessage：气泡外壳统一上移到组级，renderItem 改为 renderContent（不含 bubble），文本/结果（表格/图表）/处理步骤全部渲染在同一个 bubble 内，表格不再独立成块
  - 验证：npm run build 全绿（tsc + vite，产物 hash 更新）；纯前端改动，刷新页面生效（无需重启 Go 服务）
- [x] Q-16 会话 7468b8d32d02aba3 表格不输出修复（2026-08-14 用户反馈"这个会话的表格没有输出"）：
  - **根因**：该会话表格轮无 markdown 文本，只有一条 tool(kind=table) 结构化消息，而 renderItem（ChatMessage.tsx）的 table 分支无条件渲染"原始数据（表格）"折叠块（JSON），用户看不到表格。折叠设计源自之前"markdown 表格重复渲染"场景，但纯结构化表格轮不应折叠
  - **修复**：① renderItem 增加 collapseTable 参数——该组已有 assistant 文本消息时折叠（markdown 内已渲染表格），纯表格轮直接渲染 TableView；② ChatMessage 组件计算 hasText（组内是否存在非空 assistant 文本）传入；③ 顺带加固 refineClarification（ChatWindow.tsx）——仅当同轮存在澄清卡片才删除该卡片，避免误删表格/图表轮的 tool_calls 声明消息
  - 验证：npm run build 全绿（tsc + vite，产物 hash 更新）；纯前端改动，刷新页面生效
