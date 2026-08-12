# nl2chart-python:3.12 — Python 数据分析沙箱镜像

> 面向 LLM/执行器 的镜像使用契约。所有脚本在此镜像内运行：**仅做数据分析、不内置任何数据库驱动、运行时强制断网，禁止安装依赖、无 shell、无网络工具**。

## 1. 镜像概述

| 项 | 值 |
|---|---|
| 镜像 tag | `nl2chart-python:3.12`（构建机本地产出） |
| 镜像大小 | 952 MB（去除数据库驱动后比原 1.06 GB 减小约 110 MB） |
| 基础镜像 | `python:3.12.13-slim-bookworm`（Debian bookworm，非 Alpine） |
| 基础镜像 digest | `sha256:4766d8b510c428e595d74b9cc5bbb2fae8e26316fffb4adc89908d79aacd58a2`（固定，防漂移） |
| 平台 | 当前已验证 `linux/amd64`（多架构限制见 §8） |
| 入口 | `ENTRYPOINT ["python", "-B"]`，脚本路径作为参数直接执行，无 shell 参与 |

## 2. 内置依赖（全部精确版本锁定，无浮动版本）

### 数据分析核心
```
numpy==2.5.2  pandas==3.0.5  scipy==1.18.0  scikit-learn==1.9.0
statsmodels==0.14.6  openpyxl==3.1.5  pyarrow==25.0.1  tzdata==2026.3
```

### 数据库驱动
```
无 — 镜像不内置任何数据库驱动（SQLAlchemy/PyMySQL/psycopg2/oracledb/clickhouse_connect 均不存在）
```

### 传递依赖（9 个，pip freeze 完整锁定）
```
et_xmlfile==2.0.0  joblib==1.5.3  narwhals==2.24.0  packaging==26.3
patsy==1.0.2  python-dateutil==2.9.0.post0  six==1.17.0
threadpoolctl==3.6.0  typing_extensions==4.16.0
```

**镜像不含任何数据库驱动**：脚本 import 任一数据库驱动模块都会报 ModuleNotFoundError；配合运行时 `--network none`，沙箱彻底无法连接数据库。

## 3. 安全加固（镜像内建）

| 限制 | 实现 |
|---|---|
| 禁止安装新依赖 | 已删除 pip/setuptools/wheel，`import pip` / `python -m pip` 均报 No module named pip |
| 无数据库驱动 | 未安装 SQLAlchemy/PyMySQL/psycopg2/oracledb/clickhouse_connect，import 即 ModuleNotFoundError |
| 运行时强制断网 | 运行命令必须携带 `--network none`，杜绝 socket/http 等任何网络连接（含直连 DB 端口） |
| 无 shell | `/bin/sh`、`/bin/dash` 已删除 |
| 无网络工具 | curl/wget/apt-get/apt 已删除，无法作为网络跳板 |
| 非 root | `USER 10001`（容器内 UID=10001） |
| 无字节码残留 | 构建期清空 `__pycache__`、删除 `/root/.cache` 等 |

**注意**：容器内删除 shell 导致 `docker exec` 无法进入容器（没有可执行 shell），这是预期行为；调试请走 Dockerfile 构建期或换调试镜像。

## 4. 环境确定性（镜像预设 ENV）

```
TZ=UTC  LANG=C.UTF-8  LC_ALL=C.UTF-8
PYTHONIOENCODING=utf-8  PYTHONDONTWRITEBYTECODE=1  PYTHONHASHSEED=0
PYTHONPYCACHEPREFIX=/tmp/pycache  HOME=/tmp/home
```

## 5. 构建

```bash
cd docker/python-sandbox
docker build -t nl2chart-python:3.12 .
```

- Dockerfile 为**多阶段构建**：builder 阶段装依赖并做构建期冒烟（8 个数据分析模块导入 + DB 驱动不可导入断言 + pandas 计算断言），final 阶段只拷贝 site-packages/bin 并加固。
- 注意：本 Dockerfile **不含** `# syntax=docker/dockerfile:1`（该指令会触发从 Docker Hub 拉取前端，离线/受限环境会失败）。
- 构建机若 Docker Hub 直连不可达，可先经镜像源拉取基础镜像并打标：
  ```bash
  docker pull docker.1ms.run/library/python:3.12.13-slim-bookworm
  docker tag docker.1ms.run/library/python:3.12.13-slim-bookworm python:3.12.13-slim-bookworm
  ```

## 6. 运行（标准执行命令）

```bash
# /host/path/run_xxx 为单次执行的运行目录，内含 script.py 与 input_data.json
docker run --rm -i \
  --name nl2chart-run \
  --read-only --tmpfs /tmp \
  --cap-drop ALL --security-opt no-new-privileges \
  --network none \
  --pids-limit 64 --memory 512m \
  -v /host/path/run_xxx:/workspace:ro \
  nl2chart-python:3.12 /workspace/script.py
```

要点：

