# NL2Chart

基于 [Eino](https://github.com/cloudwego/eino) `compose` 图编排实现的「自然语言 → 图表配置」命令行工具。用户输入一句业务问题（如「统计近6个月华东区各产品的销售额」），系统自动完成意图澄清、SQL 生成、数据查询与 ECharts option 生成。

## 架构

`pipeline` 通过 `compose.NewGraph` 构建一张有向图，核心拓扑如下：

```
                  ┌─────────────────────────────────────────────────────────────────────────────────────────┐
                  │                              Graph: nl2chart                                            │
 query ──► to_state ──► clarify ──┬─ (clear) ──► router ──┬─ sql ──► nl2sql ──► execute ──┐
                                  │                       │                                │
                                  │                       └─ python ──► gen_queries ──► fetch_data ──► gen_analysis ──► sandbox_exec ──┐
                                  │                                                                                                      │
                                  └─ (模糊) ──► to_clarification ──► questions（交互补全后重入）                                         │
                                                                                                                                         │
                                                               option_gen ──► option ◄───────────────────────────────────────────────────┘
```

- `clarify`：判定问题是否明确（时间范围、筛选条件等是否缺失），缺失时返回澄清问题；
- `router`：LLM 判定需求复杂度并写入 `mode`（`sql`/`python`），失败时按关键词规则兜底回退 `sql`；
- `nl2sql`：结合数据库元数据生成 `SELECT`/`SHOW` 等只读 SQL；
- `execute`：对 SQL 做白名单校验（防注入）后只读执行，截断超出行数；
- `gen_queries`：为 `python` 分支生成一到多条只读 `SELECT` SQL，供 `fetch_data` 在沙箱外预取分析所需数据；
- `fetch_data`：执行 `gen_queries` 生成的 SQL，将多结果集聚合为 JSON 写入 `State.ScriptInputData`；
- `gen_analysis`：基于用户请求与 `fetch_data` 预取的查询结果，生成可在沙箱内做纯数据分析的 Python 脚本——标准库可任意 import、第三方依赖仅限 `docker/python-sandbox/requirements.txt` 白名单，脚本禁止 import 任何数据库驱动；
- `sandbox_exec`：将 `fetch_data` 产出的输入数据注入沙箱，执行脚本并把结果归一化为 `QueryResult`；
- `option_gen`：依据查询结果生成 ECharts option，并做结构校验。

## 目录结构

```
.
├── cmd/demo/            # CLI 入口
├── cmd/server/          # Web 后端 HTTP API 服务入口（REST + SSE + 前端静态托管）
├── server/              # Web 后端：会话 JSON 文件持久化、Chat Runner、REST/SSE Handler
├── web/                 # 前端工程（React + Vite + TypeScript，构建产物 web/dist）
│   └── design/          # 前端视觉设计稿（HTML 示意页）
├── pipeline/            # 图编排、节点类型、回调日志
│   ├── graph.go         # compose 构图（节点名注入 RunInfo）
│   ├── callback.go      # NewCallbackLogger 全局回调处理器
│   ├── smoke_test.go    # M5-4 冒烟测试（fake model + fake datasource，无需网络）
│   └── nodes/           # clarify / nl2sql / execute / option_gen 节点
├── agent/               # Agent 化：Pipeline 编译为 GraphTool，挂载 Eino ADK ChatModelAgent
├── model/               # OpenAI 兼容 ChatModel 封装
├── datasource/          # mysql/postgres/clickhouse/oracle/sqlserver 元数据读取、只读执行、SQL 校验
├── chart/               # ECharts option 生成与校验
├── config/              # 配置加载（yaml + env 展开 + 校验）
├── docs/sample/         # 示例数据库脚本（销售/产品/订单/营销/HR 多域表）
├── config.yaml          # 示例配置
└── go.mod
```

## 环境要求

- Go 1.21+（本项目 `go.mod` 声明 1.26.5）
- 数据源（可选其一或多个）：MySQL 8.0+ / PostgreSQL / ClickHouse / Oracle / SQL Server
- DeepSeek（或任意 OpenAI 兼容）API Key

## 快速开始

### 1. 配置模型

设置 API Key（推荐环境变量方式）：

```bash
export DEEPSEEK_API_KEY=sk-xxxx
```

或直接写入 `config.yaml`：

```yaml
model:
  base_url: https://api.deepseek.com/v1
  api_key: ${DEEPSEEK_API_KEY}   # 支持 ${ENV} 展开
```

### 2. 准备数据库并导入示例数据

`docs/sample/schema.sql` 提供 13 张表，覆盖销售、产品与库存、客户与订单、运营与营销、人力资源五个业务域，日期相对当前时间生成：

| 业务域 | 表 | 说明 |
| --- | --- | --- |
| 销售 | `sales` | 销售明细（3 区域 × 3 产品 × 近 6 个月） |
| 产品与库存 | `categories` / `products` / `inventory` | 品类、商品、库存 |
| 客户与订单 | `customers` / `orders` / `order_items` | 客户、订单、订单明细 |
| 运营与营销 | `campaigns` / `coupons` / `traffic` | 营销活动、优惠券、流量统计 |
| 人力资源 | `departments` / `employees` / `salaries` | 部门、员工、薪资 |

```bash
mysql -u root -p < docs/sample/schema.sql
```

修改 `config.yaml` 中的数据源连接。数据源采用 `datasources` 列表（唯一形态，无默认数据源），支持 mysql / postgres / clickhouse / oracle / sqlserver，可同时载入多个：

```yaml
datasources:
  - name: demo                 # 数据源名，用于限定表名（<源名>.<库名>.<表名>）与查询路由
    type: mysql
    dsn: "root:123456@tcp(127.0.0.1:3306)/nl2chart_demo?parseTime=true&charset=utf8mb4"
```

### 3. 运行（Web 界面）

构建前端并启动 Web 服务（首次需安装前端依赖）：

```bash
cd web && npm install && npm run build && cd ..
go build ./...
go run ./cmd/server -c config.yaml
```

启动后访问 `http://localhost:8080`：左侧为任务（会话）列表，右侧为聊天窗口，支持多轮对话、流式输出与图表/表格结果渲染。会话持久化于 `server.data_dir`（默认 `./data`，重启自动恢复）。

开发模式（前端热更新 + 代理到 Go 后端 `:8080`）：

```bash
go run ./cmd/server -c config.yaml   # 终端 1：后端
cd web && npm run dev                 # 终端 2：前端 dev server（/api 代理到 8080）
```

### 3b. 运行（CLI，可选）

```bash
go run ./cmd/demo -c config.yaml "统计近6个月华东区各产品的销售额"
```

## 使用方式

```
usage: ./demo -c config.yaml "自然语言问题"
```

### 清晰问题 → 直接出图

```bash
go run ./cmd/demo -c config.yaml "统计近6个月华东区各产品的销售额"
```

输出 `kind=option` 的 JSON，包含 ECharts option：

```json
{
  "kind": "option",
  "option": {
    "type": "bar",
    "title": { "text": "近6个月华东区各产品销售额" },
    "xAxis": { "type": "category", "data": ["智能音箱", "蓝牙耳机", "智能手表"] },
    "yAxis": { "type": "value" },
    "series": [ { "name": "销售额", "type": "bar", "data": [872500, 716000, 1056000] } ]
  }
}
```

### 模糊问题 → 澄清追问 → 补充后出图

```bash
go run ./cmd/demo -c config.yaml "统计华东区的销售额"
```

缺少时间范围，CLI 会逐条追问：

```
请问统计的时间范围是？（例如近6个月、2024全年）
> 近6个月
```

补充完成后重新运行图，返回 `kind=option`。

## Agent 对话模式（B3）

Pipeline 被编译为 GraphTool（工具名 `nl2chart`）挂载到 Eino ADK ChatModelAgent（`agent` 包），以对话形式交互：Agent 自主决定何时调用图表能力，澄清问答自然融入多轮会话。

```bash
go run ./cmd/demo -c config.yaml -agent
```

进入 REPL 对话模式（提示符 `>`），输入 `exit` 或 `quit` 退出：

```
> 统计华东区的销售额
请提供统计的时间范围，例如具体日期或近6个月等。
> 近6个月，按区域分组
已为你生成华东区近6个月销售额统计图表（柱状图）
```

与单次问答模式的区别：

- 单次模式（无 `-agent`）：一次请求输出 `kind=option` 的 JSON；
- Agent 模式：多轮对话、澄清由 Agent 主动追问、最终以自然语言总结图表要点。

> 注意：Agent 模式需要模型支持函数调用（DeepSeek 等 OpenAI 兼容模型均支持）。

## 配置说明（config.yaml）

| 配置项 | 说明 | 默认值 |
| --- | --- | --- |
| `environment` | 运行环境：`production`（数据源账号必须只读，初始化时探测并拦截写权限）/ `test`（跳过只读校验） | `production` |
| `model.provider` | 模型供应商（openai-compatible） | `openai-compatible` |
| `model.base_url` | OpenAI 兼容端点 | `https://api.deepseek.com/v1` |
| `model.api_key` | API Key，支持 `${ENV}` 展开 | 必填 |
| `model.name` | 模型名 | `deepseek-chat` |
| `model.temperature` | 生成温度，建议低温 | `0.1` |
| `datasources[].name` | 数据源名，用于限定表名（`<源名>.<库名>.<表名>`）与查询路由，禁止含 `.` | 必填 |
| `datasources[].type` | 数据源类型（`mysql`/`postgres`/`clickhouse`/`oracle`/`sqlserver`） | `mysql` |
| `datasources[].dsn` | 只读账号 DSN | 空（未配置则执行节点报错） |
| `datasources[].meta_dsn` | 元数据读取 DSN（可复用主 DSN） | 空 |
| `datasources[].schemas` | 限定元数据扫描的库，留空按各类型默认规则枚举 | 空 |
| `datasources[].whitelist_mode` | 白名单模式：`true` 时仅 `include_tables` 内表可被系统查询 | `false` |
| `datasources[].include_tables` | 白名单条目：`schema.table` / `schema.*` / `*` / 裸 `table` | 空 |
| `datasources[].max_rows` | 单次查询最大返回行数 | `1000` |
| `datasources[].query_timeout` | 查询超时 | `30s` |
| `datasources[].max_concurrency` | 并发上限 | `4` |
| `meta_cache.dir` | 元数据缓存目录（顶层全局配置，作用于所有数据源） | `./meta` |
| `meta_cache.sample_categories` | 是否采样低基数列值 | `true` |
| `meta_cache.max_sample_values` | 低基数列最大采样值数 | `20` |
| `retry.max_attempts` | 模型调用重试次数 | `1` |
| `retry.initial_backoff` | 重试初始退避 | `500ms` |
| `sandbox.enabled` | 是否启用 Python 沙箱执行（关闭时 python 分支报「python 沙箱未配置」错误） | `false` |
| `sandbox.docker_image` | 沙箱 Docker 镜像 | `nl2chart-python:3.12` |
| `sandbox.memory_limit` | 容器内存上限（如 `512m`） | 空（不限制） |
| `sandbox.cpu_limit` | 容器 CPU 配额（核数） | `0`（不限制） |
| `sandbox.timeout` | 脚本执行超时，超时强杀容器 | `60s` |
| `sandbox.max_output_bytes` | stdout 结果读取上限，超限截断报错 | `1048576` |
| `sandbox.pids_limit` | 容器 PID 数量上限 | `64` |
| `sandbox.keep_scripts` | 宿主留痕脚本保留最近次数，超限自动清理 | `20` |
| `log.dir` | 日志输出目录，按类别分文件写入 | `./logs` |
| `log.level` | 日志级别：`debug`/`info`/`warn`/`error` | `info` |
| `debug.enable_callback` | 是否启用节点回调日志 | `false` |
| `debug.log_sql` | 是否在结果里回传 SQL | `false` |
| `debug.devops.enable` | 是否启用 Eino Dev 可视化调试服务 | `false` |
| `debug.devops.ip` | Eino Dev 调试服务监听地址 | `127.0.0.1` |
| `debug.devops.port` | Eino Dev 调试服务监听端口 | `52538` |

## 多数据源与白名单模式

- **无默认数据源**：所有已载入数据源同时参与运算，查询必须显式声明 `data_source`，执行节点按声明路由到对应数据源。
- **表以限定名呈现**：表在 prompt 中以 `<源名>.<库名>.<表名>` 呈现；生成的 SQL 表引用使用声明源本地方言名（不加源前缀），并在输出中声明 `data_source`。
- **LLM 输出契约**：nl2sql 输出 `{"data_source","sql","reason"}`；gen_queries 输出 `{"queries":[{"data_source","sql"}],"reason"}`。
- **白名单模式**：`whitelist_mode=true` 时，仅 `include_tables` 内的表可被系统查询（元数据收敛 + 查询期强制校验双保险）。条目格式：`schema.table` / `schema.*` / `*` / 裸 `table`。
- **生产环境只读账号**：`environment=production`（默认）时，初始化每个数据源都会探测其连接账号的授权信息，检测到 `INSERT/UPDATE/DELETE/CREATE/ALTER/DROP` 等写权限即启动失败。本地联调可使用 `environment=test` 跳过该校验。
- **旧 `datasource:` 单源块已废弃**（有意的 BREAKING 变更）：配置校验会报错并提示迁移，请改为 `datasources:` 列表，并补上 `name` 与 `type` 字段。
- **沙箱断网**：Python 沙箱强制 `--network none` 完全断网，不暴露任何数据库连接凭据。

## 沙箱脚本执行（M6）

相关性、聚类、回归、滚动平均/移动平均、透视、主成分、异常检测等复杂分析需求用单条 SQL 难以表达或无法实现。`router` 节点由 LLM 判定需求复杂度并分流：**简单需求走 `sql`**（`router → nl2sql → execute`，与改造前行为一致）；**复杂需求走 `python`**（`router → gen_queries → fetch_data → gen_analysis → sandbox_exec`），两路汇合到 `option_gen` 出图，`option_gen` 不感知数据来源。LLM 分类失败时按复杂度关键词兜底，仍失败则回退 `sql` 分支，不阻断主链路。

### 依赖白名单

`gen_analysis` 节点生成脚本时，**Python 标准库（内置依赖，如 `json`/`os`/`sys`/`statistics`/`collections`/`io`/`re`/`datetime`/`math` 等）可任意 import**；**第三方数据分析依赖仅限 `docker/python-sandbox/requirements.txt` 白名单**中的包（`numpy`/`pandas`/`scipy`/`scikit-learn`/`statsmodels`/`openpyxl` 等）。数据库驱动（`sqlalchemy`/`pymysql`/`psycopg2`/`oracledb`/`clickhouse_connect` 等）即使存在于镜像中，也**禁止在分析脚本中 import**；生成后对脚本 import 语句做静态检查，目标模块不在标准库或数据分析白名单内则拒绝并重试。同时拒绝子进程/系统命令调用（`os.system`/`os.popen`/`subprocess`/`shutil`），禁止安装依赖、写盘与交互输入。

### 安全策略

- **数据获取在主链路完成**：`gen_queries` 输出多条只读 `SELECT` SQL，由 `fetch_data` 使用系统 `datasource` 只读账号在沙箱外执行并聚合结果，再把 JSON 数据注入沙箱；脚本不再连接数据库，沙箱内不暴露任何连接凭据。
- **容器加固**：`docker run --rm -i --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges --pids-limit <n>`，并按 `sandbox.memory_limit`/`sandbox.cpu_limit` 限制资源；镜像内无 shell/pip 等网络工具，脚本无法安装依赖或作为网络跳板。
- **网络约束**：运行时强制 `--network none` 完全断网，脚本无法发起任何网络连接（含直连数据库端口）。
- **脚本留痕**：脚本写入宿主文件，命名 `script_<unixnano>_<rand>.py`（时间戳 + 随机后缀，防并发/重复覆盖），文件名写入 `State.ScriptFile` 供审计；按 `sandbox.keep_scripts` 保留最近 N 次，超限自动清理。

### 执行契约

脚本**只将结果 JSON 写到 stdout**（`{"columns": [...], "rows": [[...]], "types"?: [...]}`，`types` 缺省时按值推断 number/string/boolean/time），**日志与调试信息写 stderr**，退出码 `0`=成功 / 非 `0`=失败。`sandbox_exec` 节点把 stdout JSON 归一化为 `QueryResult` 写入 `State.Result`；超时与输出超限均返回明确错误（含 stderr 摘要）。沙箱未配置（`sandbox.enabled=false` 或 `sandbox.docker_image` 为空）时 python 分支返回「python 沙箱未配置」错误，不静默走 sql 分支。

## 日志分类输出

应用通过标准库 `log/slog` 输出结构化日志，并按业务类别分流到独立文件
（文件名带当天日期后缀，按天滚动）。`config.yaml` 的 `log` 节控制目录与
级别：

```yaml
log:
  dir: ./logs          # 日志目录，自动创建
  level: info          # debug/info/warn/error
```

运行后在 `log.dir` 目录下生成四个文件：

| 文件 | 内容 |
| --- | --- |
| `llm_日期.log` | 与 LLM 的交互原文：请求的完整消息列表（系统提示词 + 历史 + 用户请求 + 查询结果）、模型响应原文、重试与错误 |
| `sql_日期.log` | SQL 执行明细：白名单校验拒绝、单条执行记录（SQL/耗时/行数/是否截断 + 完整查询数据）、执行错误 |
| `session_日期.log` | 会话运行过程：请求 → 意图判定 → SQL 生成 → 执行概要 → 图表输出，一个节点一个转折点，可直接还原整条会话 |
| `all_日期.log` | 上述全部记录的汇总，含未标记类别的启动/框架日志 |

会话日志示例（一次「模糊 → 澄清 → 补充 → 出图」的完整过程）：

```text
session request      nl=统计华东区的销售额 history=0
session clarify      clear=false questions=["请提供统计的时间范围，例如具体日期或近6个月等。"]
session clarification questions=[请提供统计的时间范围，例如具体日期或近6个月等。]
session request      nl=统计华东区的销售额 history=1
session clarify      clear=true questions=[]
session nl2sql       sql="SELECT DATE_FORMAT(date, '%Y-%m') AS month, SUM(amount) ..." attempts=1
session execute      rows=7 total_count=7 truncated=false
session output       kind=option type=line title="华东区近6个月销售额统计"
```

SQL 日志为单条执行记录，`data` 字段携带完整查询结果：

```text
node=execute phase=done sql="SELECT region, SUM(amount) ..." duration_ms=17 rows=5 total_count=5 truncated=false data="{\"columns\":[\"region\",\"total_sales\"],\"rows\":[[\"华南\",\"500085.69\"],...]}"
```

每条记录带 `category`（`llm`/`sql`/`session`）与 `node`/`phase` 等属性，
便于 `grep` 检索，例如：

```bash
grep "node=nl2sql" logs/llm_*.log        # 查看 NL2SQL 的 LLM 交互（请求/响应原文）
grep "category=sql" logs/all_*.log       # 在汇总中过滤 SQL 执行记录
grep "session clarify" logs/session_*.log # 查看意图判定过程
```

## 可观测性（Callback）

`debug.enable_callback: true` 时，CLI 会通过 `compose.WithCallbacks` 注入全局回调处理器
[`pipeline.NewCallbackLogger`](pipeline/callback.go)，对四个关键节点
（`clarify` / `nl2sql` / `execute` / `option_gen`）记录 `OnStart / OnEnd / OnError` 日志，
输出节点名称、耗时与中间产物：

- `clarify`：`clear` 判定结果、澄清问题列表；
- `nl2sql`：生成的 SQL 与 reason；
- `execute`：返回列、行数（`total_count`）、是否截断（`truncated`）；
- `option_gen`：生成的 ECharts option。

日志示例：

```text
time=... level=INFO msg="pipeline: node start" node=clarify
time=... level=INFO msg="pipeline: node end" node=clarify duration_ms=452 output="map[clear:true questions:[]]"
time=... level=INFO msg="pipeline: node end" node=nl2sql duration_ms=1783 output="map[reason:... sql:SELECT ... FROM sales ...]"
time=... level=INFO msg="pipeline: node end" node=execute duration_ms=23 output="map[columns:[region product amount] total_count:2 truncated:false]"
time=... level=INFO msg="pipeline: node end" node=option_gen duration_ms=621 output="map[kind:option option:map[type:bar ...]]"
```

以库方式集成时同样可以注入（`cfg.Debug.EnableCallback` 控制开关）：

```go
opts := []compose.Option{}
if cfg.Debug.EnableCallback {
    opts = append(opts, compose.WithCallbacks(pipeline.NewCallbackLogger(slog.Default())))
}
out, err := runnable.Invoke(ctx, query, opts...)
```

## Eino Dev 可视化调试（B7）

通过 [Eino Dev](https://www.cloudwego.io/zh/docs/eino/core_modules/devops/visual_debug_plugin_guide/) 插件可以对
`nl2chart` 这张 Graph 进行可视化调试：查看图拓扑、从任意节点 mock 输入开始执行、逐节点查看输入/输出与耗时。

### 启用

在 `config.yaml` 中打开开关：

```yaml
debug:
  devops:
    enable: true      # 启动 Eino Dev 调试服务
    ip: 127.0.0.1     # 监听地址（默认仅本机可连）
    port: "52538"     # 监听端口
```

CLI 会在构建流水线（图编译）**之前**启动调试服务，因此编译后的 `nl2chart` 图会被自动注册；运行完一次查询后进程
会保持存活，直到按 `Ctrl+C` 退出，保证调试服务持续可用：

```bash
go run ./cmd/demo -c config.yaml "统计近6个月华东区各产品的销售额"
```

启动后终端会打印类似提示：

```
[devops] eino dev server listening on http://127.0.0.1:52538, press Ctrl+C to exit
```

### 连接插件

1. 在 Eino Dev 插件中打开「调试」功能，配置调试地址为 `127.0.0.1:52538`，确认后连接状态指示器变绿；
2. 在图列表中选择 `nl2chart`；
3. 点击「Test Run」从 START 节点执行，或从任意中间节点（如 `nl2sql`）开始 mock 输入调试；
4. 调试区域会按执行顺序展示每个节点的输入、输出与耗时。

不安装插件也可以直接访问 `http://127.0.0.1:52538` 或用 curl 调用调试 API，例如查询已注册的图：

```bash
curl http://127.0.0.1:52538/eino/devops/debug/v1/graphs
```

> 注意：调试服务默认仅监听 `127.0.0.1`。若需远程调试，将 `debug.devops.ip` 设为 `0.0.0.0` 并确保端口可访问，
> 但需注意这会暴露调试接口，存在安全风险。

## 测试

```bash
go build ./... && go test ./...
```

冒烟测试（`pipeline/smoke_test.go`）使用实现 `model.BaseChatModel` 的 fake chat model
与 fake datasource，按系统提示词返回预设 JSON，**无需任何网络访问**，验证完整图拓扑：

- `TestSmokeClearQuestionProducesOption`：清晰问题 → `clarify → nl2sql → execute → option_gen`，同时校验全局回调日志记录四个节点；
- `TestSmokeVagueQuestionClarifiesThenProducesOption`：模糊问题 → `clarify → to_clarification`（不执行 SQL），补充时间范围后 → 完整链路出 option。

## 里程碑

- M1 项目骨架与依赖 —— ✅
- M2 模型层与配置 —— ✅
- M3 数据库元数据与查询 —— ✅
- M4 图编排与节点 —— ✅
- M5 回调可观测、示例数据、冒烟测试、README —— ✅
- M6 沙箱脚本执行（Router 复杂度分流 + gen_queries 查询生成 + gen_analysis 脚本生成 + Docker 沙箱执行）—— ✅
