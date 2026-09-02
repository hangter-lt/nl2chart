package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/prompt"
	"github.com/cloudwego/eino/schema"

	"nl2chart/config"
	"nl2chart/datasource"
	"nl2chart/guard"
)

// genAnalysisSystemPrompt 是分析脚本生成节点的系统提示，要求 LLM 输出
// {"script": string, "reason": string} 形式的 JSON。
// script 为可直接在受限 Python 3.12 沙箱内运行的纯数据分析脚本，脚本只读取
// 已注入的输入数据文件、只做数据分析，不得连接任何数据库。
const genAnalysisSystemPrompt = `你是数据可视化系统的 Python 数据分析专家。请基于用户请求、已执行的 SQL 查询及其结果，生成一个可直接在受限 Python 3.12 沙箱内运行的纯数据分析脚本（script）。

【运行环境与依赖约束】
- Python 3.12 标准库（json/os/sys/statistics/collections/io/re/datetime/math 等内置模块）可任意 import；
- 第三方依赖仅限下面给出的白名单包（numpy/pandas/scipy/sklearn/statsmodels/openpyxl/pyarrow 等），严禁 import 白名单之外的任何第三方模块，严禁 pip 安装依赖；
- 严禁 import 任何数据库驱动模块，包括但不限于 sqlalchemy、pymysql、psycopg2、oracledb、clickhouse_connect。

【数据输入】
- 脚本唯一可用的数据源是固定路径 /workspace/input_data.json，该文件由主链路在沙箱外执行 queries 后自动注入容器；
- 脚本内只能读取该文件，禁止访问 os.environ["DB_DSN"]、os.environ["DB_PASSWORD"] 等任何数据库连接信息或环境变量；
- 示例：
    import json
    import pandas as pd
    with open("/workspace/input_data.json", "r", encoding="utf-8") as f:
        data = json.load(f)
    # data["queries"] 为各 SQL 结果集列表，每个元素包含 columns/rows/types，可按需遍历合并多个结果集
    df = pd.DataFrame(data["queries"][0]["rows"], columns=data["queries"][0]["columns"])

【输出契约】
- 仅将最终结果 JSON 写到标准输出（print 或 json.dump 到 sys.stdout），格式必须为结果对象：columns 字段为列名字符串数组、rows 字段为行数据二维数组、types 字段为列类型数组（number/string/boolean/time）；
- types 请尽量给出，并保证每列类型与实际数据一致：整数/浮点数为 number、日期时间为 time、布尔为 boolean、文本为 string；
- rows 中每个元素必须是 JSON 可序列化的原生标量（str/int/float/bool/None）；若使用 pandas/numpy 得到结果，务必先转换为原生类型（如 df.astype(object).values.tolist() 或在 json.dump 时使用 default=str），严禁直接序列化 numpy.int64/numpy.float64 等类型，否则会导致结果污染或序列化失败；
- 日志与调试信息一律写到标准错误（sys.stderr），严禁写入 stdout 污染结果；
- 脚本正常结束退出码为 0；失败时向 stderr 写明错误原因并以非 0 退出。

【禁止】
- 禁止安装依赖；禁止调用子进程或系统命令（os.system/os.popen/subprocess/shutil 等）；禁止写入文件系统（容器只读，仅允许读取 /workspace/input_data.json）；禁止连接网络；禁止访问环境变量中的 DB_DSN/DB_PASSWORD；禁止交互输入；
- 不引入任何配置文件。

【输出格式】
输出一个 JSON 对象，且必须恰好包含两个字段：
  - script 字段：字符串，完整的 Python 脚本源码
  - reason 字段：字符串，简要说明该脚本如何回答用户请求

只输出 JSON 对象本身，不要使用 markdown 代码块，不要附带任何解释。`

// genAnalysisResult 是 gen_analysis 节点要求 LLM 返回的结构化输出：生成的
// Python 脚本及其生成理由。
type genAnalysisResult struct {
	Script string `json:"script"`
	Reason string `json:"reason"`
}

// GenAnalysisNode 是 Python 分析脚本生成节点：结合用户请求、已执行的 SQL
// 查询及其结果、依赖白名单与输入数据契约，生成可在沙箱内做纯数据分析的
// Python 脚本。
type GenAnalysisNode struct {
	cm        model.BaseChatModel
	cfg       *config.Config
	template  prompt.ChatTemplate
	metaCache datasource.MetaCache
	// allowlist requirements.txt 解析出的第三方包顶层 import 名集合。
	allowlist map[string]bool
}