- **只读根盘 + tmpfs /tmp**：脚本唯一可写区是 `/tmp`（`HOME`、`PYTHONPYCACHEPREFIX` 均指向其下）。
- **强制断网**：`--network none` 为必需参数，沙箱无任何网络命名空间，无法连接数据库或外网。
- **输入**：脚本路径作为 `python -B` 的参数传入；分析所需数据由宿主机预先写入运行目录（与脚本同目录）下的 `input_data.json`，整个目录以 `:ro` 挂载到 `/workspace`，脚本运行时只读该固定路径。
- **脚本**：放在运行目录中随目录一起挂载（`:ro`），或打包进镜像（`/workspace` 已预建）。
- **权限最小化**：`--cap-drop ALL` + `--no-new-privileges` + pids/memory 限制为推荐基线。

## 7. 执行契约（脚本必须遵守）

| 通道 | 约定 |
|---|---|
| 输入数据 | `/workspace/input_data.json`，由宿主机预先写入运行目录并随目录 `:ro` 挂载到 `/workspace`，脚本只读该固定路径 |
| stdout | 唯一的**结果 JSON**（`ensure_ascii=False` 可含中文），不得混入日志 |
| stderr | 日志/警告/堆栈（stdout 之外的任何过程输出都走 stderr） |
| 退出码 | 0 = 成功；非 0 = 异常（未捕获异常时堆栈在 stderr） |
| 禁止事项 | 不得 `pip install`、不得开子进程 shell、不得写根盘（只读）、不得做交互输入、不得连接数据库/网络 |

### 运行目录布局

执行器每次运行会创建一个独立的宿主运行目录，命名形如 `run_<unixnano>_<rand>`，目录内固定包含：

```
run_<id>/
├── script.py          # 待执行的 Python 脚本
└── input_data.json    # 当次输入数据（data 非空时写入）
```

整个 `run_<id>` 目录以只读方式挂载到容器的 `/workspace`，因此容器内固定路径为 `/workspace/script.py` 与 `/workspace/input_data.json`。

### 输入数据文件 `/workspace/input_data.json`

该文件由宿主机在启动容器前写入运行目录，格式为：

```json
{
  "queries": [
    {
      "name": "q0",
      "columns": ["region", "month", "amount"],
      "rows": [["华东", "2024-01", 120000], ["华东", "2024-02", 135000]],
      "types": ["string", "string", "number"]
    }
  ]
}
```

脚本通过标准 `open('/workspace/input_data.json')` 读取，禁止访问任何环境变量（如 `DB_DSN`、`DB_PASSWORD`）或尝试连接数据库、网络。

### 纯数据分析示例

```python
import json
import pandas as pd
from sklearn.cluster import KMeans

with open('/workspace/input_data.json', 'r', encoding='utf-8') as f:
    data = json.load(f)

# 取第一条查询结果构造 DataFrame
df = pd.DataFrame(data['queries'][0]['rows'], columns=data['queries'][0]['columns'])

# 示例：按 region 聚合后做 KMeans 聚类
agg = df.groupby('region')['amount'].sum().reset_index()
labels = KMeans(n_clusters=2, random_state=0, n_init='auto').fit_predict(agg[['amount']])
agg['cluster'] = labels.tolist()

result = {
    "columns": agg.columns.tolist(),
    "rows": agg.values.tolist()
}
print(json.dumps(result, ensure_ascii=False))
```

## 8. 已验证结论

- 构建成功（含构建期冒烟：8 个数据分析模块导入 + 数据库驱动不可导入断言 + pandas 计算断言），镜像可运行，大小 952MB。
- 运行期完整冒烟（`--network none` + 只读 + tmpfs + UID 10001 + 全量加固参数）：EXIT=0、stdout 合法 JSON、无 "Read-only file system" 错误；`import pymysql` 报 ModuleNotFoundError、socket 连接报 Network is unreachable。
- 输入数据文件 `/workspace/input_data.json` 随运行目录以 `:ro` 挂载正确注入，脚本只读分析后输出合法结果。
- 确定性：同一输入两次运行 stdout 逐字节一致（SHA1 相同）。
- 多架构：已尝试 `--platform linux/amd64,linux/arm64`，本机 Docker Hub 不可达导致 arm64 平台清单拉取失败，**仅产出 linux/amd64**；镜像源为 OCI 多架构索引，在可访问 Docker Hub 的环境执行 `docker buildx build --platform linux/amd64,linux/arm64 -t nl2chart-python:3.12 --push .` 即可产出双架构。

## 9. 冒烟测试

运行期冒烟脚本与输入数据放在同一运行目录，例如 `/host/path/run_smoke/script.py` 与 `/host/path/run_smoke/input_data.json`。执行器将运行目录以只读方式挂载到容器后启动：

```bash
# 先创建容器（不启动），运行目录整体挂载到 /workspace:ro
docker create --name nl2chart-smoke \
  --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges \
  --network none \
  --pids-limit 64 --memory 512m \
  -v /host/path/run_smoke:/workspace:ro \
  nl2chart-python:3.12 /workspace/script.py

# 启动并运行（无需 docker cp）
docker start -a nl2chart-smoke

# 清理容器
docker rm nl2chart-smoke
```

## 10. 关联规格文档

- 镜像构建规格：`.trae/specs/build-python-sandbox-image/spec.md`
- 镜像构建任务：`.trae/specs/build-python-sandbox-image/tasks.md`
- 镜像构建验收：`.trae/specs/build-python-sandbox-image/checklist.md`（全部 ✅）
- Python 分支改造（多 SQL 取数 + 纯分析脚本）：`.trae/specs/refactor-python-branch-data-injection/spec.md`
