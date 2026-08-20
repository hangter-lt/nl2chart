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
- [ ] 9. 支持更多数据库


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
### F. B2 对话式多轮修改（P1，部分）
- [ ] F-1 B2-2 上下文管理：历史问题/结果/图表浓缩注入提示词
- [ ] F-2 B2-3 变更指令识别（"换成柱状图"、"只看华东区"）——与 A-3（改旧图）联动设计

### G. B16 默认 chart 规格与按数据结构选图（P2）
- [ ] G-1 "查询结果结构→图表类型"映射规则（时间+单指标→line，类别+单指标→bar，占比→pie，多指标→grouped bar/line，两数值列→scatter）
- [ ] G-2 默认规格兜底接入 option_gen 校验与重试链路
- [ ] G-3 默认规格定义（类型/配色/标题/必填项填充）——可与 A-2 坐标轴校验一并设计

### I. B10 评测体系（P2）
- [ ] I-1 测试集（问题→期望 SQL/option）建设（现 `docs/sample/test_cases.json` 25 TC，pass_rate=92%，TC-010/TC-024 失败）
- [ ] I-2 效果评估与回归机制（eval runner，B15-4 依赖此项）

### J. B13 业务语义与字段别名增强（P2）
- [ ] J-1 语义层 / 数据字典 / 向量检索机制设计
- [ ] J-2 字段别名与口径映射能力实现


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