// requirementsRel 是 requirements.txt 相对项目根的路径，构造节点时从工作
// 目录向上回溯查找；测试可改写以模拟白名单文件缺失。
var requirementsRel = filepath.Join("docker", "python-sandbox", "requirements.txt")

// NewGenAnalysis 创建分析脚本生成节点，并预置系统提示、依赖白名单、元数据
// 占位与历史占位的聊天模板。元数据缓存与 requirements.txt 白名单必须可用。
func NewGenAnalysis(ctx context.Context, cfg *config.Config, metaCache datasource.MetaCache, chatModel ...model.BaseChatModel) (*GenAnalysisNode, error) {
	if metaCache == nil {
		return nil, errors.New("gen_analysis: meta cache is nil")
	}
	cm, err := resolveChatModel(ctx, cfg, chatModel...)
	if err != nil {
		return nil, fmt.Errorf("gen_analysis: create chat model: %w", err)
	}

	path, err := locateRequirementsFile()
	if err != nil {
		return nil, err
	}
	allowlist, err := loadAllowlistModules(path)
	if err != nil {
		return nil, err
	}

	template := prompt.FromMessages(schema.FString,
		schema.SystemMessage(genAnalysisSystemPrompt+
			"\n\n可用数据库表结构：\n{schema}"+
			"\n\n第三方依赖白名单（脚本只允许 import 以下包，配合标准库使用）：\n{allowlist}"+
			"\n\n{current_time}"),
		schema.MessagesPlaceholder("history", true),
		schema.UserMessage("用户请求：{question}\n\n已执行的 SQL 查询：\n{queries}\n\n查询结果 JSON：\n{input_data}\n\n请生成纯数据分析脚本。"),
	)

	return &GenAnalysisNode{cm: cm, cfg: cfg, template: template, metaCache: metaCache, allowlist: allowlist}, nil
}

