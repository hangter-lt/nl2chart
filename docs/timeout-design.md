# 查询超时机制设计说明

> 本文档只聚焦「超时」这一件事:如何防止 SQL 查询过慢拖垮数据库与应用连接池。
> limit(返回行数/截断)与数据降采样是独立的保护机制,不在本文档范围内。

## 1. 目标与范围

- **目标**:在数据库查询真正执行前/执行中,用最小改动挡住慢查询,避免拖库、拖死连接池或拖死 HTTP 连接。
- **适用数据源**:`mysql` / `postgres` / `clickhouse` / `oracle` / `sqlserver`。
- **范围之外**:EXPLAIN 预检、limit 注入、结果降采样、自动降级重查,均不在此处展开。

## 2. 既定决策

这三条是本次设计排坑时明确定下的边界,后续实现需一致遵守:

1. **超时后不返回部分结果**:查询超时一律视为失败,直接返回 `TIMEOUT`,不携带已取到的部分行。
2. **不自动降级重查**:超时不触发"放宽时间/换粗粒度再查一次"的兜底逻辑。
3. **保持 client 端 context 取消为主,不引入会话级语句超时变量**:避免会话状态泄漏与"用后复位"的复杂度。

## 3. 超时分层模型

超时统一抽象为两层:

| 层 | 作用 | 现状 |
|---|---|---|
| `query_timeout`(主) | 查询执行的总预算,客户端 context 取消 | ✅ 已实现 |
| `connect_timeout` + `socket/read_timeout`(兜底) | 建立连接、网络读写的僵死保护 | ✅ 已实现 |

约束关系:**`read_timeout > query_timeout`**。让 `query_timeout` 先触发并主动取消查询,`read_timeout` 只做最后兜底,防止连接僵死。

### 3.1 主超时:query_timeout(已实现)

- 实现位置:`datasource/executor.go` 的 `execQuery`,通过 `context.WithTimeout(ctx, timeout)` + `db.QueryContext` 实现。
- 触发方式:context 超时 → Go 驱动对当前查询发起 cancel。
- 特点:**零会话状态**,不存在"复位会话参数"问题。
- **配置约束**:`query_timeout` 可省略,缺省回退默认 `30s`;也可直接写在各库 DSN 中(以各驱动支持的连接/读写超时参数为准),系统不再强制要求显式配置。

### 3.2 兜底超时:connect / read(已实现)

- `connect_timeout`:建立数据库连接的最大等待时间。
- `socket/read_timeout`:连接建立后,读写层面的网络超时兜底。

这两者都是 **DSN/驱动参数**,不属于会话级状态,补起来最干净。

## 4. 边界行为

### 4.1 触发流程

```
收到 SQL
  → 只读校验(ValidateSQL,已有)
  → 建立带 query_timeout 的 context
  → 执行查询
      ├─ 正常返回        → 成功
      └─ context 超时    → driver cancel → 返回 TIMEOUT
```

### 4.2 超时结果约定

- 状态:`TIMEOUT`(错误)。
- 错误分类:`STATEMENT_TIMEOUT`。
- 不携带部分结果(`partial` 恒为 false)。
- 不进入降级重查。

### 4.3 重试规则

- **网络/连接类错误**可与超时区分,沿用现有 retry 策略。
- **`STATEMENT_TIMEOUT` 不重试**(重试无意义,且会重复占用资源)。
- **DML 一律不重试**(本系统为只读,默认不涉及)。

### 4.4 取消可靠性(遗留风险,需如实认知)

context 取消对部分库是"客户端 cancel + 断连",**不保证服务端立刻终止查询**。Oracle、SQL Server 尤其可能出现短时残留的孤儿查询。当前阶段可接受该权衡:

- 连接会被取消/断连回收;
- 极端情况下服务端查询可能多跑一小段才被回收。

若后续观察到慢查询真正拖垮数据库,再针对 Oracle/SQL Server 补"执行后 kill/cancel + 连接标记失效",并为 PG/MySQL 引入原生语句超时(那时才需要处理会话复位)。

### 4.5 连接池

- 现有连接池由 `applyPool` 管理:`MaxOpen/MaxIdle = max_concurrency`,`ConnMaxLifetime = 30 分钟`。
- 超时/取消后的连接交给连接池 + 生命周期自然回收,当前不额外做"主动标记失效"。

### 4.6 与脚本执行的结合

Python 沙箱场景是"双重超时",两层独立计时,任一触发都终止:

- 单条 SQL:`query_timeout`。
- 脚本整体:`sandbox.timeout`(默认 60s,见配置)。

## 5. 配置参数

### 5.1 现有参数(已实现)

| YAML 路径 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `datasources[].query_timeout` | 时长 | `30s` | 单次查询执行超时(主超时),缺省回退默认;也可直接写在各库 DSN 中 |
| `datasources[].max_rows` | int | `1000` | 单次查询最大返回行数(独立于超时,保留现状) |
| `datasources[].max_concurrency` | int | `4` | 连接池最大并发/空闲连接数 |

### 5.2 新增参数(已实现)

| YAML 路径 | 类型 | 建议默认 | 说明 |
|---|---|---|---|
| `datasources[].connect_timeout` | 时长 | `5s` | 建立数据库连接的最大等待时间 |
| `datasources[].read_timeout` | 时长 | `query_timeout + 缓冲`(如 `35s`) | 网络读写兜底,须大于 `query_timeout` |

建议的 YAML 片段:

```yaml
datasources:
  - name: orders_mysql
    type: mysql
    dsn: "user:password@tcp(mysql-host:3306)/orders?charset=utf8&parseTime=True&loc=Local"
    query_timeout: 30s     # 已有
    connect_timeout: 5s    # 建议新增
    read_timeout: 35s      # 建议新增,须 > query_timeout
```

## 6. 各库兜底超时参数映射

连接超时与读写超时落在各驱动/DSN 上,命名不同,见下表:

| 数据库 | connect_timeout | socket/read_timeout | 原生语句超时(暂不启用) |
|---|---|---|---|
| MySQL | DSN `timeout` | DSN `readTimeout` / `writeTimeout` | `max_execution_time`(仅 SELECT) |
| PostgreSQL(pgx) | DSN `connect_timeout` | 主要靠 context,无独立 readTimeout | `statement_timeout` |
| ClickHouse | DSN `connect_timeout` / `dial_timeout` | DSN `read_timeout` / `write_timeout` | `max_execution_time` |
| Oracle | 连接串 connect timeout | 主要靠 context 取消 | 无原生语句超时 |
| SQL Server | 连接串 `connection timeout` | 主要靠 context | 无直接语句超时 |

实现说明:`connect_timeout` 对五库均会注入各自 DSN;`read_timeout` 仅对 MySQL(`readTimeout`/`writeTimeout`)与 ClickHouse(`read_timeout`)实际注入,PG/Oracle/SQL Server 无独立 readTimeout 参数,继续依赖 context 取消。

## 7. 演进方向(不在当前范围)

- 引入 EXPLAIN 预检,在执行前拦截高风险查询。
- 为 Oracle/SQL Server 增加服务端 kill/cancel 兜底,彻底消除孤儿查询。
- 为 PG/MySQL 启用原生语句超时时,同步设计"会话参数复位"策略。