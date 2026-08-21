# NL2Chart 项目学习教程

> 本文档面向想要深入理解 NL2Chart 项目源码的学习者，从「是什么」出发，逐层拆解
> 架构设计、数据契约、图编排、各节点实现、安全机制与测试体系，并给出动手练习建议。
> 建议配合源码一起阅读：先通读本文，再按「第 8 节学习路径」逐文件精读。

---

## 目录

1. [项目是什么](#1-项目是什么)
2. [技术栈与依赖](#2-技术栈与依赖)
3. [架构全景](#3-架构全景)
4. [核心数据契约](#4-核心数据契约)
5. [图编排：一次请求的完整旅程](#5-图编排一次请求的完整旅程)
6. [四大 LLM 节点逐个拆解](#6-四大-llm-节点逐个拆解)
7. [安全机制与执行保护](#7-安全机制与执行保护)
8. [可观测性：Callback 回调日志](#8-可观测性callback-回调日志)
9. [配置系统](#9-配置系统)
10. [测试体系](#10-测试体系)
11. [从运行到调试](#11-从运行到调试)
12. [学习路径与动手练习](#12-学习路径与动手练习)
13. [扩展点与设计预留](#13-扩展点与设计预留)

---

## 1. 项目是什么

NL2Chart（Natural Language to Chart）是一个基于 **Go + Eino** 构建的命令行工具：
用户输入一句自然语言问题（如「统计近6个月华东区各产品的销售额」），系统自动完成：

```
自然语言问题
   │
   ▼
意图澄清（缺什么问什么）
   │
   ▼
NL → SQL（结合数据库元数据生成只读 SQL）
   │
   ▼
SQL 安全校验 + 查询执行
   │
   ▼
ECharts Option 生成（可直接交给前端渲染的 JSON）
```

一句话概括：**把"看懂业务问题 + 写 SQL + 查数据库 + 选图表"这四件事全部自动化**。

### 1.1 核心价值

- 让非技术用户无需写 SQL 即可从数据库获得可视化图表
- 用 Eino 的**图编排（compose）**构建确定性的、可解释的、可兜底的 Pipeline
- SQL 安全双保险：代码层校验 + 数据库只读账号

### 1.2 设计关键词

| 关键词 | 含义 |
|---|---|
| 确定性 Pipeline | 流程是固定图，不是自由 Agent 漫游，每一步都可观测、可重试、可解释 |
| 意图澄清（Clarify） | 需求不明确时反问用户，而不是猜错硬做 |
| 结构化输出（JSON） | LLM 的每个中间产物都是可解析的 JSON，用校验兜底 |
| 统一数据契约（QueryResult） | 无论数据来自 SQL 还是未来的沙箱，下游只认一种结构 |
| 只读安全 | 白名单关键字 + 危险词黑名单 + 只读账号 + 超时 + 行数上限 |

---

## 2. 技术栈与依赖

见 [go.mod](../go.mod)，核心依赖只有 4 个直接依赖：

| 依赖 | 版本 | 作用 |
|---|---|---|
| `github.com/cloudwego/eino` | v0.9.13 | 核心框架：`compose` 图编排、`model` 接口、`prompt` 模板、`callbacks` 回调、`schema` 消息结构 |
| `github.com/cloudwego/eino-ext/components/model/openai` | v0.1.13 | OpenAI 兼容的 ChatModel 实现（用来接 DeepSeek） |
| `github.com/go-sql-driver/mysql` | v1.10.0 | MySQL 驱动 |
| `gopkg.in/yaml.v3` | v3.0.1 | 配置解析 |

环境要求：Go 1.21+（go.mod 声明 1.26.5）、数据源 MySQL 8.0+ / PostgreSQL / ClickHouse（可选其一或多个）、任意 OpenAI 兼容 API Key（如 DeepSeek）。

> **学习提示**：Eino 是字节跳动 CloudWeGo 开源的 LLM 应用编排框架。你只需要先掌握
> 它 5 个核心概念即可读懂本项目——`Graph`（图）、`Node`（节点）、`Edge`（边）、
> `Branch`（分支）、`Runnable`（可运行单元）。项目本身就是很好的 Eino 教学案例。

---

## 3. 架构全景

### 3.1 目录结构与职责

```
nl2chart_eino/
├── go.mod / go.sum            # 依赖管理
├── config.yaml                # 示例配置（模型 / 数据源 / 重试 / 沙箱 / 调试）
├── cmd/demo/main.go           # CLI 入口：参数解析、澄清交互循环、JSON 输出
├── pipeline/                  # ★ 核心：图编排层
│   ├── graph.go               #   compose 构图：节点注册、连线、分支、编译
│   ├── types.go               #   对外数据契约：Query / QA / PipelineOutput
│   ├── callback.go            #   全局回调处理器（节点日志可观测）
│   ├── smoke_test.go          #   冒烟测试（fake model + fake datasource，无需网络）
│   └── nodes/                 #   图内节点
│       ├── state.go           #     节点间流转的共享状态 State + 模型解析工具
│       ├── clarify.go         #     意图澄清节点
│       ├── nl2sql.go          #     NL → SQL 节点
│       ├── execute.go         #     SQL 执行节点
│       ├── option_gen.go      #     ECharts Option 生成节点
│       ├── retry.go           #     通用重试工具 withRetry
│       └── metadata.go        #     元数据 / 查询结果格式化工具（喂给 LLM 的文本）
├── model/chat.go              # ChatModel 工厂（统一基于 eino BaseChatModel）
├── datasource/                # 数据源抽象层（多源注册表 + 各类型实现 + 白名单）
│   ├── types.go               #   数据结构：Registry / SourceConfig / QueryResult 等
│   ├── registry.go            #   多源注册表（按名路由到各数据源）
│   ├── mysql.go               #   MySQL 实现（双连接池：查询 + 元数据）
│   ├── postgres.go            #   PostgreSQL 实现
│   ├── clickhouse.go          #   ClickHouse 实现
│   ├── oracle.go              #   Oracle 实现
│   ├── sqlserver.go           #   SQL Server 实现
│   ├── whitelist.go           #   白名单表校验（whitelist_mode）
│   ├── meta.go                #   各类型元数据读取 + 类型归一化
│   └── executor.go            #   SQL 校验（ValidateSQL）+ 查询执行
├── chart/option.go            # EChartsOption 类型 + 结构校验
├── config/config.go           # 配置加载（yaml + 默认值 + ${ENV} 展开 + 校验）
├── sandbox/executor.go        # 沙箱执行接口（M6 预留，仅有定义）
└── docs/sample/schema.sql     # 示例数据库（sales 表 + 近 6 个月演示数据）
```

### 3.2 分层视角

```
┌─────────────────────────────────────────────────┐
│ 入口层  cmd/demo/main.go                         │  ← 交互循环、参数解析
├─────────────────────────────────────────────────┤
│ 编排层  pipeline/graph.go                        │  ← Eino 图：谁先谁后、如何分流
│         ├── nodes/clarify.go                     │
│         ├── nodes/nl2sql.go                      │
│         ├── nodes/execute.go                     │  ← 调数据源
│         └── nodes/option_gen.go                  │  ← 调 chart 校验
├─────────────────────────────────────────────────┤
│ 组件层  model/     ChatModel 工厂                │
│         datasource/  多源注册表（mysql/pg/ck）       │
│         chart/      EChartsOption 校验           │
│         config/     配置加载                     │
└─────────────────────────────────────────────────┘
```

依赖方向是**单向向下**的：编排层依赖组件层，组件层之间互相独立。这正是
「核心逻辑封装为可复用库 + CLI demo」的交付形态——后续加 HTTP API 时只需要
复用 `pipeline.New()` 即可。

### 3.3 图拓扑（最关键的一张图）

```
                    ┌─────────────────────────────────────────────┐
                    │               Graph: nl2chart               │
 query ──► to_state ──► clarify ──┬─ (clear) ──► router ──► nl2sql ──► execute ──► option_gen ──► option
                                  │                                                   │
                                  └─ (模糊) ──► to_clarification ──► questions（交互补全后重入）
```

节点一览：

| 节点 | 类型 | 作用 |
|---|---|---|
| `to_state` | Lambda | 外部 `Query` → 内部 `State`，校验非空、拷贝历史 |
| `clarify` | LLM 节点 | 判定意图是否清晰，模糊时产出追问问题；顺便加载元数据 |
| `router` | Lambda | **占位节点**，原样透传，为 M6 沙箱路由预留 |
| `nl2sql` | LLM 节点 | 结合元数据生成只读 SQL |
| `execute` | 数据源节点 | 按 `st.SQL.DataSource` 路由到对应数据源，二次校验 SQL 后只读执行，结果写入 `State.Result` |
| `option_gen` | LLM 节点 | 基于查询结果生成 ECharts option 并校验 |
| `to_clarification` | Lambda | 把澄清问题包装成 `PipelineOutput`（kind=clarification） |

---

## 4. 核心数据契约

### 4.1 对外输入：`Query`（pipeline/types.go）

```go
type Query struct {
    NL      string `json:"nl"`                // 用户的自然语言请求
    History []QA   `json:"history,omitempty"` // 澄清问答历史（多轮上下文）
}
```

### 4.2 对内流转：`State`（pipeline/nodes/state.go）

图内节点之间共享的"行李箱"，每个节点往里面放东西、读东西：

```go
type State struct {
    NL          string                  // 用户请求
    History     []QA                    // 对话历史
    Clear       bool                    // clarify 的判定结果
    Questions   []string                // 澄清问题
    Metadata    []*datasource.TableMeta // 数据库元数据
    SQL         ScriptQuery              // nl2sql 生成的查询（携带目标数据源）
    Reason      string                  // 生成 SQL 的理由
    SqlAttempts int                     // 实际尝试次数
    Result      *datasource.QueryResult // 查询结果
}
```

**理解 State 是理解全图的关键**：图把"数据怎么长出来的"全部串在 State 上。

### 4.3 查询结果：`QueryResult`（datasource/types.go）

统一数据契约——无论数据从哪来（SQL 直查、未来沙箱），下游 option 生成节点
只认这个结构：

```go
type QueryResult struct {
    Columns    []string     // 列名
    Rows       [][]any      // 行数据
    Types      []ColumnType // 列类型（string/number/boolean/time/unknown）
    TotalCount int64        // 实际返回行数
    Truncated  bool         // 是否因超过 max_rows 被截断
}
```

### 4.4 对外输出：`PipelineOutput`（pipeline/types.go）

二选一的出口：

```go
type PipelineOutput struct {
    Kind      OutputKind           // "option" 或 "clarification"
    Option    *chart.EChartsOption // kind=option 时携带
    Questions []string             // kind=clarification 时携带
}
```

> **设计启示**：图既可能正常出图，也可能需要澄清。作者没有用错误来区分这两种
> 情况，而是用 `Kind` 字段显式建模——CLI 拿到 clarification 就交互追问，拿到
> option 就输出，逻辑非常清晰。

---

## 5. 图编排：一次请求的完整旅程

图在 [pipeline/graph.go](../pipeline/graph.go) 的 `NewWithDeps` 中构建，分四步：
**实例化节点 → 包装 Lambda → 注册到图 → 连线 + 编译**。

### 5.1 依赖注入

```go
type Dependencies struct {
    ChatModel    model.BaseChatModel    // 可注入 fake（测试用）
    Registry     *datasource.Registry   // 多源注册表，优先使用；未注入时按配置或 MetaProvider/Executor 兼容构建
    MetaProvider datasource.MetaProvider // 兼容注入：Registry 未注入时用于构造单源注册表
    Executor     datasource.Executor     // 兼容注入：同上
}
```

`NewWithDeps(ctx, cfg, deps)` 允许外部注入组件；`Registry` 未注入时按配置的 `datasources` 列表构建多源注册表（`buildRegistry`），最后回退到注入的 `MetaProvider`/`Executor` 包装成单源注册表（兼容测试桩）。这让测试可以不碰任何真实网络/数据库。

### 5.2 把节点包成 Lambda

图里的每个节点都是 `compose.InvokableLambda` 包裹的闭包，签名统一为
`func(ctx, 输入) (输出, error)`：

```go
clarifyLambda := compose.InvokableLambda(func(ctx context.Context, st *nodes.State) (*nodes.State, error) {
    return clarify.Invoke(ctx, st)
})
```

`to_state` 和 `option_gen` 是特殊的：输入输出类型不同（`Query→State`、
`State→PipelineOutput`），这就是图泛型 `compose.NewGraph[*Query, *PipelineOutput]`
允许的"类型渐变"——中间节点类型由 Eino 自动推断。

### 5.3 注册与连线

```go
g := compose.NewGraph[*Query, *PipelineOutput]()
g.AddLambdaNode("to_state", toState, compose.WithNodeName("to_state"))
// ... 其余节点同理

g.AddEdge(compose.START, "to_state")   // 起点
g.AddEdge("to_state", "clarify")
g.AddBranch("clarify", branch)         // ★ 分支
g.AddEdge("router", "nl2sql")
g.AddEdge("nl2sql", "execute")
g.AddEdge("execute", "option_gen")
g.AddEdge("option_gen", compose.END)   // 终点
g.AddEdge("to_clarification", compose.END)
```

### 5.4 分支：意图清晰与否的岔路口

```go
branch := compose.NewGraphBranch(func(ctx context.Context, st *nodes.State) (string, error) {
    if st.Clear {
        return "router", nil
    }
    return "to_clarification", nil
}, map[string]bool{"router": true, "to_clarification": true})
```

`NewGraphBranch` 接受一个"路由函数"（决定走哪条路）和一个合法的分支目标集合
（编译期校验）。分支挂在 `clarify` 节点上：清晰 → 主链路；模糊 → 澄清出口。

### 5.5 编译与调用

```go
r, err := g.Compile(ctx, compose.WithGraphName("nl2chart"))
out, err := r.Invoke(ctx, query, opts...)  // opts 可带回调
```

编译后返回 `compose.Runnable[*Query, *PipelineOutput]`，构图阶段校验拓扑合法性
（如分支目标是否真实存在、边的两端类型是否匹配）。

### 5.6 完整旅程（清晰问题）

```
用户输入："统计近6个月华东区各产品的销售额"

to_state
  └─ 校验非空，拷贝 History → State{NL: "..."}

clarify（LLM #1）
  ├─ 加载元数据（information_schema → TableMeta）
  ├─ 组装消息（系统提示 + 元数据 + 历史 + 问题）
  ├─ LLM 返回 {"clear": true, "questions": []}
  └─ State.Clear = true

router（占位透传）

nl2sql（LLM #2）
  ├─ 渲染 ChatTemplate（系统提示 + schema + history + question）
  ├─ LLM 返回 {"sql": "...", "reason": "..."}
  ├─ 校验：JSON 可解析、sql/reason 非空、ValidateSQL 通过
  └─ State.SQL = ...

execute
  ├─ 再次 ValidateSQL（执行前二次校验）
  ├─ exec.Query(ctx, sql) → 超时 + 行数截断 + 类型归一化
  └─ State.Result = QueryResult

option_gen（LLM #3）
  ├─ 组装消息（系统提示 + 历史 + 请求 + QueryResult 文本）
  ├─ LLM 返回 ECharts option JSON
  ├─ opt.Validate()（必填字段 + 类型合法性）
  └─ PipelineOutput{Kind: option, Option: opt}
```

### 5.7 完整旅程（模糊问题 → 澄清重入）

```
第一次 Invoke："统计华东区的销售额"
  clarify：缺时间范围 → {"clear": false, "questions": ["请提供统计的时间范围..."]}
  to_clarification → PipelineOutput{Kind: clarification, Questions: [...]}
  ★ 注意：此时没有执行任何 SQL

CLI 交互：
  打印问题 → 读 stdin → 用户答"近6个月"
  query.History = [{Q: "请提供统计的时间范围...", A: "近6个月"}]

第二次 Invoke：携带 History 重新跑图
  clarify：已有时间范围 → clear=true
  nl2sql：把 Q&A 作为上下文 → 生成带时间条件的 SQL
  execute → option_gen → 出图
```

**这就是"多轮"的实现方式**：不是真正的流式对话，而是"图跑一遍 → 外循环收集
回答 → 把回答塞进 History → 再跑一遍"，每次重跑图的拓扑完全相同。

---

## 6. 四大 LLM 节点逐个拆解

三个 LLM 节点（clarify / nl2sql / option_gen）的模式高度一致：
**系统提示词 → 结构化 JSON 输出 → 解析 + 校验 → 失败带错误重试**。
建议横向对比阅读。

### 6.1 意图澄清节点（nodes/clarify.go）

- 系统提示词 `clarifySystemPrompt`：要求 LLM 判断请求是否"清晰"，输出
  `{"clear": bool, "questions": [string]}`；
- 元数据懒加载：只在 `State.Metadata` 为空时 `meta.GetTables` 一次（避免重复查库）；
- 解析输出：`extractJSON` 剥离 markdown 围栏后取首尾大括号；
- 兜底校验：`clear=false` 但 `questions` 为空 → 报错（不合规输出）；
- **没有用 withRetry 包裹**（对比 nl2sql / option_gen）——澄清结论格式简单，
  失败概率低，这也展示了重试是"按需选择"而非"一刀切"。

### 6.2 NL → SQL 节点（nodes/nl2sql.go）

- 使用 `prompt.FromMessages` 构建 **ChatTemplate**：

```go
template := prompt.FromMessages(schema.FString,
    schema.SystemMessage(nl2sqlSystemPrompt+"\n\n数据库表结构概览：\n{schema}"),
    schema.MessagesPlaceholder("history", true),  // 历史消息占位
    schema.UserMessage("用户请求：{question}"),
)
```

- `Format(ctx, map)` 渲染变量（schema / history / question）；
- **重试闭环**（与 option_gen 相同的模式）：`withRetry` 包住"Generate + 解析 +
  校验"，失败时把上次错误作为额外 UserMessage 追加，引导模型修正：

```go
out, attempts, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, backoff, func(ctx, lastErr) {
    msgs := messages
    if lastErr != nil {
        msgs = append(msgs, schema.UserMessage(fmt.Sprintf(
            "The previous attempt was rejected: %v. Output ONLY a valid JSON object {...}", lastErr)))
    }
    // Generate → json.Unmarshal → 非空校验 → ValidateSQL
})
```

- 生成结果写回 `st.SQL / st.Reason / st.SqlAttempts`。

### 6.3 SQL 执行节点（nodes/execute.go）

最短的节点——不含 LLM，只是：

```go
func (n *ExecuteNode) Invoke(ctx context.Context, st *State) (*State, error) {
    // 0. 按声明的 data_source 路由到对应数据源（缺失 / 不在注册表则报错）
    source := n.registry.Get(st.SQL.DataSource)
    // 1. 二次校验（防止模型生成的 SQL 漏网）
    if err := datasource.ValidateSQL(st.SQL.SQL); err != nil { ... }
    // 2. 执行
    result, err := source.Exec.Query(ctx, st.SQL.SQL)
    // 3. 回填
    st.Result = result
    return st, nil
}
```

### 6.4 ECharts Option 生成节点（nodes/option_gen.go）

- 系统提示词要求输出含 `type/title/series` 必填要素的 option JSON；
  bar / line / scatter / area 需含 `xAxis`/`yAxis`，pie / funnel / radar 可省略坐标轴；
  合法 `type`：bar / line / pie / scatter / funnel / radar / area；
- 消息组装见 `buildOptionGenMessages`：系统提示 + 历史 + 请求 + 查询结果；
- 用 `withRetry` 包住，校验通过 `opt.Validate()`（见 chart/option.go）；
- 返回值直接是 `*chart.EChartsOption`，由 graph.go 包装成 `PipelineOutput`。

### 6.5 共享工具（nodes/metadata.go / retry.go）

- `formatMetadata`：把 TableMeta 渲染成 LLM 易读的文本（TABLE 头 + 每列 名称(类型):注释）；
- `formatQueryResult`：把 QueryResult 渲染成 JSON 文本，**最多保留 50 行样本**
  （控制上下文长度，避免超大结果集撑爆 prompt）；
- `withRetry[T]`：泛型重试工具，`maxAttempts` 次重试 + `backoff` 固定退避，
  ctx 取消时立即返回。

---

## 7. 安全机制与执行保护

安全是分层设计的（对应 spec.md 第 8 节）：

| 层 | 措施 | 实现位置 |
|---|---|---|
| 应用层 | 白名单（SELECT/WITH/SHOW 开头）+ 危险词黑名单 + 禁止多语句 | `ValidateSQL`（datasource/executor.go） |
| 数据层 | 只读账号 DSN（`datasources[].dsn`），元数据可独立 `datasources[].meta_dsn`；白名单模式仅放行 `include_tables` 内表 | `NewMySQL`/`NewPostgres`/`NewClickhouse` + `ValidateSQLTables` |
| 执行层 | 查询超时（默认 30s）、行数上限（默认 1000 截断）、并发上限 | `execQuery` + `applyPool` |
| 配置层 | API Key 走 `${ENV}` 展开，不落盘明文 | `config.expandEnv` |

### 7.1 ValidateSQL 拆解

```go
func ValidateSQL(raw string) error {
    stmt, err := sanitizeSQL(raw)   // 1. 剥字符串/注释/反引号
    if strings.Contains(stmt, ";") { // 2. 残留分号 → 多语句，拒绝
    }
    first := leadingWordRe.FindString(stmt)  // 3. 首词必须是 SELECT/WITH/SHOW
    if dangerousRe.FindString(stmt) != "" {  // 4. 危险关键字黑名单
    }
}
```

**为什么要先 sanitize 再检查？** 因为 `INSERT` 可能藏在字符串字面量里
（如 `SELECT 'INSERT'`），直接正则会在字面上误报；反过来，如果不剥注释，攻击者
可以把 `INSERT` 藏在 `/* INSERT */` 里绕过检查。sanitize 把引号内容替换为占位符
（`''`/``` `` ```）、丢弃注释，让关键字检查只针对"真实的 SQL 结构"。

### 7.2 执行保护细节（executor.go）

- `execQuery`：`context.WithTimeout` 超时；扫描时**多取一行**（`limit = maxRows + 1`）
  判断是否截断，再裁剪并置 `Truncated = true`；
- `normalizeValue`：`[]byte→string`、`int/int32→int64`、`float32→float64`，
  保证 JSON 序列化稳定；
- `runtimeColumnType`：TINYINT/BIT 补长度区分布尔（`TINYINT(1)`/`BIT(1)` 是布尔，
  其他是数值）；
- `applyPool`：`SetMaxOpenConns(maxConcurrency)`、连接最长存活 30 分钟。

### 7.3 元数据读取（datasource/meta.go）

- 只扫 DSN 指定的库；未指定时枚举全部非系统库；
- 从 `information_schema.TABLES` / `.COLUMNS` 读取表与列（含注释）；
- `classifyDataType`：把 MySQL 类型归一化为 5 类（string/number/boolean/time/unknown），
  **LLM 只看归一化类型，不接触原始类型细节**。

---

## 8. 可观测性：Callback 回调日志

Eino 提供全局回调机制：`compose.WithCallbacks(handler)` 注入后，每个节点执行时
会触发 `OnStart / OnEnd / OnError`。项目在 [pipeline/callback.go](../pipeline/callback.go)
实现 `NewCallbackLogger`：

- 只关心 4 个关键节点（clarify / nl2sql / execute / option_gen），其余忽略；
- `OnStart`：记录节点名 + 把当前时间放入 context（用于算耗时）；
- `OnEnd`：输出节点名、耗时（ms）、中间产物摘要；
- `OnError`：输出错误 + 耗时。

`summarizeNodeOutput` 按节点类型提取关键字段：
- clarify → `{clear, questions}`
- nl2sql → `{sql, reason, attempts}`
- execute → `{columns, total_count, truncated}`
- option_gen → `{kind, option}`

启用方式（config.yaml）：

```yaml
debug:
  enable_callback: true
```

```go
opts := []compose.Option{}
if cfg.Debug.EnableCallback {
    opts = append(opts, compose.WithCallbacks(pipeline.NewCallbackLogger(slog.Default())))
}
out, err := runnable.Invoke(ctx, query, opts...)
```

---

## 9. 配置系统

[config/config.go](../config/config.go) 的 `Load` 流程：**解析 yaml → 填默认值 →
展开 ${ENV} → 校验**。

```go
func Load(path string) (*Config, error) {
    data, _ := os.ReadFile(path)
    yaml.Unmarshal(data, cfg)
    cfg.applyDefaults()
    cfg.expandEnv()   // 例如 ${DEEPSEEK_API_KEY} → os.Getenv
    cfg.Validate()    // api_key / base_url 必填、retry 非负
}
```

值得学习的两个细节：

1. **`Duration` 自定义类型**：`type Duration time.Duration` 实现
   `UnmarshalYAML`，让 YAML 里可以写 `query_timeout: 30s` 这种人类可读字符串；
2. **默认值集中管理**：所有默认常量（`DefaultMaxRows`、`DefaultQueryTimeout`…）
   定义在文件顶部，`applyDefaults` 统一填充，避免散落各处。

主要配置项速查：

| 配置项 | 说明 | 默认值 |
|---|---|---|
| `environment` | 运行环境：`production`（只读账号强制校验）/ `test`（跳过校验） | `production` |
| `model.provider` | 供应商（openai-compatible 等） | `openai-compatible` |
| `model.base_url` / `api_key` / `name` / `temperature` | 模型接入 | api_key 必填 |
| `datasources[].dsn` / `meta_dsn` | 只读 DSN / 元数据 DSN | 空 |
| `datasources[].max_rows` / `query_timeout` / `max_concurrency` | 执行保护 | 1000 / 30s / 4 |
| `datasources[].whitelist_mode` / `include_tables` | 白名单模式 | false / 空 |
| `meta_cache.dir` / `sample_categories` / `max_sample_values` | 元数据缓存（顶层全局） | ./meta / true / 20 |
| `retry.max_attempts` / `initial_backoff` | LLM 重试 | 1 / 500ms |
| `sandbox.*` | M6 预留 | — |
| `debug.enable_callback` / `log_sql` | 可观测性 | false |

---

## 10. 测试体系

冒烟测试 [pipeline/smoke_test.go](../pipeline/smoke_test.go) 是理解整个项目的最佳
"第二入口"——它**不依赖任何网络与数据库**，通过两个 fake 组件验证整张图：

### 10.1 两大 fake

- **fakeChatModel**：实现 eino 的 `model.BaseChatModel` 接口（Generate / Stream /
  GetType），按"系统提示词里的关键词"返回预设 JSON：
  - 提示词含 `意图澄清` → 返回 `{"clear": true/false, ...}`
  - 含 `SQL 专家` → 返回固定的合法 SQL
  - 含 `数据可视化专家` → 返回固定的合法 option
- **fakeDatasource**：实现 `MetaProvider` + `Executor`，返回固定表结构和固定
  QueryResult，并记录所有执行过的 SQL（供断言）。

### 10.2 两条测试用例

**测试 1：清晰问题主链路**

```go
out, err := r.Invoke(ctx, &Query{NL: "统计近6个月华东区各产品的销售额"}, ...)
// 断言：
//   1. out.Kind == option 且 Option.Validate() 通过
//   2. 节点执行顺序 == [clarify, nl2sql, execute, option_gen]（用回调记录）
//   3. 数据源只被查询 1 次且 SQL 包含 "FROM sales"
//   4. 回调日志中包含所有 4 个节点名
```

**测试 2：模糊问题澄清重入**

```go
first := r.Invoke(ctx, &Query{NL: "统计华东区的销售额"})
// 断言：Kind == clarification、有问题列表、节点顺序 [clarify, to_clarification]、
//       且数据源查询次数 == 0（澄清阶段绝不该碰 SQL）

second := r.Invoke(ctx, &Query{NL: "统计华东区的销售额",
    History: []QA{{Question: first.Questions[0], Answer: "近6个月"}}})
// 断言：Kind == option、节点顺序走全链路、数据源查询 1 次
```

### 10.3 测试技巧小结

- `NewWithDeps` 注入 fake，避免真实模型调用（省时、可重复、CI 友好）；
- 用回调（`recordCallback`）而非图内日志断言节点执行顺序——回调是 Eino 提供的
  标准观测点；
- 用 `sync.Mutex` 保护 fake 组件的状态记录（并发安全）。

运行：

```bash
go build ./... && go test ./...
```

---

## 11. 从运行到调试

### 11.1 环境准备

```bash
# 1. 配置 API Key（推荐环境变量）
export DEEPSEEK_API_KEY=sk-xxxx

# 2. 导入示例数据库
mysql -u root -p < docs/sample/schema.sql

# 3. 修改 config.yaml 的 datasources 列表指向你的库（多源可同时载入）
#    datasources:
#      - name: demo
#        type: mysql
#        dsn: "root:123456@tcp(127.0.0.1:3306)/nl2chart_demo?parseTime=true&charset=utf8mb4"
```

### 11.2 运行两种场景

```bash
# 清晰问题 → 直接出图
go run ./cmd/demo -c config.yaml "统计近6个月华东区各产品的销售额"

# 模糊问题 → 交互澄清
go run ./cmd/demo -c config.yaml "统计华东区的销售额"
# 输出：请问统计的时间范围是？（例如近6个月、2024全年）
# > 近6个月
```

### 11.3 打开调试

```bash
# config.yaml 中开启
debug:
  enable_callback: true   # 打印各节点中间产物（含耗时）
  log_sql: true
```

日志示例：

```text
time=... level=INFO msg="pipeline: node start" node=clarify
time=... level=INFO msg="pipeline: node end" node=clarify duration_ms=452 output="map[clear:true questions:[]]"
time=... level=INFO msg="pipeline: node end" node=nl2sql duration_ms=1783 output="map[reason:... sql:SELECT ... FROM sales ...]"
time=... level=INFO msg="pipeline: node end" node=execute duration_ms=23 output="map[columns:[region product amount] total_count:2 truncated:false]"
time=... level=INFO msg="pipeline: node end" node=option_gen duration_ms=621 output="map[kind:option option:map[type:bar ...]]"
```

这是调试 LLM 管线最实用的手段：一眼看出哪一步耗时、产物长什么样、失败在哪个节点。

---

## 12. 学习路径与动手练习

### 12.1 建议阅读顺序

| 阶段 | 文件 | 目标 |
|---|---|---|
| 1. 总览 | README.md、.trae/specs/spec.md | 理解项目定位与设计决策（先读 spec 再读代码，理解"为什么"） |
| 2. 契约 | pipeline/types.go、pipeline/nodes/state.go、datasource/types.go | 掌握所有数据结构的形状 |
| 3. 编排 | pipeline/graph.go | 掌握图拓扑、分支、注入、编译 |
| 4. 节点 | nodes/clarify.go → nl2sql.go → execute.go → option_gen.go | 掌握每个 LLM 节点与执行节点 |
| 5. 数据源 | datasource/mysql.go → meta.go → executor.go | 掌握 MySQL 双连接池、元数据、安全校验 |
| 6. 辅助 | chart/option.go、config/config.go、pipeline/callback.go、retry.go | 校验、配置、可观测性、重试 |
| 7. 测试 | pipeline/smoke_test.go | 用测试反证你对全链路的理解 |
| 8. 入口 | cmd/demo/main.go | 最后看入口，把一切串起来 |

### 12.2 动手练习（按难度递增）

1. **改配置**：把 `datasources[0].max_rows` 调到 5，跑一条会返回多行的查询，观察
   `truncated:true`；
2. **改提示词**：修改 `optionGenSystemPrompt` 让它优先出折线图，重新跑冒烟测试
   看是否被 `Validate` 拦截；
3. **加图表类型**：在 `chart/option.go` 的 `validTypes` 里新增一个类型（如
   `heatmap`），理解校验如何联动；
4. **写一个新节点**：在 `clarify` 后插一个"SQL 脱敏"节点（比如把 SQL 里的
   具体数值替换成占位符再传给 execute），体会改图拓扑的流程（注册 Lambda →
   AddNode → 改边）；
5. **换个模型**：把 `model.base_url` 换成其他 OpenAI 兼容端点，验证模型层
   抽象是否真的"可切换"；
6. **给 execute 写个单测**：用 `fakeDatasource` 风格给 `ExecuteNode` 写测试，
   覆盖"SQL 非法应报错"的场景。

### 12.3 常见问题自查

- **为什么图跑不通 / 报 `datasource is not configured` / `datasource not found`？**
  检查 `config.yaml` 的 `datasources` 列表是否为空，或查询是否未声明 `data_source` / `data_source` 是否在注册表内。
- **为什么模型总返回格式错误？** 调低 `temperature`（建议 0.1），或调大
  `retry.max_attempts`。
- **为什么执行结果只有 50 行？** option 节点只把前 50 行样本喂给 LLM
  （`formatQueryResult` 的 `maxSampleRows`），这是有意的上下文控制；
  真正的完整结果行数由 `max_rows` 控制。
- **为什么 clarify 之后 SQL 结果不对？** 用 `enable_callback: true` 看中间产物，
  重点看 nl2sql 节点的 `sql` 字段与 execute 节点的 `columns/total_count`。

---

## 13. 扩展点与设计预留

项目刻意保留了若干"接口先行、实现后置"的扩展点，读懂它们能理解作者的设计意图：

| 扩展点 | 现状 | 未来（spec.md 待办） |
|---|---|---|
| `sandbox.SandboxExecutor` | 只有接口定义 | B1：Docker 沙箱执行 Python 脚本，结果归一化为 QueryResult，下游零改动 |
| `router` 节点 | 占位透传 | 接入 LLM 路由分类：SQL 直查 vs 沙箱计算 |
| `Query.History` | 只用于澄清 | B2：对话式多轮修改图表（"换成柱状图"） |
| `datasource` 实现 | 已支持 mysql / postgres / clickhouse / oracle / sqlserver（多源注册表按名路由） | 复用现有接口扩展更多数据库方言 |
| `MetaProvider` | 读全表元数据 | B13：业务语义层 / 字段别名增强 |
| 交付形态 | CLI demo | B4：HTTP API 服务（Gin），复用 `pipeline.New` |
| `debug.log_sql` | 配置存在 | 在结果中回传 SQL（README 表格已预留） |

**最大的设计原则**：`QueryResult` 作为统一数据契约，把"数据来源"与"图表生成"
彻底解耦——这是 M6 沙箱能"不改拓扑直接接入"的根本原因。

---

*本文档基于源码与 [spec.md](../.trae/specs/spec.md) 编写，构建与测试均已在本机验证
通过（`go build ./...` + `go test ./...`）。*