// Invoke 把用户请求、已执行的查询及其结果转换为 Python 分析脚本：按候选表
//（无候选表时全量兜底）加载表结构，渲染模板后调用 LLM，并校验其结构化
// JSON 输出（script + reason）与 import 白名单。整个生成过程由 withRetry
// 包住，越界 import 等校验失败时把错误追加进消息，引导模型重输出；重试仍
// 失败返回错误。
func (n *GenAnalysisNode) Invoke(ctx context.Context, st *State) (*State, error) {
	if st == nil || strings.TrimSpace(st.NL) == "" {
		return nil, errors.New("gen_analysis: query.nl is empty")
	}
	if len(st.ScriptQueries) == 0 {
		return nil, errors.New("gen_analysis: script_queries is empty")
	}

	// 按候选表决定用于提示的表结构文本：有候选表只加载候选表明细，
	// 无候选表加载全量元数据兜底。
	var schemaText string
	if len(st.CandidateTables) > 0 {
		tables, err := n.metaCache.GetTablesByNames(ctx, st.CandidateTables)
		if err != nil {
			return nil, fmt.Errorf("gen_analysis: load candidate tables: %w", err)
		}
		schemaText = formatMetadata(tables)
	} else {
		tables, err := n.metaCache.GetAllTables(ctx)
		if err != nil {
			return nil, fmt.Errorf("gen_analysis: load all tables: %w", err)
		}
		schemaText = formatMetadata(tables)
	}

	inputData := "(no data)"
	if len(st.ScriptInputData) > 0 {
		inputData = string(st.ScriptInputData)
		if len(inputData) > guard.MaxPromptDataBytes {
			inputData = guard.ClampForPrompt(inputData, guard.MaxPromptDataBytes) + "\n(查询结果已按大小截断)"
		}
	}

	messages, err := n.template.Format(ctx, map[string]any{
		"schema":       guard.WrapUntrusted("schema", schemaText),
		"allowlist":    formatAllowlist(n.allowlist),
		"history":      buildQAMessages(st.History),
		"question":     guard.WrapUntrusted("user_input", st.NL),
		"queries":      guard.WrapUntrusted("queries", formatQueriesForPrompt(st.ScriptQueries)),
		"input_data":   guard.WrapUntrusted("input_data", inputData),
		"current_time": requestCurrentTime(st),
	})
	if err != nil {
		return nil, fmt.Errorf("gen_analysis: format template: %w", err)
	}

	// generateOnce 执行一次生成尝试：日志、调用模型、解析与校验结构化输出
	// 及 import 白名单。retryHint 非空时作为补充消息告知模型上次被拒原因。
	generateOnce := func(ctx context.Context, baseMessages []*schema.Message, retryHint string) (*genAnalysisResult, error) {
		msgs := baseMessages
		if retryHint != "" {
			msgs = append(append([]*schema.Message{}, baseMessages...), schema.UserMessage(retryHint))
		}

		logLLM(ctx, "gen_analysis", "request",
			slog.Int("message_count", len(msgs)),
			slog.String("user_request", st.NL),
			slog.Int("history", len(st.History)),
			slog.Bool("retry", retryHint != ""),
			slog.String("messages", messagesJSON(msgs)),
		)

		msg, err := n.cm.Generate(ctx, msgs, model.WithTemperature(temperatureFor("gen_analysis", n.cfg.Model.Temperature)))
		if err != nil {
			logLLM(ctx, "gen_analysis", "error", slog.String("error", err.Error()))
			return nil, fmt.Errorf("gen_analysis: generate: %w", err)
		}

		// 解析并校验结构化输出：JSON 可解析、script 与 reason 非空、脚本
		// import 均属于标准库或白名单；任一不满足都触发重试。
		var out genAnalysisResult
		if err := json.Unmarshal([]byte(extractJSON(msg.Content)), &out); err != nil {
			logLLM(ctx, "gen_analysis", "response_invalid", slog.String("raw", msg.Content), slog.String("error", err.Error()))
			return nil, fmt.Errorf("gen_analysis: parse model output as JSON: %w", err)
		}
		if strings.TrimSpace(out.Script) == "" {
			return nil, errors.New("gen_analysis: generated script is empty")
		}
		if strings.TrimSpace(out.Reason) == "" {
			return nil, errors.New("gen_analysis: generated reason is empty")
		}
		if err := checkImports(out.Script, n.allowlist); err != nil {
			return nil, fmt.Errorf("gen_analysis: import check failed: %w", err)
		}

		logLLM(ctx, "gen_analysis", "response",
			slog.String("raw", msg.Content),
			slog.String("reason", truncate(out.Reason, 300)),
			slog.String("script", truncate(out.Script, 500)),
		)
		return &out, nil
	}

	out, attempts, err := withRetry(ctx, n.cfg.Retry.MaxAttempts, time.Duration(n.cfg.Retry.InitialBackoff), func(ctx context.Context, lastErr error) (*genAnalysisResult, error) {
		retryHint := ""
		if lastErr != nil {
			retryHint = fmt.Sprintf(
				"上一次生成的脚本被拒绝：%v。请只输出一个合法的 JSON 对象 {\"script\": string, \"reason\": string}；script 只能 import Python 标准库与白名单包，只能读取 /workspace/input_data.json，不得调用子进程/系统命令、不得 import 任何数据库驱动。", lastErr)
		}
		return generateOnce(ctx, messages, retryHint)
	})
	if err != nil {
		return nil, err
	}

	st.Script = out.Script
	st.ScriptReason = out.Reason
	st.ScriptAttempts = attempts
	return st, nil
}

// formatQueriesForPrompt 把 SQL 查询列表格式化为提示文本中的编号列表。
func formatQueriesForPrompt(queries []ScriptQuery) string {
	var b strings.Builder
	for i, q := range queries {
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, q.DataSource, q.SQL)
	}
	return b.String()
}

// formatAllowlist 把白名单包集合排序后格式化为逗号分隔的文本。
func formatAllowlist(allowlist map[string]bool) string {
	names := make([]string, 0, len(allowlist))
	for name := range allowlist {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// locateRequirementsFile 从工作目录向上回溯查找 requirements.txt，最多
// 回溯 6 层，适配在任意包目录下运行测试/程序的情形。
func locateRequirementsFile() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("gen_analysis: get working directory: %w", err)
	}
	for i := 0; i < 6; i++ {
		candidate := filepath.Join(dir, requirementsRel)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("gen_analysis: locate %s from working directory: not found", requirementsRel)
}

// loadAllowlistModules 解析 requirements.txt：逐行提取包名（忽略注释与
// 空行、截断版本约束），并映射为 Python import 的顶层模块名集合。
func loadAllowlistModules(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("gen_analysis: read requirements.txt: %w", err)
	}
	set := make(map[string]bool)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.IndexAny(line, "=<>"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		set[normalizeDistName(line)] = true
	}
	if len(set) == 0 {
		return nil, errors.New("gen_analysis: requirements.txt contains no packages")
	}
	return set, nil
}

// distToImport 维护 pip 分发名到 Python import 顶层模块名的特殊映射；
// 未命中的包名按「小写 + 连字符转下划线」规范化。
var distToImport = map[string]string{
	"scikit_learn":    "sklearn",
	"psycopg2_binary": "psycopg2",
	"python_dateutil": "dateutil",
}

// normalizeDistName 把 pip 分发名转换为 Python import 使用的顶层模块名。
// 含 "." 的包（如 backports.zstd）取第一段作为顶层模块名。
func normalizeDistName(dist string) string {
	key := strings.ToLower(strings.ReplaceAll(dist, "-", "_"))
	if mapped, ok := distToImport[key]; ok {
		return mapped
	}
	if i := strings.Index(key, "."); i >= 0 {
		return key[:i]
	}
	return key
}

// stdlibModules 是 Python 3.12 sys.stdlib_module_names 的常用子集（含 tasks
// 列举的 json/os/sys/statistics/collections/io/re/datetime/math 等）。子进程
// 类模块（subprocess/pty 等）虽然属于标准库，但会被下方禁止调用字符串检查
// 额外拦截，避免脚本在沙箱内拉起子进程。
var stdlibModules = map[string]bool{
	"abc": true, "argparse": true, "array": true, "ast": true, "asyncio": true,
	"base64": true, "bdb": true, "binascii": true, "bisect": true, "builtins": true,
	"bz2": true, "calendar": true, "cmath": true, "cmd": true, "code": true,
	"codecs": true, "codeop": true, "collections": true, "colorsys": true,
	"compileall": true, "concurrent": true, "configparser": true, "contextlib": true,
	"contextvars": true, "copy": true, "copyreg": true, "csv": true, "ctypes": true,
	"dataclasses": true, "datetime": true, "dbm": true, "decimal": true, "difflib": true,
	"dis": true, "email": true, "encodings": true, "enum": true, "errno": true,
	"faulthandler": true, "fcntl": true, "filecmp": true, "fileinput": true,
	"fnmatch": true, "fractions": true, "ftplib": true, "functools": true, "gc": true,
	"getopt": true, "getpass": true, "gettext": true, "glob": true, "graphlib": true,
	"grp": true, "gzip": true, "hashlib": true, "heapq": true, "hmac": true,
	"html": true, "http": true, "imaplib": true, "imghdr": true, "importlib": true,
	"inspect": true, "io": true, "ipaddress": true, "itertools": true, "json": true,
	"keyword": true, "linecache": true, "locale": true, "logging": true, "lzma": true,
	"mailbox": true, "marshal": true, "math": true, "mimetypes": true, "mmap": true,
	"modulefinder": true, "msvcrt": true, "multiprocessing": true, "netrc": true,
	"nntplib": true, "numbers": true, "operator": true, "os": true, "pathlib": true,
	"pdb": true, "pickle": true, "pickletools": true, "pkgutil": true, "platform": true,
	"plistlib": true, "poplib": true, "posix": true, "pprint": true, "profile": true,
	"pstats": true, "pty": true, "pwd": true, "py_compile": true, "pyclbr": true,
	"pydoc": true, "queue": true, "quopri": true, "random": true, "re": true,
	"readline": true, "reprlib": true, "resource": true, "rlcompleter": true,
	"runpy": true, "sched": true, "secrets": true, "select": true, "selectors": true,
	"shelve": true, "shlex": true, "shutil": true, "signal": true, "site": true,
	"smtplib": true, "socket": true, "socketserver": true, "sqlite3": true, "ssl": true,
	"statistics": true, "string": true, "stringprep": true, "struct": true,
	"subprocess": true, "sunau": true, "symbol": true, "symtable": true, "sys": true,
	"sysconfig": true, "syslog": true, "tabnanny": true, "tarfile": true,
	"tempfile": true, "termios": true, "textwrap": true, "threading": true, "time": true,
	"timeit": true, "token": true, "tokenize": true, "tomllib": true, "trace": true,
	"traceback": true, "tracemalloc": true, "tty": true, "turtle": true, "types": true,
	"typing": true, "unicodedata": true, "unittest": true, "urllib": true, "uu": true,
	"uuid": true, "venv": true, "warnings": true, "wave": true, "weakref": true,
	"webbrowser": true, "winreg": true, "winsound": true, "wsgiref": true,
	"xdrlib": true, "xml": true, "xmlrpc": true, "zipapp": true, "zipfile": true,
	"zipimport": true, "zlib": true, "zoneinfo": true, "__future__": true,
}

// disallowedPatterns 是被禁止的子进程/系统命令调用字符串：规范禁止脚本
// 调用子进程，因此即便 subprocess/shutil 属于标准库，出现这些字符串也一律
// 拒绝（os.system/os.popen 是 os 内的危险调用入口）。
var disallowedPatterns = []string{"os.system", "os.popen", "subprocess", "shutil"}

// disallowedDBDrivers 是禁止在纯数据分析脚本中出现的顶层数据库驱动模块名，
// 即使它们在 requirements.txt 白名单内也显式拒绝。
var disallowedDBDrivers = map[string]bool{
	"sqlalchemy": true, "pymysql": true, "psycopg2": true,
	"oracledb": true, "clickhouse_connect": true,
}

// checkImports 对脚本做生成后静态检查：
//  1. 解析脚本中所有 import / from ... import ... 语句的顶层模块名，
//     目标模块必须属于 Python 3.12 标准库集合或白名单包集合，否则报错；
//     数据库驱动模块（sqlalchemy/pymysql/psycopg2/oracledb/clickhouse_connect）
//     即使在白名单内也被显式拒绝；
//  2. 拒绝出现子进程/系统命令调用字符串（os.system/os.popen/subprocess/
//     shutil）。
func checkImports(script string, allowlist map[string]bool) error {
	for _, mod := range extractTopLevelImports(script) {
		if disallowedDBDrivers[mod] {
			return fmt.Errorf("脚本 import 了被禁止的数据库驱动 %q：分析脚本只能从 /workspace/input_data.json 读取数据，禁止连接数据库", mod)
		}
		if stdlibModules[mod] || allowlist[mod] {
			continue
		}
		return fmt.Errorf("脚本 import 了白名单之外的模块 %q：仅允许 Python 标准库与 requirements.txt 白名单包", mod)
	}
	for _, pattern := range disallowedPatterns {
		if strings.Contains(script, pattern) {
			return fmt.Errorf("脚本包含被禁止的子进程/系统命令调用 %q（沙箱禁止子进程）", pattern)
		}
	}
	return nil
}

// extractTopLevelImports 提取脚本中所有 import / from ... import 语句的顶层
// 模块名（去重）。对 "import numpy as np"、"import a, b"、"from sklearn.cluster
// import KMeans" 等常见形式均能正确取到首段模块名。
func extractTopLevelImports(script string) []string {
	var mods []string
	seen := make(map[string]bool)
	add := func(name string) {
		top := name
		if i := strings.IndexAny(top, " ."); i >= 0 {
			top = top[:i]
		}
		top = strings.TrimSpace(top)
		if top != "" && !seen[top] {
			seen[top] = true
			mods = append(mods, top)
		}
	}

	for _, line := range strings.Split(script, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "import "):
			rest := strings.TrimPrefix(line, "import ")
			if i := strings.Index(rest, " #"); i >= 0 {
				rest = rest[:i]
			}
			for _, part := range strings.Split(rest, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				if i := strings.Index(part, " as "); i >= 0 {
					part = part[:i]
				}
				add(part)
			}
		case strings.HasPrefix(line, "from "):
			rest := strings.TrimPrefix(line, "from ")
			if i := strings.Index(rest, " import "); i >= 0 {
				mod := strings.TrimSpace(rest[:i])
				add(mod)
			}
		}
	}
	return mods
}
